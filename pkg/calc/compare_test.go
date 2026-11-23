package calc

import (
	"math"
	"strings"
	"testing"
)

// side 构造一个口径齐全的一侧（默认两边四同 → 可比）。
func side(label string, tonnage float64, metal map[string]float64) CompareSide {
	return CompareSide{
		Label: label, Tonnage: tonnage, Metal: metal,
		DatasetVersionID: 42, CutoffSchemeID: 6, UnitFactorID: 17,
		DensityMode: "by_lithology", DensityValue: 2.75, DensitySampleCount: 120,
	}
}

// ===== 算例：差异率 =====

// TestCompare_DiffRateExamples 设计 ALG-14 的算例。
//
// 块段 311769.15 t / 断面 322000.00 t → −0.031773（断面法偏大 3.18%）
// 金属 1.013249 / 1.030400 → −0.016645
// 反向：断面 280000 → +0.1135（块段法偏大 11.35%）
//
// 三组都要断言，因为符号是最容易写反的地方：分母换成块段法，
// 第一组会变成 +0.0328，看起来"也是 3%"，但方向完全反了。
func TestCompare_DiffRateExamples(t *testing.T) {
	// 主算例
	rate, err := DiffRate(311769.15, 322000.00)
	if err != nil {
		t.Fatalf("DiffRate 失败：%v", err)
	}
	if math.Abs(rate+0.031773) > 1e-6 {
		t.Errorf("吨位差异率 = %v，期望 −0.031773", rate)
	}
	// 金属量
	mrate, err := DiffRate(1.013249, 1.030400)
	if err != nil {
		t.Fatalf("DiffRate 失败：%v", err)
	}
	if math.Abs(mrate+0.016645) > 1e-6 {
		t.Errorf("金属量差异率 = %v，期望 −0.016645", mrate)
	}
	// 超差反例
	rate, err = DiffRate(311769.15, 280000.00)
	if err != nil {
		t.Fatalf("DiffRate 失败：%v", err)
	}
	if math.Abs(rate-0.113461) > 1e-6 {
		t.Errorf("反例差异率 = %v，期望 +0.113461", rate)
	}
	if DiffRateText(rate) != "+11.35%" {
		t.Errorf("格式化 = %q，期望 +11.35%%", DiffRateText(rate))
	}
	if DiffRateText(-0.0317735) != "−3.18%" {
		t.Errorf("负值格式化 = %q，期望 −3.18%%", DiffRateText(-0.0317735))
	}
}

// TestCompare_DenominatorIsSection C1：分母固定为断面法。
//
// 注意符号：换分母**不会**换符号（分子同为 block−section，分母都为正），
// 换的是数值大小。真正的危害是"同一个矿两次对比得出两个不同的数字"：
// 断面法 322000 时用断面法分母得 −3.18%，用块段法分母得 −3.28%，
// 报表上差 0.1 个百分点，复核的人会以为两次算的不是同一份东西。
// 更糟的是"用绝对值大的做分母"——同一矿不同版本数据，谁大不定，
// 差异率在两次报告间会来回跳。
func TestCompare_DenominatorIsSection(t *testing.T) {
	block, section := 311769.15, 322000.00
	rate, _ := DiffRate(block, section)
	wrong := (block - section) / block // 错的分母（块段法）

	if rate >= 0 {
		t.Errorf("断面法偏大时差异率应为负，得到 %v", rate)
	}
	if math.Abs(rate+0.031773) > 1e-6 {
		t.Errorf("正确分母下差异率 = %v，期望 −0.031773", rate)
	}
	if math.Abs(wrong+0.032815) > 1e-6 {
		t.Errorf("错误分母下差异率 = %v，期望 −0.032815", wrong)
	}
	// 两者数值不同（不是符号不同）：差异率本身就会变
	if math.Abs(rate-wrong) < 1e-4 {
		t.Error("两种分母应给出不同数值，否则这条测试证明不了什么")
	}
	// 落到 4 位小数后仍然不同：0.0318 vs 0.0328，报表上一眼能看出
	if math.Round(rate*1e4)/1e4 == math.Round(wrong*1e4)/1e4 {
		t.Errorf("4 位小数后应可区分：%v vs %v", rate, wrong)
	}
}

