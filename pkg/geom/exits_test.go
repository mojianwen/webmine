package geom

import (
	"errors"
	"math"
	"strings"
	"testing"
)

// skinOf 用给定断面建一个闭合实体，供出口检查用例复用。
func skinOf(t *testing.T, secs []SkinSection) (*SkinResult, error) {
	t.Helper()
	return Skin(SkinInput{Sections: secs})
}

// straightLine 沿 +X 的中线（三段），是绝大多数用例的基准。
func straightLine() [][3]float64 {
	return [][3]float64{{0, 0, 0}, {5, 0, 0}, {10, 0, 0}}
}

// TestFindExitRingsDesignCase 设计算例的正面情形：两个端盖都贴着中线端点，
// 距离≈0、夹角≈0，两个都判为出口。
func TestFindExitRingsDesignCase(t *testing.T) {
	const n = 24
	r := radiusForArea(12.2832, n)
	skin, err := skinOf(t, []SkinSection{
		{Station: 0, Ring: regularRing(0, r, n)},
		{Station: 5, Ring: regularRing(5, r, n)},
		{Station: 10, Ring: regularRing(10, r, n)},
	})
	if err != nil {
		t.Fatalf("蒙皮失败：%v", err)
	}

	rings, err := FindExitRings(skin.Vertices, skin.Faces, straightLine(), DefaultExitThresholds())
	if err != nil {
		t.Fatalf("出口检查失败：%v", err)
	}
	if len(rings) != 2 {
		t.Fatalf("应检出 2 个出口，实得 %d 个", len(rings))
	}
	for i, r := range rings {
		if !r.IsExit {
			t.Errorf("第 %d 个环应判为出口，实得 IsExit=false（%s）", i+1, r.Reason)
		}
		if r.EdgeCount != n {
			t.Errorf("第 %d 个环边数应为 %d，实得 %d", i+1, n, r.EdgeCount)
		}
		if r.Distance > 1e-6 {
			t.Errorf("第 %d 个环心应落在中线上（d≈0），实得 %.6f", i+1, r.Distance)
		}
		if r.AngleDeg > 0.5 {
			t.Errorf("第 %d 个环法向应与中线平行（ang≈0），实得 %.2f°", i+1, r.AngleDeg)
		}
		if r.Seq != i+1 {
			t.Errorf("序号应从 1 连续编号，第 %d 个实得 %d", i+1, r.Seq)
		}
	}
}

// TestFindExitRingsCentroidOffset 断面形心偏离中线（拱形、仰拱）不是破面。
//
// 这是缺陷 8 的回归用例：真实现场 3.1 m 全高的拱形断面，形心在轴线上方
// 0.829 m，比 0.5 m 的阈值还大。按"环心到端点的三维距离"判，每条拱巷的
// 两个端头都被判成疑似破面，得逐个驳回才能进计量。
// 判据改成"沿走向的偏离"之后，端盖平面本来就穿过中线端点，距离≈0；
// 形心偏心只作为 Offset 显示，不参与判定。
func TestFindExitRingsCentroidOffset(t *testing.T) {
	const n = 12
	const lift = 0.9 // 形心相对中线的竖向偏心（> 0.5 m 阈值）
	r := radiusForArea(12.0, n)

	shifted := func(x float64) [][3]float64 {
		ring := regularRing(x, r, n)
		for i := range ring {
			ring[i][2] += lift
		}
		return ring
	}
	skin, err := skinOf(t, []SkinSection{
		{Station: 0, Ring: shifted(0)},
		{Station: 5, Ring: shifted(5)},
		{Station: 10, Ring: shifted(10)},
	})
	if err != nil {
		t.Fatalf("蒙皮失败：%v", err)
	}

	rings, err := FindExitRings(skin.Vertices, skin.Faces, straightLine(), DefaultExitThresholds())
	if err != nil {
		t.Fatalf("出口检查失败：%v", err)
	}
	if len(rings) != 2 {
		t.Fatalf("应检出 2 个出口，实得 %d：%+v", len(rings), rings)
	}
	for _, rr := range rings {
		if !rr.IsExit {
			t.Errorf("形心偏心 %.3f m 的端盖应判为出口，实得 IsExit=false（%s）", lift, rr.Reason)
		}
		if rr.Distance > 1e-6 {
			t.Errorf("端盖穿过中线端点，沿走向偏离应为 0，实得 %.6f", rr.Distance)
		}
		if math.Abs(rr.Offset-lift) > 1e-6 {
			t.Errorf("形心偏心应记 %.3f m，实得 %.6f", lift, rr.Offset)
		}
	}
}

