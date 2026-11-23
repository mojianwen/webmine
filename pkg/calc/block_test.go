package calc

import (
	"math"
	"testing"
)

// TestCalcBlockGeom_Alg10Example 逐项对账 ALG-10 的设计算例。
//
// 输入：A_h = 12500.00 m²、α = 30°、Tm = 8.000 m、D = 2.695 t/m³
// 期望：Tv = 9.237604、Th = 16.000000、A_t = 14433.757、A_v = 7216.878、
// 三对体积相等（V ≈ 115470.0538），吨位走未舍入路径得 311191.7951。
func TestCalcBlockGeom_Alg10Example(t *testing.T) {
	got, err := CalcBlockGeom(BlockGeomInput{
		OreDipDeg:      30,
		ThicknessTrue:  8.0,
		Density:        2.695,
		AreaHorizontal: 12500,
	})
	if err != nil {
		t.Fatalf("主算例应通过，实得错误：%v", err)
	}

	if math.Abs(got.Thickness.Vertical-9.237604) > 1e-5 {
		t.Errorf("Tv 期望 9.237604，实得 %.6f", got.Thickness.Vertical)
	}
	if math.Abs(got.Thickness.Horizontal-16.0) > 1e-5 {
		t.Errorf("Th 期望 16.000000，实得 %.6f", got.Thickness.Horizontal)
	}
	if math.Abs(got.Areas.True-14433.757) > 1e-3 {
		t.Errorf("A_t 期望 14433.757，实得 %.3f", got.Areas.True)
	}
	if math.Abs(got.Areas.Vertical-7216.878) > 1e-3 {
		t.Errorf("A_v 期望 7216.878，实得 %.3f", got.Areas.Vertical)
	}

	// 三对配对必须同体积（相对误差 ≤ 1e-9）
	for i := 1; i < 3; i++ {
		if rel := math.Abs(got.Pairs[i]-got.Pairs[0]) / got.Pairs[0]; rel > 1e-9 {
			t.Errorf("第 %d 对体积与第 1 对相对差 %g，超过 1e-9", i+1, rel)
		}
	}
	if math.Abs(got.Volume-115470.0538) > 1e-3 {
		t.Errorf("V 期望 115470.0538，实得 %.6f", got.Volume)
	}

	// 吨位必须用未舍入 V
	if math.Abs(got.Tonnage-311191.7951) > 1e-3 {
		t.Errorf("吨位期望 311191.7951，实得 %.6f", got.Tonnage)
	}
}

// TestTonnageUsesUnroundedVolume 锁 ALG-10 C5 的舍入陷阱。
//
// 先落库再读回来乘体重（V 舍入到 6 位小数、再按设计示例的 2 位）会差 0.01 t；
// 2 万块段汇总差 200 t，两法对比时会被误判成算法差异。
func TestTonnageUsesUnroundedVolume(t *testing.T) {
	in := BlockGeomInput{OreDipDeg: 30, ThicknessTrue: 8, Density: 2.695, AreaHorizontal: 12500}
	got, err := CalcBlockGeom(in)
	if err != nil {
		t.Fatalf("计算失败：%v", err)
	}

	// 模拟"先按 2 位小数写库、再读回来乘体重"的错误路径
	rounded := math.Round(got.Volume*100) / 100
	wrong := rounded * in.Density

	if math.Abs(got.Tonnage-wrong) < 1e-9 {
		t.Fatalf("未舍入与舍入路径得出了同一个吨位（%.6f），说明算例没有覆盖 C5", got.Tonnage)
	}
	// 设计算例：311191.80 vs 311191.78
	if math.Abs(got.Tonnage-311191.7951) > 1e-3 {
		t.Errorf("正确路径期望 311191.7951，实得 %.6f", got.Tonnage)
	}
	if math.Abs(wrong-311191.7848) > 1e-3 {
		t.Errorf("错误路径期望 311191.7848，实得 %.6f", wrong)
	}
}

