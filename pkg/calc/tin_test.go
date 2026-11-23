package calc

import (
	"math"
	"testing"
)

// gridMesh 生成 n×n 个点的规则网格三角网（间距 step），并可按单元跳过。
// 顶点编号 = j*n + i（i 沿 E，j 沿 N）。
func gridMesh(n int, step float64, skip func(i, j int) bool) ([][3]float64, [][3]uint32) {
	verts := make([][3]float64, 0, n*n)
	for j := 0; j < n; j++ {
		for i := 0; i < n; i++ {
			verts = append(verts, [3]float64{float64(i) * step, float64(j) * step, 0})
		}
	}
	faces := make([][3]uint32, 0)
	for j := 0; j < n-1; j++ {
		for i := 0; i < n-1; i++ {
			if skip != nil && skip(i, j) {
				continue
			}
			a := uint32(j*n + i)
			b := a + 1
			c := uint32((j+1)*n + i + 1)
			d := uint32((j+1)*n + i)
			faces = append(faces, [3]uint32{a, b, c}, [3]uint32{a, c, d})
		}
	}
	return verts, faces
}

func TestBoundaryRingsSquare(t *testing.T) {
	verts, faces := gridMesh(2, 10, nil) // 10×10 两个三角形
	rings, err := BoundaryRings(verts, faces)
	if err != nil {
		t.Fatalf("提取边界失败：%v", err)
	}
	if len(rings) != 1 {
		t.Fatalf("正方形应只有 1 个环，实得 %d", len(rings))
	}
	if len(rings[0]) != 4 {
		t.Fatalf("外环应有 4 个顶点，实得 %d", len(rings[0]))
	}
	if area := RingArea2D(verts, rings[0]); math.Abs(area-100) > 1e-9 {
		t.Fatalf("外环面积应为 100，实得 %v", area)
	}
	if RingArea2D(verts, rings[0]) < 0 {
		t.Fatal("外环应为逆时针（正面积）")
	}

	st := MeshStats(verts, faces)
	if st.Area != 100 || st.FaceCount != 2 || st.PointCount != 4 {
		t.Fatalf("整网统计不对：%+v", st)
	}
}

func TestBoundaryRingsWithHole(t *testing.T) {
	// 4×4 网格去掉正中一个单元 → 中间出现一个 3×3 的方洞。
	verts, faces := gridMesh(4, 3, func(i, j int) bool { return i == 1 && j == 1 })
	rings, err := BoundaryRings(verts, faces)
	if err != nil {
		t.Fatalf("提取边界失败：%v", err)
	}
	if len(rings) != 2 {
		t.Fatalf("应识别出 2 个环（外环 + 1 个洞），实得 %d", len(rings))
	}
	if a := math.Abs(RingArea2D(verts, rings[0])); math.Abs(a-81) > 1e-9 {
		t.Fatalf("外环面积应为 81，实得 %v", a)
	}
	if a := math.Abs(RingArea2D(verts, rings[1])); math.Abs(a-9) > 1e-9 {
		t.Fatalf("洞面积应为 9，实得 %v", a)
	}
	if RingArea2D(verts, rings[1]) > 0 {
		t.Fatal("内环应为顺时针（负面积）")
	}
}

func TestBoundaryRingsRejectsBadMesh(t *testing.T) {
	verts, _ := gridMesh(2, 10, nil)
	verts = append(verts, [3]float64{20, 20, 0})
	// 边 (0,1) 被三个面共用 → 非流形（边界无法定义内外）
	faces := [][3]uint32{{0, 1, 2}, {0, 1, 3}, {0, 1, 4}}
	if _, err := BoundaryRings(verts, faces); err == nil {
		t.Fatal("非流形边界应报错")
	}
	if _, err := BoundaryRings(verts, nil); err == nil {
		t.Fatal("空面集应报错")
	}
}

func TestFilterTinFaces(t *testing.T) {
	verts := [][3]float64{
		{0, 0, 0}, {10, 0, 0}, {10, 10, 0}, {0, 10, 0},
		{1000, 0, 0},
	}
	faces := [][3]uint32{
		{0, 1, 2},
		{0, 2, 3},
		{2, 4, 0}, // 超长边（约 990 m）
		{0, 0, 1}, // 退化（重复顶点，面积为 0）
	}
	kept, st := FilterTinFaces(verts, faces, 50)
	if len(kept) != 2 {
		t.Fatalf("应保留 2 个面，实得 %d", len(kept))
	}
	if st.DroppedLongEdge != 1 || st.DroppedDegenerate != 1 {
		t.Fatalf("丢弃统计不对：%+v", st)
	}
	if math.Abs(st.MinAngleDeg-45) > 1e-6 {
		t.Fatalf("最小角应为 45°，实得 %v", st.MinAngleDeg)
	}
	if st.MedianEdge <= 0 {
		t.Fatal("中位边长应大于 0")
	}

	// maxEdge<=0 时只丢退化面
	kept2, st2 := FilterTinFaces(verts, faces, 0)
	if len(kept2) != 3 || st2.DroppedLongEdge != 0 {
		t.Fatalf("不设边长上限时不该按长度丢面：%+v", st2)
	}
}

func TestSplitTinChunks(t *testing.T) {
	// 两簇相距 2 km，按 500 m 网格应切成 2 块
	verts := [][3]float64{
		{0, 0, 1}, {10, 0, 2}, {10, 10, 3}, {0, 10, 4},
		{2000, 0, 5}, {2010, 0, 6}, {2010, 10, 7}, {2000, 10, 8},
	}
	faces := [][3]uint32{{0, 1, 2}, {0, 2, 3}, {4, 5, 6}, {4, 6, 7}}
	chunks := SplitTinChunks(verts, faces, 500, 50000)
	if len(chunks) != 2 {
		t.Fatalf("应切成 2 块，实得 %d", len(chunks))
	}
	for _, c := range chunks {
		if c.Faces != 2 || c.Verts != 4 {
			t.Fatalf("块内面/顶点数不对：%+v", c)
		}
		if c.Mesh.Faces[0][0] != 0 {
			t.Fatalf("块内索引应重映射为 0 起，实得 %v", c.Mesh.Faces[0])
		}
	}

	// 同一单元内面数超限 → 按 maxFaces 再切，chunk_no 连续
	sub := SplitTinChunks(verts[:4], faces[:2], 500, 1)
	if len(sub) != 2 {
		t.Fatalf("maxFaces=1 时应切成 2 块，实得 %d", len(sub))
	}
	if sub[0].No != 0 || sub[1].No != 1 {
		t.Fatalf("块序号应连续：%d %d", sub[0].No, sub[1].No)
	}
	if sub[0].CellX != sub[1].CellX || sub[0].CellY != sub[1].CellY {
		t.Fatal("同单元的子块应共用网格坐标")
	}
}

func TestSplitTinChunksEmpty(t *testing.T) {
	if got := SplitTinChunks(nil, nil, 0, 0); len(got) != 0 {
		t.Fatalf("空输入应返回空切片，实得 %d", len(got))
	}
}
