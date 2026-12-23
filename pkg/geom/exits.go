// exits.go 出口检查的几何判据（ALG-23 / BR-31）。
//
// 这一份实现与设计文档的表述有一处**必须讲清的换算**，否则看代码的人会以为漏了步骤。
//
// 设计 ALG-23 的步骤是「ST_Dump 出所有面 → 统计每条边被引用次数 n_e →
// n_e=1 的边构成开口环」。它假设的输入是 CAD 里常见的**无端盖管状面片**：
// 巷道画到某处就断了，断口就是一圈开口边。
//
// 但 ALG-21 明确要求端盖（face_count = 2N(m−1)+2，欧拉示性数 2），M5-4 落库的
// 实体是**闭合**的——开口边恰好 0 条。照字面实现，出口检查在自家数据上永远
// 找不到任何环，"全部通过"这个结果看起来还挺正常。
//
// 所以本文件的口径是：**出口 = 实体上那一小片"法向与巷道走向平行"的封闭面**
// （端盖），无论它是 ALG-21 加的那两个多边形面，还是将来从 CAD 导入的破口环。
// 两者在几何上是同一件事，区别只是前者有端盖、后者没有。实现上统一走
// 「共面聚类 → 取组边界环」，于是：
//
//   - 端盖 = 一个多边形面，自己成一组，边界环就是它自己；
//   - 破口 = 一圈单边，共面聚类后边界环就是那个破口；
//   - 布尔并集后的端盖可能被 SFCGAL 重新三角化成 20 多个三角形，同组内会被
//     重新拼回一个环——这一点很关键：不拼的话一个 24 边形端盖会变成 22 个
//     "出口"，检查结果满屏都是假出口，用户直接不信这个功能。
package geom

import (
	"errors"
	"fmt"
	"math"
	"sort"
	"strings"
)

// ErrTopology 实体拓扑不成立（非流形边 / 端面环串不起来）。
// 服务层据此回 70003，并指出边的坐标。
var ErrTopology = errors.New("geom: 实体拓扑不成立")

// endFaceNormalTolDeg 判定"这一组面是不是端面"的宽松阈值（度）。
//
// 端盖法向与巷道走向平行（0°），侧壁法向与之垂直（90°）。取 45° 作分界：
// 斜切端盖在现场最多偏 20~30°，而弯道处侧壁用"最近中线端点的切向"去比
// 也可能偏到 60°，45° 两边都留足余量。
//
// 注意这是**筛选**阈值，不是判定阈值。真正的出口判定用 NormalAngleTol（默认 15°）。
const endFaceNormalTolDeg = 45.0

// ExitThresholds 出口判定阈值（ALG-23 C2：从 sys_setting 取，不硬编码）。
type ExitThresholds struct {
	// CenterTol 环心到最近中线端点的距离上限（m）。
	CenterTol float64
	// NormalAngleTol 环法向与中线切向的夹角上限（度）。
	NormalAngleTol float64
}

// DefaultExitThresholds ALG-23 的默认值（sys_setting 缺省时用）。
func DefaultExitThresholds() ExitThresholds {
	return ExitThresholds{CenterTol: 0.5, NormalAngleTol: 15}
}

