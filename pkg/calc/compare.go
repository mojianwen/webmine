// compare.go 两法对比口径与差异判定（ALG-14）。
//
// 依据《webMine 系统概要设计说明书》：
//   - 8.4 ALG-14 两法对比口径与差异判定，BR-25，错误码 50012 / 50030 / 50031
//   - 5.5 表 57 res_compare
//   - C.3 F-C11（两法对比）
//
// 为什么"口径"比公式更重要：
//
//	两法（地质块段法按块段平均厚度、平行断面法按两断面几何插值）算出来的数
//	天然不同，规范允许 5%~10% 的差。真正的问题不是"差多少"，而是两个数
//	是不是在同一个口径下算的：不同数据集版本、不同工业指标、不同体重、
//	不同单位系数——这四个只要有一个不同，差异率就没有意义，必须先拦。
//	拦不住的话，用户会花两天时间研究"为什么差 12%"，而真正的答案是
//	"你拿 9 月的版本比了 10 月的指标方案"。
//
// 两条不能商量的算法口径：
//
//	C1 分母固定用断面法：(block − section) / section。断面法是地勘报告的
//	   传统口径，用它可以和外部报告直接比。绝不能"用绝对值大的做分母"——
//	   同一个矿两次对比会得出两个符号相反的差异率，读者无法判断谁大谁小。
//	C2 差异率保留符号：存小数（0.0318 表示 +3.18%），展示时再 ×100。
//	   存成绝对值就丢掉了"哪一法偏大"这个最关键的信息。
package calc

import (
	"fmt"
	"math"
	"sort"
	"strings"
)

// ===== 容差 =====

// 默认容差（sys_setting：reserve.compareThreshold / reserve.compareMetalThreshold）。
const (
	DefaultTonnageTolerance = 0.05 // 吨位 5%
	DefaultMetalTolerance   = 0.10 // 金属量 10%
)

// CompareDBFloorTonnageRate res_compare.ck_compare_explained 里硬编码的 0.05。
//
// 这是个必须在应用层对齐的**结构性事实**：数据库约束写死了
//
//	CHECK (tonnage_diff_rate IS NULL OR abs(tonnage_diff_rate) <= 0.05 OR is_explained)
//
// 也就是说 |rate| > 5% 的行，is_explained 必须为 true 才插得进去。
// 如果 sys_setting 把阈值放宽到 8%，应用层判定"7% 不用填说明"，
// 写库时会被 23514 拒掉——报错信息是约束名，看起来像"程序 bug"。
//
// 所以有效阈值取 min(配置, 0.05)：宁可多要求一次说明，也不能让保存失败，
// 更不能为了插进去而把 is_explained 写成 true（那是**伪造审批意见**）。
const CompareDBFloorTonnageRate = 0.05

// EffectiveTonnageTolerance 计算实际生效的吨位阈值（见 CompareDBFloorTonnageRate）。
//
// 配置非法（≤0 或非有限）时回落到默认 5%。
func EffectiveTonnageTolerance(cfg float64) float64 {
	if !isFinite(cfg) || cfg <= 0 {
		return DefaultTonnageTolerance
	}
	if cfg > CompareDBFloorTonnageRate {
		return CompareDBFloorTonnageRate
	}
	return cfg
}

// EffectiveMetalTolerance 计算实际生效的金属量阈值。
//
// 金属量没有 DB 层的硬编码下限（ck_compare_explained 只管吨位），
// 所以这里直接用配置值；配置非法时回落默认 10%。
func EffectiveMetalTolerance(cfg float64) float64 {
	if !isFinite(cfg) || cfg <= 0 {
		return DefaultMetalTolerance
	}
	return cfg
}

// ===== 输入 =====

// CompareSide 一法（块段法或断面法）参与对比的输入。
type CompareSide struct {
	Label   string             // "block" / "section"，只用于错误文案
	Tonnage float64            // t
	Metal   map[string]float64 // 元素 → 金属量

	// 四同：dataset_version_id / cutoff_scheme_id / density_* / unit_factor_id
	DatasetVersionID   int64
	CutoffSchemeID     int64
	UnitFactorID       int64
	DensityMode        string
	DensityValue       float64
	DensitySampleCount int
}