// TestFindExitRingsOffsetBeyondRadius 端面整体平移到别处（另一条平行巷道的端盖）
// 仍然要拦：走向对、端面正，但中线端点已经跑出断面外接圆。
func TestFindExitRingsOffsetBeyondRadius(t *testing.T) {
	const n = 12
	r := radiusForArea(12.0, n) // 半径约 2.2 m

	shifted := func(x float64) [][3]float64 {
		ring := regularRing(x, r, n)
		for i := range ring {
			ring[i][1] += 5.0 // 横向平移 5 m，远超断面半径
		}
		return ring
	}
	skin, err := skinOf(t, []SkinSection{
		{Station: 0, Ring: shifted(0)},
		{Station: 5, Ring: shifted(5)},
		{Station: 10, Ring: shifted(10)},
	})
	if err != nil {
		t.Fatalf("蒙皮失败：%v", err)
	}
	rings, err := FindExitRings(skin.Vertices, skin.Faces, straightLine(), DefaultExitThresholds())
	if err != nil {
		t.Fatalf("出口检查失败：%v", err)
	}
	for _, rr := range rings {
		if rr.IsExit {
			t.Errorf("横向平移 5 m 的端面不应判为出口（%s）", rr.Reason)
		}
	}
}

// TestFindExitRingsDistanceThreshold 距离判定的临界值与超限行为。
//
// 0.500 恰好算通过、0.5001 不再算出口——设计算例明确写了这一条
// （"阈值比较必须用 ≤"）。这不是抠字眼：现场量出来的数经常正好压在
// 整毫米刻度上，差 0.1 mm 就从"通过"翻成"不通过"会让人天天来问。
func TestFindExitRingsDistanceThreshold(t *testing.T) {
	const n = 12
	r := radiusForArea(12.0, n)
	line := straightLine()

	cases := []struct {
		name      string
		headX     float64
		wantExit  bool
		wantSuspe bool
	}{
		{"恰好 0.500 通过", -0.5, true, false},
		{"0.5001 不通过", -0.5001, false, true},
		{"1.870 疑似破面", -1.87, false, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			skin, err := skinOf(t, []SkinSection{
				{Station: 0, Ring: regularRing(tc.headX, r, n)},
				{Station: 5, Ring: regularRing(5, r, n)},
				{Station: 10, Ring: regularRing(10, r, n)},
			})
			if err != nil {
				t.Fatalf("蒙皮失败：%v", err)
			}
			rings, err := FindExitRings(skin.Vertices, skin.Faces, line, DefaultExitThresholds())
			if err != nil {
				t.Fatalf("出口检查失败：%v", err)
			}
			if len(rings) != 2 {
				t.Fatalf("应检出 2 个环，实得 %d", len(rings))
			}
			// 排序后真出口在前；这里按距离找首端那个环。
			var head *ExitRing
			for i := range rings {
				if rings[i].Distance > 0.1 {
					head = &rings[i]
					break
				}
			}
			if head == nil {
				t.Fatalf("没找到偏离中线的那个环，实得 %+v", rings)
			}
			if head.IsExit != tc.wantExit {
				t.Errorf("IsExit 应为 %v，实得 %v（%s）", tc.wantExit, head.IsExit, head.Reason)
			}
			if head.Suspect != tc.wantSuspe {
				t.Errorf("Suspect 应为 %v，实得 %v", tc.wantSuspe, head.Suspect)
			}
			if !tc.wantExit && !strings.Contains(head.Reason, "超限") {
				t.Errorf("不通过时必须说明哪一条超限，实得：%s", head.Reason)
			}
		})
	}
}

