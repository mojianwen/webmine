// service.go 圈矿与储量模块（M3）的业务规则与编排。
//
// 设计分工（与 M1/M2 一致）：
//   - validate.go 负责「给定输入该报哪个码」的判定（纯函数、可单测）；
//   - pkg/calc/delineate.go 负责圈矿判定本身（ALG-08，纯函数）；
//   - 本文件负责「读什么、判什么、写什么」的顺序与事务边界。
//
// 主线1 覆盖 F-C01~F-C06（指标方案、品位/岩性/手工圈定、矿段合并分离、矿段表），
// 对应 API-097~API-104、页面 PG-40 / PG-41 / PG-42。
package reserve

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"strings"
	"time"

	"gorm.io/gorm"

	"github.com/daoyuntech/webmine/internal/kernel/errs"
	"github.com/daoyuntech/webmine/internal/platform/task"
	"github.com/daoyuntech/webmine/pkg/calc"
)

// Service 圈矿与储量服务。
//
// 直接持有 *Repo 而不是接口（与 M1/M2 一致）：规则判定抽到 validate.go 与 pkg/calc，
// 需要连库验证的路径由集成测试覆盖。
type Service struct {
	repo  *Repo
	tasks *task.Service
	guard ManifestGuard
}

// ManifestGuard 计算输入凭据的校验端口。
//
// 为什么不直接 import geo：架构校验规定业务模块之间不得直接依赖
// （internal/arch「跨模块协作走平台服务或事件」）。由 cmd 层把 geo 的实现注入进来。
type ManifestGuard interface {
	// HashByVersion 取某数据集版本的 manifest 哈希（API-064）。
	HashByVersion(ctx context.Context, mineID, versionID int64) (string, error)
}

// NewService 构造服务。
func NewService(repo *Repo) *Service { return &Service{repo: repo} }

// WithTask 注入任务服务（圈矿登记任务记录；未注入时只返回结果，便于测试）。
func (s *Service) WithTask(t *task.Service) *Service {
	s.tasks = t
	return s
}

// WithManifestGuard 注入输入凭据校验端口。
func (s *Service) WithManifestGuard(g ManifestGuard) *Service {
	s.guard = g
	return s
}

// Page 分页结果。
type Page[T any] struct {
	Items []T   `json:"items"`
	Total int64 `json:"total"`
	Page  int   `json:"page"`
	Size  int   `json:"size"`
}

// ===== 圈矿方案（F-C01，API-097/098/099）=====

// CutoffSchemeView 方案视图（含分区分项与预演快照）。
type CutoffSchemeView struct {
	CutoffScheme
	Items   []CutoffItem   `json:"items"`
	Preview *PreviewResult `json:"preview,omitempty"`
}

// ListCutoffSchemes 方案列表（API-097）。
func (s *Service) ListCutoffSchemes(ctx context.Context, mineID, projectID int64) ([]CutoffSchemeView, error) {
	list, err := s.repo.CutoffSchemeList(ctx, mineID, projectID)
	if err != nil {
		return nil, err
	}
	// 分区分项与预演一次取齐，避免前端逐方案拉（N+1）
	out := make([]CutoffSchemeView, 0, len(list))
	for i := range list {
		v := CutoffSchemeView{CutoffScheme: list[i]}
		if items, err := s.repo.CutoffItemList(ctx, list[i].ID); err == nil {
			v.Items = nonNil(items)
		}
		if len(list[i].Preview) > 0 {
			var p PreviewResult
			if json.Unmarshal(list[i].Preview, &p) == nil {
				v.Preview = &p
			}
		}
		out = append(out, v)
	}
	return out, nil
}

