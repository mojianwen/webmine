// version_service.go 储量成果版本的业务编排（API-119~124，页面 PG-45）。
//
// 这一层的职责只有三件：
//  1. 把"用户想干什么"翻译成"当前数据允不允许"（链是否存在、结果是否算完、状态对不对）；
//  2. 汇总两法结果（块段法为主口径，断面法作为校核口径一并返回）；
//  3. 组织状态迁移的参数，交给 repo 的唯一入口 VersionTransition。
//
// 不允许在这里出现 UPDATE ... status。理由见 version_repo.go 顶部。
package reserve

import (
	"context"
	"fmt"
	"strings"

	"gorm.io/gorm"

	"github.com/daoyuntech/webmine/internal/kernel/errs"
)

// CreateVersion 新建或更新成果版本（API-119）。
//
// 复用规则（重要）：同项目已有 draft 就直接覆盖它，而不是再插一条。
// 理由：PG-45 的实操是"算 → 调参 → 再算 → 再汇总"，若每次都新建，
// 一个上午就能攒出二十条同名草稿，且它们的 code 还得靠唯一键避让，
// 越避让越乱。设计也说"提交审批前 status='draft'，可反复重算"。
func (s *Service) CreateVersion(ctx context.Context, mineID, userID int64, in VersionCreateInput) (*VersionDetail, error) {
	if err := ValidateVersionCreate(&in); err != nil {
		return nil, err
	}

	blockSum, sectionSum, err := s.resolveMethodSummaries(ctx, mineID, in)
	if err != nil {
		return nil, err
	}

	// 主口径取块段法（与差异率分子一致），断面法只作为校核口径随详情返回。
	primary := blockSum
	if in.CalcMethod == CalcMethodSection {
		primary = sectionSum
	}

	v := &ReserveVersion{
		MineID:       mineID,
		ProjectID:    in.ProjectID,
		Code:         in.Code,
		Name:         in.Name,
		CalcMethod:   in.CalcMethod,
		VersionNo:    1,
		Status:       VersionStatusDraft,
		CreatedBy:    userID,
		UpdatedBy:    userID,
		TotalVolume:  f64ptr(primary.TotalVolume),
		TotalTonnage: primary.TotalTonnage,
		AvgGrades:    mustJSON(primary.AvgGrades),
		MetalMass:    mustJSON(primary.MetalMass),
	}
	if in.BlockChainID > 0 {
		v.BlockChainID = &in.BlockChainID
	}
	if in.SectionChainID > 0 {
		v.SectionChainID = &in.SectionChainID
	}
	if len(primary.CategorySummary) > 0 {
		v.CategorySummary = mustJSON(primary.CategorySummary)
	}

	var versionID int64
	err = s.repo.DB().WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		target := in.ReserveVersionID
		if target > 0 {
			cur, gerr := s.repo.VersionGet(ctx, mineID, target)
			if gerr != nil {
				return notFoundOr(gerr, "要更新的成果版本不存在或不属于该矿山")
			}
			if cur.Status != VersionStatusDraft {
				return errs.New(errs.CodeStateConflict, fmt.Sprintf(
					"该成果当前状态为「%s」，只有草稿才能修改；如需调整请新建版本", VersionStatusText(cur.Status)))
			}
			if cur.ProjectID != in.ProjectID {
				return badParamf("成果版本 %d 不属于项目 %d", target, in.ProjectID)
			}
		} else if draft, derr := s.repo.VersionFindDraft(ctx, tx, mineID, in.ProjectID); derr == nil {
			target = draft.ID
		} else if derr != ErrNotFound {
			return derr
		}

		if target > 0 {
			v.ID = target
			if uerr := s.repo.VersionUpdateDraft(ctx, tx, v, 0); uerr != nil {
				return uerr
			}
			versionID = target
			// 覆盖草稿也要留痕：谁在什么时候把草稿的数值换过一次，报告出争议时要能查。
			return insertVersionAudit(tx, mineID, userID, s.repo.UserNameByID(ctx, userID),
				auditVersionCreate, target, VersionStatusDraft, VersionStatusDraft, "覆盖草稿汇总")
		}

		id, ierr := s.repo.VersionInsert(ctx, tx, v)
		if ierr != nil {
			if isCheckViolation(ierr) {
				return badParamf("成果版本参数不合法（计算路径或状态取值不在白名单内）")
			}
			if isUniqueViolation(ierr) {
				return newErrWithDetails(errs.CodeCodeDup,
					fmt.Sprintf("成果编号「%s」在该项目下已存在同版本号的记录，请换一个编号", in.Code),
					map[string]any{"code": in.Code})
			}
			return ierr
		}
		versionID = id
		return insertVersionAudit(tx, mineID, userID, s.repo.UserNameByID(ctx, userID),
			auditVersionCreate, id, "", VersionStatusDraft, "新建成果版本")
	})
	if err != nil {
		return nil, err
	}
	return s.GetVersion(ctx, mineID, versionID)
}

