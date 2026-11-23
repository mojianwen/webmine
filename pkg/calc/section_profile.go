// section_profile.go 断面轮廓生成（ALG-20，M5 井下测量）。
//
// 依据《webMine 系统概要设计说明书》：
//   - 8.6 ALG-20 断面轮廓生成（四类型 + 中心偏移），BR-34 / BR-35，F-E04
//   - 错误码 70001（断面未闭合）、70009（参数非法）
//   - 5.7 表 70 sur_tunnel_section
//
// 与 section.go 的关系：那个文件是 ALG-12 断面法**储量**体积，本文件是 ALG-20
// 巷道**断面轮廓**生成。两者都叫 section，但一个算矿体、一个算巷道，互不相干。
//
// 三条最容易实现错、也最贵的地方：
//
//	① center_offset 不是"平移图形"而是"移动坐标原点"（BR-35）。
//	   center_offset = -1 表示中线在底板以上 1m，即底板 V = -1、拱顶 V = h₁+f-1，
//	   等价于把几何**下移** 1m。写成上移会让整条巷道标高系统性偏 1m——
//	   2000 条巷道一起偏，直到验收才发现。所以这里固定 V' = V + center_offset，
//	   并单测断言 minV = -1 / maxV = h₁+f-1 / 面积不变。
//
//	② 设计正文说"统一从左下角起、逆时针"，但它给的三心拱 7 点算例本身是**顺时针**
//	   （Shoelace 为负，面积 9.4000 不受影响）。C1 与单测要点④ 都以"逆时针、
//	   Shoelace 为正"为准，故本实现一律输出逆时针；实测断面传入的折线会被
//	   归一化到逆时针（面积不变）。这处矛盾已在文档与测试里注明，等设计侧勘误。
//
//	③ 解析面积与几何面积必须互为校验（C3），但不是所有类型都有解析式。
//	   三心拱 A 只能 Shoelace；曲线拱的几何面积是**内接多边形**，天然偏小，
//	   arc_segments 越小偏得越多——见 SegmentsForAreaTolerance 的说明。
package calc

import (
	"errors"
	"fmt"
	"math"
)

// ===== 断面类型（与 ck_tsection_type 逐字对齐）=====

const (
	// SectionArcArch 规则(半圆)拱：直墙 + 半圆拱顶。设计别名 arch_regular。
	SectionArcArch = "arc_arch"
	// SectionThreeCenter 三心拱。设计别名 arch_three_center。
	SectionThreeCenter = "three_center_arch"
	// SectionFourCenter 四心拱。DDL 允许，但设计只给了三心拱的算例，构造规则待确认。
	SectionFourCenter = "four_center_arch"
	// SectionFiveCenter 五心拱。同上。
	SectionFiveCenter = "five_center_arch"
	// SectionCircle 圆形断面（圆心为原点，B 即直径）。
	SectionCircle = "circle"
	// SectionTrapezoid 梯形：顶宽 B、底宽 B₂、全高 H。
	SectionTrapezoid = "trapezoid"
	// SectionRect 矩形：宽 B、全高 H。
	SectionRect = "rect"
)

// sectionTypeAliases 设计文档表 T449 用的类型名与 DDL 取值不一致，这里显式对齐。
//
// 设计写 arch_regular / arch_three_center / rect / trapezoid，
// 而 0006 迁移的 ck_tsection_type 是 arc_arch / three_center_arch / ...。
// 落库以 DDL 为准（列已经建好），但接口与导入文件里两种写法都得认——
// 否则用户按设计表填的 "arch_regular" 会被判成"未知断面类型"。
var sectionTypeAliases = map[string]string{
	"arch_regular":      SectionArcArch,
	"arch_three_center": SectionThreeCenter,
	"arch_four_center":  SectionFourCenter,
	"arch_five_center":  SectionFiveCenter,
	"rectangle":         SectionRect,
	"trapezoid_":        SectionTrapezoid, // 防"多打一个下划线"这类手误
}