// CreateCutoffScheme 新建方案（API-098）。
//
// 一个方案是一整套指标；同一项目内 code 唯一（DB 唯一索引兜底）。
// 改指标的正确姿势是「新建方案」而不是改旧方案——旧方案仍被已圈矿段引用（BR-01）。
func (s *Service) CreateCutoffScheme(ctx context.Context, mineID, userID int64, in CutoffSchemeCreate) (*CutoffScheme, error) {
	if e := ValidateCutoffSchemeCreate(in); e != nil {
		return nil, e
	}
	if ok, err := s.repo.ProjectExists(ctx, mineID, in.ProjectID); err != nil {
		return nil, err
	} else if !ok {
		return nil, errs.New(errs.CodeBadParam, "项目不存在或不属于该矿山")
	}

	minableByMerge := true
	if in.MinableByMerge != nil {
		minableByMerge = *in.MinableByMerge
	}
	scheme := &CutoffScheme{
		MineID:                    mineID,
		ProjectID:                 in.ProjectID,
		Code:                      strings.TrimSpace(in.Code),
		Name:                      strings.TrimSpace(in.Name),
		ElementCode:               in.ElementCode,
		CutoffGrade:               in.CutoffGrade,
		IndustrialGrade:           in.IndustrialGrade,
		MinMinableThickness:       in.MinMinableThickness,
		WastePartingThickness:     in.WastePartingThickness,
		MaxInternalWasteThickness: in.MaxInternalWasteThickness,
		MinableByMerge:            minableByMerge,
		OreDip:                    in.OreDip,
		ThicknessType:             defaultStr(in.ThicknessType, "true"),
		ProjectionType:            defaultStr(in.ProjectionType, "horizontal"),
		DensityMode:               defaultStr(in.DensityMode, "lith_avg"),
		DensityValue:              in.DensityValue,
		IsCurrent:                 in.SetCurrent,
		CreatedBy:                 userID,
		UpdatedBy:                 userID,
		Remark:                    in.Remark,
	}

	err := s.repo.DB().WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := s.repo.CutoffSchemeInsert(ctx, tx, scheme); err != nil {
			if isUniqueViolation(err) {
				return errs.New(errs.CodeCodeDup, fmt.Sprintf("方案编号 %s 在项目内已存在", scheme.Code))
			}
			return err
		}
		if len(in.Items) > 0 {
			items := make([]CutoffItem, 0, len(in.Items))
			for _, it := range in.Items {
				items = append(items, CutoffItem{
					MineID:                mineID,
					CutoffSchemeID:        scheme.ID,
					ZoneDim:               it.ZoneDim,
					ZoneCode:              it.ZoneCode,
					CutoffGrade:           it.CutoffGrade,
					IndustrialGrade:       it.IndustrialGrade,
					MinMinableThickness:   it.MinMinableThickness,
					WastePartingThickness: it.WastePartingThickness,
					OreDip:                it.OreDip,
					DensityValue:          it.DensityValue,
				})
			}
			if err := s.repo.CutoffItemInsertBatch(ctx, tx, items); err != nil {
				return err
			}
		}
		if in.SetCurrent {
			if err := s.repo.CutoffSchemeSetCurrent(ctx, tx, mineID, in.ProjectID, scheme.ID); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return scheme, nil
}

// PreviewRequest 预演请求（API-099）。
//
// 预演与圈矿共用同一份算法实现——预演看到的数就是落库的数，
// 不允许出现"预演 18 段、落库 17 段"这种事。
type PreviewRequest struct {
	ProjectID        int64    `json:"projectId"`
	DatasetVersionID int64    `json:"datasetVersionId"`
	Mode             string   `json:"mode"`
	ElementCode      string   `json:"elementCode"`
	LithCodes        []string `json:"lithCodes"`
	HoleIDs          []int64  `json:"holeIds"`
}

// PreviewResult 预演结果（会写回 res_cutoff_scheme.preview）。
type PreviewResult struct {
	SegmentCount  int     `json:"segmentCount"`
	TotalLength   float64 `json:"totalLength"`
	AvgGrade      float64 `json:"avgGrade"`
	WasteCount    int     `json:"wasteCount"`
	WasteLength   float64 `json:"wasteLength"`
	TableOutCount int     `json:"tableOutCount"`
	HoleCount     int     `json:"holeCount"`
	MinSegment    float64 `json:"minSegment"`
	MaxSegment    float64 `json:"maxSegment"`
	Samples       int     `json:"samples"`
	// PerHole 逐孔摘要（前端右侧列表用）
	PerHole []PreviewHole `json:"perHole"`
	// Warnings 需要用户注意的提示（0 段、单孔无矿等）
	Warnings []string `json:"warnings"`
}

// PreviewHole 单孔预演摘要。
type PreviewHole struct {
	HoleID   int64   `json:"holeId"`
	HoleNo   string  `json:"holeNo"`
	Segments int     `json:"segments"`
	Length   float64 `json:"length"`
	AvgGrade float64 `json:"avgGrade"`
	TableOut int     `json:"tableOut"`
}

// PreviewCutoffByScheme 对已保存方案预演（API-099），结果回写 preview 字段。
func (s *Service) PreviewCutoffByScheme(ctx context.Context, mineID, userID, schemeID int64, req PreviewRequest) (*PreviewResult, error) {
	scheme, err := s.repo.CutoffSchemeGet(ctx, mineID, schemeID)
	if err != nil {
		return nil, notFoundOr(err, "圈矿方案不存在或不属于该矿山")
	}
	if req.ProjectID == 0 {
		req.ProjectID = scheme.ProjectID
	}
	if req.ElementCode == "" {
		req.ElementCode = scheme.ElementCode
	}
	res, err := s.preview(ctx, mineID, scheme, req)
	if err != nil {
		return nil, err
	}
	if b, e := json.Marshal(res); e == nil {
		_ = s.repo.CutoffSchemeUpdatePreview(ctx, schemeID, b)
	}
	return res, nil
}

// PreviewCutoffDraft 对「尚未保存」的指标直接预演。
//
// 设计 SF-12 的流程是「录指标 → 预演 → 满意后保存」，而 API-099 挂在已保存方案上，
// 走一遍会留下一堆废方案。所以补这条入口：同一套算法、同一份返回结构，只是不落库。
func (s *Service) PreviewCutoffDraft(ctx context.Context, mineID, userID int64, in CutoffSchemeCreate, req PreviewRequest) (*PreviewResult, error) {
	if e := ValidateCutoffSchemeCreate(in); e != nil {
		return nil, e
	}
	minableByMerge := true
	if in.MinableByMerge != nil {
		minableByMerge = *in.MinableByMerge
	}
	scheme := &CutoffScheme{
		MineID: mineID, ProjectID: in.ProjectID,
		ElementCode: in.ElementCode, CutoffGrade: in.CutoffGrade,
		IndustrialGrade:           in.IndustrialGrade,
		MinMinableThickness:       in.MinMinableThickness,
		WastePartingThickness:     in.WastePartingThickness,
		MaxInternalWasteThickness: in.MaxInternalWasteThickness,
		MinableByMerge:            minableByMerge,
		OreDip:                    in.OreDip,
		ThicknessType:             defaultStr(in.ThicknessType, "true"),
	}
	if req.ProjectID == 0 {
		req.ProjectID = in.ProjectID
	}
	if req.ElementCode == "" {
		req.ElementCode = in.ElementCode
	}
	return s.preview(ctx, mineID, scheme, req)
}

// preview 预演核心：取数 → 逐孔圈定 → 汇总。
func (s *Service) preview(ctx context.Context, mineID int64, scheme *CutoffScheme, req PreviewRequest) (*PreviewResult, error) {
	if req.DatasetVersionID <= 0 {
		return nil, errBadParam("预演必须指定数据集版本（datasetVersionId）")
	}
	ver, err := s.repo.VersionInfoGet(ctx, mineID, req.DatasetVersionID)
	if err != nil {
		return nil, notFoundOr(err, "数据集版本不存在或不属于该矿山")
	}
	if ver.Status == "draft" {
		return nil, errs.New(errs.CodeVersionLocked,
			"草稿版本不能作为圈矿输入，请先在数据集版本页提交为正式版本")
	}

	holes, err := s.repo.HolesOfDataset(ctx, mineID, ver.DatasetID, req.HoleIDs)
	if err != nil {
		return nil, err
	}
	samples, err := s.repo.SamplesForDelineate(ctx, mineID, ver.DatasetID, pickElement(scheme, &req))
	if err != nil {
		return nil, err
	}

	byHole := groupByHole(samples)
	element := pickElement(scheme, &req)
	res := &PreviewResult{HoleCount: len(holes), Samples: len(samples), MinSegment: math.MaxFloat64, PerHole: []PreviewHole{}, Warnings: []string{}}
	var gradeSum, lengthSum float64

	for _, h := range holes {
		out, err := calc.Delineate(calc.DelineateInput{
			Scheme:          buildCalcScheme(scheme, &req),
			Samples:         toCalcSamples(byHole[h.ID]),
			ThicknessFactor: ThicknessFactor(scheme.OreDip, h.Dip),
		})
		if err != nil {
			return nil, errs.New(errs.CodeCutoffBad, err.Error()).Wrap(err)
		}
		ph := PreviewHole{HoleID: h.ID, HoleNo: h.HoleNo, Segments: len(out.Segments), TableOut: len(out.TableOut)}
		for _, seg := range out.Segments {
			ph.Length += seg.Length
			gradeSum += seg.Grades[element] * seg.Length
			lengthSum += seg.Length
			if seg.Length < res.MinSegment {
				res.MinSegment = seg.Length
			}
			if seg.Length > res.MaxSegment {
				res.MaxSegment = seg.Length
			}
			res.WasteCount++
		}
		res.SegmentCount += len(out.Segments)
		res.TotalLength += out.TotalORE
		res.WasteLength += out.TotalWaste
		res.TableOutCount += len(out.TableOut)
		if len(out.Segments) > 0 {
			ph.AvgGrade = safeDiv(sumGrade(out.Segments, element), ph.Length)
		}
		if len(out.Segments) == 0 && len(byHole[h.ID]) > 0 {
			res.Warnings = append(res.Warnings, fmt.Sprintf("钻孔 %s 按当前指标未圈出矿段", h.HoleNo))
		}
		res.PerHole = append(res.PerHole, ph)
	}

	if res.SegmentCount == 0 {
		// 设计 EX-27：预演 0 段不落库，返回 0 结果 + 提示（不是错误）
		res.MinSegment = 0
		res.Warnings = append(res.Warnings, fmt.Sprintf(
			"当前指标下未圈出任何矿段（边界品位 %s、最低工业品位 %s、最小可采厚度 %s m），"+
				"请降低边界品位或最小可采厚度后重试",
			fmtNum(scheme.CutoffGrade), fmtNum(deref(scheme.IndustrialGrade)), fmtNum(scheme.MinMinableThickness)))
	}
	res.AvgGrade = safeDiv(gradeSum, lengthSum)
	return res, nil
}

// ===== 圈矿（F-C02~C05，API-100）=====

// DelineateRequest 圈矿请求（API-100）。
type DelineateRequest struct {
	ProjectID        int64    `json:"projectId"`
	DatasetVersionID int64    `json:"datasetVersionId"`
	ManifestHash     string   `json:"manifestHash"`
	CutoffSchemeID   int64    `json:"cutoffSchemeId"`
	Mode             string   `json:"mode"`
	ElementCode      string   `json:"elementCode"`
	LithCodes        []string `json:"lithCodes"`
	SplitByLevel     bool     `json:"splitByLevel"`
	HoleIDs          []int64  `json:"holeIds"`
	OverwritePolicy  string   `json:"overwritePolicy"`
	ReserveCategory  string   `json:"reserveCategory"`
}

// DelineateResult 圈矿结果。
type DelineateResult struct {
	TaskID        int64    `json:"taskId,omitempty"`
	SegmentCount  int      `json:"segmentCount"`
	TotalLength   float64  `json:"totalLength"`
	AvgGrade      float64  `json:"avgGrade"`
	TableOutCount int      `json:"tableOutCount"`
	Superseded    int64    `json:"superseded"`
	Warnings      []string `json:"warnings"`
	VersionID     int64    `json:"datasetId"`
}

// CreateDelineation 圈定矿段（API-100）。
//
// 同步执行核心逻辑并直接返回结果，同时（若注入了任务服务）登记一条 res.delineate 任务
// 记录，前端在任务中心能看到这次圈矿。之所以不把计算塞进 worker：圈矿是 O(n) 的区间扫描，
// 万级样品也就百毫秒，异步只会让前端多一次轮询。
func (s *Service) CreateDelineation(ctx context.Context, mineID, userID int64, in DelineateRequest) (*DelineateResult, error) {
	if in.ProjectID <= 0 {
		return nil, errBadParam("必须指定项目")
	}
	if in.DatasetVersionID <= 0 {
		return nil, errBadParam("必须指定数据集版本（先调 manifest 接口拿版本）")
	}
	if in.CutoffSchemeID <= 0 {
		return nil, errBadParam("必须指定圈矿方案")
	}
	mode := in.Mode
	switch mode {
	case ModeGrade, ModeLithology, ModeCombined:
	case ModeManual:
		return nil, errBadParam("手工圈定请走手工矿段接口（PATCH /reserve/segments/{id}）")
	default:
		return nil, errBadParam("圈定方式必须是 grade / lithology / combined")
	}
	policy := in.OverwritePolicy
	if policy == "" {
		policy = OverwriteSupersede
	}
	if policy != OverwriteSupersede && policy != OverwriteReject {
		return nil, errBadParam("覆盖策略必须是 supersede 或 reject")
	}

	if ok, err := s.repo.ProjectExists(ctx, mineID, in.ProjectID); err != nil {
		return nil, err
	} else if !ok {
		return nil, errs.New(errs.CodeBadParam, "项目不存在或不属于该矿山")
	}
	scheme, err := s.repo.CutoffSchemeGet(ctx, mineID, in.CutoffSchemeID)
	if err != nil {
		return nil, notFoundOr(err, "圈矿方案不存在或不属于该矿山")
	}
	if scheme.ProjectID != in.ProjectID {
		return nil, errBadParam("圈矿方案不属于该项目，同一项目才能共用指标")
	}
	ver, err := s.repo.VersionInfoGet(ctx, mineID, in.DatasetVersionID)
	if err != nil {
		return nil, notFoundOr(err, "数据集版本不存在或不属于该矿山")
	}
	if ver.Status == "draft" {
		return nil, errs.New(errs.CodeVersionLocked, "草稿版本不能作为圈矿输入，请先提交为正式版本")
	}
	// 输入凭据校验（50009）：算到一半数据被改，结果就不可复现（BR-01）
	if in.ManifestHash != "" && s.guard != nil {
		hash, err := s.guard.HashByVersion(ctx, mineID, in.DatasetVersionID)
		if err != nil {
			return nil, err
		}
		if hash != "" && hash != in.ManifestHash {
			return nil, errs.New(errs.CodeInputChanged,
				"该数据集版本的内容已变化（manifest 哈希不一致），请重新获取输入凭据后重试")
		}
	}

	if policy == OverwriteReject {
		n, err := s.repo.SegmentCountByScheme(ctx, mineID, in.ProjectID, in.CutoffSchemeID)
		if err != nil {
			return nil, err
		}
		if n > 0 {
			return nil, errs.New(errs.CodeSegmentOverlap, fmt.Sprintf(
				"该方案下已有 %d 条有效矿段，覆盖策略为 reject，请先清理或改用 supersede", n))
		}
	}

	// 取数
	holes, err := s.repo.HolesOfDataset(ctx, mineID, ver.DatasetID, in.HoleIDs)
	if err != nil {
		return nil, err
	}
	req := &PreviewRequest{Mode: mode, ElementCode: in.ElementCode, LithCodes: in.LithCodes}
	samples, err := s.repo.SamplesForDelineate(ctx, mineID, ver.DatasetID, pickElement(scheme, req))
	if err != nil {
		return nil, err
	}
	byHole := groupByHole(samples)
	// 品位汇总一律用「实际参与圈定的元素」：req 里没给时回落方案的目标元素，
	// 直接用 req.ElementCode 会取到空串，段品位全算成 0。
	element := pickElement(scheme, req)

	category := in.ReserveCategory
	if category == "" {
		category = CategoryInferred
	}
	switch category {
	case CategoryMeasured, CategoryIndicated, CategoryInferred:
	default:
		return nil, errBadParam("储量类别必须是 measured / indicated / inferred")
	}

	res := &DelineateResult{VersionID: in.DatasetVersionID, Warnings: []string{}}
	var gradeSum, lengthSum float64

	// 编号跨历史唯一（见 Repo.SegmentNoSet），先取一次已占用清单。
	takenNo, err := s.repo.SegmentNoSet(ctx, mineID, in.ProjectID)
	if err != nil {
		return nil, err
	}

	type pendingSeg struct {
		seg      *Segment
		evidence []SegmentEvidenceRow
	}
	var pending []pendingSeg

	for _, h := range holes {
		out, err := calc.Delineate(calc.DelineateInput{
			Scheme:          buildCalcScheme(scheme, req),
			Samples:         toCalcSamples(byHole[h.ID]),
			ThicknessFactor: ThicknessFactor(scheme.OreDip, h.Dip),
		})
		if err != nil {
			return nil, errs.New(errs.CodeCutoffBad, err.Error()).Wrap(err)
		}
		if len(out.Segments) == 0 && len(byHole[h.ID]) > 0 {
			res.Warnings = append(res.Warnings, fmt.Sprintf("钻孔 %s 按当前指标未圈出矿段", h.HoleNo))
		}
		for _, seg := range out.Segments {
			grades, _ := json.Marshal(seg.Grades)
			row := &Segment{
				MineID:           mineID,
				ProjectID:        in.ProjectID,
				DatasetVersionID: in.DatasetVersionID,
				CutoffSchemeID:   in.CutoffSchemeID,
				HoleID:           h.ID,
				SegmentNo:        uniqueSegmentNo(segmentNo(scheme.ID, h.HoleNo, seg.DepthFrom), takenNo),
				DepthFrom:        round3(seg.DepthFrom),
				DepthTo:          round3(seg.DepthTo),
				Grades:           grades,
				WasteLength:      round3(seg.WasteLength),
				LithCode:         strPtrOrNil(seg.LithCode),
				ReserveCategory:  category,
				DelineateMode:    mode,
				Status:           SegmentValid,
				CreatedBy:        userID,
				UpdatedBy:        userID,
			}
			evs := make([]SegmentEvidenceRow, 0, len(seg.Evidence))
			for _, e := range seg.Evidence {
				evs = append(evs, SegmentEvidenceRow{
					MineID:     mineID,
					Seq:        e.Seq,
					Kind:       e.Kind,
					SampleNo:   strPtrOrNil(e.SampleNo),
					DepthFrom:  f64ptrRound3(e.DepthFrom),
					DepthTo:    f64ptrRound3(e.DepthTo),
					GradeValue: e.GradeValue,
					RuleValue:  e.RuleValue,
					Reason:     e.Reason,
				})
			}
			pending = append(pending, pendingSeg{seg: row, evidence: evs})
			gradeSum += seg.Grades[element] * seg.Length
			lengthSum += seg.Length
		}
		res.SegmentCount += len(out.Segments)
		res.TotalLength += out.TotalORE
		res.TableOutCount += len(out.TableOut)
	}

	if res.SegmentCount == 0 {
		// EX-27：0 段不是错误，但要把原因说清楚（前端提示调指标）
		res.Warnings = append(res.Warnings, fmt.Sprintf(
			"当前指标下未圈出任何矿段（边界品位 %s、最小可采厚度 %s m），请降低边界品位或最小可采厚度后重试",
			fmtNum(scheme.CutoffGrade), fmtNum(scheme.MinMinableThickness)))
		res.TaskID, err = s.recordResult(ctx, nil, in.ProjectID, "res.delineate", "圈定矿段（0 段）", in, task.Result{Kind: "batch", Table: "res_segment"})
		if err != nil {
			return nil, err
		}
		return res, nil
	}
	res.AvgGrade = safeDiv(gradeSum, lengthSum)

	err = s.repo.DB().WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if policy == OverwriteSupersede {
			n, err := s.repo.SegmentSupersede(ctx, tx, mineID, in.ProjectID, in.CutoffSchemeID)
			if err != nil {
				return err
			}
			res.Superseded = n
		}
		segs := make([]*Segment, 0, len(pending))
		for _, p := range pending {
			segs = append(segs, p.seg)
		}
		if err := s.repo.SegmentInsertBatch(ctx, tx, segs); err != nil {
			if isExclusionViolation(err) {
				return errs.New(errs.CodeSegmentOverlap,
					"矿段区间与已有矿段重叠（同一方案内同孔不允许重叠），请先删除旧段或改用 supersede 策略")
			}
			if isUniqueViolation(err) {
				return errs.New(errs.CodeCodeDup, "矿段编号重复，请重试（若持续失败请联系管理员检查编号规则）")
			}
			return err
		}
		var evRows []SegmentEvidenceRow
		for i, p := range pending {
			for j := range p.evidence {
				p.evidence[j].SegmentID = segs[i].ID
				evRows = append(evRows, p.evidence[j])
			}
		}
		if err := s.repo.EvidenceInsertBatch(ctx, tx, evRows); err != nil {
			return err
		}
		ids := make([]int64, len(segs))
		for index, segment := range segs {
			ids[index] = segment.ID
		}
		var recordErr error
		res.TaskID, recordErr = s.recordResult(ctx, tx, in.ProjectID, "res.delineate", "圈定矿段", in, task.Result{Kind: "batch", Table: "res_segment", IDs: ids})
		return recordErr
	})
	if err != nil {
		return nil, err
	}
	return res, nil
}

