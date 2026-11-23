package calc

import (
	"errors"
	"math"
	"strconv"
	"strings"
	"testing"
)

// ALG-20 断面轮廓生成的验收用例。
//
// 期望值全部来自《系统概要设计说明书》8.6 节 ALG-20 的算例，**不是**跑一遍
// 实现把输出抄回来——那样只能证明"代码没变过"，证明不了"算对了"。
//
//	算例 A 半圆拱 B=4.000 h₁=1.500 f=2.000 → A=12.2832、P=13.2832（±0.001）
//	算例 B 三心拱 7 点折线                    → A=9.4000（±0.001）
//	算例 C 矩形 B=3.0 H=2.8 → A=8.400、P=11.600；梯形 B=3.0 B₂=3.6 H=2.8 → A=9.240
//	算例 D 非法参数 B=13.0 / arc_segments=8 → 70009

func wantNear(t *testing.T, got, want, tol float64, what string) {
	t.Helper()
	if math.Abs(got-want) > tol {
		t.Errorf("%s = %v，期望 %v（容差 %v）", what, got, want, tol)
	}
}

// 算例 A：半圆拱的面积与周长（解析式优先落库）。
func TestTunnelSectionArcArchExampleA(t *testing.T) {
	p, err := BuildTunnelSection(TunnelSectionInput{
		SectionType: SectionArcArch,
		Width:       4.000,
		WallHeight:  1.500,
		ArchHeight:  2.000, // = B/2
	})
	if err != nil {
		t.Fatalf("生成失败：%v", err)
	}
	wantNear(t, p.Area, 12.2832, 0.001, "面积")
	wantNear(t, p.Perimeter, 13.2832, 0.001, "周长")

	// 落库值取解析式，几何值只作互校（C3：差 ≤ 0.5%）。
	if !p.AreaConsistent() {
		t.Errorf("解析面积 %v 与几何面积 %v 差 %v%%，超过 C3 的 %v%%",
			p.AnalyticArea, p.GeomArea, p.AreaDeviationPct, SectionAreaTolerancePct)
	}
	// 24 段内接多边形应该比真值小 0.2%~0.3%，不可能是 0 也不可能大。
	if p.GeomArea >= p.AnalyticArea {
		t.Errorf("几何面积 %v 不应大于解析面积 %v（内接多边形恒偏小）", p.GeomArea, p.AnalyticArea)
	}

	// C1：逆时针且闭合。
	if s := SignedArea(p.Points); s <= 0 {
		t.Errorf("点列必须逆时针（Shoelace 为正），实际 %v", s)
	}
	if len(p.Points) < 2 || dist2d(p.Points[0], p.Points[len(p.Points)-1]) > 1e-12 {
		t.Error("点列必须闭合（首末点相同）")
	}
	// 底板 V=0、拱顶 V=h₁+f=3.5。
	wantNear(t, p.MinV, 0, 1e-9, "最低点 V")
	wantNear(t, p.MaxV, 3.5, 1e-9, "最高点 V")
}

// BR-35 中心偏移：不是平移图形，而是移动坐标原点——几何整体沿 V 下移。
//
// 这一条写反（上移）会让 2000 条巷道标高系统性偏 1 m，所以三个断言必须同时成立：
// 面积不变、最低点 = -1.000、最高点 = h₁+f-1。
func TestTunnelSectionCenterOffsetBR35(t *testing.T) {
	base, err := BuildTunnelSection(TunnelSectionInput{
		SectionType: SectionArcArch, Width: 4, WallHeight: 1.5, ArchHeight: 2,
	})
	if err != nil {
		t.Fatalf("基准断面生成失败：%v", err)
	}
	off, err := BuildTunnelSection(TunnelSectionInput{
		SectionType: SectionArcArch, Width: 4, WallHeight: 1.5, ArchHeight: 2,
		CenterOffset: -1.0,
	})
	if err != nil {
		t.Fatalf("带偏移断面生成失败：%v", err)
	}

	wantNear(t, off.Area, base.Area, 1e-9, "平移后面积必须不变")
	wantNear(t, off.MinV, -1.000, 1e-3, "center_offset=-1 时底板应到 -1.000")
	wantNear(t, off.MaxV, 2.500, 1e-3, "center_offset=-1 时拱顶应到 h₁+f-1 = 2.500")

	// 反向再验一次：偏 -1 就是把每个点整体下移 1 m，不是"只挪底板"。
	for i := range base.Points {
		wantNear(t, off.Points[i][1], base.Points[i][1]-1, 1e-9,
			"第 "+strconv.Itoa(i)+" 点的 V 未整体下移 1 m")
	}
}