// TestAreasFromAny 三个面积任给其一，推出来的另外两个必须一致。
func TestAreasFromAny(t *testing.T) {
	base, err := AreasFrom(BlockGeomInput{OreDipDeg: 30, AreaHorizontal: 12500})
	if err != nil {
		t.Fatalf("按 A_h 推面积失败：%v", err)
	}
	fromV, err := AreasFrom(BlockGeomInput{OreDipDeg: 30, AreaVertical: base.Vertical})
	if err != nil {
		t.Fatalf("按 A_v 推面积失败：%v", err)
	}
	fromT, err := AreasFrom(BlockGeomInput{OreDipDeg: 30, AreaTrue: base.True})
	if err != nil {
		t.Fatalf("按 A_t 推面积失败：%v", err)
	}
	for _, got := range []Areas{fromV, fromT} {
		if math.Abs(got.Horizontal-base.Horizontal) > 1e-6 ||
			math.Abs(got.Vertical-base.Vertical) > 1e-6 ||
			math.Abs(got.True-base.True) > 1e-6 {
			t.Fatalf("三条推导路径结果不一致：base=%+v got=%+v", base, got)
		}
	}
}

// TestAreasFromNone 三个面积全空必须报错（不能默认 0 蒙过去）。
func TestAreasFromNone(t *testing.T) {
	if _, err := AreasFrom(BlockGeomInput{OreDipDeg: 30}); err == nil {
		t.Fatal("三面积全空应报错")
	}
	if _, err := CalcBlockGeom(BlockGeomInput{OreDipDeg: 30, ThicknessTrue: 8, Density: 2.7}); err == nil {
		t.Fatal("三面积全空时 CalcBlockGeom 应报错")
	}
}

// TestPairingOf 配对表四种合法组合 + 错配。
func TestPairingOf(t *testing.T) {
	ok := []struct {
		proj, thick   string
		wantArea      string
		wantThickness string
	}{
		{ProjectionHorizontal, ThicknessVertical, "horizontal", "vertical"},
		{ProjectionVerticalLong, ThicknessHorizontal, "vertical_long", "horizontal"},
		{ProjectionVerticalCross, ThicknessHorizontal, "vertical_cross", "horizontal"},
		{ProjectionHorizontal, ThicknessTrue, "true", "true"},
		{ProjectionVerticalLong, ThicknessTrue, "true", "true"},
		{"", ThicknessTrue, "true", "true"}, // 真厚度时投影方式无意义
	}
	for _, c := range ok {
		got, err := PairingOf(c.proj, c.thick)
		if err != nil {
			t.Fatalf("%s + %s 应合法，实得错误：%v", c.proj, c.thick, err)
		}
		if got.AreaType != c.wantArea || got.ThicknessType != c.wantThickness {
			t.Fatalf("%s + %s 期望 (%s,%s)，实得 (%s,%s)",
				c.proj, c.thick, c.wantArea, c.wantThickness, got.AreaType, got.ThicknessType)
		}
	}

	bad := []struct{ proj, thick, desc string }{
		{ProjectionHorizontal, ThicknessHorizontal, "水平投影配水平厚度"},
		{ProjectionVerticalLong, ThicknessVertical, "垂直纵投影配垂直厚度"},
		{ProjectionVerticalCross, ThicknessVertical, "垂直横投影配垂直厚度"},
		{"diagonal", ThicknessVertical, "未知投影方式"},
		{ProjectionHorizontal, "", "厚度口径为空"},
	}
	for _, c := range bad {
		t.Run(c.desc, func(t *testing.T) {
			if _, err := PairingOf(c.proj, c.thick); err == nil {
				t.Fatalf("%s（%q+%q）应报错", c.desc, c.proj, c.thick)
			}
		})
	}
}

// TestPairingMatchesVolumeColumns 配对出来的口径与三对体积列的对应关系一致。
//
// 这条是给 DB 的 ck_blockcalc_pairing 做"算法侧对齐"：area_type 决定用哪列面积，
// thickness_type 决定用哪列厚度，两者乘出来必须等于 Pair[0]。
func TestPairingMatchesVolumeColumns(t *testing.T) {
	ar, th := Areas{Horizontal: 12500, Vertical: 7216.8784, True: 14433.7568},
		ThreeThickness{True: 8, Vertical: 9.237604, Horizontal: 16}

	cases := []struct {
		proj, thick string
		wantArea    float64
		wantThick   float64
	}{
		{ProjectionHorizontal, ThicknessVertical, ar.Horizontal, th.Vertical},
		{ProjectionVerticalLong, ThicknessHorizontal, ar.Vertical, th.Horizontal},
		{ProjectionVerticalCross, ThicknessHorizontal, ar.Vertical, th.Horizontal},
		{ProjectionHorizontal, ThicknessTrue, ar.True, th.True},
	}
	for _, c := range cases {
		p, err := PairingOf(c.proj, c.thick)
		if err != nil {
			t.Fatalf("%s+%s 应合法：%v", c.proj, c.thick, err)
		}
		v := pickArea(ar, p.AreaType) * pickThickness(th, c.thick)
		if v != c.wantArea*c.wantThick {
			t.Fatalf("%s+%s 体积 %v 与列的取值不符", c.proj, c.thick, v)
		}
	}
}

