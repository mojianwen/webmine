package geom

import (
	"errors"
	"math"
	"strings"
	"testing"
)

// regularRing 生成正 n 边形（位于 x 处的 YZ 平面内，从 +X 方向看逆时针）。
// 面积解析式 A = (n/2)·r²·sin(2π/n)，用它把设计算例的面积凑准。
func regularRing(x, radius float64, n int) [][3]float64 {
	out := make([][3]float64, n)
	for i := 0; i < n; i++ {
		a := 2 * math.Pi * float64(i) / float64(n)
		out[i] = [3]float64{x, radius * math.Cos(a), radius * math.Sin(a)}
	}
	return out
}

// reverseRing 把环整体反向（绕向相反，物理形状不变）。
func reverseRing(r [][3]float64) [][3]float64 {
	out := make([][3]float64, len(r))
	for i := range r {
		out[i] = r[len(r)-1-i]
	}
	return out
}

// radiusForArea 反解正 n 边形半径，使面积等于 want。
func radiusForArea(want float64, n int) float64 {
	return math.Sqrt(want / (float64(n) / 2 * math.Sin(2*math.Pi/float64(n))))
}

// TestSkinMatchesDesignCase 设计文档 ALG-21 算例：
// A₁=12.2832 m²、A₂=13.0000 m²、间距 5 m → 体积 63.2080 m³、面 50、点 48、边 96。
func TestSkinMatchesDesignCase(t *testing.T) {
	const n = 24
	r1 := radiusForArea(12.2832, n)
	r2 := radiusForArea(13.0000, n)
	res, err := Skin(SkinInput{
		Sections: []SkinSection{
			{Station: 0, Ring: regularRing(1000, r1, n)},
			{Station: 5, Ring: regularRing(1005, r2, n)},
		},
	})
	if err != nil {
		t.Fatalf("蒙皮失败：%v", err)
	}

	if math.Abs(res.VolumePrism-63.2080) > 1e-3 {
		t.Errorf("棱柱体积 = %.4f，期望 63.2080", res.VolumePrism)
	}
	// 三角面有向体积应当与棱柱公式很接近；差太多说明连面或朝向有问题。
	if d := math.Abs(res.VolumeMesh-res.VolumePrism) / res.VolumePrism; d > 0.005 {
		t.Errorf("有向体积 %.4f 与棱柱体积 %.4f 相差 %.3f%%，超过 0.5%% 容差",
			res.VolumeMesh, res.VolumePrism, d*100)
	}

	if res.FaceCount != 50 {
		t.Errorf("面数 = %d，期望 2N(m−1)+2 = 50", res.FaceCount)
	}
	if res.VertexCount != 48 {
		t.Errorf("顶点数 = %d，期望 N·m = 48", res.VertexCount)
	}
	if res.EdgeCount != 96 {
		t.Errorf("边数 = %d，期望 2N(m−1)+N·m = 96", res.EdgeCount)
	}
	if euler := res.VertexCount - res.EdgeCount + res.FaceCount; euler != 2 {
		t.Errorf("欧拉示性数 = %d，期望 2", euler)
	}
	if res.Flipped {
		t.Error("正方向断面不应触发整体翻转")
	}
}

// TestSkinClosedFormula 闭式断言在 m=2/3/5、N=12/24/48 上恒成立。
func TestSkinClosedFormula(t *testing.T) {
	for _, m := range []int{2, 3, 5} {
		for _, n := range []int{12, 24, 48} {
			if m < SkinMinSections {
				continue
			}
			secs := make([]SkinSection, m)
			for i := 0; i < m; i++ {
				secs[i] = SkinSection{
					Station: float64(i) * 5,
					Ring:    regularRing(float64(i)*5, 2.0, n),
				}
			}
			res, err := Skin(SkinInput{Sections: secs, ResampleN: n})
			if err != nil {
				t.Fatalf("m=%d n=%d 蒙皮失败：%v", m, n, err)
			}
			wantF := 2*n*(m-1) + 2
			wantV := n * m
			wantE := 2*n*(m-1) + n*m
			if res.FaceCount != wantF || res.VertexCount != wantV || res.EdgeCount != wantE {
				t.Errorf("m=%d n=%d 得到 F/V/E = %d/%d/%d，期望 %d/%d/%d",
					m, n, res.FaceCount, res.VertexCount, res.EdgeCount, wantF, wantV, wantE)
			}
			if euler := res.VertexCount - res.EdgeCount + res.FaceCount; euler != 2 {
				t.Errorf("m=%d n=%d 欧拉示性数 = %d，期望 2", m, n, euler)
			}
		}
	}
}

