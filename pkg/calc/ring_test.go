// ring_test.go B-08 收口：边界环方向与扣洞面积。
//
// 这两件事是体积算量的地基，错了数值不会报错、只会静默算错：
//   - 环方向反了（外环顺时针），格网法的扫描线会把"区域外"当成"区域内"，
//     体积凭空多出一大块；
//   - 洞环没有反向，或者扣洞时用了有向面积直接相加，中间的空腔会被算成实体。
//
// 用解析解守：4×4 顶点网格（0..30）挖掉中间一格 → 外环 900、洞 100、净 800。
package calc

import (
	"math"
	"testing"
)

// TestReverseRingOrder 环顶点原地反转（体积算量统一方向用）。
func TestReverseRingOrder(t *testing.T) {
	cases := []struct {
		name string
		in   []uint32
		want []uint32
	}{
		{"空", nil, nil},
		{"单点", []uint32{7}, []uint32{7}},
		{"偶数", []uint32{1, 2, 3, 4}, []uint32{4, 3, 2, 1}},
		{"奇数", []uint32{1, 2, 3, 4, 5}, []uint32{5, 4, 3, 2, 1}},
	}
	for _, c := range cases {
		got := append([]uint32(nil), c.in...)
		reverseRingOrder(got)
		if len(got) != len(c.want) {
			t.Fatalf("%s：长度 %d，应为 %d", c.name, len(got), len(c.want))
		}
		for i := range got {
			if got[i] != c.want[i] {
				t.Fatalf("%s：反转结果 %v，应为 %v", c.name, got, c.want)
			}
		}
	}

	// 反转两次必须回到原样（幂等性；否则重算时会来回抖动）
	r := []uint32{3, 1, 4, 1, 5, 9, 2}
	orig := append([]uint32(nil), r...)
	reverseRingOrder(r)
	reverseRingOrder(r)
	for i := range orig {
		if r[i] != orig[i] {
			t.Fatalf("反转两次应还原，实际 %v，原 %v", r, orig)
		}
	}
}

// gridWithHole 4×4 顶点网格（坐标 0..30，格子 10），挖掉中间一格形成 10×10 方洞。
func gridWithHole() ([][3]float64, [][3]uint32) {
	verts := make([][3]float64, 0, 16)
	for y := 0; y < 4; y++ {
		for x := 0; x < 4; x++ {
			verts = append(verts, [3]float64{float64(x * 10), float64(y * 10), 100})
		}
	}
	idx := func(x, y int) uint32 { return uint32(y*4 + x) }

	var faces [][3]uint32
	for y := 0; y < 3; y++ {
		for x := 0; x < 3; x++ {
			if x == 1 && y == 1 {
				continue // 中间格挖空 → 洞
			}
			faces = append(faces,
				[3]uint32{idx(x, y), idx(x+1, y), idx(x+1, y+1)},
				[3]uint32{idx(x, y), idx(x+1, y+1), idx(x, y+1)})
		}
	}
	return verts, faces
}

// TestBoundaryRingsOuterCCWHolesCW 外环逆时针（正）、洞顺时针（负），净面积 800。
func TestBoundaryRingsOuterCCWHolesCW(t *testing.T) {
	verts, faces := gridWithHole()
	rings, err := BoundaryRings(verts, faces)
	if err != nil {
		t.Fatalf("边界环提取失败：%v", err)
	}
	if len(rings) != 2 {
		t.Fatalf("应识别 1 个外环 + 1 个洞，实际 %d 个环", len(rings))
	}

	outer := RingArea2D(verts, rings[0])
	if outer <= 0 {
		t.Fatalf("外环必须是逆时针（有向面积 > 0），实际 %v", outer)
	}
	if math.Abs(outer-900) > 1e-9 {
		t.Fatalf("外环面积应为 900（30×30），实际 %v", outer)
	}

	hole := RingArea2D(verts, rings[1])
	if hole >= 0 {
		t.Fatalf("洞必须是顺时针（有向面积 < 0），实际 %v", hole)
	}
	if math.Abs(hole+100) > 1e-9 {
		t.Fatalf("洞面积应为 -100（10×10），实际 %v", hole)
	}

	// 净面积：外环减洞，必须用绝对值相减，不能直接加起来（有向面积相加恰好也对，
	// 但一旦某个环方向没统一就会翻倍出错，所以这里断的是 RingsArea 的实现口径）。
	rings2 := make([][]Point2D, 0, len(rings))
	for _, r := range rings {
		ring := make([]Point2D, 0, len(r))
		for _, k := range r {
			ring = append(ring, Point2D{E: verts[k][0], N: verts[k][1]})
		}
		rings2 = append(rings2, ring)
	}
	if got := RingsArea(rings2); math.Abs(got-800) > 1e-9 {
		t.Fatalf("净面积应为 800（900 − 100），实际 %v", got)
	}
}

// TestRingsAreaEdgeCases 空环 / 退化环 / 洞比外环还大。
func TestRingsAreaEdgeCases(t *testing.T) {
	if got := RingsArea(nil); got != 0 {
		t.Fatalf("无环应回 0，实际 %v", got)
	}

	// 直角三角：(0,0),(4,0),(0,3) → 面积 6
	tri := [][]Point2D{{
		{E: 0, N: 0}, {E: 4, N: 0}, {E: 0, N: 3},
	}}
	if got := RingsArea(tri); math.Abs(got-6) > 1e-9 {
		t.Fatalf("三角形面积应为 6，实际 %v", got)
	}

	// 只有两个点（退化）：面积为 0，不能 panic
	two := [][]Point2D{{{E: 0, N: 0}, {E: 1, N: 1}}}
	if got := RingsArea(two); got != 0 {
		t.Fatalf("退化环应回 0，实际 %v", got)
	}

	// 洞比外环大（数据错乱时的防御）：净面积不能是负数
	bad := [][]Point2D{
		{{E: 0, N: 0}, {E: 1, N: 0}, {E: 1, N: 1}, {E: 0, N: 1}},
		{{E: -5, N: -5}, {E: 5, N: -5}, {E: 5, N: 5}, {E: -5, N: 5}},
	}
	if got := RingsArea(bad); got != 0 {
		t.Fatalf("洞大于外环时应夹到 0（不能为负），实际 %v", got)
	}
}
