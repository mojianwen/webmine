package calc

import (
	"math"
	"strings"
	"testing"
)

// ===== 工具 =====

// seg 构造一段输入：两端都有面积、有实测控制（非尖灭）。
func seg(from, to string, s1, s2, l, angle float64) SectionSegment {
	return SectionSegment{
		FromNo: from, ToNo: to,
		Area1: s1, Area2: s2, Distance: l, AngleDeg: angle,
		FromExists: true, ToExists: true, FromMeasured: true, ToMeasured: true,
	}
}

// pinchSeg 构造尖灭段：s2 = 0，to 端按参数决定是否存在/实测。
func pinchSeg(s1, l float64, exists, measured bool) SectionSegment {
	return SectionSegment{
		FromNo: "0", ToNo: "1",
		Area1: s1, Area2: 0, Distance: l,
		FromExists: true, FromMeasured: true,
		ToExists: exists, ToMeasured: measured,
	}
}

func wantVolume(t *testing.T, name string, got, want, tol float64) {
	t.Helper()
	if math.Abs(got-want) > tol {
		t.Errorf("%s = %v，期望 %v（容差 %v）", name, got, want, tol)
	}
}

// ===== 算例：① 梯形 vs ② 截锥 =====

// TestSection_TrapezoidVsFrustumExample 设计算例（TABLE 393）。
//
// S₁=1000、S₂=1600、L=50：梯形 65000.00、截锥 64415.18，差 0.908%；
// 面积比 1.60 > 1.4，所以 auto 必须选截锥。选错差 584.82 m³，
// 矿体 200 段就是 11.7 万 m³ 的系统性偏差——这就是 BR-26 要有量化门槛的原因。
func TestSection_TrapezoidVsFrustumExample(t *testing.T) {
	const s1, s2, l = 1000.0, 1600.0, 50.0

	trap := TrapezoidVolume(s1, s2, l)
	frus := FrustumVolume(s1, s2, l)
	wantVolume(t, "梯形", trap, 65000.00, 0.01)
	wantVolume(t, "截锥", frus, 64415.18, 0.01)
	wantVolume(t, "两式差", trap-frus, 584.8156, 0.001)

	ratio := AreaRatioOf(s1, s2)
	if math.Abs(ratio-1.60) > 1e-6 {
		t.Errorf("面积比 = %v，期望 1.60", ratio)
	}

	formula, pinchout, err := SelectFormula(seg("A", "B", s1, s2, l, 0), PolicyAuto)
	if err != nil {
		t.Fatalf("选公式失败：%v", err)
	}
	if formula != FormulaFrustum {
		t.Errorf("auto 选到 %q，期望 %q（面积比 1.60 > 1.4）", formula, FormulaFrustum)
	}
	if pinchout != "" {
		t.Errorf("两端都有面积时不应产生尖灭形态，得到 %q", pinchout)
	}
}

// ===== 算例：③a 楔形 vs ③b 锥形 =====