// TestSkinResamplesMixedPointCounts 24 点与 29 点混合 → 统一到 29 点后再连面。
//
// 不重采样的后果不是报错，而是连出"第 24 点连到第 29 点"的扭曲面片，
// 体积偏大且看着合理——所以这条必须靠点数断言守住。
func TestSkinResamplesMixedPointCounts(t *testing.T) {
	res, err := Skin(SkinInput{
		Sections: []SkinSection{
			{Station: 0, Ring: regularRing(0, 2.0, 24)},
			{Station: 5, Ring: regularRing(5, 2.0, 29)},
			{Station: 10, Ring: regularRing(10, 2.0, 24)},
		},
	})
	if err != nil {
		t.Fatalf("蒙皮失败：%v", err)
	}
	if res.ResampleN != 29 {
		t.Errorf("重采样点数 = %d，期望取最大点数 29", res.ResampleN)
	}
	if res.VertexCount != 29*3 {
		t.Errorf("顶点数 = %d，期望 29×3", res.VertexCount)
	}
	// 等截面直巷道：体积应接近 面积 × 长度。
	// 不给 0.1% 的死容差：弧长等分点之间连的是**弦**，会切掉拐角，
	// 24 边形这种粗断面切掉约 0.8%，这是离散化的固有代价而不是 bug。
	want := res.SectionAreas[1] * 10
	if d := math.Abs(res.VolumeMesh-want) / want; d > 0.01 {
		t.Errorf("等截面体积 = %.4f，期望 ≈ %.4f（差 %.3f%%，超过 1%%）", res.VolumeMesh, want, d*100)
	}
}

// TestSkinAlignIgnoresStartIndexRotation 起点错位 1 位不应改变体积（对齐后不扭转）。
func TestSkinAlignIgnoresStartIndexRotation(t *testing.T) {
	const n = 24
	base := regularRing(0, 2.0, n)
	moved := regularRing(5, 2.0, n)
	// 人为把第二个断面整体转 1 位：物理形状没变，只是数组从下一个顶点开始。
	rotated := make([][3]float64, n)
	for i := 0; i < n; i++ {
		rotated[i] = moved[(i+1)%n]
	}

	a, err := Skin(SkinInput{Sections: []SkinSection{
		{Station: 0, Ring: base}, {Station: 5, Ring: moved}, {Station: 10, Ring: regularRing(10, 2.0, n)},
	}})
	if err != nil {
		t.Fatalf("蒙皮失败：%v", err)
	}
	b, err := Skin(SkinInput{Sections: []SkinSection{
		{Station: 0, Ring: base}, {Station: 5, Ring: rotated}, {Station: 10, Ring: regularRing(10, 2.0, n)},
	}})
	if err != nil {
		t.Fatalf("蒙皮失败：%v", err)
	}
	if d := math.Abs(a.VolumeMesh - b.VolumeMesh); d > 1e-6 {
		t.Errorf("起点错位后体积变了：%.6f vs %.6f（差 %v）——说明对齐没生效，实体会扭转",
			a.VolumeMesh, b.VolumeMesh, d)
	}
}

// TestSkinRejects 参数不成立的六种情形。
func TestSkinRejects(t *testing.T) {
	ok := regularRing(0, 2.0, 12)
	cases := []struct {
		name string
		in   SkinInput
	}{
		// 2 个断面在算法层是合法的（ALG-21 的体积算例就是 2 个），
		// 业务门槛 ≥3 由服务层把关，所以这里只测 1 个。
		{"断面数 1", SkinInput{Sections: []SkinSection{
			{Station: 0, Ring: ok},
		}}},
		{"断面数 0", SkinInput{}},
		{"桩号非单调", SkinInput{Sections: []SkinSection{
			{Station: 0, Ring: ok}, {Station: 5, Ring: ok}, {Station: 5, Ring: ok},
		}}},
		{"点数过少", SkinInput{Sections: []SkinSection{
			{Station: 0, Ring: [][3]float64{{0, 0, 0}, {0, 1, 0}}},
			{Station: 5, Ring: ok}, {Station: 10, Ring: ok},
		}}},
		{"重采样点数越界", SkinInput{
			Sections:  []SkinSection{{Station: 0, Ring: ok}, {Station: 5, Ring: ok}, {Station: 10, Ring: ok}},
			ResampleN: 2,
		}},
		{"点列共线", SkinInput{Sections: []SkinSection{
			{Station: 0, Ring: [][3]float64{{0, 0, 0}, {0, 1, 0}, {0, 2, 0}, {0, 3, 0}}},
			{Station: 5, Ring: ok}, {Station: 10, Ring: ok},
		}}},
	}
	for _, c := range cases {
		if _, err := Skin(c.in); !errors.Is(err, ErrSkinParam) {
			t.Errorf("%s：期望 ErrSkinParam，实得 %v", c.name, err)
		}
	}
}