// ExitRing 一个出口候选环。
type ExitRing struct {
	// Seq 序号，1 起。落库时直接写 sur_exit_check.seq。
	Seq int
	// Ring 组成该环的顶点索引。
	Ring []uint32
	// Center 环心（顶点算术平均）。
	Center [3]float64
	// Normal 环平面法向（Newell 法向，已归一化）。
	Normal [3]float64
	// EdgeCount 环的边数（= 顶点数）。设计算例里的 24 / 18 就是它。
	EdgeCount int
	// Distance 端面沿巷道走向偏离最近中线端点的距离 d（m）。
	//
	// 为什么是"沿走向"而不是"环心到端点的三维距离"：断面形心天生偏离中线
	// （拱顶面积大 → 形心在轴线上方，仰拱巷道反之）。三维距离**恒等于**这个
	// 偏心量，0.5 m 的阈值对拱形断面永远失败——实测拱巷端头 0.829 m，于是
	// 每条拱巷/高断面巷的端头都被判成疑似破面，必须人工逐条处置才能开闸。
	// 沿走向投影把两件事分开：「端面在不在设计端点上」才是判据，
	// 「断面对中线偏心多少」是断面形状的固有属性，不该进阈值。
	Distance float64
	// Offset 端面形心相对中线的横向偏移（m）。它是断面的固有偏心，
	// 只用于显示与自检（端点必须落在环的外接圆内），不参与阈值判定。
	Offset float64
	// Radius 环的外接圆半径（m），Offset 的合理性上界。
	Radius float64
	// AngleDeg 环法向与中线切向的夹角（度，0~90）。
	//
	// 取 |dot| 而不是裸夹角：端盖法向朝外，首端朝 −T、尾端朝 +T，裸夹角会
	// 让首端盖恒为 180° 而永远判不成出口。物理上"法向与走向平行"就够，
	// 朝向由端盖在实体的哪一端决定，不该进判定。
	AngleDeg float64
	// IsExit 两个几何条件同时满足（d ≤ CenterTol 且 ang ≤ NormalAngleTol）。
	IsExit bool
	// Suspect 只满足一个条件 → 疑似破面，需要人工判。
	Suspect bool
	// Reason 判定依据，直接给界面显示（"距离 1.870 m 超限 0.500 m"）。
	Reason string
}

// ExitEndpoint 中线端点：设计出口位置 + 该处沿中线向外的切向。
//
// 为什么不是"一条中线折线"：合并实体（ALG-22 的布尔并集）对应多条导线，
// 它们的中线在交叉处并不首尾相接。拼成一条折线会在接缝处造出一个不存在的
// "端点"，那个位置恰好是两个断面相交的地方，于是每次都多报一个假出口。
// 拆成端点列表就没有这个问题：每个端盖各自去找离自己最近的那个端点。
type ExitEndpoint struct {
	Pos     [3]float64
	Tangent [3]float64 // 已归一化，指向实体外侧
}

// EndpointsOfLines 把若干条中线折线展开成端点列表。
func EndpointsOfLines(lines [][][3]float64) []ExitEndpoint {
	out := make([]ExitEndpoint, 0, len(lines)*2)
	for _, line := range lines {
		if len(line) < 2 {
			continue
		}
		out = append(out, ExitEndpoint{
			Pos:     line[0],
			Tangent: endpointTangent(line, 0),
		})
		out = append(out, ExitEndpoint{
			Pos:     line[len(line)-1],
			Tangent: endpointTangent(line, len(line)-1),
		})
	}
	return out
}

// FindExitRings 单条中线的便利入口（绝大多数巷道只有一条导线）。
func FindExitRings(
	verts [][3]float64, faces []SkinFace, centerline [][3]float64, th ExitThresholds,
) ([]ExitRing, error) {
	return FindExitRingsAt(verts, faces, EndpointsOfLines([][][3]float64{centerline}), th)
}

