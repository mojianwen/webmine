// prism.go 棱柱体积五分支与手性修正（ALG-13）。
//
// 依据《webMine 系统概要设计说明书》：
//   - 8.4 ALG-13 棱柱体积五分支与手性修正，BR-19，错误码 50002 / 50027 / 50028 / 50029
//   - 5.5 表 49 res_block_calc.volume
//
// 为什么"五分支"而不是一个通用公式：
//
//	通用棱柱体公式 V = H/6·(S₁+4S_m+S₂) 需要中截面，而中截面在"两面完全
//	不重叠"时根本不存在（S_m 只能插值，误差可达 20%）。五分支把每种拓扑
//	关系对应到解析精确的公式，只有第 ④ 类（部分重叠）才退回通用公式，
//	并强制用实测中截面。
//
// 分工（与设计一致，不要越界）：
//
//	拓扑判定（ST_Equals / ST_Contains / ST_Intersects）在 SQL / repo 层做，
//	因为那是 GEOS 的强项，把几何拉到 Go 里重算是自找精度麻烦；
//	本文件只负责「已知拓扑关系 → 选哪个分支 → 算体积」，并把手性、
//	顶点配对、中截面插值这三件纯算术的事做对。
//
// 三条最容易写错的地方（都写在这里，因为踩过一遍就很难再想起来）：
//
//	C4：H 必须取上下面的**标高差**（z_top − z_bot），不是两面重心的三维距离。
//	    用三维距离会把"平移错位"当成立柱高度，斜棱柱的体积直接虚高
//	    （设计算例：H=20、错位 15、重心三维距离 25，按 25 算得 30000，多 25%）。
//	④  中截面 P_mid 不是 ST_Intersection 的凸包——正确的是把两多边形的**对应顶点**
//	    按 50% 插值生成新多边形再算面积。凸包会抹掉凹口，中截面偏大。
//	勘误：SFCGAL 交叉校验用 ST_Volume（m³）。ST_3DArea 算的是三维**表面积**（m²），
//	    两者数值常同量级（30 m³ 的实体表面积可能 60 m²），用错函数
//	    交叉校验"看起来也能过"，是 SFCGAL 最隐蔽的一处坑（设计 8.9.1 勘误 2）。
package calc

import (
	"fmt"
	"math"
)

// ===== 分支（与设计 TABLE 397 逐条对应）=====

// 棱柱分支标识（落日志/响应，不落库）。
const (
	PrismRegular  = "regular"  // ① 正棱柱：上下底全等且投影完全重合
	PrismOblique  = "oblique"  // ② 斜棱柱：上下底全等但平移错位
	PrismFrustum  = "frustum"  // ③ 棱台：一面完全在另一面内，形状相似缩放
	PrismWedge    = "wedge"    // ④ 楔形/部分重叠：相交但不包含
	PrismRejected = "rejected" // ⑤ 完全交错：棱柱体不存在
)

// areaEqualTol 判定"上下底全等"的相对容差（ST_Area 有浮点噪声）。
const areaEqualTol = 1e-9

// PrismTopology 拓扑关系（由 SQL 层判定后传入）。
//
// 三个谓词与设计判定表一一对应：
//
//	ProjectedEquals ← ST_Equals(proj(上底), proj(下底))
//	Intersects      ← ST_Intersects(proj(上底), proj(下底))
//	Contains        ← ST_Contains(大, 小) OR ST_Contains(小, 大)
type PrismTopology struct {
	ProjectedEquals bool
	Intersects      bool
	Contains        bool
}