// TestCompare_DiffRateInvalid 分母为 0 / 负数 / NaN 必须报错。
func TestCompare_DiffRateInvalid(t *testing.T) {
	if _, err := DiffRate(100, 0); err == nil {
		t.Error("断面法为 0 应报错（差异率无意义）")
	}
	if _, err := DiffRate(100, -1); err == nil {
		t.Error("断面法为负应报错")
	}
	if _, err := DiffRate(-1, 100); err == nil {
		t.Error("块段法为负应报错")
	}
	if _, err := DiffRate(math.NaN(), 100); err == nil {
		t.Error("NaN 应报错")
	}
}

// ===== 四同校验 =====

// TestCompare_CheckComparable 四同逐项：任一不同都必须点名，且带具体值。
func TestCompare_CheckComparable(t *testing.T) {
	base := side("block", 100, nil)
	same := side("section", 100, nil)
	if got := CheckComparable(base, same); len(got) != 0 {
		t.Fatalf("口径一致时不应有差异项，得到 %v", got)
	}

	cases := []struct {
		name  string
		mut   func(*CompareSide)
		field string
	}{
		{"数据集版本", func(s *CompareSide) { s.DatasetVersionID = 43 }, "数据集版本"},
		{"指标方案", func(s *CompareSide) { s.CutoffSchemeID = 7 }, "工业指标方案"},
		{"单位系数", func(s *CompareSide) { s.UnitFactorID = 18 }, "单位换算系数"},
		{"体重方式", func(s *CompareSide) { s.DensityMode = "manual" }, "体重取值方式"},
		{"体重数值", func(s *CompareSide) { s.DensityValue = 3.1; s.DensitySampleCount = 99 }, "体重数值"},
	}
	for _, c := range cases {
		other := side("section", 100, nil)
		c.mut(&other)
		got := CheckComparable(base, other)
		if len(got) != 1 {
			t.Errorf("%s：期望 1 条差异，得到 %d 条 %v", c.name, len(got), got)
			continue
		}
		if !strings.Contains(got[0], c.field) {
			t.Errorf("%s：差异描述缺少 %q：%s", c.name, c.field, got[0])
		}
		// 必须写成"块段法 X / 断面法 Y"，用户要能一眼看出两边各是什么
		if !strings.Contains(got[0], "块段法") || !strings.Contains(got[0], "断面法") {
			t.Errorf("%s：差异描述应写明两侧取值：%s", c.name, got[0])
		}
	}
}

// TestCompare_DensitySampleCount 体重"同方式 + 同样数"算同一口径（设计原文括号）。
func TestCompare_DensitySampleCount(t *testing.T) {
	a := side("block", 100, nil)
	b := side("section", 100, nil)
	// 数值略有舍入差，但样数一致 → 视为同一口径
	b.DensityValue = 2.7500001
	if got := CheckComparable(a, b); len(got) != 0 {
		t.Errorf("同方式同样数应视为一致，得到 %v", got)
	}
	// 样数不同且数值也不同 → 不一致
	b.DensityValue = 3.1
	b.DensitySampleCount = 99
	if got := CheckComparable(a, b); len(got) != 1 {
		t.Errorf("样数与数值都不同应报 1 条，得到 %v", got)
	}
}

// TestCompare_NotComparableReturnsDetails 口径不一致时仍要返回差异项（供 50030 的 detail）。
func TestCompare_NotComparableReturnsDetails(t *testing.T) {
	b := side("block", 100, map[string]float64{"TFe": 20})
	s := side("section", 110, map[string]float64{"TFe": 22})
	s.DatasetVersionID = 99
	s.UnitFactorID = 88

	res, err := CalcCompare(CompareInput{Block: b, Section: s})
	if err == nil {
		t.Fatal("口径不一致应报错")
	}
	if res == nil {
		t.Fatal("即使不可比也必须返回结果对象（要拿差异项做 detail）")
	}
	if res.Comparable {
		t.Error("Comparable 应为 false")
	}
	if len(res.MismatchedFields) != 2 {
		t.Errorf("差异项 %d 条，期望 2 条：%v", len(res.MismatchedFields), res.MismatchedFields)
	}
	if !strings.Contains(err.Error(), "口径不一致") {
		t.Errorf("错误信息应说明口径不一致：%v", err)
	}
	// 不可比时不应给出差异率（给了就会被误用）
	if res.TonnageDiffRate != 0 {
		t.Errorf("不可比时差异率应为 0，得到 %v", res.TonnageDiffRate)
	}
}