// NormalizeSectionType 把设计写法 / 大小写差异归一成 DDL 取值。
func NormalizeSectionType(t string) string {
	if v, ok := sectionTypeAliases[t]; ok {
		return v
	}
	return t
}

// ===== 参数边界（ALG-20 步骤 1 与算例 D）=====

const (
	// SectionWidthMin / SectionWidthMax 断面净宽允许范围（算例 D：B=13.0 → 70009）。
	SectionWidthMin = 1.0
	SectionWidthMax = 12.0
	// SectionArcSegmentsMin 曲线拱最小分段数（C2）。低于 12 目视有棱角。
	SectionArcSegmentsMin = 12
	// SectionArcSegmentsMax 上限只为防呆：再多也不会更准，只会把点列撑爆。
	SectionArcSegmentsMax = 180
	// SectionDefaultArcSegments 缺省分段数。
	//
	// 取 24 而不是 12：C3 要求解析面积与几何面积差 ≤ 0.5%，而内接多边形
	// 面积恒偏小，24 段时半圆拱差 0.28%（合格），12 段时 1.14%（不合格）。
	// 也就是说 C2 的 12 只是"目视下限"，要满足 C3 实际得 ≥ 18。
	SectionDefaultArcSegments = 24
	// SectionDefaultArcSegmentsCircle 圆形断面的缺省分段数。
	//
	// 圆形要整圈分摊误差：24 段时面积差 1.14%、40 段才降到 0.42%。
	// 半径越大越明显，所以圆形单独给 40。
	SectionDefaultArcSegmentsCircle = 40
	// SectionAreaTolerancePct 解析面积与几何面积的允许偏差（C3）。
	SectionAreaTolerancePct = 0.5
	// SectionClosedTol 折线闭合判定容差（m）。1mm 够用：实测点给到毫米。
	SectionClosedTol = 1e-3
)

// ===== 错误（由 service 层翻译成 errs.CodeSectionOpen2 / CodeSectionParam）=====

var (
	// ErrSectionNotClosed 对应 70001：实测断面轮廓未闭合。
	ErrSectionNotClosed = errors.New("断面轮廓未闭合")
	// ErrSectionParam 对应 70009：断面参数非法（信息里必须指出是哪个字段）。
	ErrSectionParam = errors.New("断面参数非法")
)

// ===== 输入 / 输出 =====

// TunnelSectionInput 断面轮廓生成入参。
//
// 字段名与设计 T449 / sur_tunnel_section.params 的键保持一致（width/wallHeight/
// archHeight/bottomWidth/height），便于 params jsonb 直接解成这个结构。
type TunnelSectionInput struct {
	// SectionType 断面类型，取 DDL 取值；也接受设计别名（见 NormalizeSectionType）。
	SectionType string
	// Width 净宽 B（m）。圆形断面时为直径。
	Width float64
	// WallHeight 直墙高 h₁（m）。矩形/梯形不使用。
	WallHeight float64
	// ArchHeight 拱高 f（m）。半圆拱留空（0）时自动取 B/2（单测要点②）。
	ArchHeight float64
	// BottomWidth 梯形底宽 B₂（m）。
	BottomWidth float64
	// Height 矩形/梯形全高 H（m）。
	Height float64
	// ArcSegments 曲线拱分段数；0 = 用缺省值，<12 拒绝（C2）。
	ArcSegments int
	// CenterOffset 中心偏移（BR-35）。V' = V + CenterOffset。
	CenterOffset float64
	// Polyline 显式点列（局部坐标 U/V），仅用于"实测断面"或三心拱这类
	// 无通用构造规则的折线轮廓。给了 Polyline 就跳过参数化生成。
	Polyline [][2]float64
}