// CompareCategory 分类别（331/332/333）对比的一项。
type CompareCategory struct {
	Category        string  `json:"category"`
	BlockTonnage    float64 `json:"blockTonnage"`
	SectionTonnage  float64 `json:"sectionTonnage"`
	TonnageDiffRate float64 `json:"tonnageDiffRate"`
	OverTolerance   bool    `json:"overTolerance"`
}

// CompareInput 两法对比输入。
type CompareInput struct {
	Block   CompareSide
	Section CompareSide

	// 分类别吨位（可选）。设计：总量不超差但 333 超差 30% 是常见情形，必须显形。
	BlockCategories   map[string]float64
	SectionCategories map[string]float64

	TonnageTolerance float64 // 0 表示用默认 5%
	MetalTolerance   float64 // 0 表示用默认 10%
}

// CompareResult 两法对比结论。
type CompareResult struct {
	TonnageDiffRate float64            `json:"tonnageDiffRate"` // 有符号小数，分母为断面法
	MetalDiffRate   map[string]float64 `json:"metalDiffRate"`

	// RequiresNote 超差必须填说明（≥ 20 字），否则 50012。
	RequiresNote bool `json:"requiresNote"`
	// OverTonnage / OverMetal 分别标出是哪一项超差，前端要能精确提示。
	OverTonnage bool     `json:"overTonnage"`
	OverMetal   []string `json:"overMetal"`

	// MismatchedFields 四同校验的差异项（空 = 口径一致，可比）。
	MismatchedFields []string `json:"mismatchedFields"`
	Comparable       bool     `json:"comparable"`

	Categories []CompareCategory `json:"categories"`

	TonnageTolerance float64 `json:"tonnageTolerance"`
	MetalTolerance   float64 `json:"metalTolerance"`
}

// ===== 差异率 =====

// DiffRate 差异率 = (block − section) / section（C1：分母固定断面法、C2：保留符号）。
//
// 分母 ≤ 0 时报错而不是返回 0：断面法总量为 0 说明这一侧根本没算出东西，
// 此时"差异率 0%"是最危险的结论——它看起来平衡，实际是一侧缺数据。
func DiffRate(block, section float64) (float64, error) {
	if !isFinite(block) || !isFinite(section) {
		return 0, fmt.Errorf("吨位/金属量必须是有限数值（块段法 %v、断面法 %v）", block, section)
	}
	if section <= 0 {
		return 0, fmt.Errorf("断面法结果必须大于 0（当前 %v）：差异率的分母固定为断面法，分母为 0 时差异率无意义", section)
	}
	if block < 0 {
		return 0, fmt.Errorf("块段法结果不能为负（当前 %v）", block)
	}
	return (block - section) / section, nil
}

// DiffRateText 把差异率格式化成人话：+3.18% / −3.18%（U+2212 减号，报告排版用）。
func DiffRateText(rate float64) string {
	sign := "+"
	if rate < 0 {
		sign = "−" // 排版用真减号，不是连字符
	}
	return fmt.Sprintf("%s%.2f%%", sign, math.Abs(rate)*100)
}

// ===== 四同校验 =====