func (service *Service) recordResult(ctx context.Context, tx *gorm.DB, projectID int64, kind, title string, input any, result task.Result) (int64, error) {
	if service.tasks == nil {
		return 0, nil
	}
	return service.tasks.RecordCompleted(ctx, tx, task.Submit{Type: kind, Title: title, Params: input, ProjectID: &projectID}, result)
}

// ===== 矿段（F-C06，API-101~104）=====

// SegmentDetail 矿段详情（含理由链）。
type SegmentDetail struct {
	Segment
	HoleNo   string               `json:"holeNo"`
	Evidence []SegmentEvidenceRow `json:"evidence"`
}

// ListSegments 矿段列表（API-101）。
func (s *Service) ListSegments(ctx context.Context, mineID int64, q SegmentQuery) (*Page[SegmentView], error) {
	rows, total, err := s.repo.SegmentList(ctx, mineID, q)
	if err != nil {
		return nil, err
	}
	return &Page[SegmentView]{Items: nonNil(rows), Total: total, Page: q.Page, Size: q.Size}, nil
}

// GetSegment 矿段详情（含理由链，审核专家点三次能看到触发样品）。
func (s *Service) GetSegment(ctx context.Context, mineID, id int64) (*SegmentDetail, error) {
	seg, err := s.repo.SegmentGet(ctx, mineID, id)
	if err != nil {
		return nil, notFoundOr(err, "矿段不存在或不属于该矿山")
	}
	ev, err := s.repo.EvidenceList(ctx, id)
	if err != nil {
		return nil, err
	}
	var holeNo string
	if no, err := s.repo.HoleNoGet(ctx, mineID, seg.HoleID); err == nil {
		holeNo = no
	}
	return &SegmentDetail{Segment: *seg, HoleNo: holeNo, Evidence: nonNil(ev)}, nil
}