// FindExitRingsAt 从实体几何里找出口候选环。
//
// endpoints 是所有"设计出口位置"（每条导线首尾各一个）。一个环取离它最近的
// 那个端点做判定，因此合并实体里每个端盖都能对上自己那条导线的端点。
func FindExitRingsAt(
	verts [][3]float64, faces []SkinFace, endpoints []ExitEndpoint, th ExitThresholds,
) ([]ExitRing, error) {
	if len(verts) == 0 || len(faces) == 0 {
		return nil, fmt.Errorf("%w: 实体没有面", ErrTopology)
	}
	if len(endpoints) == 0 {
		return nil, fmt.Errorf("%w: 没有任何中线端点，无法判断出口方向", ErrTopology)
	}
	// 非流形边先拦：n_e > 2 时"哪一圈是端面"本身就没有定义，
	// 继续算下去只会得到一堆看着像出口的东西。
	if m := CheckManifold(faces); m.NonManifold > 0 {
		var b strings.Builder
		fmt.Fprintf(&b, "%d 条非流形边（被 3 个以上面共用）", m.NonManifold)
		if len(m.OpenEdgeList) > 0 {
			e := m.OpenEdgeList[0]
			fmt.Fprintf(&b, "，例如 %v—%v", verts[e[0]], verts[e[1]])
		}
		return nil, fmt.Errorf("%w: %s", ErrTopology, b.String())
	}

	groups := coplanarGroups(verts, faces)
	rings := make([]ExitRing, 0, len(groups))
	for gi, g := range groups {
		loop, edges, err := groupBoundaryLoop(faces, g)
		if err != nil {
			return nil, err
		}
		if len(loop) < 3 || edges < 3 {
			continue
		}
		ring := make([][3]float64, 0, len(loop))
		for _, vi := range loop {
			ring = append(ring, verts[vi])
		}
		n := newellNormal(ring)
		if math.Abs(n[0])+math.Abs(n[1])+math.Abs(n[2]) < 1e-12 {
			// 退化环（所有点共线）：不是端面，也不是可信的破口，直接跳过。
			// 报错会让一条几何瑕疵废掉整次检查，而它通常只是侧壁上的一个碎三角。
			continue
		}
		c := centroid(ring)
		ep, d3 := nearestEndpoint(c, endpoints)
		ang := angleDegBetween(n, ep.Tangent)
		axial, off := axialOffsetOf(c, ep, d3)
		radius := ringRadius(ring, c)

		// 端面筛选：法向必须与巷道走向平行（|dot| 大），侧壁会被排除在这里。
		if ang > 90-endFaceNormalTolDeg {
			continue
		}
		r := ExitRing{
			Ring: loop, Center: c, Normal: n, EdgeCount: len(loop),
			Distance: roundTo(axial, 3), Offset: roundTo(off, 3), Radius: roundTo(radius, 3),
			AngleDeg: roundTo(ang, 2),
		}
		dOK := axial <= th.CenterTol+1e-9
		// 端点必须落在端面的外接圆内：真端盖上中线穿过断面内部，形心到轴线的
		// 距离必然小于断面外接圆半径。这一条挡的是"另一条平行巷道的端盖"——
		// 它的走向也对、端面也正，但整片端面平移到了别处。
		oOK := radius <= 1e-9 || off <= radius+1e-9
		aOK := ang <= th.NormalAngleTol+1e-9
		switch {
		case dOK && aOK && oOK:
			r.IsExit = true
			r.Reason = "端面沿走向偏离中线端点 " + fmtM(axial) + " m ≤ " + fmtM(th.CenterTol) +
				" m，法向夹角 " + fmtA(ang) + "° ≤ " + fmtA(th.NormalAngleTol) + "°"
			if off > 1e-6 {
				r.Reason += "（断面形心相对中线偏心 " + fmtM(off) + " m，已按走向投影扣除）"
			}
		case !dOK:
			r.Suspect = true
			r.Reason = "端面沿走向偏离中线端点 " + fmtM(axial) + " m 超限 " + fmtM(th.CenterTol) +
				" m：端盖不在设计端点上，疑似破面或中线画多了，需人工判断"
		case !oOK:
			r.Suspect = true
			r.Reason = "端面形心偏离中线 " + fmtM(off) + " m，超出断面外接圆半径 " +
				fmtM(radius) + " m：这不是本巷道的端盖"
		default:
			r.Suspect = true
			r.Reason = "法向夹角 " + fmtA(ang) + "° 超限 " + fmtA(th.NormalAngleTol) +
				"°：疑似破面，需人工判断"
		}
		r.Seq = gi // 先按组序占位，排序后重编
		rings = append(rings, r)
	}

	// 排序：真出口在前，再按距离升序。界面按这个顺序展示，确认时不容易看漏。
	sort.SliceStable(rings, func(i, j int) bool {
		if rings[i].IsExit != rings[j].IsExit {
			return rings[i].IsExit
		}
		return rings[i].Distance < rings[j].Distance
	})
	for i := range rings {
		rings[i].Seq = i + 1
	}
	return rings, nil
}