// resolveMethodSummaries 按计算路径取两法汇总，并校验链条归属与类型。
func (s *Service) resolveMethodSummaries(ctx context.Context, mineID int64, in VersionCreateInput) (
	blockSum, sectionSum *MethodSummary, err error,
) {
	check := func(chainID int64, wantType, label string) error {
		projectID, calcType, cerr := s.repo.ChainBrief(ctx, mineID, chainID)
		if cerr != nil {
			return notFoundOr(cerr, fmt.Sprintf("%s计算链不存在或不属于该矿山", label))
		}
		if calcType != wantType {
			return badParamf("%s计算链的类型是 %s，不能当作%s使用（可能是两条链传反了）",
				label, calcType, label)
		}
		if projectID != in.ProjectID {
			return badParamf("%s计算链属于项目 %d，与本次成果的项目 %d 不一致", label, projectID, in.ProjectID)
		}
		return nil
	}

	if in.CalcMethod == CalcMethodBlock || in.CalcMethod == CalcMethodBoth {
		if cerr := check(in.BlockChainID, CalcMethodBlock, "块段法"); cerr != nil {
			return nil, nil, cerr
		}
		blockSum, err = s.repo.BlockChainSummary(ctx, mineID, in.BlockChainID)
		if err == ErrNotFound {
			return nil, nil, newErrWithDetails(errs.CodeChainUnusable,
				"该块段法计算链下没有任何有效计算结果，请先完成块段计算再汇总成果",
				map[string]any{"blockChainId": in.BlockChainID})
		}
		if err != nil {
			return nil, nil, err
		}
	}
	if in.CalcMethod == CalcMethodSection || in.CalcMethod == CalcMethodBoth {
		if cerr := check(in.SectionChainID, CalcMethodSection, "断面法"); cerr != nil {
			return nil, nil, cerr
		}
		sectionSum, err = s.repo.SectionChainSummary(ctx, mineID, in.SectionChainID)
		if err == ErrNotFound {
			return nil, nil, newErrWithDetails(errs.CodeChainUnusable,
				"该断面法计算链下没有计算结果，请先完成断面法计算再汇总成果",
				map[string]any{"sectionChainId": in.SectionChainID})
		}
		if err != nil {
			return nil, nil, err
		}
	}
	return blockSum, sectionSum, nil
}