// MergeRequest 合并矿段（API-102）。
type MergeRequest struct {
	SegmentIDs []int64 `json:"segmentIds"`
	Reason     string  `json:"reason"`
}

// MergeSegments 合并相邻矿段（理由必填）。
//
// 语义：把若干条同孔、同方案、首尾相接的矿段合成一条新段；原段置 superseded（历史不删），
// 新段 is_manual=true 且必须带理由（DB ck_segment_manual_reason 兜底）。
func (s *Service) MergeSegments(ctx context.Context, mineID, userID int64, in MergeRequest) (*SegmentDetail, error) {
	if len(in.SegmentIDs) < 2 {
		return nil, errBadParam("合并至少需要 2 条矿段")
	}
	if len(strings.TrimSpace(in.Reason)) < 2 {
		return nil, errBadParam("合并必须填写理由（至少 2 个字），审核时要能说清为什么要合并")
	}
	segs := make([]*Segment, 0, len(in.SegmentIDs))
	for _, id := range in.SegmentIDs {
		seg, err := s.repo.SegmentGet(ctx, mineID, id)
		if err != nil {
			return nil, notFoundOr(err, fmt.Sprintf("矿段 %d 不存在或不属于该矿山", id))
		}
		if seg.Status != SegmentValid {
			return nil, errs.New(errs.CodeSegmentOverlap,
				fmt.Sprintf("矿段 %s 当前状态为 %s，只有 valid 状态才能参与合并", seg.SegmentNo, seg.Status))
		}
		segs = append(segs, seg)
	}
	base := segs[0]
	for _, seg := range segs[1:] {
		if seg.HoleID != base.HoleID || seg.CutoffSchemeID != base.CutoffSchemeID {
			return nil, errBadParam("只能合并同一钻孔、同一圈矿方案下的矿段")
		}
	}
	sortSegsByDepth(segs)
	for i := 1; i < len(segs); i++ {
		if math.Abs(segs[i].DepthFrom-segs[i-1].DepthTo) > 1e-6 {
			return nil, errBadParam(fmt.Sprintf(
				"矿段 %.3f~%.3f 与 %.3f~%.3f 之间有间隔，只能合并首尾相接的矿段",
				segs[i-1].DepthFrom, segs[i-1].DepthTo, segs[i].DepthFrom, segs[i].DepthTo))
		}
	}

	from := segs[0].DepthFrom
	to := segs[len(segs)-1].DepthTo
	var waste float64
	gradeAcc := map[string]float64{}
	for _, seg := range segs {
		waste += seg.WasteLength
		for k, v := range decodeGrades(seg.Grades) {
			gradeAcc[k] += v * (seg.DepthTo - seg.DepthFrom)
		}
	}
	grades := map[string]float64{}
	for k, v := range gradeAcc {
		grades[k] = v / (to - from)
	}
	gb, _ := json.Marshal(grades)
	reason := strings.TrimSpace(in.Reason)

	newNo := fmt.Sprintf("%s-M%d", trimNo(base.SegmentNo), time.Now().UnixNano()%10000)
	newSeg := &Segment{
		MineID: mineID, ProjectID: base.ProjectID,
		DatasetVersionID: base.DatasetVersionID, CutoffSchemeID: base.CutoffSchemeID,
		HoleID:          base.HoleID,
		SegmentNo:       newNo,
		DepthFrom:       from,
		DepthTo:         to,
		Grades:          gb,
		WasteLength:     waste,
		LithCode:        base.LithCode,
		ReserveCategory: base.ReserveCategory,
		DelineateMode:   ModeManual,
		IsManual:        true,
		ManualReason:    &reason,
		Status:          SegmentValid,
		CreatedBy:       userID,
		UpdatedBy:       userID,
	}

	// 顺序很重要：必须先把原段置 superseded，再插新段。
	// ex_res_segment_overlap 只约束 valid 行，若先插新段（区间与原段必然重叠）会被 23P01 拒掉。
	err := s.repo.DB().WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		for _, seg := range segs {
			if err := s.repo.SegmentStatusSet(ctx, tx, seg.ID, SegmentSuperseded, userID); err != nil {
				return err
			}
		}
		if err := s.repo.SegmentInsertBatch(ctx, tx, []*Segment{newSeg}); err != nil {
			return err
		}
		return s.repo.EvidenceInsertBatch(ctx, tx, []SegmentEvidenceRow{{
			MineID: mineID, SegmentID: newSeg.ID, Seq: 1, Kind: "manual",
			Reason: fmt.Sprintf("手工合并 %d 条矿段：%s", len(segs), reason),
		}})
	})
	if err != nil {
		return nil, err
	}
	return s.GetSegment(ctx, mineID, newSeg.ID)
}