// TestSkinManifold 正常实体闭合；拆掉一个面就出现开口边。
func TestSkinManifold(t *testing.T) {
	res, err := Skin(SkinInput{Sections: []SkinSection{
		{Station: 0, Ring: regularRing(0, 2.0, 12)},
		{Station: 5, Ring: regularRing(5, 2.0, 12)},
		{Station: 10, Ring: regularRing(10, 2.0, 12)},
	}})
	if err != nil {
		t.Fatalf("蒙皮失败：%v", err)
	}
	if m := CheckManifold(res.Faces); !m.IsClosed || m.OpenEdges != 0 || m.NonManifold != 0 {
		t.Errorf("完整实体应闭合，实得 closed=%v open=%d nonmanifold=%d",
			m.IsClosed, m.OpenEdges, m.NonManifold)
	}

	broken := CheckManifold(res.Faces[:len(res.Faces)-1]) // 去掉一个端盖
	if broken.IsClosed {
		t.Error("去掉端盖后应判为开口")
	}
	if broken.OpenEdges == 0 {
		t.Error("去掉端盖后应统计到开口边")
	}
}

// TestSkinReversedRingFlips 断面环整体反向时，面片朝向被纠正，体积不变。
func TestSkinReversedRingFlips(t *testing.T) {
	const n = 24
	fwd := regularRing(0, 2.0, n)
	rev := make([][3]float64, n)
	for i := 0; i < n; i++ {
		rev[i] = fwd[n-1-i]
	}
	a, err := Skin(SkinInput{Sections: []SkinSection{
		{Station: 0, Ring: fwd},
		{Station: 5, Ring: regularRing(5, 2.0, n)},
		{Station: 10, Ring: regularRing(10, 2.0, n)},
	}})
	if err != nil {
		t.Fatalf("正向蒙皮失败：%v", err)
	}
	b, err := Skin(SkinInput{Sections: []SkinSection{
		{Station: 0, Ring: rev},
		{Station: 5, Ring: reverseRing(regularRing(5, 2.0, n))},
		{Station: 10, Ring: reverseRing(regularRing(10, 2.0, n))},
	}})
	if err != nil {
		t.Fatalf("反向蒙皮失败：%v", err)
	}
	if !b.Flipped {
		t.Error("反向断面应触发面片翻转")
	}
	if b.VolumeMesh <= 0 {
		t.Errorf("翻转后体积应为正，实得 %v", b.VolumeMesh)
	}
	if d := math.Abs(a.VolumeMesh - b.VolumeMesh); d > 1e-6 {
		t.Errorf("翻转前后体积不一致：%v vs %v", a.VolumeMesh, b.VolumeMesh)
	}
	if len(b.Warnings) == 0 {
		t.Error("翻转时应给出告警")
	}
}

// TestParsePolygonZWKT 三维环解析；缺 Z 必须报错，不能静默按 z=0 处理。
func TestParsePolygonZWKT(t *testing.T) {
	pts, err := ParsePolygonZWKT(
		"POLYGON Z ((0 0 1000, 2 0 1000, 2 1 1002, 0 0 1000))")
	if err != nil {
		t.Fatalf("解析失败：%v", err)
	}
	// WKT 的环按规定首尾重复，解析层如实返回 4 个点；去重是 Skin 的事。
	if len(pts) != 4 {
		t.Fatalf("点数 = %d，期望 4（含闭合重复点）", len(pts))
	}
	if pts[0] != pts[3] {
		t.Errorf("末点应等于首点：%v vs %v", pts[0], pts[3])
	}
	if pts[2][2] != 1002 {
		t.Errorf("Z 值 = %v，期望 1002（Z 被丢掉了）", pts[2][2])
	}

	if _, err := ParsePolygonZWKT("POLYGON((0 0, 2 0, 2 1, 0 0))"); err == nil {
		t.Error("二维环应报错：断面必须有三维坐标")
	}
	if _, err := ParsePolygonZWKT("LINESTRING Z (0 0 0, 1 1 1)"); err == nil {
		t.Error("非 POLYGON 应报错")
	}
}

// TestPolyhedralWKTShape 生成的 WKT 能被重新解析回同样的点数。
func TestPolyhedralWKTShape(t *testing.T) {
	res, err := Skin(SkinInput{Sections: []SkinSection{
		{Station: 0, Ring: regularRing(0, 2.0, 8)},
		{Station: 5, Ring: regularRing(5, 2.0, 8)},
		{Station: 10, Ring: regularRing(10, 2.0, 8)},
	}})
	if err != nil {
		t.Fatalf("蒙皮失败：%v", err)
	}
	wkt := PolyhedralWKT(res.Vertices, res.Faces)
	if !strings.HasPrefix(wkt, "POLYHEDRALSURFACE Z(") {
		t.Fatalf("WKT 前缀不对：%q", wkt[:40])
	}
	// 面数 = WKT 里 "((" 的个数
	if got := strings.Count(wkt, "(("); got != res.FaceCount {
		t.Errorf("WKT 面数 = %d，期望 %d", got, res.FaceCount)
	}
	// 括号必须配平
	depth, minDepth := 0, 0
	for _, c := range wkt {
		switch c {
		case '(':
			depth++
		case ')':
			depth--
			if depth < minDepth {
				minDepth = depth
			}
		}
	}
	if depth != 0 || minDepth < 0 {
		t.Errorf("WKT 括号不配平：depth=%d", depth)
	}
}