// PrismInput 棱柱体积输入。
type PrismInput struct {
	Top    []Point2D // 上底环（顶点，首尾可不重复；顺序任意，内部会修正手性）
	Bottom []Point2D // 下底环
	H      float64   // 上下底标高差 z_top − z_bot（m），必须 > 0（C4）

	// MidRing 中截面环（可选）。分支 ④ 有实测中截面时传入；
	// 不传则按对应顶点 50% 插值生成（设计 TABLE 400 的正确定义）。
	MidRing []Point2D

	// AllowResample 允许在顶点数不同时自动按弧长等分重采样配对。
	// 默认 false：顶点数不同直接报 50028，让调用方先 ST_Segmentize。
	// 原因是重采样会改变环的形状（采样点落在边上，面积略小），
	// 这种偏差在④分支里和真实的中截面误差混在一起，事后分不开。
	AllowResample bool

	// Topology 由 SQL 判定的拓扑关系。生产路径**必须**传（设计明确要求
	// 分支判定用 ST_* 系列，不给 Go 留重算的机会）；只有单测与离线校验
	// 才留空，此时退化为 inferTopology 的保守推断。
	Topology *PrismTopology
}

// PrismResult 棱柱体积结果。
type PrismResult struct {
	Branch string
	Volume float64
	H      float64

	S1 float64 // 上底面积（绝对值）
	S2 float64 // 下底面积
	Sm float64 // 中截面面积（仅分支 ③④ 有意义）

	SignedTop    float64 // 上底有向面积（负=顺时针）
	SignedBottom float64 // 下底有向面积
	WindingFlip  int     // 被反转的环个数；>0 说明上游 CAD 绕向不规范
	Resampled    bool    // 是否发生了自动重采样配对
}

// ===== 手性 =====

// ShoelaceSignedArea 有向面积（鞋带公式）：A = ½·Σ(xᵢ·yᵢ₊₁ − xᵢ₊₁·yᵢ)。
//
// 逆时针为正、顺时针为负。首尾重复点会被自动忽略，不重复计数。
func ShoelaceSignedArea(ring []Point2D) float64 {
	p := normalizeRing(ring)
	n := len(p)
	if n < 3 {
		return 0
	}
	var s float64
	for i := 0; i < n; i++ {
		j := (i + 1) % n
		s += p[i].E*p[j].N - p[j].E*p[i].N
	}
	return s / 2
}

// normalizeRing 去掉首尾重复点。
//
// 断面/块段轮廓从 WKT 来时常带闭合点（ST_NPoints 已含），不剔除会让
// 鞋带公式多算一条零长度边（数学上无影响，但顶点配对会错位一位）。
func normalizeRing(ring []Point2D) []Point2D {
	n := len(ring)
	for n >= 2 && samePoint2D(ring[0], ring[n-1]) {
		n--
	}
	return ring[:n]
}

// FixRingWinding 手性修正：有向面积为负则反转顶点序，返回新的环与有向面积。
//
// 为什么必须在算面积之前修（设计给了两条理由，都很实在）：
//
//	① 有向面积为负时，√(S₁·S₂) 仍是正数（乘积为正），但中截面插值的符号会错，
//	   楔形分支会算出负体积；
//	② 上下底绕向不一致时，侧面蒙皮会自交（ST_IsValid=false），实体无法生成。
func FixRingWinding(ring []Point2D) (fixed []Point2D, signed float64, flipped bool) {
	p := normalizeRing(ring)
	signed = ShoelaceSignedArea(p)
	if signed < 0 {
		out := make([]Point2D, len(p))
		for i, pt := range p {
			out[len(p)-1-i] = pt
		}
		return out, signed, true
	}
	// 复制一份，避免调用方后续修改入参影响返回值。
	out := make([]Point2D, len(p))
	copy(out, p)
	return out, signed, false
}

// samePoint2D 判两点是否重合（1e-9 m ≈ 1 nm，远小于任何测量精度）。
func samePoint2D(a, b Point2D) bool {
	return math.Abs(a.E-b.E) <= 1e-9 && math.Abs(a.N-b.N) <= 1e-9
}

// ===== 分支判定 =====