// faceGroup 一组共面的面。
type faceGroup struct {
	faces  []int
	normal [3]float64
	// point 组内第一个面的一个顶点，用于共面判定。
	point [3]float64
}

// coplanarGroups 把面按"共面且连通"聚成组。
//
// 为什么必须聚类：CG_3DUnion 会把端盖重新三角化，一个 24 边形端盖变成 22 个
// 三角形。不聚类的话每个三角形都是一个"环"，出口清单里会冒出几十条假出口，
// 而人看第一眼就会把这个功能判定为不可用。
func coplanarGroups(verts [][3]float64, faces []SkinFace) []faceGroup {
	used := make([]bool, len(faces))
	groups := make([]faceGroup, 0, 4)

	for i := range faces {
		if used[i] {
			continue
		}
		if len(faces[i].Ring) < 3 || int(faces[i].Ring[0]) >= len(verts) {
			used[i] = true
			continue
		}
		n := faceNormal(verts, faces[i])
		if norm3(n) < 1e-12 {
			used[i] = true
			continue
		}
		g := faceGroup{faces: []int{i}, normal: n, point: verts[faces[i].Ring[0]]}
		used[i] = true

		// 广度扩展：与组内任一面共享边、且法向一致、且顶点落到同一平面上。
		for changed := true; changed; {
			changed = false
			for j := range faces {
				if used[j] {
					continue
				}
				nj := faceNormal(verts, faces[j])
				if norm3(nj) < 1e-12 {
					used[j] = true
					continue
				}
				if math.Abs(dot3(nj, g.normal)) < math.Cos(degToRad(1.0)) {
					continue
				}
				if !sharesEdge(faces, g.faces, j) {
					continue
				}
				if !onPlane(verts, faces[j], g.point, g.normal) {
					continue
				}
				g.faces = append(g.faces, j)
				used[j] = true
				changed = true
			}
		}
		groups = append(groups, g)
	}
	return groups
}

// groupBoundaryLoop 求一组面在拓扑上的边界环（组内只被引用一次的边）。
//
// 返回的环按首尾相接（不重复首点）；edges 是边界边数，与环顶点数相等。
// 串不成单一闭环时返回 ErrTopology：多段不连（说明这个"端面"被挖了洞或者
// 中间断开了），取任意一段都会得到一个假出口。
func groupBoundaryLoop(faces []SkinFace, g faceGroup) ([]uint32, int, error) {
	cnt := make(map[[2]uint32]int, len(g.faces)*4)
	for _, fi := range g.faces {
		addFaceEdgeCount(cnt, faces[fi])
	}

	adj := make(map[uint32][]uint32, len(cnt))
	edges := 0
	for e, c := range cnt {
		if c != 1 {
			continue
		}
		edges++
		adj[e[0]] = append(adj[e[0]], e[1])
		adj[e[1]] = append(adj[e[1]], e[0])
	}
	if edges < 3 || len(adj) < 3 {
		return nil, 0, nil
	}
	// C1：开口边集合里每个顶点必须恰好出现 2 次，否则串不成闭环（70003）。
	for v, ns := range adj {
		if len(ns) != 2 {
			return nil, 0, fmt.Errorf("%w: 端面边界在顶点 %v 处连接了 %d 条边（应为 2）",
				ErrTopology, v, len(ns))
		}
	}

	// 从任一顶点出发走一圈。
	var start uint32
	for v := range adj {
		start = v
		break
	}
	loop := make([]uint32, 0, edges)
	prev, cur := start, adj[start][0]
	loop = append(loop, start)
	for cur != start {
		loop = append(loop, cur)
		n0, n1 := adj[cur][0], adj[cur][1]
		next := n0
		if n0 == prev {
			next = n1
		}
		prev, cur = cur, next
		if len(loop) > edges {
			// 走过头说明不止一个环（带洞的端面）。这时候报错比随便取一个环好：
			// 取错的那个环会给出一个位置离谱的假出口，用户按它去画控制线，
			// 画完了也永远连不上。
			return nil, 0, fmt.Errorf("%w: 端面边界不连通（边界边 %d 条，走过 %d 个顶点仍在环外）",
				ErrTopology, edges, len(loop))
		}
	}
	if len(loop) != edges {
		return nil, 0, fmt.Errorf("%w: 端面边界分成多段（%d 条边，成环 %d 条）",
			ErrTopology, edges, len(loop))
	}
	return loop, edges, nil
}

