package calc

import (
	"errors"
	"math"
	"strings"
	"testing"

	"github.com/daoyuntech/webmine/pkg/geom"
)

// ===== 辅助 =====

func rectRing(x0, y0, x1, y1 float64) []Point2D {
	return []Point2D{{E: x0, N: y0}, {E: x1, N: y0}, {E: x1, N: y1}, {E: x0, N: y1}}
}

func constSampler(v float64) SampleFunc {
	return func(x, y float64) (float64, bool) { return v, true }
}

func near(a, b, tol float64) bool { return math.Abs(a-b) <= tol }

// TestGridCellsDesignCaseA ALG-18 算例（A）：2 m×2 m，格距 1.0，逐格 Δz 分别是
// +1.0 / −0.5 / +2.0 / 0。期望 fill=3.00、clip=0.50、net=2.50。
func TestGridCellsDesignCaseA(t *testing.T) {
	dz := map[[2]int]float64{{0, 0}: 1.0, {1, 0}: -0.5, {0, 1}: 2.0, {1, 1}: 0}
	upper := func(x, y float64) (float64, bool) {
		return 100 + dz[[2]int{int(math.Floor(x)), int(math.Floor(y))}], true
	}

	cells, st, err := GridCells([][]Point2D{rectRing(0, 0, 2, 2)},
		VolumeOptions{GridSpacing: 1, MinThickness: 0.05}, upper, constSampler(100))
	if err != nil {
		t.Fatalf("积分失败：%v", err)
	}
	// 挖填量与设计算例一致；净方量按 DDL 生成列口径 = 挖 − 填 = −2.50
	// （ALG-18 正文写的是 fill−clip=+2.50，与库里的生成列定义相反，以库为准）。
	if !near(st.FillVolume, 3.00, 1e-9) || !near(st.ClipVolume, 0.50, 1e-9) || !near(st.NetVolume, -2.50, 1e-9) {
		t.Fatalf("算例 A 结果不符：fill=%.6f clip=%.6f net=%.6f（应 3.00/0.50/−2.50）",
			st.FillVolume, st.ClipVolume, st.NetVolume)
	}
	if st.FilteredCells != 1 {
		t.Fatalf("Δz=0 的格应被 min_thickness 滤掉，filtered=%d", st.FilteredCells)
	}
	if len(cells) != 3 || st.CellCount != 3 {
		t.Fatalf("参与计算的格应为 3 个，实际 cells=%d CellCount=%d", len(cells), st.CellCount)
	}
	if err := CheckVolumeConsistency(st); err != nil {
		t.Fatalf("自洽校验失败：%v", err)
	}

	// min_thickness=0.6 时 −0.5 的格也被滤掉 → clip=0、net=3.00（设计子例）
	_, st2, err := GridCells([][]Point2D{rectRing(0, 0, 2, 2)},
		VolumeOptions{GridSpacing: 1, MinThickness: 0.6}, upper, constSampler(100))
	if err != nil {
		t.Fatalf("积分失败：%v", err)
	}
	if st2.ClipVolume != 0 || !near(st2.NetVolume, -3.00, 1e-9) {
		t.Fatalf("min_thickness=0.6 子例不符：clip=%.6f net=%.6f", st2.ClipVolume, st2.NetVolume)
	}
}

// TestGridCellsEdgeAreaCloses ALG-18 C2：Σ 格面积必须等于范围面积（边缘半格要折算）。
//
// 用三角形范围（边界斜穿格网）而不是矩形：矩形边界正好压在格线上，
// 测不出"格心在外但格与范围相交"这条路径。
func TestGridCellsEdgeAreaCloses(t *testing.T) {
	rings := [][]Point2D{{{E: 0, N: 0}, {E: 10, N: 0}, {E: 0, N: 10}}}
	want := 50.0 // 直角边 10 的等腰直角三角形

	_, st, err := GridCells(rings, VolumeOptions{GridSpacing: 1}, constSampler(100), constSampler(100))
	if err != nil {
		t.Fatalf("积分失败：%v", err)
	}
	// GridCells 只累加"参与计算"的格；Δz=0 会被默认 minThickness=0 放过（0 < 0 不成立）。
	if rel := math.Abs(st.CellAreaSum-want) / want; rel > 1e-6 {
		t.Fatalf("边缘折算面积不闭合：%.6f vs 解析 %.1f（相对差 %.2e，上限 1e-6）",
			st.CellAreaSum, want, rel)
	}
	if st.EdgeCells == 0 {
		t.Fatal("三角形范围必须产生边缘折算格，实际 0 个")
	}
}