// DecidePrismBranch 按设计判定表从 ① 到 ⑤ 依次试，命中即停。
//
// 判定只依赖 SQL 给的三个谓词与两个面积，不含几何重算——
// 这样"SQL 判定 → 分支"这段映射可以被单测逐条钉死，
// 而真正的拓扑判定仍由 PostGIS 负责。
func DecidePrismBranch(topo PrismTopology, s1, s2, h float64) (string, error) {
	if !isFinite(h) || h <= 0 {
		// H ≤ 0 在几何上就是"上底不高于下底"，棱柱不存在。
		// 设计单测要点④：H = 0 → 50027（与分支⑤同一个码，处置也一样：
		// 检查块段边界或标高）。
		return PrismRejected, fmt.Errorf("上下底标高差 H 必须大于 0（当前 %v m）：H 取 z_top − z_bot，不是两面重心的三维距离", h)
	}
	if !isFinite(s1) || !isFinite(s2) || s1 <= 0 || s2 <= 0 {
		return PrismRejected, fmt.Errorf("上下底面积必须大于 0（当前 %v / %v m²）", s1, s2)
	}
	// ⑤ 完全不重叠：棱柱体不存在，先判（其余分支都以 Intersects 为前提）。
	if !topo.Intersects {
		return PrismRejected, fmt.Errorf("上下底面投影完全不重叠（上底 %v m²、下底 %v m²）：两面错开无法构成棱柱，请检查块段边界或标高", s1, s2)
	}
	equal := nearlyEqual(s1, s2, areaEqualTol)
	switch {
	case equal && topo.ProjectedEquals:
		return PrismRegular, nil // ①
	case equal:
		return PrismOblique, nil // ②
	case topo.Contains:
		return PrismFrustum, nil // ③
	default:
		return PrismWedge, nil // ④
	}
}

// ===== 中截面 =====

// MidSectionRing 由上下底的对应顶点按 50% 插值生成中截面环。
//
// 顶点数不同时：默认报错（50028），AllowResample=true 时按弧长等分重采样配对。
func MidSectionRing(top, bot []Point2D, allowResample bool) (ring []Point2D, resampled bool, err error) {
	t := normalizeRing(top)
	b := normalizeRing(bot)
	if len(t) < 3 || len(b) < 3 {
		return nil, false, fmt.Errorf("上下底顶点数不足 3（%d / %d），无法插值中截面", len(t), len(b))
	}
	if len(t) != len(b) {
		if !allowResample {
			return nil, false, fmt.Errorf(
				"上下底顶点数不同（%d 与 %d），无法自动配对：请先 ST_Segmentize 统一顶点数或手工配对",
				len(t), len(b))
		}
		n := len(t)
		if len(b) > n {
			n = len(b)
		}
		t = resampleRing(t, n)
		b = resampleRing(b, n)
		resampled = true
	}
	out := make([]Point2D, len(t))
	for i := range t {
		out[i] = Point2D{
			E: (t[i].E + b[i].E) / 2,
			N: (t[i].N + b[i].N) / 2,
		}
	}
	return out, resampled, nil
}

// MidSectionArea 中截面面积（绝对值）。
//
// 注意：不是 ST_Intersection 的凸包面积——凸包会抹掉凹口，中截面偏大，
// 体积随之偏大。设计 TABLE 400 明确给了正确做法（对应顶点 50% 插值）。
func MidSectionArea(top, bot []Point2D, allowResample bool) (area float64, resampled bool, err error) {
	ring, r, err := MidSectionRing(top, bot, allowResample)
	if err != nil {
		return 0, r, err
	}
	return math.Abs(ShoelaceSignedArea(ring)), r, nil
}

// resampleRing 按弧长等分把环重采样到 n 个点（n ≥ 原点数）。
//
// 采样点落在原边上，因此面积只会略微变小——这是"自动配对"的代价，
// 所以结果里带 Resampled 标记，调用方应在 warnings 里说明。
func resampleRing(ring []Point2D, n int) []Point2D {
	p := normalizeRing(ring)
	m := len(p)
	if n <= m {
		out := make([]Point2D, m)
		copy(out, p)
		return out
	}
	// 累计弧长
	cum := make([]float64, m+1)
	for i := 0; i < m; i++ {
		j := (i + 1) % m
		cum[i+1] = cum[i] + math.Hypot(p[j].E-p[i].E, p[j].N-p[i].N)
	}
	total := cum[m]
	out := make([]Point2D, 0, n)
	if total <= 0 {
		// 退化环（所有点重合）：原样返回，让上层面积=0 的校验去报错。
		return append(out, p...)
	}
	for k := 0; k < n; k++ {
		d := total * float64(k) / float64(n)
		// 找到 d 落在哪个边上
		i := 0
		for i < m-1 && cum[i+1] < d {
			i++
		}
		segLen := cum[i+1] - cum[i]
		var t float64
		if segLen > 0 {
			t = (d - cum[i]) / segLen
		}
		j := (i + 1) % m
		out = append(out, Point2D{
			E: p[i].E + (p[j].E-p[i].E)*t,
			N: p[i].N + (p[j].N-p[i].N)*t,
		})
	}
	return out
}