func addFaceEdgeCount(cnt map[[2]uint32]int, f SkinFace) {
	k := len(f.Ring)
	for i := 0; i < k; i++ {
		a, b := f.Ring[i], f.Ring[(i+1)%k]
		if a == b {
			continue
		}
		cnt[edgeKey(a, b)]++
	}
}

// faceNormal 面的 Newell 法向（未归一化）。
func faceNormal(verts [][3]float64, f SkinFace) [3]float64 {
	ring := make([][3]float64, 0, len(f.Ring))
	for _, vi := range f.Ring {
		if int(vi) < len(verts) {
			ring = append(ring, verts[vi])
		}
	}
	return newellNormal(ring)
}

// newellNormal Newell 法向：对任意（含非严格共面的）多边形环都稳定，
// 不像"取前三点叉积"那样在三点近共线时给出噪声方向。
func newellNormal(ring [][3]float64) [3]float64 {
	var n [3]float64
	k := len(ring)
	for i := 0; i < k; i++ {
		cur := ring[i]
		nxt := ring[(i+1)%k]
		n[0] += (cur[1] - nxt[1]) * (cur[2] + nxt[2])
		n[1] += (cur[2] - nxt[2]) * (cur[0] + nxt[0])
		n[2] += (cur[0] - nxt[0]) * (cur[1] + nxt[1])
	}
	m := norm3(n)
	if m < 1e-12 {
		return [3]float64{}
	}
	return [3]float64{n[0] / m, n[1] / m, n[2] / m}
}

func norm3(v [3]float64) float64 { return math.Sqrt(dot3(v, v)) }

// nearestEndpoint 最近的中线端点及其距离。
//
// 只比端点，不是比"整条中线上的最近点"：设计的判据原文就是
// "distance(环心, 最近的中线端点)"。用整条中线的话，任何位置贴着中线的
// 侧壁拐角都会被算成 0 距离，出口判定立刻失去区分度。
func nearestEndpoint(c [3]float64, eps []ExitEndpoint) (ExitEndpoint, float64) {
	var best ExitEndpoint
	bestD := math.Inf(1)
	for _, e := range eps {
		if d := dist3(c, e.Pos); d < bestD {
			best, bestD = e, d
		}
	}
	return best, bestD
}

// axialOffsetOf 把「环心 − 中线端点」分解成两个分量：
//
//	axial 沿走向（也就是端面法向）的距离 —— 判据用它；
//	offset 垂直走向的距离 —— 断面对中线的固有偏心，只做自检与显示。
//
// 端盖所在的平面本来就穿过中线端点，所以真端盖的 axial ≈ 0；而断面的形心
// 天生偏离轴线（拱顶面积大），offset 是零点几米到一米。把两者混成三维距离，
// 等于拿"断面形状"去判"端面位置"，拱形断面上必然误判。
func axialOffsetOf(c [3]float64, ep ExitEndpoint, d3 float64) (axial, offset float64) {
	t := ep.Tangent
	if norm3(t) < 1e-9 {
		// 退化中线（两点重合）：没有走向可投影，只能退回三维距离。
		return d3, 0
	}
	v := sub3(c, ep.Pos)
	axial = dot3(v, t)
	offset = norm3(sub3(v, scale3(t, axial)))
	return math.Abs(axial), offset
}