// SplitRequest 拆分矿段（API-103）。
type SplitRequest struct {
	SplitDepth float64 `json:"splitDepth"`
	Reason     string  `json:"reason"`
}

// SplitSegment 拆分矿段（给拆分深度 + 理由）。
func (s *Service) SplitSegment(ctx context.Context, mineID, userID, id int64, in SplitRequest) ([]SegmentDetail, error) {
	if len(strings.TrimSpace(in.Reason)) < 2 {
		return nil, errBadParam("拆分必须填写理由（至少 2 个字）")
	}
	seg, err := s.repo.SegmentGet(ctx, mineID, id)
	if err != nil {
		return nil, notFoundOr(err, "矿段不存在或不属于该矿山")
	}
	if seg.Status != SegmentValid {
		return nil, errs.New(errs.CodeSegmentOverlap, "只有 valid 状态的矿段才能拆分")
	}
	if in.SplitDepth <= seg.DepthFrom+1e-6 || in.SplitDepth >= seg.DepthTo-1e-6 {
		return nil, errBadParam(fmt.Sprintf("拆分深度必须落在段内（%.3f ~ %.3f）",
			seg.DepthFrom, seg.DepthTo))
	}
	reason := strings.TrimSpace(in.Reason)
	gb, _ := json.Marshal(decodeGrades(seg.Grades))
	stamp := time.Now().UnixNano() % 10000

	left := *seg
	left.ID = 0
	left.Version = 0 // 新行重新从 1 起算，不继承原段的乐观锁版本
	left.DepthTo = in.SplitDepth
	left.SegmentNo = fmt.Sprintf("%s-a%d", trimNo(seg.SegmentNo), stamp)
	left.Grades = gb
	left.IsManual = true
	left.ManualReason = &reason
	left.DelineateMode = ModeManual

	right := *seg
	right.ID = 0
	right.Version = 0
	right.DepthFrom = in.SplitDepth
	right.SegmentNo = fmt.Sprintf("%s-b%d", trimNo(seg.SegmentNo), stamp)
	right.Grades = gb
	right.IsManual = true
	right.ManualReason = &reason
	right.DelineateMode = ModeManual

	// 同样先作废旧段再插新段：新段区间必然与原段重叠（拆分本就覆盖原区间）。
	err = s.repo.DB().WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := s.repo.SegmentStatusSet(ctx, tx, seg.ID, SegmentSuperseded, userID); err != nil {
			return err
		}
		if err := s.repo.SegmentInsertBatch(ctx, tx, []*Segment{&left, &right}); err != nil {
			return err
		}
		rows := []SegmentEvidenceRow{
			{MineID: mineID, SegmentID: left.ID, Seq: 1, Kind: "manual",
				Reason: fmt.Sprintf("由矿段 %s 在 %.3f m 处手工拆分（左段）：%s", seg.SegmentNo, in.SplitDepth, reason)},
			{MineID: mineID, SegmentID: right.ID, Seq: 1, Kind: "manual",
				Reason: fmt.Sprintf("由矿段 %s 在 %.3f m 处手工拆分（右段）：%s", seg.SegmentNo, in.SplitDepth, reason)},
		}
		return s.repo.EvidenceInsertBatch(ctx, tx, rows)
	})
	if err != nil {
		return nil, err
	}
	l, err := s.GetSegment(ctx, mineID, left.ID)
	if err != nil {
		return nil, err
	}
	r, err := s.GetSegment(ctx, mineID, right.ID)
	if err != nil {
		return nil, err
	}
	return []SegmentDetail{*l, *r}, nil
}