// ===== 阈值与 requiresNote =====

// TestCompare_RequiresNote 超差则必填说明。
func TestCompare_RequiresNote(t *testing.T) {
	b := side("block", 311769.15, map[string]float64{"TFe": 1.013249})
	s := side("section", 322000.00, map[string]float64{"TFe": 1.030400})
	res, err := CalcCompare(CompareInput{Block: b, Section: s})
	if err != nil {
		t.Fatalf("对比失败：%v", err)
	}
	if math.Abs(res.TonnageDiffRate+0.031773) > 1e-6 {
		t.Errorf("吨位差异率 = %v，期望 −0.031773", res.TonnageDiffRate)
	}
	if res.OverTonnage {
		t.Error("3.18% 未超 5%，不应标记超差")
	}
	if res.RequiresNote {
		t.Error("各项都未超差时不应要求填说明")
	}

	// 超差：断面法反而小 20%
	s2 := side("section", 250000, map[string]float64{"TFe": 1.030400})
	res, err = CalcCompare(CompareInput{Block: b, Section: s2})
	if err != nil {
		t.Fatalf("对比失败：%v", err)
	}
	if !res.OverTonnage || !res.RequiresNote {
		t.Errorf("+24.7%% 应超差并要求说明：over=%v note=%v", res.OverTonnage, res.RequiresNote)
	}
}

// TestCompare_MetalTolerance 金属量阈值独立于吨位（默认 10%）。
func TestCompare_MetalTolerance(t *testing.T) {
	b := side("block", 1000, map[string]float64{"TFe": 100})
	s := side("section", 1000, map[string]float64{"TFe": 108}) // +7.4% 金属量（分母断面）
	res, err := CalcCompare(CompareInput{Block: b, Section: s})
	if err != nil {
		t.Fatalf("对比失败：%v", err)
	}
	if len(res.OverMetal) != 0 {
		t.Errorf("7.4%% 未超 10%% 金属量阈值，得到超差元素 %v", res.OverMetal)
	}
	s2 := side("section", 1000, map[string]float64{"TFe": 120}) // 100 vs 120 → -16.7%
	res, err = CalcCompare(CompareInput{Block: b, Section: s2})
	if err != nil {
		t.Fatalf("对比失败：%v", err)
	}
	if len(res.OverMetal) != 1 || res.OverMetal[0] != "TFe" {
		t.Errorf("应标出 TFe 超差，得到 %v", res.OverMetal)
	}
	if !res.RequiresNote {
		t.Error("金属量超差也应要求填说明")
	}
}

// TestCompare_ToleranceFloor 有效阈值取 min(配置, 0.05)，与 DB CHECK 对齐。
//
// 这一条防的是一个很隐蔽的生产事故：sys_setting 放宽到 8% 之后，
// 应用层判"7% 不用填说明"，写库时被 ck_compare_explained 拒掉（23514），
// 报错是约束名，排查方向直接跑偏到"是不是 SQL 写错了"。
func TestCompare_ToleranceFloor(t *testing.T) {
	cases := []struct{ cfg, want float64 }{
		{0, 0.05},    // 未配置 → 默认 5%
		{0.05, 0.05}, // 与 DB 一致
		{0.03, 0.03}, // 收紧：允许（DB 只限制上限）
		{0.08, 0.05}, // 放宽：必须压回 5%（DB 硬编码）
		{-1, 0.05},   // 非法
		{math.NaN(), 0.05},
	}
	for _, c := range cases {
		if got := EffectiveTonnageTolerance(c.cfg); math.Abs(got-c.want) > 1e-12 {
			t.Errorf("EffectiveTonnageTolerance(%v) = %v，期望 %v", c.cfg, got, c.want)
		}
	}
	// 金属量无 DB 下限，放宽就放宽
	if got := EffectiveMetalTolerance(0.20); math.Abs(got-0.20) > 1e-12 {
		t.Errorf("金属量阈值应允许放宽到 20%%，得到 %v", got)
	}
	if got := EffectiveMetalTolerance(0); math.Abs(got-0.10) > 1e-12 {
		t.Errorf("金属量默认阈值应为 10%%，得到 %v", got)
	}
}