// ringRadius 环的外接圆半径（环心到最远顶点的距离）。
func ringRadius(ring [][3]float64, c [3]float64) float64 {
	var r float64
	for _, p := range ring {
		if d := dist3(p, c); d > r {
			r = d
		}
	}
	return r
}

func scale3(v [3]float64, k float64) [3]float64 {
	return [3]float64{v[0] * k, v[1] * k, v[2] * k}
}

// endpointTangent 端点处沿中线"向外"的切向。
func endpointTangent(line [][3]float64, idx int) [3]float64 {
	var v [3]float64
	if idx == 0 {
		v = sub3(line[0], line[1]) // 首端向外 = 反向
	} else {
		v = sub3(line[idx], line[idx-1])
	}
	m := norm3(v)
	if m < 1e-12 {
		return [3]float64{}
	}
	return [3]float64{v[0] / m, v[1] / m, v[2] / m}
}

// angleDegBetween 两个向量的夹角（0~90 度）——用法向的绝对值，
// 因为端盖朝内朝外都算"与走向平行"。
func angleDegBetween(a, b [3]float64) float64 {
	d := math.Abs(dot3(a, b))
	if d > 1 {
		d = 1
	}
	return math.Acos(d) * 180 / math.Pi
}

func sub3(a, b [3]float64) [3]float64 {
	return [3]float64{a[0] - b[0], a[1] - b[1], a[2] - b[2]}
}

func degToRad(d float64) float64 { return d * math.Pi / 180 }

func onPlane(verts [][3]float64, f SkinFace, p, n [3]float64) bool {
	for _, vi := range f.Ring {
		if int(vi) >= len(verts) {
			return false
		}
		if math.Abs(dot3(sub3(verts[vi], p), n)) > 1e-6 {
			return false
		}
	}
	return true
}

// sharesEdge 面 i 与 faces 里的任一面是否共享一条边。
func sharesEdge(faces []SkinFace, group []int, j int) bool {
	set := make(map[[2]uint32]struct{}, len(group)*4)
	for _, gi := range group {
		addFaceEdges(set, faces[gi])
	}
	k := len(faces[j].Ring)
	for i := 0; i < k; i++ {
		a, b := faces[j].Ring[i], faces[j].Ring[(i+1)%k]
		if _, ok := set[edgeKey(a, b)]; ok {
			return true
		}
	}
	return false
}

func addFaceEdges(set map[[2]uint32]struct{}, f SkinFace) {
	k := len(f.Ring)
	for i := 0; i < k; i++ {
		if f.Ring[i] == f.Ring[(i+1)%k] {
			continue
		}
		set[edgeKey(f.Ring[i], f.Ring[(i+1)%k])] = struct{}{}
	}
}

func edgeKey(a, b uint32) [2]uint32 {
	if a > b {
		return [2]uint32{b, a}
	}
	return [2]uint32{a, b}
}

func fmtM(v float64) string { return trimFloat(v, 3) }
func fmtA(v float64) string { return trimFloat(v, 2) }

func trimFloat(v float64, prec int) string {
	s := fmt.Sprintf("%.*f", prec, v)
	s = strings.TrimRight(s, "0")
	s = strings.TrimRight(s, ".")
	if s == "-0" || s == "" {
		return "0"
	}
	return s
}

// roundTo 保留 n 位小数（服务层与几何层共用同一套取整口径）。
func roundTo(v float64, n int) float64 {
	p := math.Pow(10, float64(n))
	return math.Round(v*p) / p
}