// TestSection_PinchoutWedgeVsCone 设计算例（TABLE 394）。
//
// S=1200、L=40：楔形 24000.00、锥形 16000.00，差 50%。
// auto 默认给锥形（低估侧，C5）；要出楔形必须人工锁定。
func TestSection_PinchoutWedgeVsCone(t *testing.T) {
	const s, l = 1200.0, 40.0

	wedge := WedgeVolume(s, l)
	cone := ConeVolume(s, l)
	wantVolume(t, "楔形", wedge, 24000.00, 0.01)
	wantVolume(t, "锥形", cone, 16000.00, 0.01)
	if diff := (wedge - cone) / cone; math.Abs(diff-0.5) > 1e-9 {
		t.Errorf("楔形比锥形大的比例 = %v，期望 0.5", diff)
	}

	// ⑤ 判不出形态 → cone（不是 wedge）
	unknown := pinchSeg(s, l, false, false)
	f, p, err := SelectFormula(unknown, PolicyAuto)
	if err != nil {
		t.Fatalf("选公式失败：%v", err)
	}
	if f != FormulaCone || p != PinchoutPoint {
		t.Errorf("纯外推尖灭应得 cone/point，得到 %q/%q", f, p)
	}
	// ⑥ 尖灭端断面存在且实测 → wedge
	measured := pinchSeg(s, l, true, true)
	f2, p2, err := SelectFormula(measured, PolicyAuto)
	if err != nil {
		t.Fatalf("选公式失败：%v", err)
	}
	if f2 != FormulaWedge || p2 != PinchoutLine {
		t.Errorf("实测控制的尖灭应得 wedge/line，得到 %q/%q", f2, p2)
	}

	// auto 整体跑一遍：同一条断面默认出 16000
	force := FunctionAutoRun(t, measured)
	wantVolume(t, "auto 默认（实测线尖灭）", force, 24000.00, 0.01)
	def := FunctionAutoRun(t, unknown)
	wantVolume(t, "auto 默认（外推点尖灭）", def, 16000.00, 0.01)
}

// FunctionAutoRun 跑单段 auto 并返回总体积。
func FunctionAutoRun(t *testing.T, s SectionSegment) float64 {
	t.Helper()
	s.Seq = 1
	res, err := CalcSection([]SectionSegment{s}, PolicyAuto)
	if err != nil {
		t.Fatalf("CalcSection 失败：%v", err)
	}
	return res.TotalVolume
}

// TestSection_FrustumDegeneratesToCone 单测要点⑦：frustum(S,0,L) 必须等于 cone(S,L)。
//
// 这条不成立说明截锥实现写错了（典型错法：把 √(S₁·S₂) 写成 |S₁−S₂|，
// 于是 S₂=0 时得 (L/3)(S+S) = 2SL/3，比锥形大一倍）。
func TestSection_FrustumDegeneratesToCone(t *testing.T) {
	cases := []struct{ s, l float64 }{
		{1200, 40}, {1, 1}, {1e6, 0.001}, {0.5, 999.999}, {99999.99, 33.333},
	}
	for _, c := range cases {
		got := FrustumVolume(c.s, 0, c.l)
		want := ConeVolume(c.s, c.l)
		if math.Abs(got-want) > 1e-9 {
			t.Errorf("frustum(%v,0,%v)=%v 与 cone=%v 差 %v > 1e-9",
				c.s, c.l, got, want, math.Abs(got-want))
		}
	}
}

// ===== 算例：④ 分段梯形 =====

// TestSection_SubdividedExample 设计算例（TABLE 395）。
//
// γ=18° 拆两段：20×(800+1000)/2 = 18000，12.5×(400+200)/2 = 3750，合计 21750。
// 直接套首末两段梯形（S₁=800,S₂=200,L=32.5）得 16250，少 25%——
// 这就是"不平行断面不能拿首末两段硬套梯形"的量化证据。
func TestSection_SubdividedExample(t *testing.T) {
	subs := []SubSegment{
		{Area1: 800, Area2: 1000, Distance: 20},
		{Area1: 400, Area2: 200, Distance: 12.5},
	}
	wantVolume(t, "分段梯形", SubdividedVolume(subs), 21750.00, 0.01)

	// 错误的做法：首末两段硬套梯形
	wrong := TrapezoidVolume(800, 200, 32.5)
	wantVolume(t, "首末硬套梯形", wrong, 16250.00, 0.01)
	if under := (21750.0 - wrong) / 21750.0; math.Abs(under-0.2529) > 0.001 {
		t.Errorf("硬套梯形的偏低比例 = %v，期望约 0.2529", under)
	}

	s := SectionSegment{
		Seq: 1, FromNo: "0", ToNo: "1",
		Area1: 800, Area2: 200, Distance: 32.5, AngleDeg: 18,
		FromExists: true, ToExists: true, FromMeasured: true, ToMeasured: true,
		SubSegments: subs,
	}
	res, err := CalcSection([]SectionSegment{s}, PolicyAuto)
	if err != nil {
		t.Fatalf("CalcSection 失败：%v", err)
	}
	if res.Items[0].Formula != FormulaSubdivided {
		t.Errorf("γ=18° 应选 subdivided，得到 %q", res.Items[0].Formula)
	}
	wantVolume(t, "整体体积", res.TotalVolume, 21750.00, 0.01)
	if res.Items[0].SubSegments != 2 {
		t.Errorf("分段数 = %d，期望 2", res.Items[0].SubSegments)
	}
}