// TestCompare_CFGOverrideToFloor 配置 8% + 实际差异 7% → 仍然必须填说明（否则撞 DB）。
func TestCompare_CFGOverrideToFloor(t *testing.T) {
	b := side("block", 1070, map[string]float64{"TFe": 100})
	s := side("section", 1000, map[string]float64{"TFe": 100})
	res, err := CalcCompare(CompareInput{Block: b, Section: s, TonnageTolerance: 0.08})
	if err != nil {
		t.Fatalf("对比失败：%v", err)
	}
	if math.Abs(res.TonnageDiffRate-0.07) > 1e-9 {
		t.Fatalf("差异率 = %v，期望 0.07", res.TonnageDiffRate)
	}
	if res.TonnageTolerance != 0.05 {
		t.Errorf("有效阈值 = %v，期望压回 0.05", res.TonnageTolerance)
	}
	if !res.RequiresNote {
		t.Error("7% > 5% 必须要求填说明（DB CHECK 会拒掉未说明的行）")
	}
}

// ===== 分类别 =====

// TestCompare_CategoryOverTolerance 总量不超差但某类超差，必须显形。
//
// 设计原话：331/332/333 逐类算差异率，"总量不超差但 333 超差 30% 是常见情形"。
// 只比总量的话，这种情况会被"总量 −1%"掩盖掉，而 333 差 30% 意味着
// 推断资源量被高估——正是最该被质询的那一类。
func TestCompare_CategoryOverTolerance(t *testing.T) {
	b := side("block", 1000, map[string]float64{"TFe": 100})
	s := side("section", 1000, map[string]float64{"TFe": 100})
	res, err := CalcCompare(CompareInput{
		Block:             b,
		Section:           s,
		BlockCategories:   map[string]float64{"measured": 600, "indicated": 300, "inferred": 100},
		SectionCategories: map[string]float64{"measured": 600, "indicated": 300, "inferred": 130},
	})
	if err != nil {
		t.Fatalf("对比失败：%v", err)
	}
	if res.RequiresNote == false {
		t.Error("333 差异 30% 应要求填说明（即使总量 0%）")
	}
	var inferred *CompareCategory
	for i := range res.Categories {
		if res.Categories[i].Category == "inferred" {
			inferred = &res.Categories[i]
		}
	}
	if inferred == nil {
		t.Fatal("分类别结果缺少 inferred")
	}
	if math.Abs(inferred.TonnageDiffRate-(-0.230769)) > 1e-5 {
		t.Errorf("333 差异率 = %v，期望 −0.2308", inferred.TonnageDiffRate)
	}
	if !inferred.OverTolerance {
		t.Error("333 应标记超差")
	}
	// 顺序稳定（按类别名排序）
	if res.Categories[0].Category != "indicated" {
		t.Errorf("分类别应按名称排序，首项 = %q", res.Categories[0].Category)
	}
}

// TestCompare_CategoryMissingSide 某一类只有一侧有数据 → 差异率 ±100% 并标超差。
func TestCompare_CategoryMissingSide(t *testing.T) {
	b := side("block", 1000, map[string]float64{"TFe": 100})
	s := side("section", 1000, map[string]float64{"TFe": 100})
	res, err := CalcCompare(CompareInput{
		Block:             b,
		Section:           s,
		BlockCategories:   map[string]float64{"measured": 1000},
		SectionCategories: map[string]float64{"measured": 1000, "inferred": 50},
	})
	if err != nil {
		t.Fatalf("对比失败：%v", err)
	}
	var inf *CompareCategory
	for i := range res.Categories {
		if res.Categories[i].Category == "inferred" {
			inf = &res.Categories[i]
		}
	}
	if inf == nil {
		t.Fatal("缺少 inferred")
	}
	if !inf.OverTolerance {
		t.Error("单侧有数据的类别应标超差（差异率 −100%）")
	}
	if !res.RequiresNote {
		t.Error("类别缺失必须要求填说明")
	}
}

// ===== 元素缺失 =====

// TestCompare_MissingElement 一侧有元素、另一侧没有 → 报错（不是"跳过"）。
func TestCompare_MissingElement(t *testing.T) {
	b := side("block", 100, map[string]float64{"TFe": 10, "S": 2})
	s := side("section", 100, map[string]float64{"TFe": 10})
	if _, err := CalcCompare(CompareInput{Block: b, Section: s}); err == nil {
		t.Error("块段法多出元素 S 时应报错（说明断面法漏算）")
	}
	b2 := side("block", 100, map[string]float64{"TFe": 10})
	s2 := side("section", 100, map[string]float64{"TFe": 10, "S": 2})
	if _, err := CalcCompare(CompareInput{Block: b2, Section: s2}); err == nil {
		t.Error("断面法多出元素 S 时应报错（说明块段法漏算）")
	}
}