// pickArea / pickThickness 只在本测试里模拟"按口径取列"。
func pickArea(a Areas, areaType string) float64 {
	switch areaType {
	case "horizontal":
		return a.Horizontal
	case "vertical_long", "vertical_cross":
		return a.Vertical
	case "true":
		return a.True
	}
	return 0
}

func pickThickness(th ThreeThickness, thickType string) float64 {
	switch thickType {
	case "true":
		return th.True
	case "vertical":
		return th.Vertical
	case "horizontal":
		return th.Horizontal
	}
	return 0
}

// TestPairConsistencyRandom 随机 1000 组输入下三对体积都必须一致。
func TestPairConsistencyRandom(t *testing.T) {
	for i := 0; i < 1000; i++ {
		tm := 0.5 + float64(i%97)/7
		dip := 5 + float64(i%71) // 5°~75°，避开边界
		area := 100 + float64(i%997)*13.7
		got, err := CalcBlockGeom(BlockGeomInput{
			OreDipDeg: dip, ThicknessTrue: tm, Density: 2.7, AreaHorizontal: area,
		})
		if err != nil {
			t.Fatalf("第 %d 组（Tm=%v, α=%v, A=%v）失败：%v", i, tm, dip, area, err)
		}
		for j := 1; j < 3; j++ {
			if rel := math.Abs(got.Pairs[j]-got.Pairs[0]) / got.Pairs[0]; rel > 1e-9 {
				t.Fatalf("第 %d 组三对体积不一致：%v vs %v（相对差 %g）", i, got.Pairs[0], got.Pairs[j], rel)
			}
		}
	}
}

// TestDensityMustPositive 体重必须 > 0。
func TestDensityMustPositive(t *testing.T) {
	for _, d := range []float64{0, -2.7, math.NaN()} {
		if _, err := CalcBlockGeom(BlockGeomInput{OreDipDeg: 30, ThicknessTrue: 8, Density: d, AreaHorizontal: 100}); err == nil {
			t.Fatalf("体重 %v 应报错", d)
		}
	}
}

// ===== ALG-15 汇总 =====

// TestSummarize 金属量加权平均品位，且分类别/按中段小计正确。
func TestSummarize(t *testing.T) {
	items := []ReserveItem{
		{Category: "measured", LevelID: 1, Tonnage: 1000, MetalMass: 30, IsValid: true},
		{Category: "measured", LevelID: 1, Tonnage: 500, MetalMass: 10, IsValid: true},
		{Category: "indicated", LevelID: 2, Tonnage: 2000, MetalMass: 40, IsValid: true},
	}
	s := Summarize(items)

	if s.BlockCount != 3 {
		t.Fatalf("块段数期望 3，实得 %d", s.BlockCount)
	}
	if math.Abs(s.TotalTonnage-3500) > 1e-9 || math.Abs(s.TotalMetal-80) > 1e-9 {
		t.Fatalf("总量期望 3500 t / 80，实得 %v / %v", s.TotalTonnage, s.TotalMetal)
	}
	if math.Abs(s.AvgGrade-80.0/3500.0) > 1e-12 {
		t.Fatalf("平均品位必须金属量加权（80/3500），实得 %v", s.AvgGrade)
	}
	if len(s.ByCategory) != 2 || len(s.ByLevel) != 2 {
		t.Fatalf("分类别/中段分组数期望 2/2，实得 %d/%d", len(s.ByCategory), len(s.ByLevel))
	}
	if err := CheckSummarySums(s); err != nil {
		t.Fatalf("分项和与合计应一致：%v", err)
	}
}

// TestSummarizeAvgGradeNotArithmetic 平均品位不能被算术平均替代（设计算例差 4.7%）。
func TestSummarizeAvgGradeNotArithmetic(t *testing.T) {
	// 9 t 品位 1.0（金属 9）、1 t 品位 5.0（金属 5）
	items := []ReserveItem{
		{Category: "measured", Tonnage: 9, MetalMass: 9, IsValid: true},
		{Category: "measured", Tonnage: 1, MetalMass: 5, IsValid: true},
	}
	s := Summarize(items)
	if math.Abs(s.AvgGrade-1.4) > 1e-9 {
		t.Fatalf("加权平均期望 1.4，实得 %v", s.AvgGrade)
	}
	if math.Abs(s.AvgGrade-3.0) < 1e-9 {
		t.Fatal("得到了算术平均 3.0：加权口径被算术平均替代了")
	}
}

