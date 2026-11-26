// surface_stats_test.go 多壳面状实体的度量。
//
// 这一组用例存在的唯一理由：SFCGAL 的 CG_Volume 对"两个互不相连的壳"直接报
// 错而不是给数字（支巷贯穿主干时就是这样），所以这块必须由我们自己量准。
// 用例覆盖的正是那几类 CG_Volume 处理不了的输入。
package geom

import (
	"errors"
	"math"
	"testing"
)

// unitBox 以原点为最小角、边长 (a,b,c) 的长方体，六个面全部朝外。
//
// 顶点编号：低面 0-3 逆时针（从 −Z 看），高面 4-7 与之对齐。
//
//	3 ------ 2        7 ------ 6
//	|        |        |        |
//	0 ------ 1        4 ------ 5
func unitBox(a, b, c float64) ([][3]float64, []SkinFace) {
	verts := [][3]float64{
		{0, 0, 0}, {a, 0, 0}, {a, b, 0}, {0, b, 0},
		{0, 0, c}, {a, 0, c}, {a, b, c}, {0, b, c},
	}
	faces := []SkinFace{
		{Ring: []uint32{0, 3, 2, 1}}, // 底面，法向 −Z
		{Ring: []uint32{4, 5, 6, 7}}, // 顶面，法向 +Z
		{Ring: []uint32{0, 1, 5, 4}}, // 前面，法向 −Y
		{Ring: []uint32{3, 7, 6, 2}}, // 后面，法向 +Y
		{Ring: []uint32{0, 4, 7, 3}}, // 左面，法向 −X
		{Ring: []uint32{1, 2, 6, 5}}, // 右面，法向 +X
	}
	return verts, faces
}

func TestMeasureSurfaceBox(t *testing.T) {
	verts, faces := unitBox(1, 2, 3)
	st, err := MeasureSurface(verts, faces)
	if err != nil {
		t.Fatalf("量长方体失败：%v", err)
	}
	if want := 6.0; math.Abs(st.Volume-want) > 1e-9 {
		t.Errorf("体积 = %.9f，期望 %.9f（1×2×3）", st.Volume, want)
	}
	if st.Shells != 1 {
		t.Errorf("壳数 = %d，期望 1", st.Shells)
	}
	if !st.Closed || st.Faces != 6 {
		t.Errorf("闭合 = %v、面数 = %d，期望 true/6", st.Closed, st.Faces)
	}
}

// TestMeasureSurfaceTwoShells 两个互不相连的长方体。
//
// 这是 CG_Volume 会直接报 "shell 0 is invalid: not connected" 的那种输入，
// 也正是支巷贯穿主干后差集结果的形态。体积必须是两块之和。
func TestMeasureSurfaceTwoShells(t *testing.T) {
	va, fa := unitBox(1, 2, 3)
	vb, fb := unitBox(2, 2, 2)
	verts := append([][3]float64{}, va...)
	faces := append([]SkinFace{}, fa...)

	offset := uint32(len(verts))
	// 把第二个长方体整体沿 X 平移 10 m，保证两块完全分离。
	for i := range vb {
		vb[i][0] += 10
		verts = append(verts, vb[i])
	}
	for _, f := range fb {
		ring := make([]uint32, len(f.Ring))
		for i, idx := range f.Ring {
			ring[i] = idx + offset
		}
		faces = append(faces, SkinFace{Ring: ring})
	}

	st, err := MeasureSurface(verts, faces)
	if err != nil {
		t.Fatalf("量双壳实体失败：%v", err)
	}
	if st.Shells != 2 {
		t.Errorf("壳数 = %d，期望 2", st.Shells)
	}
	if want := 6.0 + 8.0; math.Abs(st.Volume-want) > 1e-9 {
		t.Errorf("体积 = %.9f，期望 %.9f（6 + 8）", st.Volume, want)
	}
}

