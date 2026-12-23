package calc

import (
	"math"
	"testing"
)

// 断言口径说明：这里的期望值全部来自**几何解析解**（手算），不是"跑一遍看结果抄下来"。
// 抄结果只能证明"代码没变"，证明不了"算对了"。
// 浮点近似断言复用同包 dtmvolume_test.go 的 near()。

// 平面坡地 z = x：等高线应当是一组平行于 N 轴的直线。
func slopeGrid() (verts [][3]float64, faces [][3]uint32) {
	verts = [][3]float64{
		{0, 0, 0}, {10, 0, 10}, {10, 10, 10}, {0, 10, 0},
	}
	faces = [][3]uint32{{0, 1, 2}, {0, 2, 3}}
	return
}

func TestContoursSingleTriangle(t *testing.T) {
	verts := [][3]float64{{0, 0, 0}, {10, 0, 10}, {0, 10, 10}}
	faces := [][3]uint32{{0, 1, 2}}
	res, err := Contours(verts, faces, ContourOptions{Interval: 5})
	if err != nil {
		t.Fatalf("生成失败: %v", err)
	}
	if len(res.Lines) != 1 {
		t.Fatalf("期望 1 条等高线，实际 %d", len(res.Lines))
	}
	l := res.Lines[0]
	if !near(l.Elevation, 5, 1e-9) {
		t.Errorf("高程 期望 5，实际 %v", l.Elevation)
	}
	if len(l.Points) != 2 {
		t.Fatalf("期望 2 个点，实际 %d: %v", len(l.Points), l.Points)
	}
	// 解析解：边 (0,0,0)-(10,0,10) 上 z=5 → (5,0)；边 (0,0,0)-(0,10,10) 上 z=5 → (0,5)
	got := map[[2]float64]bool{}
	for _, p := range l.Points {
		got[[2]float64{math.Round(p[0]*1e6) / 1e6, math.Round(p[1]*1e6) / 1e6}] = true
	}
	if !got[[2]float64{5, 0}] || !got[[2]float64{0, 5}] {
		t.Errorf("端点应为 (5,0) 与 (0,5)，实际 %v", l.Points)
	}
}

func TestContoursSlopeParallel(t *testing.T) {
	verts, faces := slopeGrid()
	res, err := Contours(verts, faces, ContourOptions{Interval: 2})
	if err != nil {
		t.Fatalf("生成失败: %v", err)
	}
	// zmin=0 / zmax=10 恰在整倍数上（端面退化），有效层为 2/4/6/8
	if len(res.Lines) != 4 {
		t.Fatalf("期望 4 条等高线（z=2,4,6,8），实际 %d 条: %v", len(res.Lines), elevations(res.Lines))
	}
	want := []float64{2, 4, 6, 8}
	for i, l := range res.Lines {
		if !near(l.Elevation, want[i], 1e-9) {
			t.Errorf("第 %d 条高程 期望 %v，实际 %v", i, want[i], l.Elevation)
		}
		// z = x 的斜面：等高线从 (z,0) 走到 (z,10)，长度 10
		first, last := l.Points[0], l.Points[len(l.Points)-1]
		if !near(math.Abs(first[1]-last[1]), 10, 1e-6) {
			t.Errorf("z=%v 的线长度 期望 10，实际首尾 %v → %v", l.Elevation, first, last)
		}
		for _, p := range l.Points {
			if !near(p[0], l.Elevation, 1e-6) {
				t.Errorf("z=%v 的线上出现 x=%v 的点（应恒等于 z）", l.Elevation, p[0])
			}
		}
		if l.Closed {
			t.Errorf("z=%v 应是开线（两端在地形边界）", l.Elevation)
		}
	}
}

// 顶点恰好落在等高面上：这是最容易丢线的退化情形（文件头第 1 点）。
func TestContoursVertexOnLevel(t *testing.T) {
	// 顶点 B 的 z 恰好等于 5，等高距也是 5
	verts := [][3]float64{{0, 0, 0}, {10, 0, 5}, {0, 10, 10}}
	faces := [][3]uint32{{0, 1, 2}}
	res, err := Contours(verts, faces, ContourOptions{Interval: 5})
	if err != nil {
		t.Fatalf("生成失败: %v", err)
	}
	if len(res.Lines) < 1 {
		t.Fatalf("顶点恰在等高面上时不应丢线（实际 0 条）")
	}
	found := false
	for _, l := range res.Lines {
		if near(l.Elevation, 5, 1e-9) && len(l.Points) >= 2 {
			found = true
		}
	}
	if !found {
		t.Errorf("缺少 z=5 的等高线: %v", elevations(res.Lines))
	}
}