// TunnelSection 断面轮廓结果（可直落 sur_tunnel_section）。
type TunnelSection struct {
	// Points 轮廓点列：逆时针、闭合（首末点相同），已应用 CenterOffset（C1）。
	Points [][2]float64
	// Area 落库面积（m²）：有解析式时取解析值（ALG-20 步骤 3「优先用解析式」）。
	//
	// 不能直接用 Shoelace：曲线段是内接多边形，永远比真实弓形小一点
	// （24 段半圆拱差 0.28%），一条 2000 m 的巷道累积下来就是几十方。
	Area float64
	// Perimeter 落库周长（m）：有解析式时取解析值，支护工程量用。
	Perimeter float64
	// GeomArea / GeomPerimeter 由点列直接算出的几何值，仅用于与解析值互校（C3）。
	GeomArea      float64
	GeomPerimeter float64
	// AnalyticArea 解析面积（m²）。0 表示该类型无解析式（三心拱 / 实测折线）。
	AnalyticArea float64
	// AreaDeviationPct 几何面积相对解析面积的偏差（%）。无解析式时为 0。
	AreaDeviationPct float64
	// MinV / MaxV 轮廓最低/最高点（已含中心偏移）。界面示意图与 BR-35 核对用。
	MinV float64
	MaxV float64
	// PointCount 去重后的点数（不含闭合重复点）。
	PointCount int
	// SectionType 归一后的类型。
	SectionType string
}

// AreaConsistent 解析面积与几何面积是否在容差内（C3）。
func (p *TunnelSection) AreaConsistent() bool {
	return p.AnalyticArea <= 0 || p.AreaDeviationPct <= SectionAreaTolerancePct
}

// ===== 主入口 =====

// BuildTunnelSection 生成断面轮廓（ALG-20 步骤 1~4）。
//
// 返回的错误一律 wrap 了 ErrSectionNotClosed 或 ErrSectionParam，
// service 层用 errors.Is 翻译成 70001 / 70009，不要靠字符串匹配。
func BuildTunnelSection(in TunnelSectionInput) (*TunnelSection, error) {
	t := NormalizeSectionType(in.SectionType)

	// 实测断面 / 显式折线：跳过参数化生成，只做闭合与面积（步骤 5）。
	if len(in.Polyline) > 0 {
		return profileFromPolyline(t, in.Polyline, in.CenterOffset)
	}

	switch t {
	case SectionArcArch:
		return profileArcArch(in)
	case SectionRect:
		return profileRect(in)
	case SectionTrapezoid:
		return profileTrapezoid(in)
	case SectionCircle:
		return profileCircle(in)
	case SectionThreeCenter:
		// 设计只给了 B=4.000/h₁=1.500/f=1.3333 的 7 点算例，没有通用构造规则
		// （三心拱的顶弧/侧弧半径随 f/B 变化，不同院所用不同经验系数）。
		// 猜一个系数等于给所有三心拱巷道定错断面——面积差 23%（9.40 vs 12.28），
		// 工程量直接虚增 30%。所以这里**明确拒绝**并让调用方传点列。
		return nil, fmt.Errorf(
			"%w: 断面类型 %s 需要显式点列（Polyline）：设计文档只给出了算例点位，未给出通用构造规则，"+
				"待设计侧确认三心拱顶弧/侧弧半径与 f/B 的关系后再补参数化入口",
			ErrSectionParam, t)
	case SectionFourCenter, SectionFiveCenter:
		return nil, fmt.Errorf(
			"%w: 断面类型 %s 的构造规则在设计文档中缺失（只规定了三心拱），"+
				"暂不支持参数化生成，请传显式点列（Polyline）",
			ErrSectionParam, t)
	default:
		return nil, fmt.Errorf("%w: 未知断面类型 %q（可选 %s / %s / %s / %s / %s）",
			ErrSectionParam, in.SectionType,
			SectionArcArch, SectionThreeCenter, SectionRect, SectionTrapezoid, SectionCircle)
	}
}

// ===== 四类型参数化生成 =====

// CheckWidth 校验净宽 B ∈ [1.0, 12.0]（算例 D：B=13.0 → 70009）。
func CheckSectionWidth(b float64) error {
	if !isFinite(b) || b <= 0 {
		return fmt.Errorf("%w: width 必须大于 0（当前 %v）", ErrSectionParam, b)
	}
	if b < SectionWidthMin || b > SectionWidthMax {
		return fmt.Errorf("%w: width 超出 [%g, %g]（当前 %v）",
			ErrSectionParam, SectionWidthMin, SectionWidthMax, b)
	}
	return nil
}