// ===== 体积 =====

// CalcPrism 棱柱体积主入口（ALG-13 步骤 1~4）。
//
// 顺序严格按设计：先手性修正 → 再面积 → 再分支 → 再公式。
// 把手性放到最后会让"顺时针输入得负体积"，而且日志里看不出根因。
func CalcPrism(in PrismInput) (*PrismResult, error) {
	top, signedTop, flipTop := FixRingWinding(in.Top)
	bot, signedBot, flipBot := FixRingWinding(in.Bottom)

	s1 := math.Abs(signedTop)
	s2 := math.Abs(signedBot)
	if len(top) < 3 || len(bot) < 3 {
		return nil, fmt.Errorf("上下底顶点数不足 3（%d / %d）：多边形至少需要 3 个不同顶点", len(top), len(bot))
	}
	if s1 <= 0 || s2 <= 0 {
		return nil, fmt.Errorf("上下底面积必须大于 0（当前 %v / %v m²）：三个顶点共线时面积为 0，不是棱柱", s1, s2)
	}

	// 拓扑关系：生产路径由 SQL 判定后经 in.Topology 传入；
	// 未传时才退化为本地保守推断（仅单测/离线校验用）。
	var topo PrismTopology
	if in.Topology != nil {
		topo = *in.Topology
	} else {
		topo = inferTopology(top, bot, s1, s2)
	}

	res := &PrismResult{
		H: in.H, S1: s1, S2: s2,
		SignedTop: signedTop, SignedBottom: signedBot,
		WindingFlip: boolToInt(flipTop) + boolToInt(flipBot),
	}
	branch, err := DecidePrismBranch(topo, s1, s2, in.H)
	if err != nil {
		res.Branch = PrismRejected
		return res, err
	}
	res.Branch = branch

	switch branch {
	case PrismRegular:
		// V = S·H（上下底全等且投影重合）
		res.Volume = s1 * in.H
	case PrismOblique:
		// V = S·H：斜棱柱体积 = 底面积 × 垂直高，与斜度无关。
		// 用 25 当斜高算会得 30000（多 25%），这是把"垂直高"换成"斜高"的经典错误。
		res.Volume = s1 * in.H
	case PrismFrustum:
		v := FrustumVolume(s1, s2, in.H)
		// C2 自校验：棱台公式与通用棱柱体公式在 S_m = ((√S₁+√S₂)/2)² 时必须一致。
		// 不一致说明面积取错面（比如拿了投影面积而非真面积）。
		sm := math.Pow((math.Sqrt(s1)+math.Sqrt(s2))/2, 2)
		generic := genericPrismVolume(s1, s2, sm, in.H)
		if !nearlyEqual(v, generic, 1e-6) {
			return res, fmt.Errorf("棱台公式 %v 与通用棱柱体公式 %v 不一致（相对差 %g）：请检查上下底面积是否取自同一投影面",
				v, generic, relDiff(v, generic))
		}
		res.Sm = sm
		res.Volume = v
	case PrismWedge:
		var sm float64
		if len(in.MidRing) > 0 {
			sm = math.Abs(ShoelaceSignedArea(in.MidRing))
		} else {
			area, resampled, e := MidSectionArea(top, bot, in.AllowResample)
			if e != nil {
				return res, e
			}
			sm = area
			res.Resampled = resampled
		}
		res.Sm = sm
		res.Volume = genericPrismVolume(s1, s2, sm, in.H)
	default:
		return res, fmt.Errorf("未知棱柱分支 %q", branch)
	}

	if !isFinite(res.Volume) || res.Volume < 0 {
		return res, fmt.Errorf("棱柱体积不是有限非负数（%v），请检查面积与标高差", res.Volume)
	}
	return res, nil
}

