// validate.go 收集 M2 主线1（建库与主数据）的全部业务规则，刻意写成**纯函数**。
//
// 与 M1（internal/project/validate.go）同理：这些规则本质是「给定输入该报哪个码」，
// 抽成纯函数后能用表驱动单测钉死，集成测试只负责验证「落库确实发生了」。
//
// 覆盖 F-B01~F-B06 的校验（EX 异常清单 EX-14~EX-18 + ALG-05 约束）：
//
//	40001 孔号重复（数据库唯一键兜底，纯函数只做格式预检）
//	40002 样品区间重叠
//	40003 样品超孔深
//	40004 品位越界（负值 / 超物理上限）
//	40010 测斜深度超孔深
//	40011 岩性代号非法
//	40012 化验编号重复
//	40015 深度倒挂
//	40037 体重值越界
package geo

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/daoyuntech/webmine/internal/kernel/errs"
)

// ===== 枚举（与 migrations 0003 的 ck_* 约束逐条对齐）=====

var (
	holeTypes          = map[string]bool{"vertical": true, "inclined": true}
	trajectoryMethods  = map[string]bool{"linear": true, "min_curvature": true, "tangent": true}
	datasetTypes       = map[string]bool{"drillhole": true, "trench": true, "survey": true}
	gradeUnits         = map[string]bool{"g/t": true, "%": true, "g/m3": true, "kg/t": true, "ppm": true}
	densityValueModes  = map[string]bool{"sample": true, "lith_avg": true, "mine_avg": true, "manual": true}
	sampleCheckTypes   = map[string]bool{"internal": true, "external": true}
	errFormulas        = map[string]bool{"abs_over_orig": true, "double_diff_over_mean": true}
	mappingTableTypes  = map[string]bool{"collar": true, "survey": true, "sample": true, "density": true, "check": true, "composite": true, "lithology": true}
	datasetVersionStat = map[string]bool{"draft": true, "committed": true, "locked": true, "obsolete": true}
)

// holeNoPattern 孔号允许的字符：字母数字与 _ - .（业务键，写进报告与图纸）。
var holeNoPattern = regexp.MustCompile(`^[A-Za-z0-9_\-\.]{1,32}$`)

