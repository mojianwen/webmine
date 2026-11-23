// validate.go 圈矿与储量的输入校验（纯函数，可单测）。
//
// 约定（与 project/validate.go、geo/validate.go 一致）：
// 这里只判「给定输入该报哪个码」，不连库、不开事务、不写日志。
// 需要连库确认的（方案编码重复、项目归属）留在 service 层用唯一索引兜底。
//
// 错误码分布（附录 A.5）：
//
//	50020 指标组合非法（边界品位高于工业品位、最小可采厚度 ≤ 0、夹石厚度 < 0）
//	50024 几何参数非法（矿体倾角越界、体重值越界）
package reserve

import (
	"fmt"
	"math"
	"regexp"
	"strings"

	"github.com/daoyuntech/webmine/internal/kernel/errs"
)

var (
	// Go 的 RE2 不认 \uXXXX（那是 JS/Java 写法），汉字区间要写 \x{4e00}-\x{9fa5}
	codePattern    = regexp.MustCompile(`^[A-Za-z0-9_\-\x{4e00}-\x{9fa5}]{1,32}$`)
	elementPattern = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9]{0,15}$`)
)

// CutoffSchemeCreate 建方案入参（API-098）。
type CutoffSchemeCreate struct {
	ProjectID                 int64    `json:"projectId"`
	Code                      string   `json:"code"`
	Name                      string   `json:"name"`
	ElementCode               string   `json:"elementCode"`
	CutoffGrade               float64  `json:"cutoffGrade"`
	IndustrialGrade           *float64 `json:"industrialGrade"`
	MinMinableThickness       float64  `json:"minMinableThickness"`
	WastePartingThickness     float64  `json:"wastePartingThickness"`
	MaxInternalWasteThickness float64  `json:"maxInternalWasteThickness"`
	MinableByMerge            *bool    `json:"minableByMerge"`
	OreDip                    float64  `json:"oreDip"`
	ThicknessType             string   `json:"thicknessType"`
	ProjectionType            string   `json:"projectionType"`
	DensityMode               string   `json:"densityMode"`
	DensityValue              *float64 `json:"densityValue"`
	SetCurrent                bool     `json:"setCurrent"`
	Remark                    *string  `json:"remark"`
	// Items 分区分项（按中段/岩性差异化取指标），空值表示继承方案默认
	Items []CutoffItemInput `json:"items"`
}

// CutoffItemInput 分区分项入参。
type CutoffItemInput struct {
	ZoneDim               string   `json:"zoneDim"`
	ZoneCode              string   `json:"zoneCode"`
	CutoffGrade           *float64 `json:"cutoffGrade"`
	IndustrialGrade       *float64 `json:"industrialGrade"`
	MinMinableThickness   *float64 `json:"minMinableThickness"`
	WastePartingThickness *float64 `json:"wastePartingThickness"`
	OreDip                *float64 `json:"oreDip"`
	DensityValue          *float64 `json:"densityValue"`
}

// ValidateCutoffSchemeCreate 校验建方案入参（50020 / 50024）。
func ValidateCutoffSchemeCreate(in CutoffSchemeCreate) *errs.Error {
	if strings.TrimSpace(in.Code) == "" || len(in.Code) > 32 {
		return errBadParam("方案编号必填且不超过 32 位")
	}
	if !codePattern.MatchString(in.Code) {
		return errBadParam("方案编号只能包含字母、数字、下划线、短横线与中文")
	}
	if strings.TrimSpace(in.Name) == "" || len(in.Name) > 128 {
		return errBadParam("方案名称必填且不超过 128 位")
	}
	if !elementPattern.MatchString(in.ElementCode) {
		return errBadParam("目标元素代号不合法（字母开头，字母数字，≤16 位）")
	}
	if in.ProjectID <= 0 {
		return errBadParam("必须指定项目")
	}

	// ---- 指标组合（50020）----
	if in.CutoffGrade < 0 {
		return errs.New(errs.CodeCutoffBad, fmt.Sprintf("边界品位 %.4f 为负值，请检查指标", in.CutoffGrade))
	}
	if in.IndustrialGrade != nil && *in.IndustrialGrade > 0 && *in.IndustrialGrade < in.CutoffGrade {
		return errs.New(errs.CodeCutoffBad, fmt.Sprintf(
			"边界品位 %.4f 高于最低工业品位 %.4f，逻辑不成立，请检查", in.CutoffGrade, *in.IndustrialGrade))
	}
	if in.MinMinableThickness <= 0 {
		return errs.New(errs.CodeCutoffBad, fmt.Sprintf(
			"最小可采厚度必须大于 0（当前 %.3f m）", in.MinMinableThickness))
	}
	if in.MaxInternalWasteThickness < 0 {
		return errs.New(errs.CodeCutoffBad, fmt.Sprintf(
			"夹石最大并入厚度不能为负（当前 %.3f m）", in.MaxInternalWasteThickness))
	}
	// DDL ck_cutoff_thickness：夹石剔除厚度 ≥ 最大允许夹石厚度
	if in.WastePartingThickness > 0 && in.WastePartingThickness < in.MaxInternalWasteThickness {
		return errs.New(errs.CodeCutoffBad, fmt.Sprintf(
			"夹石剔除厚度 %.3f m 小于最大允许夹石厚度 %.3f m：前者是「大于此值必须剔除」，"+
				"后者是「小于此值可并入」，二者颠倒会导致圈矿结果自相矛盾",
			in.WastePartingThickness, in.MaxInternalWasteThickness))
	}

	// ---- 几何参数（50024）----
	if err := validateOreDip(in.OreDip); err != nil {
		return err
	}
	switch in.ThicknessType {
	case "", "true", "vertical", "horizontal":
	default:
		return errBadParam("厚度口径必须是 true / vertical / horizontal")
	}
	switch in.ProjectionType {
	case "", "horizontal", "vertical_long", "vertical_cross":
	default:
		return errBadParam("投影方式必须是 horizontal / vertical_long / vertical_cross")
	}
	switch in.DensityMode {
	case "", "sample", "lith_avg", "mine_avg", "manual":
	default:
		return errBadParam("体重取值方式必须是 sample / lith_avg / mine_avg / manual")
	}
	if in.DensityMode == "manual" {
		if in.DensityValue == nil || *in.DensityValue <= 0 {
			return errBadParam("体重取值方式为 manual 时必须填体重值（> 0）")
		}
	}
	if in.DensityValue != nil && (*in.DensityValue < 1.0 || *in.DensityValue > 5.0) {
		return errs.New(errs.CodeGeomBad, fmt.Sprintf(
			"体重 %.4f t/m³ 超出合理范围 1.0~5.0，请核对单位（是否为 kg/m³）", *in.DensityValue))
	}

	// ---- 分区分项 ----
	seen := map[string]bool{}
	for i, it := range in.Items {
		switch it.ZoneDim {
		case "lithology", "level", "hole_type":
		default:
			return errBadParam(fmt.Sprintf("第 %d 条分区：维度必须是 lithology / level / hole_type", i+1))
		}
		if strings.TrimSpace(it.ZoneCode) == "" {
			return errBadParam(fmt.Sprintf("第 %d 条分区：分区取值不能为空", i+1))
		}
		key := it.ZoneDim + "|" + it.ZoneCode
		if seen[key] {
			return errBadParam(fmt.Sprintf("第 %d 条分区：同一维度下分区取值 %q 重复", i+1, it.ZoneCode))
		}
		seen[key] = true
		if it.OreDip != nil {
			if err := validateOreDip(*it.OreDip); err != nil {
				return err
			}
		}
	}
	return nil
}

// validateOreDip 矿体倾角必须 ∈ (0, 90)。
//
// ALG-10 的 C4 说得很直白：α=0（水平矿体）时水平厚度 Th=Tm/sinα → ∞，
// α=90（直立矿体）时垂直厚度 Tv=Tm/cosα → ∞。两种情况都必须报错而不是算出 Inf。
func validateOreDip(dip float64) *errs.Error {
	if dip <= 0 || dip >= 90 {
		return errs.New(errs.CodeGeomBad, fmt.Sprintf(
			"矿体倾角必须严格介于 0° 与 90° 之间（当前 %.2f°）：0° 会让水平厚度无穷大，"+
				"90° 会让垂直厚度无穷大，都无法参与体积计算", dip))
	}
	return nil
}

// ThicknessFactor 沿孔长 → 真厚度的折算系数。
//
// Tm = L · |sin(θ_hole − α)|
//
//	θ_hole = 孔轴与水平面的夹角（垂直孔 = 90°，由 geo_hole.dip 取绝对值）
//	α      = 矿体倾角（res_cutoff_scheme.ore_dip，∈ (0,90)）
//
// 两个极限都对得上：垂直孔穿水平矿体（θ=90、α=0）→ 系数 1，Tm = L；
// 垂直孔穿直立矿体（θ=90、α=90）→ 系数 0，此时孔轴平行矿体面，切不出真厚度。
//
// 返回 0 表示「孔轴与矿体面近乎平行」，调用方应跳过该孔（不是按 1 处理）。
func ThicknessFactor(oreDip, holeDip float64) float64 {
	theta := math.Abs(holeDip)
	if theta > 90 { // 仰孔（dip 为正）：换算成与水平面的锐角
		theta = 180 - theta
	}
	f := math.Abs(math.Sin((theta - oreDip) * math.Pi / 180))
	if f < 1e-6 {
		return 0
	}
	return f
}

// errBadParam 参数类错误（10001，400）。
func errBadParam(msg string) *errs.Error { return errs.New(errs.CodeBadParam, msg) }