// 圆锥（中心高、四周低）→ 等高线闭合。
func TestContoursClosedRing(t *testing.T) {
	verts := [][3]float64{
		{0, 0, 0}, {10, 0, 0}, {10, 10, 0}, {0, 10, 0}, {5, 5, 10},
	}
	faces := [][3]uint32{{0, 1, 4}, {1, 2, 4}, {2, 3, 4}, {3, 0, 4}}
	res, err := Contours(verts, faces, ContourOptions{Interval: 5})
	if err != nil {
		t.Fatalf("生成失败: %v", err)
	}
	if len(res.Lines) != 1 {
		t.Fatalf("期望 1 条闭合环，实际 %d 条", len(res.Lines))
	}
	l := res.Lines[0]
	if !l.Closed {
		t.Errorf("期望闭合环，实际 Closed=false（点数 %d）", len(l.Points))
	}
	if len(l.Points) != 4 {
		t.Errorf("期望 4 个点（四个三角形各一段），实际 %d: %v", len(l.Points), l.Points)
	}
	// 解析解：菱形顶点 (7.5,2.5)(2.5,2.5)(2.5,7.5)(7.5,7.5) 之类，面积应为 25
	area := math.Abs(ringArea2D(l.Points))
	if !near(area, 25, 1e-6) {
		t.Errorf("闭合环面积 期望 25，实际 %v", area)
	}
}

func TestContoursFlatRejected(t *testing.T) {
	verts := [][3]float64{{0, 0, 5}, {10, 0, 5}, {0, 10, 5}}
	if _, err := Contours(verts, [][3]uint32{{0, 1, 2}}, ContourOptions{Interval: 1}); err == nil {
		t.Fatal("水平地形应报错（无起伏无从取等高线）")
	}
}

func TestContoursBadInterval(t *testing.T) {
	verts, faces := slopeGrid()
	if _, err := Contours(verts, faces, ContourOptions{Interval: 0}); err == nil {
		t.Fatal("等高距 0 应报错")
	}
	if _, err := Contours(verts, faces, ContourOptions{Interval: -1}); err == nil {
		t.Fatal("负等高距应报错")
	}
}

func TestContoursEmptyMesh(t *testing.T) {
	if _, err := Contours(nil, nil, ContourOptions{Interval: 5}); err == nil {
		t.Fatal("空网格应报错")
	}
}

// 计曲线：每 5 条一条。高程 0/5/10/15/20，interval=1 → 20 与 15 中只有能被 5 整除的算计曲线。
func TestContoursIndexLines(t *testing.T) {
	verts := [][3]float64{{0, 0, 0}, {10, 0, 10}, {0, 10, 10}}
	faces := [][3]uint32{{0, 1, 2}}
	res, err := Contours(verts, faces, ContourOptions{Interval: 1, IndexEvery: 5})
	if err != nil {
		t.Fatalf("生成失败: %v", err)
	}
	for _, l := range res.Lines {
		wantIndex := math.Abs(l.Elevation-math.Round(l.Elevation/5)*5) < 1e-9
		if l.Index != wantIndex {
			t.Errorf("z=%v 的计曲线标记 期望 %v，实际 %v", l.Elevation, wantIndex, l.Index)
		}
	}
}

func TestSimplifyOpenKeepEndpoints(t *testing.T) {
	// 共线的中间点全部可去掉
	pts := [][2]float64{{0, 0}, {1, 0}, {2, 0}, {3, 0}, {4, 0}}
	out := simplifyOpen(pts, 0.01)
	if len(out) != 2 {
		t.Fatalf("共线点应抽到 2 个端点，实际 %d: %v", len(out), out)
	}
	if out[0] != [2]float64{0, 0} || out[1] != [2]float64{4, 0} {
		t.Errorf("端点被改动了: %v", out)
	}
}

// ===== 剖面 =====

func TestSectionDenseDiagonal(t *testing.T) {
	verts := [][3]float64{{500000, 3200000, 950}, {500700, 3200000, 957}, {500700, 3200700, 971}, {500000, 3200700, 964}}
	profile, err := Section(verts, [][3]uint32{{0, 1, 2}, {0, 2, 3}}, SectionInput{P0: [2]float64{500000, 3200000}, P1: [2]float64{500700, 3200700}})
	if err != nil {
		t.Fatal(err)
	}
	if len(profile.Points) <= 100 {
		t.Fatalf("profile points=%d", len(profile.Points))
	}
	for _, point := range profile.Points {
		if !near(point.Z, 950+21*point.Dist/profile.Length, 0.01) {
			t.Fatalf("off surface: %+v", point)
		}
	}
}