// TestSummarizeSkipsInvalidAndSplitsExtrapolated 无效行剔除，外推块段单列不进主表。
func TestSummarizeSkipsInvalidAndSplitsExtrapolated(t *testing.T) {
	items := []ReserveItem{
		{Category: "measured", Tonnage: 100, MetalMass: 3, IsValid: true},
		{Category: "measured", Tonnage: 999, MetalMass: 99, IsValid: false},                    // 无效
		{Category: "inferred", Tonnage: 50, MetalMass: 1, IsValid: true, IsExtrapolated: true}, // 外推
	}
	s := Summarize(items)
	if math.Abs(s.TotalTonnage-100) > 1e-9 {
		t.Fatalf("主表吨位应只含 100，实得 %v", s.TotalTonnage)
	}
	if s.Extrapolated != 1 || math.Abs(s.ExtrapolatedT-50) > 1e-9 {
		t.Fatalf("外推应单列 1 条 / 50 t，实得 %d / %v", s.Extrapolated, s.ExtrapolatedT)
	}
	if len(s.ByCategory) != 1 {
		t.Fatalf("分类别里不该出现外推类别，实得 %d 组", len(s.ByCategory))
	}
}

// TestSummarizeSigmaRootSumSquare 误差用方和根，不是简单相加。
func TestSummarizeSigmaRootSumSquare(t *testing.T) {
	items := []ReserveItem{
		{Tonnage: 100, TonnageSigma: 3, MetalMassSigma: 0.3, IsValid: true},
		{Tonnage: 100, TonnageSigma: 4, MetalMassSigma: 0.4, IsValid: true},
	}
	s := Summarize(items)
	if math.Abs(s.TonnageSigma-5) > 1e-9 {
		t.Fatalf("吨位误差期望 √(3²+4²)=5，实得 %v", s.TonnageSigma)
	}
	if math.Abs(s.TonnageSigma-7) < 1e-9 {
		t.Fatal("误差被简单相加成了 7（最坏情况法），应为方和根")
	}
}

// TestCheckSummarySumsCatchesMissingCategory 漏一类时必须报错。
func TestCheckSummarySumsCatchesMissingCategory(t *testing.T) {
	bad := ReserveSummary{
		TotalTonnage: 300,
		TotalMetal:   9,
		ByCategory: []CategoryTotal{
			{Category: "measured", Tonnage: 200, MetalMass: 6},
		},
	}
	if err := CheckSummarySums(bad); err == nil {
		t.Fatal("分类别之和 200 与总量 300 不一致，应报错")
	}
}

// TestMetalMassOf 金属量 = 吨位 × 品位 × 系数。
func TestMetalMassOf(t *testing.T) {
	// 311191.7951 t × 31.87% × (1/100) 换算系数 → 99176.9 左右
	got := MetalMassOf(311191.7951, 31.87, 0.01)
	if math.Abs(got-311191.7951*31.87*0.01) > 1e-9 {
		t.Fatalf("金属量计算错误：%v", got)
	}
	if MetalMassOf(math.NaN(), 1, 1) != 0 {
		t.Fatal("NaN 输入应返回 0 而不是 NaN")
	}
}