// TestSection_SubdividedWithoutDataRejected γ>5° 却没给分段数据必须报错，不许退化。
func TestSection_SubdividedWithoutDataRejected(t *testing.T) {
	s := seg("0", "1", 800, 200, 32.5, 18)
	_, err := CalcSection([]SectionSegment{s}, PolicyAuto)
	if err == nil {
		t.Fatal("γ=18° 缺分段数据时应报错，实际通过（会静默少算 25%）")
	}
	msg := err.Error()
	for _, want := range []string{"18", "subdivided", "25%"} {
		if !strings.Contains(msg, want) {
			t.Errorf("错误信息缺少关键信息 %q：%s", want, msg)
		}
	}
}

// ===== 单测要点 ①：S₂=S₁ 全部退化为 S·L =====

func TestSection_EqualAreasDegenerate(t *testing.T) {
	cases := []struct{ s, l float64 }{
		{1200, 40}, {0.01, 1}, {1e5, 12.345},
	}
	for _, c := range cases {
		want := c.s * c.l
		wantVolume(t, "梯形(S₁=S₂)", TrapezoidVolume(c.s, c.s, c.l), want, 1e-9)
		wantVolume(t, "截锥(S₁=S₂)", FrustumVolume(c.s, c.s, c.l), want, 1e-9)
		wantVolume(t, "分段梯形单段(S₁=S₂)", SubdividedVolume([]SubSegment{{c.s, c.s, c.l}}), want, 1e-9)
	}
	// 说明：wedge/cone 只有一个面积入参，本就是尖灭专用，不参与"S₂=S₁ 退化"这条结论。
}

// ===== 单测要点 ②③：面积比边界 =====

func TestSection_AreaRatioBoundary(t *testing.T) {
	// 恰好 1.4 → 梯形（用 ≤）
	f, _, err := SelectFormula(seg("A", "B", 1000, 1400, 50, 0), PolicyAuto)
	if err != nil {
		t.Fatalf("选公式失败：%v", err)
	}
	if f != FormulaTrapezoid {
		t.Errorf("面积比恰 1.4 应得 trapezoid，得到 %q", f)
	}
	// 1.4001 → 截锥
	f, _, err = SelectFormula(seg("A", "B", 10000, 14001, 50, 0), PolicyAuto)
	if err != nil {
		t.Fatalf("选公式失败：%v", err)
	}
	if f != FormulaFrustum {
		t.Errorf("面积比 1.4001 应得 frustum，得到 %q", f)
	}
	// 1.3999 → 梯形（另一侧的边界）
	f, _, err = SelectFormula(seg("A", "B", 10000, 13999, 50, 0), PolicyAuto)
	if err != nil {
		t.Fatalf("选公式失败：%v", err)
	}
	if f != FormulaTrapezoid {
		t.Errorf("面积比 1.3999 应得 trapezoid，得到 %q", f)
	}
}

// ===== 单测要点 ④：夹角边界与优先级 =====