// TestGridCellsWithHole 带洞范围：洞内的格不参与积分。
func TestGridCellsWithHole(t *testing.T) {
	outer := rectRing(0, 0, 4, 4)
	hole := rectRing(1, 1, 2, 2) // 1 m² 的洞
	rings := [][]Point2D{outer, hole}

	_, st, err := GridCells(rings, VolumeOptions{GridSpacing: 1}, constSampler(10), constSampler(9))
	if err != nil {
		t.Fatalf("积分失败：%v", err)
	}
	want := 16.0 - 1.0
	if rel := math.Abs(st.CellAreaSum-want) / want; rel > 1e-6 {
		t.Fatalf("带洞范围面积应 %.1f，实际折算 %.6f", want, st.CellAreaSum)
	}
	// 洞内那一格不参与 → 15 格 × 1 m³
	if !near(st.FillVolume, 15, 1e-9) {
		t.Fatalf("填方应为 15，实际 %.6f", st.FillVolume)
	}
}

// TestGridCellsSkipsWhenNoSample 两期任一期采不到高程的格必须计入 skipped，
// 不能当 0 算（当成 0 会把"洞"算成"没变化"，结果偏小且毫无提示）。
func TestGridCellsSkipsWhenNoSample(t *testing.T) {
	holes := func(x, y float64) (float64, bool) {
		if x < 1 {
			return 0, false
		}
		return 100, true
	}
	_, st, err := GridCells([][]Point2D{rectRing(0, 0, 2, 1)},
		VolumeOptions{GridSpacing: 1}, constSampler(101), holes)
	if err != nil {
		t.Fatalf("积分失败：%v", err)
	}
	if st.SkippedCells != 1 || st.CellCount != 1 {
		t.Fatalf("应跳过 1 格、计算 1 格，实际 skipped=%d cells=%d", st.SkippedCells, st.CellCount)
	}
}

// TestGridCellsRejectsTooManyCells 格数超限要给出可操作的提示（含建议格距），
// 不能只抛"内部错误"。
func TestGridCellsRejectsTooManyCells(t *testing.T) {
	_, _, err := GridCells([][]Point2D{rectRing(0, 0, 2000, 1000)},
		VolumeOptions{GridSpacing: 0.1}, constSampler(1), constSampler(0))
	if err == nil {
		t.Fatal("2000×1000 m、0.1 m 格距应被拒绝")
	}
	if !strings.Contains(err.Error(), "格距") {
		t.Fatalf("报错应提示调整格距，实际：%v", err)
	}
}

// TestTinPrismDesignCaseB ALG-18 算例（B）：Z=0.1x 的倾斜面，两三角形合计 50000 m³。
func TestTinSharedFootprint(t *testing.T) {
	rings := [][]Point2D{rectRing(500000, 3200000, 500550, 3200700)}
	faces := [][3]uint32{{0, 1, 2}, {0, 2, 3}}
	mesh := func(width, height float64) [][3]float64 {
		return [][3]float64{{500000, 3200000, height}, {500000 + width, 3200000, height}, {500000 + width, 3200700, height}, {500000, 3200700, height}}
	}
	wide, narrow := mesh(700, 950), mesh(550, 955)
	for _, reverse := range []bool{false, true} {
		upper, lower, want := wide, narrow, 1925000.0
		if reverse {
			upper, lower, want = narrow, wide, -want
		}
		sample, err := TinSampler(tinOf(lower, faces), 50)
		if err != nil {
			t.Fatal(err)
		}
		stats, err := TinPrismVolume(upper, faces, rings, sample, 0)
		if err != nil || stats.SkippedCells != 0 || !near(stats.NetVolume, want, 1e-5) || !near(stats.CellAreaSum, 385000, 1e-5) {
			t.Errorf("reverse=%t: %+v err=%v", reverse, stats, err)
		}
	}
}