// GetVersion 取成果版本详情（API-120）。
func (s *Service) GetVersion(ctx context.Context, mineID, id int64) (*VersionDetail, error) {
	v, err := s.repo.VersionGet(ctx, mineID, id)
	if err != nil {
		return nil, notFoundOr(err, "成果版本不存在或不属于该矿山")
	}

	d := &VersionDetail{
		ReserveVersion:  *v,
		AvgGradesMap:    decodeFloatMap(v.AvgGrades),
		MetalMassMap:    decodeFloatMap(v.MetalMass),
		CategorySummary: decodeCategoryAmounts(v.CategorySummary),
	}

	if v.BlockChainID != nil && *v.BlockChainID > 0 {
		if m, berr := s.repo.BlockChainSummary(ctx, mineID, *v.BlockChainID); berr == nil {
			d.BlockSummary = m
		}
	}
	if v.SectionChainID != nil && *v.SectionChainID > 0 {
		if m, serr := s.repo.SectionChainSummary(ctx, mineID, *v.SectionChainID); serr == nil {
			d.SectionSummary = m
		}
	}

	d.Approval = VersionApproval{
		SubmittedBy: v.SubmittedBy, SubmittedAt: v.SubmittedAt,
		ApprovedBy: v.ApprovedBy, ApprovedAt: v.ApprovedAt,
		PublishedAt: v.PublishedAt,
	}
	if v.ApproveComment != nil {
		d.Approval.ApproveComment = *v.ApproveComment
	}
	if v.SubmittedBy != nil {
		d.Approval.SubmittedByName = s.repo.UserNameByID(ctx, *v.SubmittedBy)
	}
	if v.ApprovedBy != nil {
		d.Approval.ApprovedByName = s.repo.UserNameByID(ctx, *v.ApprovedBy)
	}

	d.Export = ExportDecisionOf(v)
	d.CanSubmit = versionSubmitBlockReason(v) == ""
	d.CanApprove = versionApproveBlockReason(v) == ""
	d.CanPublish = versionPublishBlockReason(v) == ""
	return d, nil
}

// ListVersions 列出成果版本（PG-45 顶部列表）。
func (s *Service) ListVersions(ctx context.Context, mineID, projectID int64, status string) ([]VersionListRow, error) {
	status = strings.TrimSpace(status)
	if status != "" && !versionKnownStatus(status) {
		return nil, badParamf("未知的状态过滤值 %q", status)
	}
	return s.repo.VersionList(ctx, mineID, projectID, status)
}

// SubmitVersion 提交审批（API-121，draft → submitted）。
func (s *Service) SubmitVersion(ctx context.Context, mineID, userID, id int64, in VersionSubmitInput) (*VersionDetail, error) {
	if err := ValidateVersionSubmit(&in); err != nil {
		return nil, err
	}
	v, err := s.repo.VersionGet(ctx, mineID, id)
	if err != nil {
		return nil, notFoundOr(err, "成果版本不存在或不属于该矿山")
	}
	if reason := versionSubmitBlockReason(v); reason != "" {
		return nil, errs.New(errs.CodeStateConflict, reason)
	}

	remark := in.Comment
	if remark == "" {
		remark = "提交审批"
	}
	if _, err := s.repo.VersionTransition(ctx, mineID, id,
		VersionStatusDraft, VersionStatusSubmitted,
		versionTransitionPatch{SubmittedBy: userID, StampSubmit: true, UpdatedBy: userID},
		in.Version, auditVersionSubmit, s.repo.UserNameByID(ctx, userID), remark); err != nil {
		return nil, err
	}
	return s.GetVersion(ctx, mineID, id)
}