// genericPrismVolume 通用棱柱体公式 V = H/6·(S₁+4S_m+S₂)。
func genericPrismVolume(s1, s2, sm, h float64) float64 {
	return h / 6 * (s1 + 4*sm + s2)
}

// inferTopology 本地保守推断拓扑关系（仅用于 pkg/calc 单测与离线校验）。
//
// 生产路径由 repo 层的 ST_Equals / ST_Contains / ST_Intersects 给真实谓词
// （见 PrismInput 的说明）。这里的判据是：
//
//	投影相等   ← 两个环的顶点集完全相同（逐点重合，旋转/反向不算，交给 SQL）
//	包含       ← 小环的每个顶点都落在大环内部（射线法）
//	相交       ← 顶点互相包含或有边相交（射线法近似：任一顶点在内即视为相交）
//
// 注意：射线法判"相交"会把"两面交叉但不含顶点"的情形漏掉，
// 所以生产路径绝不能依赖它——SQL 的 ST_Intersects 才是准的。
func inferTopology(top, bot []Point2D, s1, s2 float64) PrismTopology {
	same := len(top) == len(bot)
	if same {
		for i := range top {
			if !samePoint2D(top[i], bot[i]) {
				same = false
				break
			}
		}
	}
	if same {
		return PrismTopology{ProjectedEquals: true, Intersects: true, Contains: true}
	}
	inside := func(p Point2D, ring []Point2D) bool { return pointInRing(p, ring) }
	topInBot := allIn(top, bot, inside)
	botInTop := allIn(bot, top, inside)
	intersects := topInBot || botInTop

	// 顶点都不在对方内部、但两面仍可能相交（窄条重叠、L 形咬合）。
	// 用边相交补一次判：漏判会把"部分重叠（④）"错判成"完全不重叠（⑤）"，
	// 直接拒绝一个本来算得出来的块段。
	if !intersects && ringsEdgesIntersect(top, bot) {
		intersects = true
	}

	// 角度和法补一次"顶点都不在内但确实相交"的粗判：用中心点互测。
	if !intersects {
		if ct, ok := ringCentroid(top); ok && pointInRing(ct, bot) {
			intersects = true
		}
		if cb, ok := ringCentroid(bot); ok && pointInRing(cb, top) {
			intersects = true
		}
	}
	return PrismTopology{
		ProjectedEquals: false,
		Intersects:      intersects,
		Contains:        topInBot || botInTop,
	}
}

func allIn(ring, container []Point2D, inside func(Point2D, []Point2D) bool) bool {
	for _, p := range ring {
		if !inside(p, container) {
			return false
		}
	}
	return true
}

// pointInRing 射线法判点是否在环内（含边界视为内）。
func pointInRing(p Point2D, ring []Point2D) bool {
	r := normalizeRing(ring)
	n := len(r)
	if n < 3 {
		return false
	}
	inside := false
	for i, j := 0, n-1; i < n; j, i = i, i+1 {
		// 落在边上直接算内
		if pointOnSegment(p, r[j], r[i]) {
			return true
		}
		if (r[i].N > p.N) != (r[j].N > p.N) {
			x := (r[j].E-r[i].E)*(p.N-r[i].N)/(r[j].N-r[i].N) + r[i].E
			if p.E < x {
				inside = !inside
			}
		}
	}
	return inside
}

// pointOnSegment 判点是否落在线段上（共线且落在包围盒内）。
func pointOnSegment(p, a, b Point2D) bool {
	cross := (b.E-a.E)*(p.N-a.N) - (b.N-a.N)*(p.E-a.E)
	if math.Abs(cross) > 1e-9 {
		return false
	}
	return p.E >= math.Min(a.E, b.E)-1e-9 && p.E <= math.Max(a.E, b.E)+1e-9 &&
		p.N >= math.Min(a.N, b.N)-1e-9 && p.N <= math.Max(a.N, b.N)+1e-9
}