// SegmentPatch 手工改边界（API-104）。
type SegmentPatch struct {
	DepthFrom    *float64 `json:"depthFrom"`
	DepthTo      *float64 `json:"depthTo"`
	ManualReason string   `json:"manualReason"`
	Version      int      `json:"version"`
}

// PatchSegment 手工改边界（manualReason 必填，DB 有 ck_segment_manual_reason 兜底）。
func (s *Service) PatchSegment(ctx context.Context, mineID, userID, id int64, in SegmentPatch) (*SegmentDetail, error) {
	if len(strings.TrimSpace(in.ManualReason)) < 2 {
		return nil, errBadParam("手工调整必须填写理由（至少 2 个字），报告要标注手工处数")
	}
	seg, err := s.repo.SegmentGet(ctx, mineID, id)
	if err != nil {
		return nil, notFoundOr(err, "矿段不存在或不属于该矿山")
	}
	if seg.Status != SegmentValid {
		return nil, errs.New(errs.CodeSegmentOverlap, "只有 valid 状态的矿段才能手工调整")
	}
	if in.Version > 0 && in.Version != seg.Version {
		return nil, errs.New(errs.CodeVersionLocked, "该矿段已被其他人修改，请刷新后重试")
	}
	if in.DepthFrom != nil {
		seg.DepthFrom = round3(*in.DepthFrom)
	}
	if in.DepthTo != nil {
		seg.DepthTo = round3(*in.DepthTo)
	}
	if seg.DepthFrom < 0 {
		return nil, errBadParam("起始深度不能为负")
	}
	if seg.DepthTo <= seg.DepthFrom {
		return nil, errBadParam(fmt.Sprintf("终止深度 %.3f 必须大于起始深度 %.3f", seg.DepthTo, seg.DepthFrom))
	}
	reason := strings.TrimSpace(in.ManualReason)
	seg.ManualReason = &reason
	seg.UpdatedBy = userID
	if err := s.repo.SegmentUpdateBounds(ctx, nil, seg); err != nil {
		if err == errVersionConflict {
			return nil, errs.New(errs.CodeVersionLocked, "该矿段已被其他人修改，请刷新后重试")
		}
		if isExclusionViolation(err) {
			return nil, errs.New(errs.CodeSegmentOverlap,
				"调整后的区间与同方案同孔的其它矿段重叠，请核对边界")
		}
		return nil, err
	}
	return s.GetSegment(ctx, mineID, id)
}