func TestTinPrismDesignCaseB(t *testing.T) {
	mesh := geom.TriMesh{
		// Z = 0.1x：(0,0)=0、(100,0)=10、(100,100)=10、(0,100)=0。
		// 设计算例表把 T1 的三顶点 Z 写成 "0,0,10"，与它自己给的解析式对不上——
		// 按解析式（∫0.1x dA = 50000）反推，应为 0,10,10。
		Vertices: [][3]float64{{0, 0, 0}, {100, 0, 10}, {100, 100, 10}, {0, 100, 0}},
		Faces:    [][3]uint32{{0, 1, 2}, {0, 2, 3}},
	}
	st, err := TinPrismVolume(mesh.Vertices, mesh.Faces,
		[][]Point2D{rectRing(0, 0, 100, 100)}, constSampler(0), 0)
	if err != nil {
		t.Fatalf("积分失败：%v", err)
	}
	if !near(st.FillVolume, 50000, 0.01) {
		t.Fatalf("算例 B 应为 50000.00，实际 %.4f", st.FillVolume)
	}
	if st.ClipVolume != 0 || !near(st.NetVolume, -50000, 0.01) {
		t.Fatalf("应全为填方：clip=%.6f net=%.6f", st.ClipVolume, st.NetVolume)
	}
	if err := CheckVolumeConsistency(st); err != nil {
		t.Fatalf("自洽校验失败：%v", err)
	}
}

// TestTinPrismBoundaryClip 范围线切开三角形时用自适应细分逼近解析值。
//
// 解析：∫∫0.1x dA over x∈[0,50], y∈[0,100] = 0.1 × (50²/2) × 100 = 12500。
func TestTinPrismBoundaryClip(t *testing.T) {
	mesh := geom.TriMesh{
		// Z = 0.1x：(0,0)=0、(100,0)=10、(100,100)=10、(0,100)=0。
		// 设计算例表把 T1 的三顶点 Z 写成 "0,0,10"，与它自己给的解析式对不上——
		// 按解析式（∫0.1x dA = 50000）反推，应为 0,10,10。
		Vertices: [][3]float64{{0, 0, 0}, {100, 0, 10}, {100, 100, 10}, {0, 100, 0}},
		Faces:    [][3]uint32{{0, 1, 2}, {0, 2, 3}},
	}
	st, err := TinPrismVolume(mesh.Vertices, mesh.Faces,
		[][]Point2D{rectRing(0, 0, 50, 100)}, constSampler(0), 0)
	if err != nil {
		t.Fatalf("积分失败：%v", err)
	}
	want := 12500.0
	if rel := math.Abs(st.FillVolume-want) / want; rel > 0.005 {
		t.Fatalf("边界裁剪后体积 %.4f，解析 %.1f，相对差 %.3f%%（上限 0.5%%）",
			st.FillVolume, want, rel*100)
	}
}

// TestTinPrismBothWaysAgree 两法互校（ALG-18 C3）：同一份倾斜面上，
// 格网法与三角棱柱法差 ≤ 0.5%。
func TestTinPrismBothWaysAgree(t *testing.T) {
	// 上期 Z = 0.1x + 0.02y，下期 Z = 0 → 解析体积：
	// ∫∫(0.1x+0.02y) over 100×100 = 0.1*500000 + 0.02*500000 = 50000+10000 = 60000
	mesh := geom.TriMesh{
		Vertices: [][3]float64{{0, 0, 0}, {100, 0, 10}, {100, 100, 12}, {0, 100, 2}},
		Faces:    [][3]uint32{{0, 1, 2}, {0, 2, 3}},
	}
	rings := [][]Point2D{rectRing(0, 0, 100, 100)}

	stTin, err := TinPrismVolume(mesh.Vertices, mesh.Faces, rings, constSampler(0), 0)
	if err != nil {
		t.Fatalf("三角面法失败：%v", err)
	}
	sampler, err := TinSampler(mesh, 20)
	if err != nil {
		t.Fatalf("建采样索引失败：%v", err)
	}
	_, stGrid, err := GridCells(rings, VolumeOptions{GridSpacing: 1}, sampler, constSampler(0))
	if err != nil {
		t.Fatalf("格网法失败：%v", err)
	}

	if !near(stTin.FillVolume, 60000, 1) {
		t.Fatalf("三角面法应 60000，实际 %.4f", stTin.FillVolume)
	}
	rel := math.Abs(stGrid.FillVolume-stTin.FillVolume) / stTin.FillVolume
	if rel > 0.005 {
		t.Fatalf("两法差 %.3f%% 超过 0.5%%（格网 %.4f / 三角 %.4f）", rel*100, stGrid.FillVolume, stTin.FillVolume)
	}
}