// TestCalcBlockGeom_VerticalThickness 锁 B 方案：近垂直孔的沿孔长当垂直厚度。
//
// 真实样办暴露的缺陷：把近垂直孔的沿孔长当真厚度 Tm，再 Tv=Tm/cosα，
// 会把垂直厚度放大 1/cosα 倍（α=55° 时放大 1.74 倍，ZK13 沿孔 48m → 83.69m）。
// 这里验证 ThicknessIsVertical=true 时 Tv 原样保留、Tm/Th 反推且三厚度自洽。
func TestCalcBlockGeom_VerticalThickness(t *testing.T) {
	const dip = 55.0   // 矿体倾角
	const along = 48.0 // 近垂直孔沿孔实测长 ≈ 垂直厚度

	got, err := CalcBlockGeom(BlockGeomInput{
		OreDipDeg:           dip,
		ThicknessTrue:       along, // 语义：这是垂直厚度
		ThicknessIsVertical: true,
		Density:             3.0,
		AreaHorizontal:      900,
	})
	if err != nil {
		t.Fatalf("近垂直孔算例应通过：%v", err)
	}

	// 垂直厚度必须原样保留（不再被放大 1.74 倍）
	if math.Abs(got.Thickness.Vertical-along) > 1e-9 {
		t.Fatalf("垂直厚度应原样保留 %v，实得 %.6f", along, got.Thickness.Vertical)
	}
	// 真厚度反推 = Tv·cosα
	wantTm := along * math.Cos(dip*math.Pi/180)
	if math.Abs(got.Thickness.True-wantTm) > 1e-9 {
		t.Fatalf("真厚度应反推为 %v，实得 %.6f", wantTm, got.Thickness.True)
	}
	// 三厚度关系自洽：Tv = Tm/cosα
	if rel := math.Abs(got.Thickness.True/math.Cos(dip*math.Pi/180)-got.Thickness.Vertical) / got.Thickness.Vertical; rel > 1e-9 {
		t.Fatalf("三厚度不自洽：Tm/cosα=%v ≠ Tv=%v", got.Thickness.True/math.Cos(dip*math.Pi/180), got.Thickness.Vertical)
	}
	// 三对配对体积仍一致
	for i := 1; i < 3; i++ {
		if rel := math.Abs(got.Pairs[i]-got.Pairs[0]) / got.Pairs[0]; rel > 1e-9 {
			t.Errorf("第 %d 对体积与第 1 对相对差 %g", i+1, rel)
		}
	}
}

// TestCalcBlockGeom_VerticalVsTrue 对比「当垂直厚度」与「当真厚度」的差异。
//
// 锁定缺陷量级：同一输入（48m、α=55°），按真厚度处理会得到 Tv=48/cos55°=83.69，
// 按垂直厚度处理 Tv=48。两者相差 1/cos55°=1.743 倍，正是真实数据暴露的偏差。
func TestCalcBlockGeom_VerticalVsTrue(t *testing.T) {
	const dip = 55.0
	const along = 48.0

	asTrue, err := CalcBlockGeom(BlockGeomInput{OreDipDeg: dip, ThicknessTrue: along, Density: 3.0, AreaHorizontal: 900})
	if err != nil {
		t.Fatalf("当真厚度算例失败：%v", err)
	}
	asVertical, err := CalcBlockGeom(BlockGeomInput{OreDipDeg: dip, ThicknessTrue: along, ThicknessIsVertical: true, Density: 3.0, AreaHorizontal: 900})
	if err != nil {
		t.Fatalf("当垂直厚度算例失败：%v", err)
	}

	ratio := asTrue.Thickness.Vertical / asVertical.Thickness.Vertical
	wantRatio := 1 / math.Cos(dip*math.Pi/180)
	if math.Abs(ratio-wantRatio) > 1e-9 {
		t.Fatalf("放大倍数应为 1/cos55°=%v，实得 %v", wantRatio, ratio)
	}
	// 垂直厚度（正确）应严格小于按真厚度误算的垂直厚度
	if asVertical.Thickness.Vertical >= asTrue.Thickness.Vertical {
		t.Fatalf("近垂直孔口径的垂直厚度 %v 应小于误算的 %v", asVertical.Thickness.Vertical, asTrue.Thickness.Vertical)
	}
}

// TestThicknessFromVertical 垂直厚度反推三厚度的边界。
func TestThicknessFromVertical(t *testing.T) {
	r, err := ThicknessFromVertical(48.0, 55.0)
	if err != nil {
		t.Fatalf("应通过：%v", err)
	}
	if math.Abs(r.Vertical-48.0) > 1e-9 {
		t.Fatalf("Tv 应原样 48，实得 %v", r.Vertical)
	}
	wantTm := 48.0 * math.Cos(55*math.Pi/180)
	if math.Abs(r.True-wantTm) > 1e-9 {
		t.Fatalf("Tm 应反推 %v，实得 %v", wantTm, r.True)
	}

	// 倾角越界应报错（与 ThicknessFromTrue 同口径）
	if _, err := ThicknessFromVertical(48.0, 0); err == nil {
		t.Fatal("α=0 应报错（垂直厚度无穷大）")
	}
	if _, err := ThicknessFromVertical(48.0, 90); err == nil {
		t.Fatal("α=90 应报错（水平厚度无穷大）")
	}
	if _, err := ThicknessFromVertical(-1, 55); err == nil {
		t.Fatal("垂直厚度为负应报错")
	}
}