// TestMeasureSurfaceCavity 外盒里套一个**反向**内盒，代表实体被掏了个洞。
//
// 内壳朝内，有向体积为负，总和恰是"材料体积"。这条守住的是"别看到负体积就
// 以为算错了、把符号掰正"——掰正的后果是空腔被算成实心，体积偏大一倍。
func TestMeasureSurfaceCavity(t *testing.T) {
	outerV, outerF := unitBox(4, 4, 4)
	innerV, innerF := unitBox(2, 2, 2)

	verts := append([][3]float64{}, outerV...)
	faces := append([]SkinFace{}, outerF...)

	offset := uint32(len(verts))
	for i := range innerV {
		innerV[i][0] += 1
		innerV[i][1] += 1
		innerV[i][2] += 1
		verts = append(verts, innerV[i])
	}
	for _, f := range innerF {
		ring := make([]uint32, len(f.Ring))
		for i, idx := range f.Ring {
			ring[i] = idx + offset
		}
		// 反向：内腔的面必须朝里（朝空腔），绕向与外壳相反。
		for i, j := 0, len(ring)-1; i < j; i, j = i+1, j-1 {
			ring[i], ring[j] = ring[j], ring[i]
		}
		faces = append(faces, SkinFace{Ring: ring})
	}

	st, err := MeasureSurface(verts, faces)
	if err != nil {
		t.Fatalf("量带空腔实体失败：%v", err)
	}
	if st.Shells != 2 {
		t.Errorf("壳数 = %d，期望 2（外壳 + 内腔）", st.Shells)
	}
	if want := 64.0 - 8.0; math.Abs(st.Volume-want) > 1e-9 {
		t.Errorf("体积 = %.9f，期望 %.9f（4³ − 2³）", st.Volume, want)
	}
}

// TestMeasureSurfaceRejectsOpen 少一个面必须报错，而不是给个"看着正常"的体积。
func TestMeasureSurfaceRejectsOpen(t *testing.T) {
	verts, faces := unitBox(1, 1, 1)
	st, err := MeasureSurface(verts, faces[:5])
	if err == nil {
		t.Fatalf("少一个面竟然量出了体积 %.6f，必须报错", st.Volume)
	}
	if !errors.Is(err, ErrSurfaceOpen) {
		t.Errorf("错误 %v 不是 ErrSurfaceOpen", err)
	}
	if st.Closed {
		t.Error("Closed 应为 false")
	}
	if st.Shells != 1 {
		t.Errorf("壳数 = %d，期望 1（缺口不影响连通性）", st.Shells)
	}
}

func TestMeasureSurfaceRejectsEmpty(t *testing.T) {
	if _, err := MeasureSurface(nil, nil); !errors.Is(err, ErrSurfaceOpen) {
		t.Errorf("空输入应报 ErrSurfaceOpen，实得 %v", err)
	}
}

// TestMeasureSurfaceSkinResult 蒙皮产物必须被认成"单壳闭合"，体积与既有口径一致。
//
// 这条是回归护栏：如果哪天 CheckManifold 与 MeasureSurface 的边计数口径分叉，
// 蒙皮出的实体就会在出口检查/裁剪里被当成破面。
func TestMeasureSurfaceSkinResult(t *testing.T) {
	res, err := Skin(SkinInput{
		Sections: []SkinSection{
			{Station: 0, Ring: regularRing(0, 2.0, 24)},
			{Station: 10, Ring: regularRing(10, 2.0, 24)},
			{Station: 20, Ring: regularRing(20, 2.0, 24)},
		},
	})
	if err != nil {
		t.Fatalf("蒙皮失败：%v", err)
	}
	st, err := MeasureSurface(res.Vertices, res.Faces)
	if err != nil {
		t.Fatalf("量蒙皮实体失败：%v", err)
	}
	if !st.Closed || st.Shells != 1 {
		t.Errorf("闭合 = %v、壳数 = %d，期望 true/1", st.Closed, st.Shells)
	}
	if math.Abs(st.Volume-res.VolumeMesh) > 1e-9 {
		t.Errorf("体积 = %.9f，与 VolumeMesh %.9f 不一致", st.Volume, res.VolumeMesh)
	}
}
