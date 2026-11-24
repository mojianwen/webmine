package calc

import (
	"errors"
	"math"
	"testing"
)

// findNear 判断 pts 里是否存在与 target 相距 ≤ tol 的点。
func findNear(pts [][2]float64, target [2]float64, tol float64) bool {
	for _, p := range pts {
		if math.Hypot(p[0]-target[0], p[1]-target[1]) <= tol {
			return true
		}
	}
	return false
}

// 三心拱 2 点内插：拱顶 + 拱腰，必须过这两个实测点，且拱腰升高要能反查回来。
func TestInterpolateArchPassesThroughKeyPoints(t *testing.T) {
	b, h1 := 4.0, 1.5
	// 现场量的两个点：拱顶（U=0，高 2.8333）、右拱腰（U=B/4=1，高 2.4）。
	// 镜像后左拱腰自动补 (−1, 2.4)。
	in := InterpolateArchInput{
		Width:      b,
		WallHeight: h1,
		KeyPoints:  [][2]float64{{0, 2.8333}, {1, 2.4}},
		Samples:    12,
	}
	got, err := InterpolateArch(in)
	if err != nil {
		t.Fatalf("InterpolateArch 失败：%v", err)
	}
	if !got.Mirrored {
		t.Fatalf("只给单侧点时应镜像补全，Mirrored=false")
	}
	pts := got.Section.Points

	// ① 过点性：三个特征点必须原样出现在轮廓上（Hermite 在段端点精确过点）。
	for _, kp := range [][2]float64{{0, 2.8333}, {1, 2.4}, {-1, 2.4}} {
		if !findNear(pts, kp, 1e-9) {
			t.Errorf("轮廓未经过实测点 (%v, %v)", kp[0], kp[1])
		}
	}
	// ② 拱顶必须是最高点（切线水平这条约束的直接后果）。
	if math.Abs(got.Section.MaxV-2.8333) > 1e-3 {
		t.Errorf("MaxV = %v，期望 2.8333", got.Section.MaxV)
	}
	// ③ 拱腰升高反查：U=B/4 处的轮廓升高应等于实测的 0.9。
	if math.Abs(got.HaunchRise-0.9) > 1e-6 {
		t.Errorf("HaunchRise = %v，期望 0.9", got.HaunchRise)
	}
	// ④ 拱脚落在 ±B/2、高程 h1，且与直墙竖直相接。
	if !findNear(pts, [2]float64{2, h1}, 1e-9) || !findNear(pts, [2]float64{-2, h1}, 1e-9) {
		t.Errorf("轮廓未包含左右拱脚 (±2, 1.5)")
	}
	// ⑤ 逆时针 + 闭合。
	if SignedArea(pts) <= 0 {
		t.Errorf("轮廓应为逆时针（Shoelace > 0），实际 %v", SignedArea(pts))
	}
	if math.Hypot(pts[0][0]-pts[len(pts)-1][0], pts[0][1]-pts[len(pts)-1][1]) > 1e-12 {
		t.Errorf("轮廓未闭合：首点 %v，末点 %v", pts[0], pts[len(pts)-1])
	}
	// ⑥ 面积介于"三角形下界"与"矩形上界"之间。
	//    三角形 ½·B·f = 2.667，矩形 B·f = 5.333，加直墙 6.0。
	if got.Section.Area < 6.0+2.667 || got.Section.Area > 6.0+5.333 {
		t.Errorf("面积 %v 超出合理区间 [8.667, 11.333]：拱部形状异常", got.Section.Area)
	}
}

// 中心偏移只平移不改面积（BR-35：移动坐标原点）。
func TestInterpolateArchCenterOffsetShiftsOnly(t *testing.T) {
	base := InterpolateArchInput{
		Width: 4, WallHeight: 1.5,
		KeyPoints: [][2]float64{{0, 2.8333}, {1, 2.4}}, Samples: 12,
	}
	a, err := InterpolateArch(base)
	if err != nil {
		t.Fatalf("基准算例失败：%v", err)
	}
	base.CenterOffset = -1
	b, err := InterpolateArch(base)
	if err != nil {
		t.Fatalf("带偏移算例失败：%v", err)
	}
	if math.Abs(a.Section.Area-b.Section.Area) > 1e-9 {
		t.Errorf("中心偏移改变了面积：%v → %v", a.Section.Area, b.Section.Area)
	}
	if math.Abs(b.Section.MinV-(-1)) > 1e-9 {
		t.Errorf("底板 V 应为 −1.000，实际 %v", b.Section.MinV)
	}
	if math.Abs(b.Section.MaxV-1.8333) > 1e-3 {
		t.Errorf("拱顶 V 应为 1.8333（2.8333−1），实际 %v", b.Section.MaxV)
	}
}