func TestSection_AngleBoundary(t *testing.T) {
	sub := []SubSegment{{Area1: 1000, Area2: 1000, Distance: 50}}

	// γ = 5° → 梯形
	s := seg("A", "B", 1000, 1000, 50, 5)
	if f, _, err := SelectFormula(s, PolicyAuto); err != nil || f != FormulaTrapezoid {
		t.Errorf("γ=5° 应得 trapezoid，得到 %q（err=%v）", f, err)
	}
	// γ = 5.0001° → 分段梯形
	s = seg("A", "B", 1000, 1000, 50, 5.0001)
	s.SubSegments = sub
	if f, _, err := SelectFormula(s, PolicyAuto); err != nil || f != FormulaSubdivided {
		t.Errorf("γ=5.0001° 应得 subdivided，得到 %q（err=%v）", f, err)
	}
	// 不平行优先于面积比：γ=6° 且面积比 = 1.0，必须 subdivided 而不是 trapezoid
	s = seg("A", "B", 1000, 1000, 50, 6)
	s.SubSegments = sub
	f, _, err := SelectFormula(s, PolicyAuto)
	if err != nil {
		t.Fatalf("选公式失败：%v", err)
	}
	if f != FormulaSubdivided {
		t.Errorf("γ=6° 且面积比 1.0 应得 subdivided（不平行优先），得到 %q", f)
	}
	// 反向确认：γ=6° 且面积比 2.0 仍是 subdivided（不是 frustum）
	s = seg("A", "B", 1000, 2000, 50, 6)
	s.SubSegments = sub
	if f, _, err = SelectFormula(s, PolicyAuto); err != nil || f != FormulaSubdivided {
		t.Errorf("γ=6° 且面积比 2.0 应得 subdivided，得到 %q（err=%v）", f, err)
	}
}

// ===== 人工锁定公式 =====

func TestSection_ForcedPolicy(t *testing.T) {
	// 面积比 1.6 本会选截锥，人工锁定梯形 → 65000
	res, err := CalcSection([]SectionSegment{seg("A", "B", 1000, 1600, 50, 0)}, FormulaTrapezoid)
	if err != nil {
		t.Fatalf("人工锁定梯形失败：%v", err)
	}
	wantVolume(t, "锁定梯形", res.TotalVolume, 65000.00, 0.01)

	// 两端都有面积却锁定 wedge：必须拒绝（取哪个面积都是暗箱）
	if _, err := CalcSection([]SectionSegment{seg("A", "B", 1000, 1600, 50, 0)}, FormulaWedge); err == nil {
		t.Fatal("非尖灭段锁定 wedge 应报错")
	}
	// 尖灭段锁定 wedge：允许，得 24000
	res, err = CalcSection([]SectionSegment{pinchSeg(1200, 40, false, false)}, FormulaWedge)
	if err != nil {
		t.Fatalf("尖灭段锁定 wedge 失败：%v", err)
	}
	wantVolume(t, "锁定楔形", res.TotalVolume, 24000.00, 0.01)

	// 非法策略
	if _, err := CalcSection([]SectionSegment{seg("A", "B", 1000, 1600, 50, 0)}, "average"); err == nil {
		t.Fatal("非法公式策略应报错")
	}
}

// ===== 跳过段 =====

func TestSection_SkipBothZero(t *testing.T) {
	segs := []SectionSegment{
		{Seq: 1, FromNo: "0", ToNo: "1", Area1: 0, Area2: 0, Distance: 50},
		seg("1", "2", 1000, 1600, 50, 0),
	}
	res, err := CalcSection(segs, PolicyAuto)
	if err != nil {
		t.Fatalf("CalcSection 失败：%v", err)
	}
	if res.Skipped != 1 {
		t.Errorf("跳过段数 = %d，期望 1", res.Skipped)
	}
	if res.Items[0].Skipped != true || res.Items[0].Formula != "" {
		t.Errorf("第 1 段应标记跳过且公式为空，得到 skipped=%v formula=%q",
			res.Items[0].Skipped, res.Items[0].Formula)
	}
	if res.Items[0].Volume != 0 {
		t.Errorf("跳过段体积 = %v，期望 0", res.Items[0].Volume)
	}
	// 公式统计不能把跳过段算进去
	if res.FormulaUsage[FormulaFrustum] != 1 {
		t.Errorf("截锥计数 = %d，期望 1", res.FormulaUsage[FormulaFrustum])
	}
	var total int
	for _, n := range res.FormulaUsage {
		total += n
	}
	if total != len(res.Items)-res.Skipped {
		t.Errorf("公式统计合计 %d ≠ 非跳过段数 %d", total, len(res.Items)-res.Skipped)
	}
}