// profileArcArch 规则(半圆)拱：直墙 + 半圆拱顶。
//
//	B = Width，h₁ = WallHeight，f = ArchHeight（0 → B/2）
//	A = B·h₁ + πB²/8     P = B + 2h₁ + πB/2
//
// 点序（逆时针，从左下角起）：左下 → 右下 → 右上墙脚 → 拱顶弧 → 左上墙脚 → 闭合。
func profileArcArch(in TunnelSectionInput) (*TunnelSection, error) {
	b := in.Width
	if err := CheckSectionWidth(b); err != nil {
		return nil, err
	}
	h1 := in.WallHeight
	if !isFinite(h1) || h1 < 0 {
		return nil, fmt.Errorf("%w: wallHeight 必须 ≥ 0（当前 %v）", ErrSectionParam, h1)
	}
	f := in.ArchHeight
	if f == 0 {
		// 单测要点②：半圆拱 f 缺省自动取 B/2。
		f = b / 2
	}
	if !isFinite(f) || f <= 0 {
		return nil, fmt.Errorf("%w: archHeight 必须大于 0（当前 %v）", ErrSectionParam, f)
	}
	r := b / 2
	// 只支持半圆拱（f = B/2）。f < B/2 是扁拱、f > B/2 是高拱，面积公式不同，
	// 设计没定义；这里一律拒绝而不是拿半圆拱公式硬算——扁拱算出来偏大，
	// 高拱偏小，两种都会让支护量算错，且界面上看起来完全正常。
	if math.Abs(f-r) > 1e-9 {
		return nil, fmt.Errorf(
			"%w: archHeight(%v) 与 width/2(%v) 不一致：参数化生成仅支持半圆拱（f = B/2），"+
				"其它拱高请传实测断面点列（Polyline）",
			ErrSectionParam, f, r)
	}
	n := in.ArcSegments
	if n == 0 {
		n = SectionDefaultArcSegments
	}
	if err := checkArcSegments(n); err != nil {
		return nil, err
	}

	pts := make([][2]float64, 0, n+3)
	pts = append(pts, [2]float64{-r, 0}) // 左下
	pts = append(pts, [2]float64{r, 0})  // 右下
	pts = append(pts, [2]float64{r, h1}) // 右上墙脚（弧的起点 θ=0）
	for k := 1; k < n; k++ {             // 弧内部点 θ ∈ (0, π)
		th := math.Pi * float64(k) / float64(n)
		pts = append(pts, [2]float64{r * math.Cos(th), h1 + r*math.Sin(th)})
	}
	pts = append(pts, [2]float64{-r, h1}) // 左上墙脚（θ=π，不在循环里再算一次）

	analyticArea := b*h1 + math.Pi*b*b/8
	analyticPerim := b + 2*h1 + math.Pi*b/2
	return finalize(pts, SectionArcArch, analyticArea, analyticPerim, in.CenterOffset)
}

// profileRect 矩形：A = B·H，P = 2(B+H)。
func profileRect(in TunnelSectionInput) (*TunnelSection, error) {
	b, h := in.Width, in.Height
	if err := CheckSectionWidth(b); err != nil {
		return nil, err
	}
	if !isFinite(h) || h <= 0 {
		return nil, fmt.Errorf("%w: height 必须大于 0（当前 %v）", ErrSectionParam, h)
	}
	pts := [][2]float64{{-b / 2, 0}, {b / 2, 0}, {b / 2, h}, {-b / 2, h}}
	return finalize(pts, SectionRect, b*h, 2*(b+h), in.CenterOffset)
}