// TestFindExitRingsAngleThreshold 端盖倾斜超过 15° 时不再算出口。
func TestFindExitRingsAngleThreshold(t *testing.T) {
	const n = 12
	r := radiusForArea(12.0, n)
	// 首断面绕 Y 轴倾斜 20°：法向从 +X 偏到 (cos20, 0, -sin20)。
	tilt := 20 * math.Pi / 180
	head := make([][3]float64, n)
	base := regularRing(0, r, n)
	for i, p := range base {
		// 在 XZ 平面内绕原点旋转
		head[i] = [3]float64{p[0]*math.Cos(tilt) - p[2]*math.Sin(tilt), p[1], p[0]*math.Sin(tilt) + p[2]*math.Cos(tilt)}
	}
	skin, err := skinOf(t, []SkinSection{
		{Station: 0, Ring: head},
		{Station: 5, Ring: regularRing(5, r, n)},
		{Station: 10, Ring: regularRing(10, r, n)},
	})
	if err != nil {
		t.Fatalf("蒙皮失败：%v", err)
	}
	rings, err := FindExitRings(skin.Vertices, skin.Faces, straightLine(), DefaultExitThresholds())
	if err != nil {
		t.Fatalf("出口检查失败：%v", err)
	}
	var found bool
	for _, rr := range rings {
		if rr.AngleDeg > 15 {
			found = true
			if rr.IsExit {
				t.Errorf("夹角 %.2f° 超过 15°，不应判为出口", rr.AngleDeg)
			}
			if !strings.Contains(rr.Reason, "夹角") {
				t.Errorf("原因里应指出夹角超限，实得：%s", rr.Reason)
			}
		}
	}
	if !found {
		t.Errorf("应有一个倾斜端盖的夹角超过 15°，实得 %+v", rings)
	}
}

// TestFindExitRingsTriangulatedCapUnion 重新三角化的端盖仍应聚成一个环。
//
// 这是本文件最重要的一条用例：CG_3DUnion 会把 24 边形端盖拆成 22 个三角形。
// 不做共面聚类的话，一个端盖会变成 22 个"出口"，清单里 44 条假出口，
// 用户看一眼就会认定这个功能不能用。
func TestFindExitRingsTriangulatedCapUnion(t *testing.T) {
	const n = 24
	r := radiusForArea(12.2832, n)
	skin, err := skinOf(t, []SkinSection{
		{Station: 0, Ring: regularRing(0, r, n)},
		{Station: 5, Ring: regularRing(5, r, n)},
		{Station: 10, Ring: regularRing(10, r, n)},
	})
	if err != nil {
		t.Fatalf("蒙皮失败：%v", err)
	}

	// 找首端盖（点数 = n 的面），替换成扇形三角化。
	capIdx := -1
	for i, f := range skin.Faces {
		if len(f.Ring) == n {
			capIdx = i
			break
		}
	}
	if capIdx < 0 {
		t.Fatal("没找到端盖面")
	}
	capRing := skin.Faces[capIdx].Ring
	faces := make([]SkinFace, 0, len(skin.Faces)+n)
	for i, f := range skin.Faces {
		if i == capIdx {
			continue
		}
		faces = append(faces, f)
	}
	for i := 1; i < n-1; i++ {
		faces = append(faces, SkinFace{Ring: []uint32{capRing[0], capRing[i], capRing[i+1]}})
	}

	rings, err := FindExitRings(skin.Vertices, faces, straightLine(), DefaultExitThresholds())
	if err != nil {
		t.Fatalf("出口检查失败：%v", err)
	}
	if len(rings) != 2 {
		t.Fatalf("三角化端盖后仍应只有 2 个环（首尾各一），实得 %d 个：%+v", len(rings), rings)
	}
	for _, rr := range rings {
		if rr.EdgeCount != n {
			t.Errorf("环边数应还原为 %d，实得 %d（聚类没把三角形拼回环）", n, rr.EdgeCount)
		}
	}
}