// TestTinSamplerInterpolates 采样必须是重心坐标线性内插，不是最近顶点。
func TestTinSamplerInterpolates(t *testing.T) {
	// 平面 Z = 0.1x：任意点的采样值都应精确等于 0.1x
	mesh := geom.TriMesh{
		Vertices: [][3]float64{{0, 0, 0}, {100, 0, 10}, {100, 100, 10}, {0, 100, 0}},
		Faces:    [][3]uint32{{0, 1, 2}, {0, 2, 3}},
	}
	s, err := TinSampler(mesh, 10)
	if err != nil {
		t.Fatalf("建索引失败：%v", err)
	}
	for _, p := range [][2]float64{{12.5, 7.5}, {50, 50}, {99.9, 3.3}, {0.1, 99.9}} {
		z, ok := s(p[0], p[1])
		if !ok {
			t.Fatalf("点 (%.1f,%.1f) 应能采样", p[0], p[1])
		}
		if !near(z, 0.1*p[0], 1e-9) {
			t.Errorf("点 (%.1f,%.1f) 采样 %.6f，应 %.6f（最近顶点会给阶梯值）", p[0], p[1], z, 0.1*p[0])
		}
	}
	// 范围外必须返回 false，不能外推到天上
	if _, ok := s(-10, 50); ok {
		t.Error("范围外应返回 false")
	}
}

// TestParseLayerDSL 语法与层界展开（ALG-16）。
func TestParseLayerDSL(t *testing.T) {
	cases := []struct {
		dsl    string
		levels []float64
		field  string
	}{
		{"1140 20 1160", []float64{1140, 1160}, "net_volume"},
		{"1100 20 1160", []float64{1100, 1120, 1140, 1160}, "net_volume"},
		{"layer 1100 20 1150 ; 1150 25 1200 ; sum(clip_volume)",
			[]float64{1100, 1120, 1140, 1150, 1175, 1200}, "clip_volume"},
		// 不能整除时补终点：1100 20 1150 → 1100,1120,1140,1150（最后一层 10 m）
		{"1100 20 1150", []float64{1100, 1120, 1140, 1150}, "net_volume"},
		// 注释与换行
		{"# 台阶\n1100 10 1120\n; sum(fill_volume)", []float64{1100, 1110, 1120}, "fill_volume"},
	}
	for _, c := range cases {
		spec, err := ParseLayerDSL(c.dsl)
		if err != nil {
			t.Fatalf("%q 解析失败：%v", c.dsl, err)
		}
		if len(spec.Levels) != len(c.levels) {
			t.Fatalf("%q 层界数 %d，应 %d（%v）", c.dsl, len(spec.Levels), len(c.levels), spec.Levels)
		}
		for i := range c.levels {
			if !near(spec.Levels[i], c.levels[i], 1e-9) {
				t.Fatalf("%q 第 %d 个层界 %.3f，应 %.3f", c.dsl, i, spec.Levels[i], c.levels[i])
			}
		}
		if spec.Field != c.field {
			t.Fatalf("%q 聚合字段 %q，应 %q", c.dsl, spec.Field, c.field)
		}
	}
}

// TestParseLayerDSLErrors 错误必须带位置（EX-49），且报错能指导改写。
func TestParseLayerDSLErrors(t *testing.T) {
	cases := []struct{ dsl, want string }{
		{"", "为空"},
		{"1100 0 1200", "步距必须大于 0"},
		{"1200 20 1100", "终点必须大于起点"},
		{"1100 20", "缺终点"},
		{"1100", "缺步距"},
		{"1100 20 1200 ; 1150 20 1300", "重叠"},
		{"1100 20 1200 ; sum(net_volume) ; 1200 20 1300", "必须放在所有层界之后"},
		{"sum(net_volume) ; sum(clip_volume)", "只能出现一次"},
		{"1100 20 1200 ; sum(bar_volume)", "未知聚合字段"},
		{"1100 20 1200 ; sum", "括号"},
		// 长度上限来自落库列 varchar(255)：这里 7+250 = 257 字符，超限。
		{"0 1 10 " + strings.Repeat("#", 250), "上限 255"},
	}
	for _, c := range cases {
		_, err := ParseLayerDSL(c.dsl)
		if err == nil {
			t.Fatalf("%q 应报错", c.dsl)
		}
		if !strings.Contains(err.Error(), c.want) {
			t.Fatalf("%q 的报错应含 %q，实际：%v", c.dsl, c.want, err)
		}
		var de *LayerDSLError
		if errors.As(err, &de) && !de.Semantic && de.Line <= 0 {
			t.Fatalf("%q 的语法错误应带行号", c.dsl)
		}
	}
}