// ===== 累计体积 =====

func TestSection_CumulativeVolume(t *testing.T) {
	segs := []SectionSegment{
		seg("0", "1", 1000, 1600, 50, 0),
		seg("1", "2", 1600, 2100, 50, 0),
		seg("2", "3", 2100, 2200, 50, 0),
	}
	res, err := CalcSection(segs, PolicyAuto)
	if err != nil {
		t.Fatalf("CalcSection 失败：%v", err)
	}
	var cum float64
	for i, it := range res.Items {
		cum += it.Volume
		if math.Abs(it.CumVolume-cum) > 1e-9 {
			t.Errorf("第 %d 段累计 = %v，期望 %v", i+1, it.CumVolume, cum)
		}
		if it.CumVolume > res.TotalVolume+1e-9 {
			t.Errorf("中间累计 %v 超过总集成 %v", it.CumVolume, res.TotalVolume)
		}
	}
	wantVolume(t, "总集成", res.TotalVolume, cum, 1e-9)
	if err := CheckItemSums(res); err != nil {
		t.Errorf("CheckItemSums 应通过：%v", err)
	}
}

// ===== 外推段单列 =====

func TestSection_ExtrapolatedSeparate(t *testing.T) {
	ext := seg("2", "3", 1200, 0, 40, 0)
	ext.ToExists = false // 纯外推 → cone
	ext.IsExtrapolated = true
	segs := []SectionSegment{
		seg("0", "1", 1000, 1000, 50, 0), // 50000
		ext,                              // 1200*40/3 = 16000
	}
	res, err := CalcSection(segs, PolicyAuto)
	if err != nil {
		t.Fatalf("CalcSection 失败：%v", err)
	}
	wantVolume(t, "总集成（含外推）", res.TotalVolume, 66000.00, 0.01)
	wantVolume(t, "外推单列", res.ExtrapVolume, 16000.00, 0.01)
	if res.ExtrapVolume >= res.TotalVolume {
		t.Errorf("外推体积 %v 应小于总量 %v", res.ExtrapVolume, res.TotalVolume)
	}
}

// ===== 单测要点 ⑨：公式只出现允许值 =====

func TestSection_FormulaInAllowedSet(t *testing.T) {
	sub := []SubSegment{{Area1: 900, Area2: 1100, Distance: 25}}
	segs := []SectionSegment{
		seg("0", "1", 1000, 1000, 50, 0), // trapezoid
		seg("1", "2", 1000, 1600, 50, 0), // frustum
		pinchSeg(1200, 40, true, true),   // wedge
		pinchSeg(1200, 40, false, false), // cone
		func() SectionSegment { s := seg("5", "6", 900, 1100, 50, 12); s.SubSegments = sub; return s }(), // subdivided
		{Seq: 7, FromNo: "6", ToNo: "7", Area1: 0, Area2: 0, Distance: 50},                               // skip
	}
	res, err := CalcSection(segs, PolicyAuto)
	if err != nil {
		t.Fatalf("CalcSection 失败：%v", err)
	}
	seen := map[string]bool{}
	for _, it := range res.Items {
		if it.Skipped {
			continue
		}
		if !allowedFormula(it.Formula) {
			t.Errorf("第 %d 段公式 %q 不在允许集合内", it.Seq, it.Formula)
		}
		seen[it.Formula] = true
	}
	for _, want := range AllowedFormulas {
		if !seen[want] {
			t.Errorf("五个分支应各出现一次，缺少 %q", want)
		}
	}
	// ⑩ formula_usage 计数之和 = 非跳过段数
	var usageSum int
	for _, n := range res.FormulaUsage {
		usageSum += n
	}
	if usageSum != 5 {
		t.Errorf("公式统计合计 = %d，期望 5", usageSum)
	}
	if res.Skipped != 1 {
		t.Errorf("跳过段数 = %d，期望 1", res.Skipped)
	}
}