// 算例 B：三心拱 7 点折线。没有解析式，A 用 Shoelace。
//
// 注意设计给的点序是**顺时针**（Shoelace 为负），而 C1 要求逆时针——
// 文档自相矛盾。这里锁住"面积取绝对值 9.4000 + 输出被归一成逆时针"。
func TestTunnelSectionThreeCenterExampleB(t *testing.T) {
	// 设计原文点序（顺时针，闭合回 (-2,0)）
	pts := [][2]float64{
		{-2, 0}, {-2, 1.5}, {-1.2, 2.4}, {0, 2.8333}, {1.2, 2.4}, {2, 1.5}, {2, 0}, {-2, 0},
	}
	p, err := BuildTunnelSection(TunnelSectionInput{
		SectionType: SectionThreeCenter,
		Polyline:    pts,
	})
	if err != nil {
		t.Fatalf("三心拱生成失败：%v", err)
	}
	wantNear(t, p.Area, 9.4000, 0.001, "面积")
	if p.AnalyticArea != 0 {
		t.Errorf("三心拱不应有解析面积（设计：A 用 Shoelace），实际 %v", p.AnalyticArea)
	}
	// 输入顺时针 → 输出必须被翻成逆时针（蒙皮靠绕向判外法线）。
	if s := SignedArea(p.Points); s <= 0 {
		t.Errorf("输出必须逆时针（Shoelace 为正），实际 %v", s)
	}
	// 7 点（闭合点不算），面积 9.40 = 拱部 3.40 + 直墙 6.00。
	if p.PointCount != 7 {
		t.Errorf("点数应为 7（去掉闭合重复点），实际 %d", p.PointCount)
	}
	wantNear(t, p.Perimeter, 11.96, 0.01, "周长（折线累计）")
}

// 算例 C：矩形与梯形。
func TestTunnelSectionRectAndTrapezoidExampleC(t *testing.T) {
	rect, err := BuildTunnelSection(TunnelSectionInput{
		SectionType: SectionRect, Width: 3.0, Height: 2.8,
	})
	if err != nil {
		t.Fatalf("矩形生成失败：%v", err)
	}
	wantNear(t, rect.Area, 8.400, 1e-9, "矩形面积")
	wantNear(t, rect.Perimeter, 11.600, 1e-9, "矩形周长")
	wantNear(t, rect.GeomArea, 8.400, 1e-9, "矩形几何面积")
	if rect.AreaDeviationPct > 1e-9 {
		t.Errorf("矩形解析与几何应完全一致，偏差 %v%%", rect.AreaDeviationPct)
	}

	trap, err := BuildTunnelSection(TunnelSectionInput{
		SectionType: SectionTrapezoid, Width: 3.0, BottomWidth: 3.6, Height: 2.8,
	})
	if err != nil {
		t.Fatalf("梯形生成失败：%v", err)
	}
	wantNear(t, trap.Area, 9.240, 1e-9, "梯形面积")
	// P = B + B₂ + 2√(H² + ((B₂−B)/2)²) = 3 + 3.6 + 2√(7.84 + 0.09)
	wantP := 3.0 + 3.6 + 2*math.Sqrt(2.8*2.8+0.3*0.3)
	wantNear(t, trap.Perimeter, wantP, 1e-9, "梯形周长")
	// 底宽必须大于顶宽（梯形巷道下帮更宽），写反了侧墙就朝里斜。
	if trap.Points[1][0] <= trap.Points[2][0] {
		t.Errorf("底宽 %v 应大于顶宽 %v（点序：右下 %v，右上 %v）",
			trap.Points[1][0]*2, trap.Points[2][0]*2, trap.Points[1][0], trap.Points[2][0])
	}
}