// TestParseLayerDSLLayerLimit 层数上限 200（防"步长 0.1"把库撑爆）。
func TestParseLayerDSLLayerLimit(t *testing.T) {
	if _, err := ParseLayerDSL("0 1 300"); err == nil || !strings.Contains(err.Error(), "上限") {
		t.Fatalf("301 层应被拒绝，实际：%v", err)
	}
	if _, err := ParseLayerDSL("0 15 3000"); err != nil {
		t.Fatalf("200 层应被接受，实际报错：%v", err)
	}
	// 表达式长度上限 = 落库列 varchar(255)：正好 255 字符要放过（7+248），
	// 只多一个字符就拒绝——避免"校验通过、落库 22001"这种半路失败。
	justFit := "0 1 10 " + strings.Repeat("#", 248)
	if len(justFit) != MaxLayerDSLLength {
		t.Fatalf("用例构造错误：%d 字符，期望 %d", len(justFit), MaxLayerDSLLength)
	}
	if _, err := ParseLayerDSL(justFit); err != nil {
		t.Fatalf("%d 字符应被接受，实际报错：%v", MaxLayerDSLLength, err)
	}
}

// TestApportionLayersDesignCase ALG-16 摊层算例：1×1 m 柱、zTop=1160、zBot=1140，
// 层界 1100/1150/1200 → 两层各 10 m³。
func TestApportionLayersDesignCase(t *testing.T) {
	spec, err := ParseLayerDSL("1100 50 1200")
	if err != nil {
		t.Fatalf("解析失败：%v", err)
	}
	cells := []VolumeCell{{X: 0.5, Y: 0.5, Area: 1, ZUpper: 1160, ZLower: 1140}}
	layers := ApportionLayers(cells, spec)
	if len(layers) != 2 {
		t.Fatalf("应展开 2 层，实际 %d", len(layers))
	}
	if !near(layers[0].FillVolume, 10, 1e-9) || !near(layers[1].FillVolume, 10, 1e-9) {
		t.Fatalf("两层各应 10 m³ 填方，实际 %v / %v", layers[0].FillVolume, layers[1].FillVolume)
	}
	if layers[1].IsLastClosed != true || layers[0].IsLastClosed != false {
		t.Fatal("只有最后一层应标记闭区间")
	}
	// 摊层总和必须与柱体积一致（C1）
	st := VolumeStats{FillVolume: 20, NetVolume: -20}
	if err := CheckLayerSum(layers, st); err != nil {
		t.Fatalf("摊层总和校验失败：%v", err)
	}
}

// TestApportionLayersNotAverage 各层挖填比例差很大时，"平均分"会错得离谱。
// 这里柱体上段挖 10 m、下段填 10 m（两柱叠起来），必须各自归到对应层。
func TestApportionLayersNotAverage(t *testing.T) {
	spec, err := ParseLayerDSL("0 10 20")
	if err != nil {
		t.Fatalf("解析失败：%v", err)
	}
	cells := []VolumeCell{
		{Area: 1, ZUpper: 20, ZLower: 10}, // 新地表更高 → 填：10~20 段
		{Area: 1, ZUpper: 0, ZLower: 10},  // 新地表更低 → 挖：0~10 段
	}
	layers := ApportionLayers(cells, spec)
	if !near(layers[0].ClipVolume, 10, 1e-9) || layers[0].FillVolume != 0 {
		t.Fatalf("下层应全是挖方 10，实际 fill=%.3f clip=%.3f", layers[0].FillVolume, layers[0].ClipVolume)
	}
	if !near(layers[1].FillVolume, 10, 1e-9) || layers[1].ClipVolume != 0 {
		t.Fatalf("上层应全是填方 10，实际 fill=%.3f clip=%.3f", layers[1].FillVolume, layers[1].ClipVolume)
	}
	st := VolumeStats{ClipVolume: 10, FillVolume: 10, NetVolume: 0}
	if err := CheckLayerSum(layers, st); err != nil {
		t.Fatalf("摊层总和校验失败：%v", err)
	}
}
