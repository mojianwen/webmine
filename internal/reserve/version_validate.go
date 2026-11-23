// version_validate.go 储量成果版本的入参校验（纯函数，无 DB、无 ctx）。
//
// 校验与业务判断的分界线：
//   - 这里判"参数本身对不对"（必填、枚举、长度、格式）；
//   - service 判"当前数据能不能做这件事"（版本不存在、状态不对、没有权限）。
//
// 之所以不合并：前者可以单测穷举，后者必须连库。
package reserve

import (
	"fmt"
	"regexp"
	"strings"
)

// 成果编号的字符集：字母数字与 -_ 两种连接符。
//
// 编号会进报告封面与文件名，中文、空格、斜杠都会在导出环节出事
// （文件系统与 DXF 图层名都不接受），所以在入口就卡住。
var versionCodePattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,63}$`)

// 审批意见长度下限。驳回必须给理由——"驳回但不说明"会让提交人只能猜。
const rejectCommentMinLen = 5

// VersionCreateInput API-119 入参。
type VersionCreateInput struct {
	ProjectID int64 `json:"projectId"`
	// ReserveVersionID 可选：指定要覆盖的草稿（PG-45 从对比页带过来）。
	// 不传则复用同项目草稿；都没有才新建。理由见 version_repo.UpsertDraft。
	ReserveVersionID int64  `json:"reserveVersionId"`
	Code             string `json:"code"`
	Name             string `json:"name"`
	CalcMethod       string `json:"calcMethod"`
	BlockChainID     int64  `json:"blockChainId"`
	SectionChainID   int64  `json:"sectionChainId"`
}

// VersionSubmitInput API-121 入参。
type VersionSubmitInput struct {
	// Version 乐观锁：前端带上打开时看到的版本号，0 表示不校验（兼容脚本）。
	Version int    `json:"version"`
	Comment string `json:"comment"`
}

// VersionApproveInput API-122 入参。
type VersionApproveInput struct {
	Version int    `json:"version"`
	Approve bool   `json:"approve"` // false = 驳回，退回 draft
	Comment string `json:"comment"`
}

// VersionPublishInput API-123 入参。
type VersionPublishInput struct {
	Version int `json:"version"`
}

// ValidateVersionCreate 校验新建/更新成果版本。
func ValidateVersionCreate(in *VersionCreateInput) error {
	if in.ProjectID <= 0 {
		return badParamf("必须指定项目（projectId）")
	}

	in.Code = strings.TrimSpace(in.Code)
	in.Name = strings.TrimSpace(in.Name)
	in.CalcMethod = strings.TrimSpace(in.CalcMethod)

	if in.Code == "" {
		return badParamf("成果编号不能为空")
	}
	if !versionCodePattern.MatchString(in.Code) {
		return badParamf("成果编号只能用字母、数字、下划线和短横线，且以字母或数字开头（最长 64 位），%q 不符合", in.Code)
	}
	if in.Name == "" {
		return badParamf("成果名称不能为空")
	}
	if len([]rune(in.Name)) > 128 {
		return badParamf("成果名称不能超过 128 个字（当前 %d 个）", len([]rune(in.Name)))
	}

	switch in.CalcMethod {
	case CalcMethodBlock:
		if in.BlockChainID <= 0 {
			return badParamf("计算路径为块段法时必须指定块段法计算链（blockChainId）")
		}
	case CalcMethodSection:
		if in.SectionChainID <= 0 {
			return badParamf("计算路径为断面法时必须指定断面法计算链（sectionChainId）")
		}
	case CalcMethodBoth:
		if in.BlockChainID <= 0 || in.SectionChainID <= 0 {
			return badParamf("计算路径为两法时，块段法与断面法的计算链都必须指定")
		}
	default:
		return badParamf("计算路径只能是 block（块段法）、section（断面法）或 both（两法），收到 %q", in.CalcMethod)
	}
	return nil
}

// ValidateVersionSubmit 校验提交审批入参。
func ValidateVersionSubmit(in *VersionSubmitInput) error {
	in.Comment = strings.TrimSpace(in.Comment)
	if len([]rune(in.Comment)) > 500 {
		return badParamf("提交说明不能超过 500 个字")
	}
	if in.Version < 0 {
		return badParamf("版本号不能为负数")
	}
	return nil
}

// ValidateVersionApprove 校验审批入参。
//
// 通过可以不带意见，驳回必须给理由且不少于 5 个字：
// 设计只说"驳回记意见"，但空意见的驳回在实操中等同于"我没说什么，你自己想"。
func ValidateVersionApprove(in *VersionApproveInput) error {
	in.Comment = strings.TrimSpace(in.Comment)
	if len([]rune(in.Comment)) > 500 {
		return badParamf("审批意见不能超过 500 个字")
	}
	if in.Version < 0 {
		return badParamf("版本号不能为负数")
	}
	if !in.Approve && len([]rune(in.Comment)) < rejectCommentMinLen {
		return badParamf("驳回必须填写理由（至少 %d 个字），否则提交人无法知道要改什么", rejectCommentMinLen)
	}
	return nil
}

// ValidateVersionPublish 校验发布入参。
func ValidateVersionPublish(in *VersionPublishInput) error {
	if in.Version < 0 {
		return badParamf("版本号不能为负数")
	}
	return nil
}

// versionSubmitBlockReason 提交前的业务前置条件（不含权限）。
//
// 返回空串表示可以提交。写成"返回理由"而不是 bool，是因为
// 前端要直接把这句话显示在禁用按钮的 tooltip 上，不必再写一份文案表。
func versionSubmitBlockReason(v *ReserveVersion) string {
	switch {
	case v.Status == VersionStatusSubmitted:
		return "该成果已提交，正在等待审批"
	case v.Status == VersionStatusApproved:
		return "该成果已审批通过，可直接发布"
	case v.Status == VersionStatusPublished:
		return "该成果已发布，如需修改请新建版本"
	case v.Status == VersionStatusObsolete:
		return "该成果已作废，不能提交"
	case v.Status != VersionStatusDraft:
		return fmt.Sprintf("当前状态（%s）不能提交审批", VersionStatusText(v.Status))
	}
	if v.TotalTonnage == nil || *v.TotalTonnage <= 0 {
		return "该成果还没有吨位数据，请先完成计算再提交"
	}
	return ""
}

// versionApproveBlockReason 审批前置条件。
func versionApproveBlockReason(v *ReserveVersion) string {
	switch v.Status {
	case VersionStatusSubmitted:
		return ""
	case VersionStatusApproved:
		return "该成果已审批，无需重复操作"
	case VersionStatusPublished:
		return "该成果已发布，无需重复审批"
	case VersionStatusObsolete:
		return "该成果已作废，不能审批"
	default:
		return fmt.Sprintf("当前状态（%s）不能审批，请先提交", VersionStatusText(v.Status))
	}
}

// versionPublishBlockReason 发布前置条件。
func versionPublishBlockReason(v *ReserveVersion) string {
	switch v.Status {
	case VersionStatusApproved:
		return ""
	case VersionStatusPublished:
		return "该成果已发布，无需重复操作"
	case VersionStatusSubmitted:
		return "该成果还在审批中，审批通过后才能发布"
	default:
		return fmt.Sprintf("当前状态（%s）不能发布，必须先完成审批", VersionStatusText(v.Status))
	}
}