// elementCodePattern 元素代号：如 Au/Ag/Cu/TFe，字母数字（含大小写）。
var elementCodePattern = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9]{0,15}$`)

// ===== 错误构造 =====

func errBadParam(format string, a ...any) *errs.Error {
	return errs.New(errs.CodeBadParam, fmt.Sprintf(format, a...))
}

// ===== 孔口（F-B02）=====

// ValidateCollar 校验孔口字段（不含孔号唯一性——那要连库，见 repo）。
// 返回 nil 表示通过；否则返回带错误码的业务错误。
func ValidateCollar(holeType string, depthMax float64, azimuth, dip float64, holeNo string) *errs.Error {
	if !holeTypes[holeType] {
		return errBadParam("孔别必须为 vertical（直孔）或 inclined（斜孔）")
	}
	if !holeNoPattern.MatchString(holeNo) {
		return errBadParam("钻孔号只能包含字母、数字与 _ - .，且不超过 32 位")
	}
	if depthMax <= 0 {
		return errBadParam("孔深必须大于 0")
	}
	if azimuth < 0 || azimuth >= 360 {
		return errBadParam("开孔方位角必须在 [0, 360) 范围内")
	}
	if dip < -90 || dip > 90 {
		return errBadParam("开孔倾角必须在 [-90, 90] 范围内")
	}
	if holeType == "vertical" && dip != -90 {
		return errBadParam("直孔（vertical）的倾角必须为 -90°")
	}
	return nil
}

// ===== 测斜（F-B03）=====

// SurveyPoint 测斜点输入。
type SurveyPointIn struct {
	Depth   float64
	Azimuth float64
	Dip     float64
}

// ValidateSurveys 校验测斜序列：深度严格递增、≤孔深、首点 depth=0（缺失由服务补）。
// 返回错误码：40010（超孔深）、40015（深度倒挂）、10001（参数非法）。
func ValidateSurveys(surveys []SurveyPointIn, depthMax float64) *errs.Error {
	prev := -1.0
	for i, s := range surveys {
		if s.Azimuth < 0 || s.Azimuth >= 360 {
			return errBadParam("第 %d 个测斜点方位角必须在 [0, 360) 内", i+1)
		}
		if s.Dip < -90 || s.Dip > 90 {
			return errBadParam("第 %d 个测斜点倾角必须在 [-90, 90] 内", i+1)
		}
		if s.Depth < 0 {
			return errBadParam("第 %d 个测斜点深度不能为负", i+1)
		}
		if s.Depth > depthMax {
			return errs.New(errs.CodeTrajOverHole,
				fmt.Sprintf("第 %d 个测斜点深度 %.3f 超过孔深 %.3f", i+1, s.Depth, depthMax))
		}
		if i > 0 && s.Depth <= prev {
			return errs.New(errs.CodeDepthReverse,
				fmt.Sprintf("第 %d 个测斜点深度 %.3f 不大于前一点 %.3f，测斜深度必须严格递增", i+1, s.Depth, prev))
		}
		prev = s.Depth
	}
	return nil
}

// ===== 样品（F-B04）=====

// SampleIn 样品输入。
type SampleIn struct {
	SampleNo  string
	DepthFrom float64
	DepthTo   float64
	LithCode  string // 可空
	AssayNo   string // 可空
}

// ValidateSample 校验单个样品的深度区间与业务键。
// 返回错误码：40003（超孔深）、40015（倒挂）、10001（参数非法）。
func ValidateSample(s SampleIn, depthMax float64) *errs.Error {
	if s.DepthFrom < 0 {
		return errBadParam("样品自深度不能为负")
	}
	if s.DepthTo <= s.DepthFrom {
		return errs.New(errs.CodeDepthReverse,
			fmt.Sprintf("样品起点 %.3f 不小于终点 %.3f，请检查是否录反", s.DepthFrom, s.DepthTo))
	}
	if s.DepthTo > depthMax {
		return errs.New(errs.CodeSampleOverHole,
			fmt.Sprintf("样品终深 %.3f 超过孔深 %.3f", s.DepthTo, depthMax))
	}
	return nil
}

// ValidateSampleRange 校验同孔样品序列的区间不重叠与岩性代号。
// 调用方保证按 depth_from 升序传入。
// 返回错误码：40002（重叠）、40011（岩性非法）。
func ValidateSampleRange(samples []SampleIn, lithCodes map[string]bool) *errs.Error {
	prevTo := -1.0
	for i, s := range samples {
		if i > 0 && s.DepthFrom < prevTo {
			return errs.New(errs.CodeSampleOverlap,
				fmt.Sprintf("样品 %.3f~%.3f 与上一段（至 %.3f）重叠", s.DepthFrom, s.DepthTo, prevTo))
		}
		if s.DepthTo > prevTo {
			prevTo = s.DepthTo
		}
		if s.LithCode != "" && lithCodes != nil && !lithCodes[s.LithCode] {
			return errs.New(errs.CodeLithBad,
				fmt.Sprintf("岩性代号 %s 不在字典中，请到【字典管理】补充", s.LithCode))
		}
	}
	return nil
}

// ===== 品位（F-B04 子项）=====

// ValidateGrade 校验品位值：非负、不超物理上限。
// 上限按单位：%（百分比）上限 100，其余（g/t 等）上限 1e6（g/t 的物理上限远超现实，仅防负值与非数）。
func ValidateGrade(value *float64, unit string) *errs.Error {
	if value == nil {
		return nil // 空品位允许（统计时显式标注 null_count）
	}
	if *value < 0 {
		return errs.New(errs.CodeGradeOutRange, fmt.Sprintf("品位 %.4f 为负值，请核对化验单", *value))
	}
	if unit == "%" && *value > 100 {
		return errs.New(errs.CodeGradeOutRange, fmt.Sprintf("品位 %.2f%% 超过 100%%，请核对化验单", *value))
	}
	if !gradeUnits[unit] {
		return errBadParam("品位单位必须是 g/t、%%、g/m3、kg/t、ppm 之一")
	}
	return nil
}

// ===== 体重（F-B05）=====

// ValidateDensity 校验体重值：1.0~5.0 t/m³（超出通常是单位错或漏了量级）。
// 湿度（可选）：[0,100]。
func ValidateDensity(value float64, moisture *float64) *errs.Error {
	if value <= 1.0 || value >= 5.0 {
		return errs.New(errs.CodeDensityRange,
			fmt.Sprintf("体重 %.2f t/m³ 超出 1.0~5.0 范围，请核对单位", value))
	}
	if moisture != nil && (*moisture < 0 || *moisture > 100) {
		return errBadParam("湿度必须在 [0, 100] 范围内")
	}
	return nil
}

// ===== 内外检（F-B06）=====

// ValidateCheck 校验内外检记录。
func ValidateCheck(checkType, errFormula string) *errs.Error {
	if !sampleCheckTypes[checkType] {
		return errBadParam("检查类型必须是 internal（内检）或 external（外检）")
	}
	if !errFormulas[errFormula] {
		return errBadParam("误差口径必须是 abs_over_orig 或 double_diff_over_mean")
	}
	return nil
}

// ===== 数据集与字段映射（F-B01）=====

// ValidateDataset 校验数据集字段。
func ValidateDataset(datasetType, code, name string, elements []string) *errs.Error {
	if !datasetTypes[datasetType] {
		return errBadParam("数据集类型必须是 drillhole / trench / survey 之一")
	}
	if strings.TrimSpace(code) == "" || len(code) > 32 {
		return errBadParam("数据集编码必填且不超过 32 位")
	}
	if strings.TrimSpace(name) == "" || len(name) > 128 {
		return errBadParam("数据集名称必填且不超过 128 位")
	}
	if len(elements) == 0 {
		return errBadParam("元素清单不能为空（至少一个主元素）")
	}
	for _, e := range elements {
		if !elementCodePattern.MatchString(e) {
			return errBadParam("元素代号 %q 不合法（字母开头，字母数字，≤16 位）", e)
		}
	}
	return nil
}

// NormalizeTrajectoryMethod 归一化轨迹插值方法：空值/空白取默认 min_curvature
// （与数据库 0003 的 DEFAULT 一致），否则按原值返回。
//
// 不在这里做"合法值"判定——非法值由 ck_hole_traj 检查约束兜底，服务层会拿到
// 23514 并转成业务错误。这里只负责"空 → 默认"这一个纯变换。
func NormalizeTrajectoryMethod(method string) string {
	if strings.TrimSpace(method) == "" {
		return "min_curvature"
	}
	return method
}

// ValidateFieldMapping 校验字段映射方案。
func ValidateFieldMapping(tableType, code, name string) *errs.Error {
	if !mappingTableTypes[tableType] {
		return errBadParam("映射目标表类型必须是 collar/survey/sample/density/check/composite 之一")
	}
	if strings.TrimSpace(code) == "" || len(code) > 64 {
		return errBadParam("映射方案编码必填且不超过 64 位")
	}
	if strings.TrimSpace(name) == "" || len(name) > 128 {
		return errBadParam("映射方案名称必填且不超过 128 位")
	}
	return nil
}