// ===== 内部工具 =====

// notFoundOr 把 repo 的 ErrNotFound 翻译成业务错误，其它错误原样返回。
func notFoundOr(err error, msg string) error {
	if err == ErrNotFound {
		return errs.New(errs.CodeBadParam, msg)
	}
	return err
}

func defaultStr(v, def string) string {
	if strings.TrimSpace(v) == "" {
		return def
	}
	return v
}

func pickElement(scheme *CutoffScheme, req *PreviewRequest) string {
	if req != nil && req.ElementCode != "" {
		return req.ElementCode
	}
	return scheme.ElementCode
}

// buildCalcScheme 把 DB 方案 + 请求覆盖项转成算法入参。
func buildCalcScheme(scheme *CutoffScheme, req *PreviewRequest) calc.DelineateScheme {
	mode := ModeGrade
	if req != nil && req.Mode != "" {
		mode = req.Mode
	}
	industrial := 0.0
	if scheme.IndustrialGrade != nil {
		industrial = *scheme.IndustrialGrade
	}
	cs := calc.DelineateScheme{
		ElementCode:         pickElement(scheme, req),
		CutoffGrade:         scheme.CutoffGrade,
		IndustrialGrade:     industrial,
		MinMinableThickness: scheme.MinMinableThickness,
		MaxInternalWaste:    scheme.MaxInternalWasteThickness,
		MinableByMerge:      scheme.MinableByMerge,
		Mode:                mode,
	}
	if req != nil {
		cs.LithCodes = req.LithCodes
	}
	return cs
}