// profileTrapezoid 梯形：底宽 B₂、顶宽 B、全高 H。
//
//	A = (B + B₂)/2·H     P = B + B₂ + 2√(H² + ((B₂−B)/2)²)
//
// 底宽取 BottomWidth：巷道梯形断面的下帮总是比拱基线宽，写反了侧墙就朝里斜。
func profileTrapezoid(in TunnelSectionInput) (*TunnelSection, error) {
	b, b2, h := in.Width, in.BottomWidth, in.Height
	if err := CheckSectionWidth(b); err != nil {
		return nil, err
	}
	if !isFinite(b2) || b2 <= 0 {
		return nil, fmt.Errorf("%w: bottomWidth 必须大于 0（当前 %v）", ErrSectionParam, b2)
	}
	if !isFinite(h) || h <= 0 {
		return nil, fmt.Errorf("%w: height 必须大于 0（当前 %v）", ErrSectionParam, h)
	}
	pts := [][2]float64{
		{-b2 / 2, 0}, {b2 / 2, 0}, {b / 2, h}, {-b / 2, h},
	}
	analyticArea := (b + b2) / 2 * h
	analyticPerim := b + b2 + 2*math.Hypot(h, (b2-b)/2)
	return finalize(pts, SectionTrapezoid, analyticArea, analyticPerim, in.CenterOffset)
}

// profileCircle 圆形断面：B 为直径，原点取圆心（BR-34 允许）。
//
//	A = πB²/4     P = πB
//
// 点序从 (r,0) 起逆时针整圈（不含闭合点）。
func profileCircle(in TunnelSectionInput) (*TunnelSection, error) {
	b := in.Width
	if err := CheckSectionWidth(b); err != nil {
		return nil, err
	}
	n := in.ArcSegments
	if n == 0 {
		n = SectionDefaultArcSegmentsCircle
	}
	if err := checkArcSegments(n); err != nil {
		return nil, err
	}
	r := b / 2
	pts := make([][2]float64, 0, n)
	for k := 0; k < n; k++ {
		th := 2 * math.Pi * float64(k) / float64(n)
		pts = append(pts, [2]float64{r * math.Cos(th), r * math.Sin(th)})
	}
	return finalize(pts, SectionCircle, math.Pi*b*b/4, math.Pi*b, in.CenterOffset)
}

// checkArcSegments 分段数校验（C2 + 算例 D：8 → 70009）。
func checkArcSegments(n int) error {
	if n < SectionArcSegmentsMin {
		return fmt.Errorf("%w: arcSegments 不得小于 %d（当前 %d）：段数太少拱形会出现肉眼可见的棱角",
			ErrSectionParam, SectionArcSegmentsMin, n)
	}
	if n > SectionArcSegmentsMax {
		return fmt.Errorf("%w: arcSegments 不得大于 %d（当前 %d）",
			ErrSectionParam, SectionArcSegmentsMax, n)
	}
	return nil
}

// ===== 实测断面 / 显式折线（ALG-20 步骤 5）=====

// profileFromPolyline 处理实测断面：不生成，只校验闭合（70001）+ 算面积。
//
// 步骤 5 明确"与设计断面的面积偏差 > 20% 时告警"——那是 service 层拿两条断面
// 对比的事，纯算法层只负责单条断面的闭合、面积、周长与朝向归一。
func profileFromPolyline(t string, raw [][2]float64, centerOffset float64) (*TunnelSection, error) {
	if len(raw) < 3 {
		return nil, fmt.Errorf("%w: 轮廓至少需要 3 个点（当前 %d）", ErrSectionParam, len(raw))
	}
	// 闭合判定必须在去重**之前**做：去重会把"末点与首点重合"当成重复点删掉，
	// 删完再去判闭合就永远闭合不了（这个顺序写反过一次，报错信息还挺像真事）。
	if !isClosed(raw, SectionClosedTol) {
		return nil, fmt.Errorf(
			"%w: 实测断面轮廓首末点不重合（相距 %v m > %v m）：未闭合无法算面积与周长",
			ErrSectionNotClosed, dist2d(raw[0], raw[len(raw)-1]), SectionClosedTol)
	}
	// 去掉显式闭合点，再对轮廓本体去重（闭合点由 AppendClosure 统一补）。
	body := dedupeConsecutive(raw[:len(raw)-1], SectionClosedTol)
	if len(body) < 3 {
		return nil, fmt.Errorf("%w: 去掉闭合点后不足 3 个不重复点", ErrSectionParam)
	}
	if math.Abs(SignedArea(body)) < 1e-9 {
		return nil, fmt.Errorf("%w: 轮廓面积为 0（三点共线或整条线折返）", ErrSectionParam)
	}
	// 实测断面没有"解析面积"可对，AnalyticArea 留 0。
	return finalize(body, t, 0, 0, centerOffset)
}

