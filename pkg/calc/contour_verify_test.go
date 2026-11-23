package calc

import (
	"math"
	"testing"
)

// 3×3 不规则地形（8 个三角面），z 故意高低交错 —— 山峰、洼地、鞍部都有，
// 等高线会被切成多条独立线段、也有闭合环，是串线逻辑最容易出错的形状。
//
//	索引: 6=(0,10,1)  7=(10,10,5)  8=(20,10,9)
//	      3=(0,5,2)   4=(10,5,8)   5=(20,5,4)
//	      0=(0,0,0)   1=(10,0,3)   2=(20,0,1)
func bumpyTin() ([][3]float64, [][3]uint32) {
	verts := [][3]float64{
		{0, 0, 0}, {10, 0, 3}, {20, 0, 1},
		{0, 5, 2}, {10, 5, 8}, {20, 5, 4},
		{0, 10, 1}, {10, 10, 5}, {20, 10, 9},
	}
	faces := [][3]uint32{
		{0, 1, 4}, {0, 4, 3},
		{1, 2, 5}, {1, 5, 4},
		{3, 4, 7}, {3, 7, 6},
		{4, 5, 8}, {4, 8, 7},
	}
	return verts, faces
}

// 核心正确性断言：等高线上的每个点，用它自己的平面坐标回采地形高程，
// 必须等于这条线的高程。串线错误（把不同高程的段接到一起）、插值公式写错，
// 都会在这里立刻暴露 —— 这比"看起来像等高线"强得多。
func TestContourPointsLieOnTheirLevel(t *testing.T) {
	verts, faces := bumpyTin()
	res, err := Contours(verts, faces, ContourOptions{Interval: 1})
	if err != nil {
		t.Fatalf("生成失败: %v", err)
	}
	if len(res.Lines) == 0 {
		t.Fatal("起伏地形应当生成等高线")
	}

	sampler, err := TinSampler(tinOf(verts, faces), 0)
	if err != nil {
		t.Fatalf("建采样器失败: %v", err)
	}

	checked := 0
	for _, l := range res.Lines {
		for _, p := range l.Points {
			z, ok := sampler(p[0], p[1])
			if !ok {
				t.Errorf("z=%v 的等高线有点落在网格外: %v", l.Elevation, p)
				continue
			}
			if math.Abs(z-l.Elevation) > 1e-6 {
				t.Errorf("z=%v 的等高线上点 %v 处地形高程为 %v（应等于等高线高程）", l.Elevation, p, z)
			}
			checked++
		}
	}
	// 阈值取 30：这个 TIN 只有 8 个三角面（20×10 m），interval=1 时实测 44 个点。
	// 设成 50 就成了"断言网格必须更大"，与本测试要证明的事（点在等高面上）无关。
	if checked < 30 {
		t.Errorf("校验点太少（%d），说明等高线生成得不充分", checked)
	}
	t.Logf("校验 %d 个点，全部落在各自等高面上", checked)
}

// 相邻点不应出现"跳跃"：串线把两段不相接的线连起来时，会出现远超三角形边长的间距。
func TestContourNoJumps(t *testing.T) {
	verts, faces := bumpyTin()

	// 地形最大边长（含对角线）
	maxEdge := 0.0
	for _, f := range faces {
		for k := 0; k < 3; k++ {
			a, b := verts[f[k]], verts[f[(k+1)%3]]
			d := math.Hypot(a[0]-b[0], a[1]-b[1])
			if d > maxEdge {
				maxEdge = d
			}
		}
	}

	res, err := Contours(verts, faces, ContourOptions{Interval: 1})
	if err != nil {
		t.Fatalf("生成失败: %v", err)
	}
	for _, l := range res.Lines {
		for i := 1; i < len(l.Points); i++ {
			d := math.Hypot(l.Points[i][0]-l.Points[i-1][0], l.Points[i][1]-l.Points[i-1][1])
			// 段内间距上限取"三角形最大边长"，留 1% 浮点余量
			if d > maxEdge*1.01 {
				t.Errorf("z=%v 第 %d→%d 点间距 %.3f 超过最大边长 %.3f（疑似串线错误）",
					l.Elevation, i-1, i, d, maxEdge)
			}
		}
	}
}

// 闭合环不该是"一圈跑去又跑回来"的退化线：周长必须明显大于首尾直线距离。
func TestContourClosedNotDegenerate(t *testing.T) {
	verts, faces := bumpyTin()
	res, err := Contours(verts, faces, ContourOptions{Interval: 1})
	if err != nil {
		t.Fatalf("生成失败: %v", err)
	}
	for _, l := range res.Lines {
		if !l.Closed || len(l.Points) < 3 {
			continue
		}
		perim := 0.0
		for i := 0; i < len(l.Points); i++ {
			a, b := l.Points[i], l.Points[(i+1)%len(l.Points)]
			perim += math.Hypot(a[0]-b[0], a[1]-b[1])
		}
		if perim < 1e-6 {
			t.Errorf("z=%v 的闭合环周长几乎为 0", l.Elevation)
		}
		area := math.Abs(ringArea2D(l.Points))
		if area < 1e-9 {
			t.Errorf("z=%v 的闭合环面积为 0（退化）", l.Elevation)
		}
	}
}