// CheckComparable 四同校验（ALG-14 步骤 1）。
//
// 返回逐项差异描述；空切片 = 口径一致。描述里必须带**具体值**，
// 不能只说"版本不一致"——用户要能一眼看出差在哪两个版本上。
func CheckComparable(block, section CompareSide) []string {
	var out []string

	if block.DatasetVersionID != section.DatasetVersionID {
		out = append(out, fmt.Sprintf("数据集版本不同：块段法 %d / 断面法 %d",
			block.DatasetVersionID, section.DatasetVersionID))
	}
	if block.CutoffSchemeID != section.CutoffSchemeID {
		out = append(out, fmt.Sprintf("工业指标方案不同：块段法 %d / 断面法 %d",
			block.CutoffSchemeID, section.CutoffSchemeID))
	}
	if block.UnitFactorID != section.UnitFactorID {
		out = append(out, fmt.Sprintf("单位换算系数版本不同：块段法 %d / 断面法 %d",
			block.UnitFactorID, section.UnitFactorID))
	}
	// 体重：口径相同（同一种取值方式）且 数值一致 或 都来自加权且样数一致。
	if block.DensityMode != section.DensityMode {
		out = append(out, fmt.Sprintf("体重取值方式不同：块段法 %q / 断面法 %q",
			block.DensityMode, section.DensityMode))
	} else if !densityMatches(block, section) {
		out = append(out, fmt.Sprintf("体重数值不同：块段法 %v（%d 样）/ 断面法 %v（%d 样）",
			block.DensityValue, block.DensitySampleCount, section.DensityValue, section.DensitySampleCount))
	}
	return out
}

// densityMatches 体重是否算"同一口径"。
//
// 设计原文：「必须相等（或都来自加权且样数一致）」。所以两种情形都算通过：
//
//	① 数值相等（相对误差 1e-9）；
//	② 同一种取值方式下，加权样数一致（数值可能因为舍入差一点点）。
func densityMatches(a, b CompareSide) bool {
	if nearlyEqual(a.DensityValue, b.DensityValue, 1e-9) {
		return true
	}
	if a.DensitySampleCount > 0 && a.DensitySampleCount == b.DensitySampleCount {
		return true
	}
	return false
}

// ===== 主入口 =====

// CalcCompare 两法对比（ALG-14 步骤 1~4）。
//
// 口径不一致时：**仍然返回结果对象**（含 MismatchedFields），同时返回 error。
// 为什么不直接返回 nil：服务层要拿 MismatchedFields 塞进 50030 的 detail，
// 让前端能逐项列出差异并引导统一口径。
func CalcCompare(in CompareInput) (*CompareResult, error) {
	tolT := EffectiveTonnageTolerance(in.TonnageTolerance)
	tolM := EffectiveMetalTolerance(in.MetalTolerance)

	res := &CompareResult{
		TonnageTolerance: tolT,
		MetalTolerance:   tolM,
		MetalDiffRate:    make(map[string]float64, len(in.Block.Metal)),
	}

	res.MismatchedFields = CheckComparable(in.Block, in.Section)
	res.Comparable = len(res.MismatchedFields) == 0
	if !res.Comparable {
		return res, fmt.Errorf("两法口径不一致，差异率没有意义：%s", strings.Join(res.MismatchedFields, "；"))
	}

	rate, err := DiffRate(in.Block.Tonnage, in.Section.Tonnage)
	if err != nil {
		return res, err
	}
	res.TonnageDiffRate = rate
	res.OverTonnage = math.Abs(rate) > tolT

	// 金属量逐元素比：分母同样固定为断面法。
	for el, bv := range in.Block.Metal {
		sv, ok := in.Section.Metal[el]
		if !ok {
			// 块段法有、断面法没有：不是"差异"，是"漏算"。必须报错，
			// 否则它会以"元素不存在"的形式从报告里消失。
			return res, fmt.Errorf("块段法有元素 %s 的金属量（%v），断面法没有：请检查断面法是否漏算该元素", el, bv)
		}
		r, e := DiffRate(bv, sv)
		if e != nil {
			return res, fmt.Errorf("元素 %s：%w", el, e)
		}
		res.MetalDiffRate[el] = r
		if math.Abs(r) > tolM {
			res.OverMetal = append(res.OverMetal, el)
		}
	}
	// 反向检查：断面法有、块段法没有，同样是漏算。
	for el := range in.Section.Metal {
		if _, ok := in.Block.Metal[el]; !ok {
			return res, fmt.Errorf("断面法有元素 %s 的金属量，块段法没有：请检查块段法是否漏算该元素", el)
		}
	}
	sort.Strings(res.OverMetal)

	res.RequiresNote = res.OverTonnage || len(res.OverMetal) > 0

	// 分类别对比（步骤 4）：总量不超差但某一类超差，必须显形。
	res.Categories = compareCategories(in.BlockCategories, in.SectionCategories, tolT)
	for _, c := range res.Categories {
		if c.OverTolerance {
			res.RequiresNote = true
			break
		}
	}
	return res, nil
}