// 算例 D：非法参数必须报 ErrSectionParam 且指出字段。
func TestTunnelSectionInvalidParamsExampleD(t *testing.T) {
	cases := []struct {
		name  string
		in    TunnelSectionInput
		field string // 错误信息里必须出现这个字段名
	}{
		{
			name:  "B=13.0 超上限",
			in:    TunnelSectionInput{SectionType: SectionArcArch, Width: 13.0, WallHeight: 1.5, ArchHeight: 6.5},
			field: "width",
		},
		{
			name:  "arcSegments=8 低于下限",
			in:    TunnelSectionInput{SectionType: SectionArcArch, Width: 4, WallHeight: 1.5, ArcSegments: 8},
			field: "arcSegments",
		},
		{
			name:  "B=0",
			in:    TunnelSectionInput{SectionType: SectionRect, Width: 0, Height: 2.8},
			field: "width",
		},
		{
			name:  "矩形 height=0",
			in:    TunnelSectionInput{SectionType: SectionRect, Width: 3, Height: 0},
			field: "height",
		},
		{
			name:  "梯形缺 bottomWidth",
			in:    TunnelSectionInput{SectionType: SectionTrapezoid, Width: 3, Height: 2.8},
			field: "bottomWidth",
		},
		{
			name:  "未知类型",
			in:    TunnelSectionInput{SectionType: "hexagon", Width: 3, Height: 2.8},
			field: "未知断面类型",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, err := BuildTunnelSection(c.in)
			if err == nil {
				t.Fatalf("应报错但成功了")
			}
			if !errors.Is(err, ErrSectionParam) {
				t.Fatalf("错误应 wrap ErrSectionParam（70009），实际 %v", err)
			}
			if !strings.Contains(err.Error(), c.field) {
				t.Errorf("错误信息应指出字段 %q，实际：%v", c.field, err)
			}
		})
	}
}

// 净宽边界：1.0 与 12.0 必须能过，跨出去必须拦。
func TestTunnelSectionWidthBoundary(t *testing.T) {
	for _, b := range []float64{SectionWidthMin, SectionWidthMax} {
		if _, err := BuildTunnelSection(TunnelSectionInput{
			SectionType: SectionRect, Width: b, Height: 2.8,
		}); err != nil {
			t.Errorf("B=%v 应合法，实际报错：%v", b, err)
		}
	}
	for _, b := range []float64{SectionWidthMin - 0.01, SectionWidthMax + 0.01} {
		if _, err := BuildTunnelSection(TunnelSectionInput{
			SectionType: SectionRect, Width: b, Height: 2.8,
		}); !errors.Is(err, ErrSectionParam) {
			t.Errorf("B=%v 应被拒（70009），实际 err=%v", b, err)
		}
	}
}

// 半圆拱 f 缺省自动取 B/2（单测要点②）。
//
// 注意算例 D 又写"arch_height=0 → 70009"：两句话在 float64 结构体里是同一个值，
// 无法区分"没传"与"传了 0"。本层按"0 = 缺省"处理；"显式传 0 要报错"必须由
// API 层在解析 params 时按"键是否存在"拦（见 docs 记录）。
func TestTunnelSectionArcHeightDefault(t *testing.T) {
	withDefault, err := BuildTunnelSection(TunnelSectionInput{
		SectionType: SectionArcArch, Width: 4, WallHeight: 1.5,
	})
	if err != nil {
		t.Fatalf("缺省拱高应成功：%v", err)
	}
	explicit, err := BuildTunnelSection(TunnelSectionInput{
		SectionType: SectionArcArch, Width: 4, WallHeight: 1.5, ArchHeight: 2,
	})
	if err != nil {
		t.Fatalf("显式拱高应成功：%v", err)
	}
	wantNear(t, withDefault.Area, explicit.Area, 1e-9, "缺省 f=B/2 与显式 f=2 应同面积")

	// 扁拱 / 高拱不支持参数化生成（面积公式不同，硬算会偏）。
	if _, err := BuildTunnelSection(TunnelSectionInput{
		SectionType: SectionArcArch, Width: 4, WallHeight: 1.5, ArchHeight: 1.0,
	}); !errors.Is(err, ErrSectionParam) {
		t.Errorf("f ≠ B/2 应拒绝参数化生成，实际 err=%v", err)
	}
}