// 两侧都实测时不做镜像，且允许左右不等高（偏帮）。
func TestInterpolateArchAsymmetric(t *testing.T) {
	got, err := InterpolateArch(InterpolateArchInput{
		Width: 4, WallHeight: 1.5,
		KeyPoints: [][2]float64{{-1, 2.3}, {1, 2.5}}, // 右高左低，偏帮
		Samples:   10,
	})
	if err != nil {
		t.Fatalf("不对称算例失败：%v", err)
	}
	if got.Mirrored {
		t.Errorf("两侧都给了点，不应镜像")
	}
	// 顶点应偏向高的一侧（U>0 处更高）。
	right := riseAt(got.Section, 0.5)
	left := riseAt(got.Section, -0.5)
	if right <= left {
		t.Errorf("偏帮断面右侧应更高：U=0.5 → %v，U=−0.5 → %v", right, left)
	}
}

// 参数与几何校验：该报 70009 的都要报，而不是硬生成一个错断面。
func TestInterpolateArchRejects(t *testing.T) {
	cases := []struct {
		name string
		in   InterpolateArchInput
		want error
	}{
		{
			name: "实测点超出净宽",
			in: InterpolateArchInput{Width: 4, WallHeight: 1.5,
				KeyPoints: [][2]float64{{2.5, 2.4}}},
			want: ErrArchKeyPoints,
		},
		{
			name: "实测点不高于拱脚",
			in: InterpolateArchInput{Width: 4, WallHeight: 1.5,
				KeyPoints: [][2]float64{{1, 1.5}}},
			want: ErrArchKeyPoints,
		},
		{
			name: "点数超上限",
			in: InterpolateArchInput{Width: 4, WallHeight: 1.5,
				KeyPoints: [][2]float64{{0, 2}, {0.1, 2}, {0.2, 2}, {0.3, 2}, {0.4, 2}, {0.5, 2}, {0.6, 2}, {0.7, 2}, {0.8, 2}}},
			want: ErrArchKeyPoints,
		},
		{
			name: "净宽越界",
			in: InterpolateArchInput{Width: 13, WallHeight: 1.5,
				KeyPoints: [][2]float64{{0, 2.4}}},
			want: ErrSectionParam,
		},
		{
			name: "细分数过少",
			in: InterpolateArchInput{Width: 4, WallHeight: 1.5,
				KeyPoints: [][2]float64{{0, 2.4}}, Samples: 2},
			want: ErrSectionParam,
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, err := InterpolateArch(c.in)
			if err == nil {
				t.Fatalf("期望报错，实际成功")
			}
			if !errors.Is(err, c.want) {
				t.Errorf("错误类型不对：%v（期望 wrap %v）", err, c.want)
			}
			if !errors.Is(err, ErrSectionParam) {
				t.Errorf("所有拱部点错误都应能 Is 到 ErrSectionParam（service 靠它翻 70009）：%v", err)
			}
		})
	}
}

// 只给拱顶点时也能生成，但必须带告警（形状全靠插值，精度最低）。
func TestInterpolateArchCrownOnlyWarns(t *testing.T) {
	got, err := InterpolateArch(InterpolateArchInput{
		Width: 4, WallHeight: 1.5,
		KeyPoints: [][2]float64{{0, 2.8}},
	})
	if err != nil {
		t.Fatalf("只给拱顶点应能生成：%v", err)
	}
	if len(got.Warnings) == 0 {
		t.Errorf("只给拱顶点必须告警，实际无提示")
	}
	if math.Abs(got.Section.MaxV-2.8) > 1e-3 {
		t.Errorf("MaxV = %v，期望 2.8", got.Section.MaxV)
	}
}