func groupByHole(rows []HoleSample) map[int64][]HoleSample {
	out := map[int64][]HoleSample{}
	for _, r := range rows {
		out[r.HoleID] = append(out[r.HoleID], r)
	}
	return out
}

func toCalcSamples(rows []HoleSample) []calc.DelineateSample {
	out := make([]calc.DelineateSample, 0, len(rows))
	for _, r := range rows {
		ds := calc.DelineateSample{
			SampleNo:   r.SampleNo,
			DepthFrom:  r.DepthFrom,
			DepthTo:    r.DepthTo,
			GradeValue: r.GradeValue,
			GradeRaw:   r.GradeRaw,
		}
		if r.LithCode != nil {
			ds.LithCode = *r.LithCode
		}
		if r.TopgradeMode != nil {
			ds.TopgradeMode = *r.TopgradeMode
		}
		out = append(out, ds)
	}
	return out
}

// segmentNo 矿段编号：S-<方案>-<孔号>-<起始深度>。
//
// 唯一性由「同方案同孔不重叠」这条业务约束保证（同一方案同一孔不会有两段同起点）。
// 不用全局流水号是为了可读：报告里一眼能看出属于哪个孔、从哪儿开始。
func segmentNo(schemeID int64, holeNo string, from float64) string {
	s := fmt.Sprintf("S-%d-%s-%.2f", schemeID, holeNo, from)
	if len(s) > 64 {
		s = s[:64]
	}
	return s
}

// uniqueSegmentNo 生成项目内唯一的矿段编号。
//
// 冲突只出现在「同一方案同一孔重新圈定」这一种场景：历史段置 superseded 但不删（BR-01），
// 而 uq_res_segment_no 是 (project_id, segment_no) 的部分唯一索引，只排除软删行、不看 status，
// 所以同位置的新段撞号。这里给第二次及以后的圈定加 -2 / -3 后缀，历史段保留原号。
//
// taken 会被就地更新（同一次圈矿内的多段互相避让），调用方不必再合并。
func uniqueSegmentNo(base string, taken map[string]bool) string {
	if len(base) > 64 {
		base = base[:64]
	}
	if !taken[base] {
		taken[base] = true
		return base
	}
	stem := base
	if len(stem) > 60 { // 留出 "-999" 的位置，别把编号撑破 varchar(64)
		stem = stem[:60]
	}
	for i := 2; i < 1000; i++ {
		cand := fmt.Sprintf("%s-%d", stem, i)
		if !taken[cand] {
			taken[cand] = true
			return cand
		}
	}
	return base
}

func trimNo(no string) string {
	if len(no) > 50 {
		return no[:50]
	}
	return no
}

func decodeGrades(raw []byte) map[string]float64 {
	out := map[string]float64{}
	if len(raw) == 0 {
		return out
	}
	_ = json.Unmarshal(raw, &out)
	return out
}

func sumGrade(segs []calc.DelineatedSegment, element string) float64 {
	var s float64
	for _, seg := range segs {
		s += seg.Grades[element] * seg.Length
	}
	return s
}

func safeDiv(a, b float64) float64 {
	if math.Abs(b) < 1e-12 {
		return 0
	}
	return a / b
}

func round3(v float64) float64 { return math.Round(v*1000) / 1000 }

func f64ptrRound3(v float64) *float64 {
	r := round3(v)
	return &r
}

func strPtrOrNil(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

func deref(p *float64) float64 {
	if p == nil {
		return 0
	}
	return *p
}

func fmtNum(v float64) string {
	return strings.TrimRight(strings.TrimRight(fmt.Sprintf("%.3f", v), "0"), ".")
}

func sortSegsByDepth(segs []*Segment) {
	for i := 1; i < len(segs); i++ {
		for j := i; j > 0 && segs[j].DepthFrom < segs[j-1].DepthFrom; j-- {
			segs[j], segs[j-1] = segs[j-1], segs[j]
		}
	}
}