// 三心拱 / 四心拱 / 五心拱：没有通用构造规则时**必须明确拒绝**，不许猜。
//
// 猜一个经验系数的代价：三心拱按半圆拱算面积差 23%（9.40 vs 12.28），
// 工程量虚增 30%，而界面上看不出任何异常。
func TestTunnelSectionUnsupportedArchNeedsPolyline(t *testing.T) {
	for _, tp := range []string{SectionThreeCenter, SectionFourCenter, SectionFiveCenter} {
		_, err := BuildTunnelSection(TunnelSectionInput{
			SectionType: tp, Width: 4, WallHeight: 1.5, ArchHeight: 1.3333,
		})
		if !errors.Is(err, ErrSectionParam) {
			t.Fatalf("%s 无点列时应报 70009，实际 err=%v", tp, err)
		}
		if !strings.Contains(err.Error(), "点列") {
			t.Errorf("%s 的报错应提示改用点列，实际：%v", tp, err)
		}
	}
}

// 实测断面：未闭合必须报 70001（而不是硬算出一个面积）。
func TestTunnelSectionPolylineNotClosed(t *testing.T) {
	open := [][2]float64{{-2, 0}, {2, 0}, {2, 2.8}, {-2, 2.8}} // 缺闭合点
	_, err := BuildTunnelSection(TunnelSectionInput{
		SectionType: SectionRect, Polyline: open,
	})
	if !errors.Is(err, ErrSectionNotClosed) {
		t.Fatalf("未闭合应报 70001（ErrSectionNotClosed），实际 err=%v", err)
	}
	// 报错要给出差多远，否则用户不知道该补哪个点。
	if !strings.Contains(err.Error(), "m") {
		t.Errorf("报错应带上首末点距离，实际：%v", err)
	}

	// 补上闭合点就应通过，且面积与参数化矩形一致。
	closed := append(open, open[0])
	p, err := BuildTunnelSection(TunnelSectionInput{SectionType: SectionRect, Polyline: closed})
	if err != nil {
		t.Fatalf("闭合后应成功：%v", err)
	}
	wantNear(t, p.Area, 11.2, 1e-9, "实测矩形面积")
}

// 顺时针输入一律归一成逆时针，面积不变（C1）。
func TestTunnelSectionNormalizesClockwise(t *testing.T) {
	cw := [][2]float64{{-1.5, 0}, {-1.5, 2.8}, {1.5, 2.8}, {1.5, 0}, {-1.5, 0}}
	p, err := BuildTunnelSection(TunnelSectionInput{SectionType: SectionRect, Polyline: cw})
	if err != nil {
		t.Fatalf("生成失败：%v", err)
	}
	if s := SignedArea(p.Points); s <= 0 {
		t.Errorf("应归一成逆时针，实际 Shoelace=%v", s)
	}
	wantNear(t, p.Area, 8.4, 1e-9, "面积不应因朝向改变")
}

// 相邻重复点必须去掉：重复点产生零长度边，蒙皮时会生成退化三角形、法线 NaN。
func TestTunnelSectionDedupesRepeatedPoints(t *testing.T) {
	dup := [][2]float64{{-1.5, 0}, {-1.5, 0}, {1.5, 0}, {1.5, 2.8}, {1.5, 2.8}, {-1.5, 2.8}, {-1.5, 0}}
	p, err := BuildTunnelSection(TunnelSectionInput{SectionType: SectionRect, Polyline: dup})
	if err != nil {
		t.Fatalf("生成失败：%v", err)
	}
	if p.PointCount != 4 {
		t.Errorf("去重后应为 4 点，实际 %d", p.PointCount)
	}
	wantNear(t, p.Area, 8.4, 1e-9, "面积")
}