func TestSectionSlope(t *testing.T) {
	verts, faces := slopeGrid()
	prof, err := Section(verts, faces, SectionInput{P0: [2]float64{0, 5}, P1: [2]float64{10, 5}})
	if err != nil {
		t.Fatalf("切剖面失败: %v", err)
	}
	if !near(prof.Length, 10, 1e-9) {
		t.Errorf("剖切线长 期望 10，实际 %v", prof.Length)
	}
	// z = x：起点 z=0，终点 z=10
	if !near(prof.Points[0].Dist, 0, 1e-6) || !near(prof.Points[0].Z, 0, 1e-6) {
		t.Errorf("起点 期望 (0, 0)，实际 (%v, %v)", prof.Points[0].Dist, prof.Points[0].Z)
	}
	last := prof.Points[len(prof.Points)-1]
	if !near(last.Dist, 10, 1e-6) || !near(last.Z, 10, 1e-6) {
		t.Errorf("终点 期望 (10, 10)，实际 (%v, %v)", last.Dist, last.Z)
	}
	// 每个中间点都必须落在 z = dist 上（斜面解析解）
	for _, p := range prof.Points {
		if !near(p.Z, p.Dist, 1e-6) {
			t.Errorf("点 (%v, %v) 不在 z = x 斜面上", p.Dist, p.Z)
		}
	}
	if prof.OutRange != 0 {
		t.Errorf("线完全在范围内时 OutRange 应为 0，实际 %v", prof.OutRange)
	}
}

func TestSectionPartiallyOutside(t *testing.T) {
	verts, faces := slopeGrid()
	prof, err := Section(verts, faces, SectionInput{P0: [2]float64{-5, 5}, P1: [2]float64{15, 5}})
	if err != nil {
		t.Fatalf("切剖面失败: %v", err)
	}
	// 总长 20，覆盖 10，两侧各超 5
	if !near(prof.Length, 20, 1e-9) {
		t.Errorf("剖切线长 期望 20，实际 %v", prof.Length)
	}
	if !near(prof.Covered, 10, 1e-6) {
		t.Errorf("覆盖长 期望 10，实际 %v", prof.Covered)
	}
	if !near(prof.OutRange, 10, 1e-6) {
		t.Errorf("超出长 期望 10，实际 %v", prof.OutRange)
	}
}

func TestSectionFullyOutside(t *testing.T) {
	verts, faces := slopeGrid()
	if _, err := Section(verts, faces, SectionInput{P0: [2]float64{100, 100}, P1: [2]float64{200, 200}}); err == nil {
		t.Fatal("剖切线完全在地形外应报错")
	}
}

func TestSectionZeroLength(t *testing.T) {
	verts, faces := slopeGrid()
	if _, err := Section(verts, faces, SectionInput{P0: [2]float64{5, 5}, P1: [2]float64{5, 5}}); err == nil {
		t.Fatal("零长度剖切线应报错")
	}
}

func TestSectionEmptyMesh(t *testing.T) {
	if _, err := Section(nil, nil, SectionInput{P0: [2]float64{0, 0}, P1: [2]float64{1, 1}}); err == nil {
		t.Fatal("空网格应报错")
	}
}

// 沿 N 轴切：z = x 的斜面在 x=constant 上高程恒定 → 剖面应为水平线。
func TestSectionAlongNorthLevel(t *testing.T) {
	verts, faces := slopeGrid()
	prof, err := Section(verts, faces, SectionInput{P0: [2]float64{4, 0}, P1: [2]float64{4, 10}})
	if err != nil {
		t.Fatalf("切剖面失败: %v", err)
	}
	for _, p := range prof.Points {
		if !near(p.Z, 4, 1e-6) {
			t.Errorf("x=4 的剖面应全在 z=4，实际点 (%v, %v)", p.Dist, p.Z)
		}
	}
	if !near(prof.ZMin, 4, 1e-6) || !near(prof.ZMax, 4, 1e-6) {
		t.Errorf("水平剖面的 ZMin/ZMax 都应是 4，实际 %v / %v", prof.ZMin, prof.ZMax)
	}
}

func elevations(lines []ContourLine) []float64 {
	out := make([]float64, len(lines))
	for i, l := range lines {
		out[i] = l.Elevation
	}
	return out
}