// ringCentroid 顶点平均值（粗中心，只用于"相交"粗判）。
func ringCentroid(ring []Point2D) (Point2D, bool) {
	p := normalizeRing(ring)
	if len(p) < 3 {
		return Point2D{}, false
	}
	var e, n float64
	for _, pt := range p {
		e += pt.E
		n += pt.N
	}
	return Point2D{E: e / float64(len(p)), N: n / float64(len(p))}, true
}

// ringsEdgesIntersect 任两条边相交即视为两环相交（含贴合，含端点相接）。
//
// 只在 inferTopology 里用：生产路径的 ST_Intersects 本来就是准的，
// 这里只是让"没有 SQL 可用"的场景不要把窄条重叠漏成"完全不重叠"。
func ringsEdgesIntersect(a, b []Point2D) bool {
	ra, rb := normalizeRing(a), normalizeRing(b)
	for i := 0; i < len(ra); i++ {
		i2 := (i + 1) % len(ra)
		for j := 0; j < len(rb); j++ {
			j2 := (j + 1) % len(rb)
			if segmentsIntersect(ra[i], ra[i2], rb[j], rb[j2]) {
				return true
			}
		}
	}
	return false
}

// segmentsIntersect 线段相交判定（含端点接触/共线重叠）。
func segmentsIntersect(p1, p2, p3, p4 Point2D) bool {
	d1 := crossOf(p3, p4, p1)
	d2 := crossOf(p3, p4, p2)
	d3 := crossOf(p1, p2, p3)
	d4 := crossOf(p1, p2, p4)
	if ((d1 > 1e-9 && d2 < -1e-9) || (d1 < -1e-9 && d2 > 1e-9)) &&
		((d3 > 1e-9 && d4 < -1e-9) || (d3 < -1e-9 && d4 > 1e-9)) {
		return true
	}
	if math.Abs(d1) <= 1e-9 && pointOnSegment(p1, p3, p4) {
		return true
	}
	if math.Abs(d2) <= 1e-9 && pointOnSegment(p2, p3, p4) {
		return true
	}
	if math.Abs(d3) <= 1e-9 && pointOnSegment(p3, p1, p2) {
		return true
	}
	if math.Abs(d4) <= 1e-9 && pointOnSegment(p4, p1, p2) {
		return true
	}
	return false
}

// crossOf 向量 (b−a) × (p−a) 的叉积（>0 表示 p 在有向直线 a→b 左侧）。
func crossOf(a, b, p Point2D) float64 {
	return (b.E-a.E)*(p.N-a.N) - (b.N-a.N)*(p.E-a.E)
}

func boolToInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

// ===== 交叉校验（ST_Volume）=====

// VolumeCheckTolerance 与 SFCGAL ST_Volume 交叉校验的相对容差（设计：≤ 0.1%）。
const VolumeCheckTolerance = 0.001

// CheckAgainstSolidVolume 与闭合实体体积交叉校验（ALG-13 步骤 5）。
//
// 传进来的必须是 ST_Volume 的结果（m³）。若上游误用了 ST_3DArea，
// 数值同量级但量纲是 m²——这条检查拦不住，只能在 SQL 侧写死函数名，
// 所以这里把"必须是体积"写进参数名与文档，不做任何单位推断。
func CheckAgainstSolidVolume(formulaVolume, sfCgalVolume float64) error {
	if !isFinite(sfCgalVolume) || sfCgalVolume <= 0 {
		// 没有闭合实体时调用方不该进来（实体可能尚未生成），
		// 进来就报错，避免"拿 0 比一下正好过"。
		return fmt.Errorf("ST_Volume 结果必须为正数（当前 %v）：没有闭合实体时不应做交叉校验", sfCgalVolume)
	}
	diff := relDiff(formulaVolume, sfCgalVolume)
	if diff > VolumeCheckTolerance {
		return fmt.Errorf("公式体积 %v m³ 与 ST_Volume %v m³ 相差 %g > %g%%：请判断是公式问题还是实体数据问题",
			formulaVolume, sfCgalVolume, diff*100, VolumeCheckTolerance*100)
	}
	return nil
}