// C2 说 arcSegments ≥ 12，C3 说解析/几何差 ≤ 0.5%——两条在低段数上冲突。
//
// 这条用例把这个冲突变成可查的事实：12 段确实过不了 C3，所以缺省取 24，
// 而 SegmentsForAreaTolerance 给界面一个"要满足 C3 至少用多少段"的答案。
func TestTunnelSectionSegmentCountVsAreaTolerance(t *testing.T) {
	p12, err := BuildTunnelSection(TunnelSectionInput{
		SectionType: SectionArcArch, Width: 4, WallHeight: 1.5, ArcSegments: 12,
	})
	if err != nil {
		t.Fatalf("12 段是 C2 允许值，不应报错：%v", err)
	}
	if p12.AreaConsistent() {
		t.Errorf("12 段的面积偏差 %v%% 应在 0.5%% 之外（说明内接多边形误差被忽略了）",
			p12.AreaDeviationPct)
	}

	for _, tp := range []string{SectionArcArch, SectionCircle} {
		base := TunnelSectionInput{SectionType: tp, Width: 4, WallHeight: 1.5}
		n := SegmentsForAreaTolerance(base, SectionAreaTolerancePct)
		if n < SectionArcSegmentsMin {
			t.Fatalf("%s 找不到满足 0.5%% 的段数", tp)
		}
		// 该段数必须真的达标，而少一段必须不达标（否则就不是"最小段数"）。
		ok, err := BuildTunnelSection(TunnelSectionInput{
			SectionType: tp, Width: 4, WallHeight: 1.5, ArcSegments: n,
		})
		if err != nil {
			t.Fatalf("%s 段数 %d 生成失败：%v", tp, n, err)
		}
		if !ok.AreaConsistent() {
			t.Errorf("%s 段数 %d 偏差 %v%% 仍超 0.5%%", tp, n, ok.AreaDeviationPct)
		}
		bad, err := BuildTunnelSection(TunnelSectionInput{
			SectionType: tp, Width: 4, WallHeight: 1.5, ArcSegments: n - 1,
		})
		if err != nil {
			t.Fatalf("%s 段数 %d 生成失败：%v", tp, n-1, err)
		}
		if bad.AreaConsistent() {
			t.Errorf("%s 段数 %d 已达标，说明 %d 不是最小段数", tp, n-1, n)
		}
	}
}

// 设计别名与 DDL 取值必须互通（设计表 T449 写 arch_regular/arch_three_center，
// 而 ck_tsection_type 是 arc_arch/three_center_arch）。
func TestNormalizeSectionType(t *testing.T) {
	cases := map[string]string{
		"arch_regular":      SectionArcArch,
		"arch_three_center": SectionThreeCenter,
		"arc_arch":          SectionArcArch,
		"three_center_arch": SectionThreeCenter,
		"rect":              SectionRect,
		"trapezoid":         SectionTrapezoid,
		"circle":            SectionCircle,
		"unknown":           "unknown",
	}
	for in, want := range cases {
		if got := NormalizeSectionType(in); got != want {
			t.Errorf("NormalizeSectionType(%q) = %q，期望 %q", in, got, want)
		}
	}
	// 别名要真的能走通生成，而不是只做字符串映射。
	p, err := BuildTunnelSection(TunnelSectionInput{
		SectionType: "arch_regular", Width: 4, WallHeight: 1.5, ArchHeight: 2,
	})
	if err != nil {
		t.Fatalf("设计别名 arch_regular 应能生成：%v", err)
	}
	wantNear(t, p.Area, 12.2832, 0.001, "别名生成的面积")
	if p.SectionType != SectionArcArch {
		t.Errorf("结果里的类型应归一成 DDL 取值，实际 %q", p.SectionType)
	}
}

// 圆形断面：A=πB²/4、P=πB，原点在圆心。
func TestTunnelSectionCircle(t *testing.T) {
	p, err := BuildTunnelSection(TunnelSectionInput{SectionType: SectionCircle, Width: 3})
	if err != nil {
		t.Fatalf("圆形生成失败：%v", err)
	}
	wantNear(t, p.Area, math.Pi*9/4, 1e-9, "圆形面积")
	wantNear(t, p.Perimeter, math.Pi*3, 1e-9, "圆形周长")
	// 圆心为原点 → 关于 (0,0) 对称。
	wantNear(t, p.MinV, -1.5, 0.01, "圆最低点")
	wantNear(t, p.MaxV, 1.5, 0.01, "圆最高点")
}