// ===== 收尾：中心偏移、朝向归一、闭合、面积与周长 =====

// finalize 把"局部坐标（未含偏移、未闭合）"整理成最终结果。
//
// 顺序不能变：先归一朝向 → 再算面积 → 再应用中心偏移。反过来的话偏移不影响
// 面积（平移不改面积），但会让 minV/maxV 与朝向判断混在一起。
//
// analyticArea/analyticPerimeter 传 0 表示该类型无解析式，此时落库值退化取几何值。
func finalize(local [][2]float64, sectionType string, analyticArea, analyticPerimeter, centerOffset float64) (*TunnelSection, error) {
	body := dedupeConsecutive(local, 1e-12)
	if len(body) < 3 {
		return nil, fmt.Errorf("%w: 生成的点列不足 3 个点", ErrSectionParam)
	}
	// C1：逆时针。顺时针输入（设计的三心拱算例就是顺时针）在这里翻过来，
	// 面积取绝对值不受影响，但蒙皮（ALG-21）靠绕向判外法线，必须统一。
	if SignedArea(body) < 0 {
		reverse2d(body)
	}

	geomArea := math.Abs(SignedArea(body))
	if geomArea <= 0 {
		return nil, fmt.Errorf("%w: 轮廓面积为 0", ErrSectionParam)
	}

	closed := AppendClosure(body)
	geomPerim := PolylineLength(closed)

	// BR-35：center_offset 是移动坐标原点，等价于几何沿 V 平移 center_offset。
	if centerOffset != 0 {
		for i := range body {
			body[i][1] += centerOffset
		}
		closed = AppendClosure(body)
	}

	minV, maxV := math.Inf(1), math.Inf(-1)
	for _, p := range body {
		minV = math.Min(minV, p[1])
		maxV = math.Max(maxV, p[1])
	}

	p := &TunnelSection{
		Points:        closed,
		GeomArea:      geomArea,
		GeomPerimeter: geomPerim,
		// 步骤 3「优先用解析式」：有解析式就用它，几何值只作互校。
		Area:         geomArea,
		Perimeter:    geomPerim,
		AnalyticArea: analyticArea,
		MinV:         minV,
		MaxV:         maxV,
		PointCount:   len(body),
		SectionType:  sectionType,
	}
	if analyticArea > 0 {
		p.Area = analyticArea
		p.AreaDeviationPct = relDiffPct(geomArea, analyticArea)
	}
	if analyticPerimeter > 0 {
		p.Perimeter = analyticPerimeter
	}
	return p, nil
}

// ===== 几何小工具（供 ALG-20/21 共用）=====

// SignedArea 有符号面积（Shoelace）：逆时针为正，顺时针为负。
//
// 传闭合点列（首末相同）也正确——重复点贡献 0 项。
func SignedArea(pts [][2]float64) float64 {
	if len(pts) < 3 {
		return 0
	}
	var s float64
	for i := 0; i < len(pts); i++ {
		j := (i + 1) % len(pts)
		s += pts[i][0]*pts[j][1] - pts[j][0]*pts[i][1]
	}
	return s / 2
}

// PolygonArea 无符号面积。
func PolygonArea(pts [][2]float64) float64 { return math.Abs(SignedArea(pts)) }