// ===== 差异说明校验 =====

// TestCompare_CheckDiffNote 说明字数按"字符"算，且必填时不可为空。
func TestCompare_CheckDiffNote(t *testing.T) {
	// 不需要说明时，空也行
	if err := CheckDiffNote("", false); err != nil {
		t.Errorf("不需要说明时不应报错：%v", err)
	}
	// 需要说明但为空
	if err := CheckDiffNote("   ", true); err == nil {
		t.Error("必填时空说明应报错")
	}
	// 19 字（汉字）→ 不足
	short := "断层附近外推二十米导致断面法偏大" // 16 字
	if len([]rune(short)) != 16 {
		t.Fatalf("夹具字数 %d，期望 16", len([]rune(short)))
	}
	err := CheckDiffNote(short, true)
	if err == nil {
		t.Fatal("16 字应不足 20 字")
	}
	if !strings.Contains(err.Error(), "16") {
		t.Errorf("错误信息应给出实际字数：%v", err)
	}
	// 恰好 20 字 → 通过
	exact := "断层附近外推二十米导致断面法比块段法偏大百分之五" // 24 字
	if len([]rune(exact)) < NoteMinLength {
		t.Fatalf("夹具字数 %d，应 ≥ %d", len([]rune(exact)), NoteMinLength)
	}
	if err := CheckDiffNote(exact, true); err != nil {
		t.Errorf("足够长的说明应通过：%v", err)
	}
	// 不需要说明时填了也允许（作为附注）
	if err := CheckDiffNote("短注", false); err != nil {
		t.Errorf("非必填时短说明也应允许：%v", err)
	}
}

// TestCompare_NoteLengthCountsRunes 按字节算会把 9 个汉字当成 27 "字"，这是错的。
func TestCompare_NoteLengthCountsRunes(t *testing.T) {
	nine := "外推距离偏大导致" // 8 汉字 = 24 字节
	if len(nine) < NoteMinLength {
		t.Fatalf("夹具字节数 %d，应 ≥ %d（否则这个测试证明不了什么）", len(nine), NoteMinLength)
	}
	if len([]rune(nine)) >= NoteMinLength {
		t.Fatalf("夹具字符数 %d，应 < %d", len([]rune(nine)), NoteMinLength)
	}
	if err := CheckDiffNote(nine, true); err == nil {
		t.Error("8 个汉字应判为不足 20 字（不能按字节算）")
	}
}

// ===== 结论文案 =====

func TestCompare_SummaryText(t *testing.T) {
	b := side("block", 311769.15, map[string]float64{"TFe": 1.013249})
	s := side("section", 322000.00, map[string]float64{"TFe": 1.030400})
	res, err := CalcCompare(CompareInput{Block: b, Section: s})
	if err != nil {
		t.Fatalf("对比失败：%v", err)
	}
	text := CompareSummaryText(res, b.Tonnage, s.Tonnage)
	for _, want := range []string{"311769.15", "322000.00", "−3.18%", "分母=断面法", "未超 5%"} {
		if !strings.Contains(text, want) {
			t.Errorf("文案缺少 %q：%s", want, text)
		}
	}
}

// ===== 金属量多元素 =====

// TestCompare_MultiElement 多元素各自算率、各自判阈值。
func TestCompare_MultiElement(t *testing.T) {
	b := side("block", 1000, map[string]float64{"TFe": 100, "S": 50, "P": 10})
	s := side("section", 1000, map[string]float64{"TFe": 102, "S": 66, "P": 10})
	res, err := CalcCompare(CompareInput{Block: b, Section: s})
	if err != nil {
		t.Fatalf("对比失败：%v", err)
	}
	if len(res.MetalDiffRate) != 3 {
		t.Errorf("应有 3 个元素的差异率，得到 %d", len(res.MetalDiffRate))
	}
	// TFe: (100-102)/102 = -1.96% → 不超差
	// S:   (50-66)/66 = -24.2%   → 超差
	// P:   0%                    → 不超差
	if len(res.OverMetal) != 1 || res.OverMetal[0] != "S" {
		t.Errorf("只有 S 应超差，得到 %v", res.OverMetal)
	}
}