// ApproveVersion 审批（API-122）。
//
// 单级审批：approve=false 即驳回，退回 draft 并记意见（设计 6.6.4 分支②）。
// 设计明确"审批人 = 提交人允许"，所以这里**不**做自审拦截——加了反而与设计不符。
func (s *Service) ApproveVersion(ctx context.Context, mineID, userID, id int64, in VersionApproveInput) (*VersionDetail, error) {
	if err := ValidateVersionApprove(&in); err != nil {
		return nil, err
	}
	v, err := s.repo.VersionGet(ctx, mineID, id)
	if err != nil {
		return nil, notFoundOr(err, "成果版本不存在或不属于该矿山")
	}
	if reason := versionApproveBlockReason(v); reason != "" {
		return nil, errs.New(errs.CodeStateConflict, reason)
	}

	if in.Approve {
		remark := in.Comment
		if remark == "" {
			remark = "审批通过"
		}
		if _, err := s.repo.VersionTransition(ctx, mineID, id,
			VersionStatusSubmitted, VersionStatusApproved,
			versionTransitionPatch{ApprovedBy: userID, StampApprove: true,
				ApproveComment: in.Comment, UpdatedBy: userID},
			in.Version, auditVersionApprove, s.repo.UserNameByID(ctx, userID), remark); err != nil {
			return nil, err
		}
	} else {
		// 驳回：状态退回 draft，但保留"谁在什么时候驳的、为什么"。
		// 只把意见写进 approve_comment，不写 approved_by —— 那不是审批通过，
		// 记上会把 ck_rv_approved（approved_by 非空）与状态语义搅在一起。
		if _, err := s.repo.VersionTransition(ctx, mineID, id,
			VersionStatusSubmitted, VersionStatusDraft,
			versionTransitionPatch{ApproveComment: in.Comment, UpdatedBy: userID},
			in.Version, auditVersionReject, s.repo.UserNameByID(ctx, userID), in.Comment); err != nil {
			return nil, err
		}
	}
	return s.GetVersion(ctx, mineID, id)
}

// PublishVersion 发布（API-123，approved → published，同时置只读）。
func (s *Service) PublishVersion(ctx context.Context, mineID, userID, id int64, in VersionPublishInput) (*VersionDetail, error) {
	if err := ValidateVersionPublish(&in); err != nil {
		return nil, err
	}
	v, err := s.repo.VersionGet(ctx, mineID, id)
	if err != nil {
		return nil, notFoundOr(err, "成果版本不存在或不属于该矿山")
	}
	if reason := versionPublishBlockReason(v); reason != "" {
		return nil, errs.New(errs.CodeStateConflict, reason)
	}

	if _, err := s.repo.VersionTransition(ctx, mineID, id,
		VersionStatusApproved, VersionStatusPublished,
		// 发布必须同时置只读，且必须在同一事务里（否则会出现"已发布但仍可改"）。
		versionTransitionPatch{StampPublish: true, Readonly: true, UpdatedBy: userID},
		in.Version, auditVersionPublish, s.repo.UserNameByID(ctx, userID), "发布成果版本"); err != nil {
		return nil, err
	}
	return s.GetVersion(ctx, mineID, id)
}

// ExportDecisionOf 可导出判定（API-124 的唯一实现，详情接口复用）。
//
// BR-14 / EX-38：未审批**不是错误**，只是要打水印。所以这里返回结构体而不是 error；
// 唯一的例外是已作废（obsolete）——作废成果对外导出会把两版数据混在一起，
// 属于"不该允许"而不是"降级处理"。
func ExportDecisionOf(v *ReserveVersion) ExportDecision {
	switch v.Status {
	case VersionStatusPublished:
		return ExportDecision{
			Exportable: true,
			Reason:     "已发布的成果，导出无水印，可对外提供",
		}
	case VersionStatusObsolete:
		return ExportDecision{
			Exportable: false,
			Reason:     "该成果已作废，不能导出；请使用当前有效的成果版本",
		}
	default:
		return ExportDecision{
			Exportable:    true,
			WithWatermark: true,
			WatermarkText: "草稿",
			Reason: fmt.Sprintf("该储量成果尚未审批（当前状态：%s），导出文件将带「草稿」水印",
				VersionStatusText(v.Status)),
		}
	}
}

// versionKnownStatus 状态过滤值白名单。
func versionKnownStatus(s string) bool {
	switch s {
	case VersionStatusDraft, VersionStatusSubmitted, VersionStatusApproved,
		VersionStatusPublished, VersionStatusObsolete:
		return true
	}
	return false
}