// compareCategories 逐类算差异率（按断面法分母）。
//
// 某一类只有一侧有数据时：把缺的一侧当 0，差异率 = +100%/−100%，
// 并标超差。这比"跳过该类"安全——跳过会让"332 整类没算"这件事隐形。
func compareCategories(block, section map[string]float64, tol float64) []CompareCategory {
	keys := make(map[string]struct{}, len(block)+len(section))
	for k := range block {
		keys[k] = struct{}{}
	}
	for k := range section {
		keys[k] = struct{}{}
	}
	if len(keys) == 0 {
		return nil
	}
	sorted := make([]string, 0, len(keys))
	for k := range keys {
		sorted = append(sorted, k)
	}
	sort.Strings(sorted)

	out := make([]CompareCategory, 0, len(sorted))
	for _, k := range sorted {
		bv, sv := block[k], section[k]
		c := CompareCategory{Category: k, BlockTonnage: bv, SectionTonnage: sv}
		if sv > 0 {
			c.TonnageDiffRate = (bv - sv) / sv
		} else if bv > 0 {
			// 断面法该类为 0：差异率记为 +1（+100%），不与真正的 0% 混淆。
			c.TonnageDiffRate = 1
		}
		c.OverTolerance = math.Abs(c.TonnageDiffRate) > tol
		out = append(out, c)
	}
	return out
}

// NoteMinLength 差异说明的最短字数（设计：≥ 20 字）。
const NoteMinLength = 20

// CheckDiffNote 校验差异说明（API-118，错误码 50012）。
//
// requiresNote = true 时说明必填且 ≥ 20 字；否则可选（作为附注）。
// 字数按**字符**算（中文一个字算一个），不是字节——按字节算的话
// "F3 断层外推偏大" 这种 9 个汉字 30 字节的说明会"通过"，而用户看到
// 界面上提示"还需 11 字"时会以为系统坏了。
func CheckDiffNote(note string, requiresNote bool) error {
	s := strings.TrimSpace(note)
	n := len([]rune(s))
	if !requiresNote {
		return nil
	}
	if n == 0 {
		return fmt.Errorf("两法差异超过阈值，必须填写差异说明（不少于 %d 字）", NoteMinLength)
	}
	if n < NoteMinLength {
		return fmt.Errorf("差异说明仅 %d 字，不少于 %d 字：请写清差异原因（如外推距离、断层影响、指标差异）", n, NoteMinLength)
	}
	return nil
}

// ===== 报告文案 =====

// CompareSummaryText 生成一句对比结论（报告与日志共用）。
//
// 形如：块段法 311769.15 t / 断面法 322000.00 t，吨位差异 −3.18%（分母=断面法），未超 5% 阈值。
func CompareSummaryText(r *CompareResult, blockT, sectionT float64) string {
	if r == nil {
		return ""
	}
	var b strings.Builder
	fmt.Fprintf(&b, "块段法 %.2f t / 断面法 %.2f t，吨位差异 %s（分母=断面法）",
		blockT, sectionT, DiffRateText(r.TonnageDiffRate))
	if r.OverTonnage {
		fmt.Fprintf(&b, "，超 %.0f%% 阈值", r.TonnageTolerance*100)
	} else {
		fmt.Fprintf(&b, "，未超 %.0f%% 阈值", r.TonnageTolerance*100)
	}
	if len(r.OverMetal) > 0 {
		fmt.Fprintf(&b, "；金属量超 %.0f%% 阈值的元素：%s",
			r.MetalTolerance*100, strings.Join(r.OverMetal, "、"))
	}
	return b.String() + "。"
}