// ===== 自检：篡改结果必须被抓到 =====

func TestSection_CheckItemSumsCatchesTamper(t *testing.T) {
	segs := []SectionSegment{seg("0", "1", 1000, 1600, 50, 0), seg("1", "2", 1600, 2100, 50, 0)}
	res, err := CalcSection(segs, PolicyAuto)
	if err != nil {
		t.Fatalf("CalcSection 失败：%v", err)
	}

	// 改总量
	bad := *res
	bad.TotalVolume += 1
	if err := CheckItemSums(&bad); err == nil {
		t.Error("总量被改动 1 m³ 应被 CheckItemSums 抓到")
	}
	// 改外推体积
	bad = *res
	bad.ExtrapVolume = 100
	if err := CheckItemSums(&bad); err == nil {
		t.Error("外推体积被改动应被抓到")
	}
	// 改公式为白名单外的值
	bad = *res
	bad.Items = append([]SectionItemResult(nil), res.Items...)
	bad.Items[0].Formula = "average_section"
	if err := CheckItemSums(&bad); err == nil {
		t.Error("公式写成白名单外的值应被抓到")
	}
	// 公式统计少一类
	bad = *res
	bad.FormulaUsage = map[string]int{FormulaTrapezoid: 0}
	if err := CheckItemSums(&bad); err == nil {
		t.Error("公式统计漏计应被抓到")
	}
}

// ===== 输入校验 =====

func TestSection_InvalidInput(t *testing.T) {
	// 空段
	if _, err := CalcSection(nil, PolicyAuto); err == nil {
		t.Error("没有任何段应报错")
	}
	// L = 0
	s := seg("A", "B", 1000, 1600, 0, 0)
	if _, err := CalcSection([]SectionSegment{s}, PolicyAuto); err == nil {
		t.Error("间距为 0 应报错")
	}
	// L < 0
	s = seg("A", "B", 1000, 1600, -5, 0)
	if _, err := CalcSection([]SectionSegment{s}, PolicyAuto); err == nil {
		t.Error("间距为负应报错")
	}
	// 面积为负
	s = seg("A", "B", -1, 1600, 50, 0)
	if _, err := CalcSection([]SectionSegment{s}, PolicyAuto); err == nil {
		t.Error("面积为负应报错")
	}
	// 面积为 NaN
	s = seg("A", "B", math.NaN(), 1600, 50, 0)
	if _, err := CalcSection([]SectionSegment{s}, PolicyAuto); err == nil {
		t.Error("面积为 NaN 应报错")
	}
	// 分段距离为 0
	s = seg("A", "B", 800, 200, 32.5, 18)
	s.SubSegments = []SubSegment{{Area1: 800, Area2: 200, Distance: 0}}
	if _, err := CalcSection([]SectionSegment{s}, PolicyAuto); err == nil {
		t.Error("分段距离为 0 应报错")
	}
}

// ===== 报告页脚文案 =====