// ParseSurfaceZWKT 解析 PolyhedralSurface Z / TIN Z / MultiPolyhedralSurface Z。
//
// 为什么不复用 ParsePolygonZWKT：那个函数按"第一个环"解析，遇到实体几何会
// 只拿到第一个面，出口检查就只有一个候选，而它恰好总是被判成出口——
// 结果比报错更糟：用户看到"检查通过"，实际上其余三个开口一个都没查。
func ParseSurfaceZWKT(s string) ([][3]float64, []SkinFace, error) {
	t := strings.TrimSpace(s)
	if t == "" {
		return nil, nil, fmt.Errorf("%w: 几何为空", ErrTopology)
	}
	if i := strings.Index(t, ";"); i > 0 {
		t = strings.TrimSpace(t[i+1:]) // 去掉 SRID=0;
	}
	up := strings.ToUpper(t)
	// 接受的类型：面状实体与它们的集合容器。
	//
	// 为什么容器也要收：CG_3DDifference 的输出类型**不稳定**——同样是"两个竖直
	// 棱柱相减"，实测在 psql 里给 POLYHEDRALSURFACE，而喂真实蒙皮实体时给的是
	// GEOMETRYCOLLECTION Z (TIN Z (...))。只认 POLYHEDRALSURFACE 会让裁剪在
	// 第二种输入上直接判"不是面状实体几何"。
	//
	// 刻意不收 POLYGON / MULTIPOLYGON：带内环的面用"最内层括号即环"的解析法会
	// 把内环当成一张独立的面片，体积会凭空多出来。三维布尔的结果是三角化的，
	// 不会带内环，所以不收它们不损失能力。
	if !strings.Contains(up, "POLYHEDRALSURFACE") &&
		!strings.Contains(up, "MULTISURFACE") &&
		!strings.Contains(up, "GEOMETRYCOLLECTION") &&
		!strings.HasPrefix(up, "TIN") && !strings.Contains(up, "TIN Z") &&
		!strings.Contains(up, "TRIANGLE") {
		return nil, nil, fmt.Errorf("%w: 不是面状实体几何：%s",
			ErrTopology, truncateStr(t, 40))
	}

	groups := innermostGroups(t)
	if len(groups) == 0 {
		return nil, nil, fmt.Errorf("%w: 几何里没有环", ErrTopology)
	}

	index := make(map[[3]float64]uint32, len(groups)*4)
	verts := make([][3]float64, 0, len(groups)*4)
	faces := make([]SkinFace, 0, len(groups))

	for _, g := range groups {
		// 用 Raw 而不是 parseCoordList3：这一层是"逐个括号组猜它是不是环"，
		// 遇到点/线这类一两个坐标的组必须**跳过**而不是报错——集合容器里混进
		// 退化构件是常事，报错会把"有个点"升级成"整张曲面不能用"。
		pts, err := parseCoordList3Raw(g)
		if err != nil {
			return nil, nil, err
		}
		if len(pts) < 3 {
			continue
		}
		// WKT 的环首尾重复，几何上是一个点。
		if pts[0] == pts[len(pts)-1] {
			pts = pts[:len(pts)-1]
		}
		if len(pts) < 3 {
			continue
		}
		ring := make([]uint32, 0, len(pts))
		for _, p := range pts {
			vi, ok := index[p]
			if !ok {
				vi = uint32(len(verts))
				verts = append(verts, p)
				index[p] = vi
			}
			ring = append(ring, vi)
		}
		faces = append(faces, SkinFace{Ring: ring})
	}
	if len(faces) == 0 {
		return nil, nil, fmt.Errorf("%w: 解析后没有有效面", ErrTopology)
	}
	return verts, faces, nil
}

// innermostGroups 取出所有不含子括号的括号组内容。
//
// 不管几何是 POLYHEDRALSURFACE（面→环两层）还是 MULTIPOLYHEDRALSURFACE
// （多一层），最内层永远是环。这样就不必为每种类型写一套解析。
func innermostGroups(s string) []string {
	type frame struct {
		start    int
		hasChild bool
	}
	var stack []frame
	var out []string
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '(':
			if len(stack) > 0 {
				stack[len(stack)-1].hasChild = true
			}
			stack = append(stack, frame{start: i})
		case ')':
			if len(stack) == 0 {
				continue
			}
			f := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			if !f.hasChild {
				out = append(out, s[f.start+1:i])
			}
		}
	}
	return out
}

func truncateStr(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "…"
}