// 网格被等高距"整除"时（z 全是整 5 的倍数），端面退化处理不能把线丢了。
func TestContoursAllVerticesOnLevels(t *testing.T) {
	verts := [][3]float64{{0, 0, 0}, {10, 0, 5}, {10, 10, 10}, {0, 10, 5}}
	faces := [][3]uint32{{0, 1, 2}, {0, 2, 3}}
	res, err := Contours(verts, faces, ContourOptions{Interval: 5})
	if err != nil {
		t.Fatalf("生成失败: %v", err)
	}
	if len(res.Lines) == 0 {
		t.Fatal("所有顶点都落在等高面上时仍应生成线（不能整层丢光）")
	}
	// z=5 这条线穿过左右两个顶点 (10,0,5) 与 (0,10,5)
	found := false
	for _, l := range res.Lines {
		if near(l.Elevation, 5, 1e-9) {
			found = true
		}
	}
	if !found {
		t.Errorf("缺少 z=5 的等高线: %v", elevations(res.Lines))
	}
}

// 抽稀不能改变形状：抽稀后仍应满足"点在等高面上"（抽稀只是删点，不移动点）。
func TestContourSimplifyKeepsLevel(t *testing.T) {
	verts, faces := bumpyTin()
	raw, err := Contours(verts, faces, ContourOptions{Interval: 1})
	if err != nil {
		t.Fatalf("生成失败: %v", err)
	}
	sim, err := Contours(verts, faces, ContourOptions{Interval: 1, SimplifyTol: 0.5})
	if err != nil {
		t.Fatalf("抽稀生成失败: %v", err)
	}
	rawPts, simPts := 0, 0
	for _, l := range raw.Lines {
		rawPts += len(l.Points)
	}
	for _, l := range sim.Lines {
		simPts += len(l.Points)
	}
	if simPts >= rawPts {
		t.Errorf("抽稀后点数（%d）应少于原始（%d）", simPts, rawPts)
	}
	if len(sim.Lines) != len(raw.Lines) {
		t.Errorf("抽稀不应改变线数：原始 %d，抽稀后 %d", len(raw.Lines), len(sim.Lines))
	}

	sampler, _ := TinSampler(tinOf(verts, faces), 0)
	for _, l := range sim.Lines {
		for _, p := range l.Points {
			if z, ok := sampler(p[0], p[1]); ok && math.Abs(z-l.Elevation) > 1e-6 {
				t.Errorf("抽稀后 z=%v 的线出现偏离等高面的点 %v（地形 %v）", l.Elevation, p, z)
			}
		}
	}
}

// 剖面与等高线必须自洽：沿等高线高程走，剖面线不该出现低于/高于它的"穿越"。
// 用更直接的检验：剖面点回采地形应与剖面 z 一致。
func TestSectionPointsMatchTerrain(t *testing.T) {
	verts, faces := bumpyTin()
	prof, err := Section(verts, faces, SectionInput{P0: [2]float64{0, 2}, P1: [2]float64{20, 2}})
	if err != nil {
		t.Fatalf("切剖面失败: %v", err)
	}
	sampler, _ := TinSampler(tinOf(verts, faces), 0)
	for _, p := range prof.Points {
		// 把 dist 还原成平面坐标：沿 P0→P1 方向走
		tx := p.Dist / prof.Length
		x := 0 + tx*(20-0)
		y := 2 + tx*(2-2)
		z, ok := sampler(x, y)
		if !ok {
			t.Errorf("剖面点 dist=%v 落在网格外", p.Dist)
			continue
		}
		if math.Abs(z-p.Z) > 1e-6 {
			t.Errorf("剖面点 dist=%v 高程 %.9f，地形采样 %.9f（应一致）", p.Dist, p.Z, z)
		}
	}
}

// 剖面沿三角形共享边时不应出现重复点（去重逻辑）。
func TestSectionNoDuplicatePoints(t *testing.T) {
	verts, faces := bumpyTin()
	// 沿 x=10（正好是左右两列三角形的公共边）切
	prof, err := Section(verts, faces, SectionInput{P0: [2]float64{10, 0}, P1: [2]float64{10, 10}})
	if err != nil {
		t.Fatalf("切剖面失败: %v", err)
	}
	for i := 1; i < len(prof.Points); i++ {
		if math.Abs(prof.Points[i].Dist-prof.Points[i-1].Dist) < 1e-6 {
			t.Errorf("出现重复点 dist=%v（去重失效）", prof.Points[i].Dist)
		}
	}
}