func TestSection_FormulaUsageText(t *testing.T) {
	usage := map[string]int{
		FormulaTrapezoid: 142, FormulaFrustum: 38, FormulaWedge: 9,
		FormulaCone: 21, FormulaSubdivided: 6,
	}
	got := FormulaUsageText(usage)
	want := "本报告断面法口径：梯形 142 段 / 截锥 38 段 / 楔形(线尖灭) 9 段 / 锥形(点尖灭) 21 段 / 分段梯形 6 段；" +
		"面积比门槛 1.4，夹角门槛 5°，尖灭默认口径=锥形(S·L/3)。"
	if got != want {
		t.Errorf("页脚文案不符：\n得到 %s\n期望 %s", got, want)
	}

	// 计数为 0 的公式不打印
	got = FormulaUsageText(map[string]int{FormulaTrapezoid: 3})
	if strings.Contains(got, "楔形") {
		t.Errorf("0 计数的公式不应出现：%s", got)
	}
	if !strings.Contains(got, "梯形 3 段") {
		t.Errorf("应包含梯形计数：%s", got)
	}

	// 全 0
	got = FormulaUsageText(map[string]int{})
	if !strings.Contains(got, "无有效计算段") {
		t.Errorf("空统计应给出明确提示：%s", got)
	}
}

// TestSection_SortedFormulaNames 固定顺序输出，便于日志比对。
func TestSection_SortedFormulaNames(t *testing.T) {
	usage := map[string]int{FormulaCone: 2, FormulaTrapezoid: 5, "bogus": 1}
	got := SortedFormulaNames(usage)
	want := []string{FormulaTrapezoid, FormulaCone, "bogus"}
	if len(got) != len(want) {
		t.Fatalf("得到 %v，期望 %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("得到 %v，期望 %v", got, want)
		}
	}
}

// ===== 方位角差值 =====

func TestAngleBetweenAzimuths(t *testing.T) {
	cases := []struct{ a, b, want float64 }{
		{90, 90, 0},
		{10, 190, 0},  // 同一条线的正反方向：夹角 0，不是 180
		{10, 370, 0},  // 跨 360
		{350, 10, 20}, // 跨 0
		{0, 90, 90},
		{0, 100, 80}, // 100 的锐角夹角是 80
		{45, 135, 90},
		{0, 45, 45},
		{180, 270, 90},
	}
	for _, c := range cases {
		got := AngleBetweenAzimuths(c.a, c.b)
		if math.Abs(got-c.want) > 1e-9 {
			t.Errorf("AngleBetweenAzimuths(%v,%v) = %v，期望 %v", c.a, c.b, got, c.want)
		}
	}
}

// TestSection_AutoUsesAcuteAngle 平行断面即便方位差 180° 也不该被推给 subdivided。
func TestSection_AutoUsesAcuteAngle(t *testing.T) {
	gamma := AngleBetweenAzimuths(10, 190)
	if gamma != 0 {
		t.Fatalf("方位 10° 与 190° 夹角应为 0，得到 %v", gamma)
	}
	s := seg("A", "B", 1000, 1600, 50, gamma)
	f, _, err := SelectFormula(s, PolicyAuto)
	if err != nil {
		t.Fatalf("选公式失败：%v", err)
	}
	if f != FormulaFrustum {
		t.Errorf("平行且面积比 1.6 应得 frustum，得到 %q", f)
	}
}

// ===== 单调性（C2 的正确表述）=====

// TestSection_TrapezoidNotBelowFrustum 当 S₂ > 0 时 V_trap ≥ V_frustum（算术平均 ≥ 几何平均）。
//
// 设计专门提醒：不要断言"梯形 ≥ 截锥 ≥ 楔形"——C2 原文写的就是这条断言不成立，
// 只有 S₂>0 这一条可断言；尖灭段不参与比较。
func TestSection_TrapezoidNotBelowFrustum(t *testing.T) {
	pairs := [][2]float64{{1, 1}, {1000, 1600}, {1, 100}, {0.5, 0.51}, {1e4, 1e4 + 1}}
	for _, p := range pairs {
		trap := TrapezoidVolume(p[0], p[1], 10)
		frus := FrustumVolume(p[0], p[1], 10)
		if trap < frus-1e-12 {
			t.Errorf("S₁=%v S₂=%v：梯形 %v 小于截锥 %v，违反算术平均 ≥ 几何平均", p[0], p[1], trap, frus)
		}
	}
}