// TestFindExitRingsNonManifold 非流形边必须报错，不能"算出一个结果"。
func TestFindExitRingsNonManifold(t *testing.T) {
	verts := [][3]float64{
		{0, 0, 0}, {1, 0, 0}, // 被三个面共用的边
		{0, 1, 0}, {0, -1, 0}, {0, 0, 1},
	}
	faces := []SkinFace{
		{Ring: []uint32{0, 1, 2}},
		{Ring: []uint32{0, 1, 3}},
		{Ring: []uint32{0, 1, 4}},
	}
	_, err := FindExitRings(verts, faces, straightLine(), DefaultExitThresholds())
	if !errors.Is(err, ErrTopology) {
		t.Fatalf("非流形边应回 ErrTopology，实得 %v", err)
	}
	if !strings.Contains(err.Error(), "非流形") {
		t.Errorf("错误信息应点明非流形，实得：%v", err)
	}
}

// TestFindExitRingsRequiresCenterline 中线不足两点时无法判方向。
func TestFindExitRingsRequiresCenterline(t *testing.T) {
	verts := [][3]float64{{0, 0, 0}, {1, 0, 0}, {0, 1, 0}}
	faces := []SkinFace{{Ring: []uint32{0, 1, 2}}}
	_, err := FindExitRings(verts, faces, [][3]float64{{0, 0, 0}}, DefaultExitThresholds())
	if !errors.Is(err, ErrTopology) {
		t.Fatalf("中线不足应回 ErrTopology，实得 %v", err)
	}
}

// TestParseSurfaceZWKT 解析多面实体几何。
func TestParseSurfaceZWKT(t *testing.T) {
	// 两个共享一条边的三角形，写成 PolyhedralSurface。
	wkt := `POLYHEDRALSURFACE Z (((0 0 0,1 0 0,1 1 0,0 0 0)),((0 0 0,1 1 0,0 1 0,0 0 0)))`
	verts, faces, err := ParseSurfaceZWKT(wkt)
	if err != nil {
		t.Fatalf("解析失败：%v", err)
	}
	// 四个不同顶点（0,0,0 被两个面共用，只算一次）。
	if len(verts) != 4 {
		t.Errorf("顶点应去重为 4 个，实得 %d：%v", len(verts), verts)
	}
	if len(faces) != 2 {
		t.Fatalf("应有 2 个面，实得 %d", len(faces))
	}
	for i, f := range faces {
		if len(f.Ring) != 3 {
			t.Errorf("第 %d 个面去重首尾后应为 3 点，实得 %d", i+1, len(f.Ring))
		}
	}
}

// TestParseSurfaceZWKTRejects 非面状几何必须拒绝。
func TestParseSurfaceZWKTRejects(t *testing.T) {
	for _, s := range []string{"", "POINT Z (1 2 3)", "LINESTRING Z (0 0 0, 1 1 1)"} {
		if _, _, err := ParseSurfaceZWKT(s); err == nil {
			t.Errorf("%q 应被拒绝", s)
		}
	}
}

// TestInnermostGroups 最内层括号提取（三重嵌套也要取到环）。
func TestInnermostGroups(t *testing.T) {
	got := innermostGroups("MULTIPOLYHEDRALSURFACE Z ((((0 0 0,1 0 0,0 1 0,0 0 0))),( ((1 1 1,2 1 1,1 2 1,1 1 1)) ))")
	if len(got) != 2 {
		t.Fatalf("应取到 2 个最内层组，实得 %d：%q", len(got), got)
	}
	if !strings.Contains(got[0], "0 0 0") {
		t.Errorf("第一组内容不对：%q", got[0])
	}
}