// PolylineLength 折线长度；闭合点列传入时自然包含最后一段。
func PolylineLength(pts [][2]float64) float64 {
	var l float64
	for i := 1; i < len(pts); i++ {
		l += dist2d(pts[i-1], pts[i])
	}
	return l
}

// AppendClosure 补闭合点（首末相同）。已闭合则原样返回，不重复补。
func AppendClosure(pts [][2]float64) [][2]float64 {
	if len(pts) == 0 {
		return pts
	}
	if dist2d(pts[0], pts[len(pts)-1]) <= 1e-12 {
		return pts
	}
	out := make([][2]float64, len(pts)+1)
	copy(out, pts)
	out[len(pts)] = pts[0]
	return out
}

// isClosed 首末点是否重合。
func isClosed(pts [][2]float64, tol float64) bool {
	return len(pts) >= 3 && dist2d(pts[0], pts[len(pts)-1]) <= tol
}

// dedupeConsecutive 去掉相邻重复点（含首尾重复）。tol 之内视为同一点。
//
// 必须去：实地测量常有"同一点录两次"，重复点会产生零长度边，
// Shoelace 仍能算面积，但蒙皮时会生成退化三角形、法线 NaN（三维里表现为破洞）。
func dedupeConsecutive(pts [][2]float64, tol float64) [][2]float64 {
	out := make([][2]float64, 0, len(pts))
	for _, p := range pts {
		if n := len(out); n > 0 && dist2d(out[n-1], p) <= tol {
			continue
		}
		out = append(out, p)
	}
	// 首尾也去一次：闭合点被显式传进来时，它常与首点有微小误差。
	for len(out) > 1 && dist2d(out[0], out[len(out)-1]) <= tol {
		out = out[:len(out)-1]
	}
	return out
}

// reverse2d 原地反转点序（顺时针 → 逆时针）。
func reverse2d(pts [][2]float64) {
	for i, j := 0, len(pts)-1; i < j; i, j = i+1, j-1 {
		pts[i], pts[j] = pts[j], pts[i]
	}
}

func dist2d(a, b [2]float64) float64 {
	return math.Hypot(a[0]-b[0], a[1]-b[1])
}

// relDiffPct 相对偏差百分比（相对基准值）。
func relDiffPct(v, base float64) float64 {
	if base == 0 {
		return 0
	}
	return math.Abs(v-base) / math.Abs(base) * 100
}

// SegmentsForAreaTolerance 反推"要让解析面积与几何面积差 ≤ tolerancePct% 至少需要多少段"。
//
// 存在的理由：C2 说 arc_segments ≥ 12（目视下限），C3 说解析/几何差 ≤ 0.5%，
// 而内接多边形面积恒小于真实面积、段数越少差越大——两条约束在低段数上是冲突的。
// 所以校验只卡"≥12"，把"要满足 C3 得用多少段"交给本函数，让界面在用户选 12 段时
// 给提示，而不是悄悄收下一个偏差 1% 的断面。
//
// 实现上**不重写面积公式**，而是直接拿 BuildTunnelSection 逐段数试算。
// 曾按"半圆拱拱部比值 = (n/π)·sin(π/n)"推导过一版，结果与实际差一档：
// 断面面积含直墙 B·h₁，拱部误差被直墙稀释（h₁=1.5 时 18 段就够，纯拱部要 19 段）。
// 少写一份公式就少一处"两套实现互相印证"的假通过。
func SegmentsForAreaTolerance(in TunnelSectionInput, tolerancePct float64) int {
	if tolerancePct <= 0 {
		tolerancePct = SectionAreaTolerancePct
	}
	probe := in
	probe.Polyline = nil // 只对参数化生成的类型有意义
	for n := SectionArcSegmentsMin; n <= SectionArcSegmentsMax; n++ {
		probe.ArcSegments = n
		s, err := BuildTunnelSection(probe)
		if err != nil {
			// 该段数下参数本身不成立（例如 f 与 B/2 不符），往后试没有意义。
			return 0
		}
		if s.AnalyticArea > 0 && s.AreaDeviationPct <= tolerancePct {
			return n
		}
	}
	return 0
}
