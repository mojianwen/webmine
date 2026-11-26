// skin.go 巷道实体蒙皮构网（ALG-21 / BR-33 / F-E06）。
//
// 只做拓扑，不做几何运算：面片怎么连、点怎么对齐、流形成不成立，全在这里；
// 体积交叉校验用 SFCGAL 的 CG_Volume 在 SQL 侧做（见 internal/survey/solid_service.go）。
//
// 为什么必须先把断面点数统一：
//
//	相邻两个断面一个 24 点、一个 29 点，直接连会得到"第 24 点连到第 29 点"的扭曲
//	面片——实体自交、体积偏大，而且**照样能算出一个很像样的数**。这是 EX-54
//	（实体自交）最常见的成因，所以重采样不是优化，是前提。
//
// 为什么重采样要按弧长等分、不能按顶点序号等分：
//
//	断面的顶点密度天然不均匀（墙角密、拱顶疏）。按序号等分会让两个形状相同的
//	断面在同一个 j 上取到不同的物理位置，连出来的面整体扭转，体积偏差可达几个百分点。
package geom

import (
	"errors"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
)

// ErrSkinParam 蒙皮输入不成立（断面数、点数、桩号、闭环等）。
var ErrSkinParam = errors.New("geom: 蒙皮参数不成立")

const (
	// SkinMinSections 算法层能构网的最少断面数。
	//
	// 注意这里给 2 而不是 3：ALG-21 的体积算例本身就是两个断面（63.2080 m³），
	// 算法必须能算出来。**业务门槛**（BR-33 要求 ≥3 个断面，否则 70005）由服务层
	// 把关，见 internal/survey/solid_service.go。把业务规则塞进纯函数只会让算例
	// 无法复现，而算例是这类几何代码唯一可信的对照物。
	SkinMinSections = 2
	// SkinMinRingPoints 单个断面最少点数（三角形断面）。
	SkinMinRingPoints = 3
	// SkinMaxRingPoints 单个断面点数上限。API-142 的 resampleCount 上限也是 400，
	// 再大只会让 POLYHEDRALSURFACE 的 WKT 膨胀到 MB 级，而不会有任何精度收益。
	SkinMaxRingPoints = 400
)

// SkinSection 蒙皮输入的一个断面。
//
// Ring 是**世界坐标**闭合环，首尾不重复（重复末点会被自动去掉）。
// 之所以不在 pkg/geom 里做局部→世界的换算：那是坐标基的业务约定（ALG-21 C4 的
// 「断面须落在中线上」），属于 internal 层；这里只认「一串三维点组成的闭环」。
type SkinSection struct {
	Station float64
	Ring    [][3]float64
}

// SkinInput 蒙皮输入。
type SkinInput struct {
	Sections []SkinSection
	// ResampleN 每个断面统一到的点数；<=0 时取各断面最大点数。
	ResampleN int
	// AlignRef 起点对齐基准：bottom_left（默认）/ centroid。
	AlignRef string
}

// SkinFace 一个面。三角形 3 个索引，端盖 N 个索引。
//
// 端盖刻意不用「中心点 + 三角扇」：往端盖平面里加中心点属于退化（中心点与端盖
// 共面），欧拉示性数不适用，面/点/边的闭式断言全部失效。保持多边形面之后
// F=2N(m−1)+2、V=N·m、E=2N(m−1)+N·m 三条式子恒成立。要三角化是导出 glTF 时才做的事。
type SkinFace struct {
	Ring []uint32
}

// SkinResult 蒙皮结果。
type SkinResult struct {
	Vertices [][3]float64
	Faces    []SkinFace

	VertexCount int
	FaceCount   int
	EdgeCount   int

	// VolumePrism 棱柱公式体积 V=Σ(L/2)(Aᵢ+Aᵢ₊₁)——设计文档给的口径。
	VolumePrism float64
	// VolumeMesh 三角面有向体积和（散度定理），是实体真实的封闭体积。
	// 两者应当接近（设计给 0.5% 容差）；差很多说明断面形状变化剧烈或绕向反了。
	VolumeMesh float64

	// SectionAreas 各断面面积（Newell 法向模长），单位 m²。
	SectionAreas []float64
	// SectionSteps 相邻断面间距，长度 = 断面数 − 1。
	SectionSteps []float64

	ResampleN int
	Flipped   bool // 面片整体翻转过（说明原始绕向与坐标基约定相反）
	Warnings  []string
}

// Skin 断面连面成闭合实体。
func Skin(in SkinInput) (*SkinResult, error) {
	secs := in.Sections
	if len(secs) < SkinMinSections {
		return nil, fmt.Errorf("%w：断面数 %d，至少需要 %d 个才能判断扭转方向",
			ErrSkinParam, len(secs), SkinMinSections)
	}
	// 桩号必须严格递增：两个断面同桩号意味着零厚度，连出来的面片退化。
	for i := 1; i < len(secs); i++ {
		if !(secs[i].Station > secs[i-1].Station) {
			return nil, fmt.Errorf("%w：第 %d 个断面桩号 %v 未大于前一个 %v（必须严格递增）",
				ErrSkinParam, i+1, secs[i].Station, secs[i-1].Station)
		}
	}

	rings := make([][][3]float64, len(secs))
	maxPts := 0
	for i, s := range secs {
		r := dedupeClosedRing(s.Ring)
		if len(r) < SkinMinRingPoints {
			return nil, fmt.Errorf("%w：第 %d 个断面只有 %d 个有效点（至少 %d 个）",
				ErrSkinParam, i+1, len(r), SkinMinRingPoints)
		}
		rings[i] = r
		if len(r) > maxPts {
			maxPts = len(r)
		}
	}

	n := in.ResampleN
	if n <= 0 {
		n = maxPts
	}
	if n < SkinMinRingPoints || n > SkinMaxRingPoints {
		return nil, fmt.Errorf("%w：每断面点数 %d 超出 [%d, %d]",
			ErrSkinParam, n, SkinMinRingPoints, SkinMaxRingPoints)
	}

	unified := make([][][3]float64, len(rings))
	for i, r := range rings {
		unified[i] = resampleRing(r, n)
	}
	// 起点对齐：不做这一步，两个断面只是"点数相同"，同一个 j 仍可能指向不同的物理角点。
	for i := 1; i < len(unified); i++ {
		unified[i] = alignRing(unified[i-1], unified[i], in.AlignRef)
	}

	res := &SkinResult{ResampleN: n}
	if len(secs) == 2 {
		// 两个断面时"有没有扭转"没有任何旁证：对齐算法算出的偏移在数学上就是
		// 唯一最优，但错了也不会露馅。业务上 BR-33 本来就要求 ≥3，这里只提示。
		res.Warnings = append(res.Warnings,
			"只有 2 个断面：扭转方向无法交叉验证，建议至少 3 个断面")
	}
	m := len(unified)
	res.Vertices = make([][3]float64, 0, n*m)
	for _, r := range unified {
		res.Vertices = append(res.Vertices, r...)
	}
	res.VertexCount = n * m

	// 相邻断面连面：每个 j 出两个三角形。
	// 绕向按「从起点看向终点逆时针」，最终再用有向体积校验一次——绕向反了
	// 体积是负的，翻一下就对了；但那说明基向量的约定有问题，要留告警。
	for i := 0; i+1 < m; i++ {
		base := uint32(i * n)
		next := uint32((i + 1) * n)
		for j := 0; j < n; j++ {
			j1 := uint32((j + 1) % n)
			res.Faces = append(res.Faces,
				SkinFace{Ring: []uint32{base + uint32(j), base + j1, next + j1}},
				SkinFace{Ring: []uint32{base + uint32(j), next + j1, next + uint32(j)}},
			)
		}
	}

	// 端盖：首断面朝 −T、尾断面朝 +T。相对断面环序，一端反向、一端正向。
	//
	// 哪一端反、哪一端正不是靠推理定的，是靠有向体积量出来的：绕向整体的
	// 「正/反」由上游断面环决定（M5-2 生成的是逆时针），但端盖的朝向必须与
	// 侧壁配成一对，否则体积恰好少掉 2/3——而 ST_Volume 只会安静地返回一个
	// 小了三倍的数，不会报错。本文件初版就踩了这条，靠 n=4 的立方体算例
	// （prism=40、mesh=13.33）才暴露出来。
	first := make([]uint32, n)
	last := make([]uint32, n)
	for j := 0; j < n; j++ {
		first[j] = uint32(n - 1 - j)  // 反向
		last[j] = uint32((m-1)*n + j) // 正向
	}
	res.Faces = append(res.Faces, SkinFace{Ring: first}, SkinFace{Ring: last})

	res.FaceCount = len(res.Faces)
	res.EdgeCount = countEdges(res.Faces)
	res.VolumeMesh = signedVolume(res.Vertices, res.Faces)

	// 面片朝向拿不准（断面环的绕向由上游决定），这里用有向体积兜底。
	// 体积为负 = 所有面都朝内，整体翻一次；这比纠结端盖该正还是该反更可靠。
	if res.VolumeMesh < 0 {
		for _, f := range res.Faces {
			for l, r := 0, len(f.Ring)-1; l < r; l, r = l+1, r-1 {
				f.Ring[l], f.Ring[r] = f.Ring[r], f.Ring[l]
			}
		}
		res.VolumeMesh = -res.VolumeMesh
		res.Flipped = true
		res.Warnings = append(res.Warnings,
			"断面环的绕向与坐标基约定相反，面片已整体翻转：请检查断面的生成方向")
	}

	res.SectionAreas = make([]float64, m)
	for i, r := range unified {
		res.SectionAreas[i] = ringArea(r)
		if res.SectionAreas[i] <= 0 {
			return nil, fmt.Errorf("%w：第 %d 个断面面积算出来是 %v（点列共线或重复）",
				ErrSkinParam, i+1, res.SectionAreas[i])
		}
	}
	res.SectionSteps = make([]float64, 0, m-1)
	var prism float64
	for i := 0; i+1 < m; i++ {
		// 步距用桩号差，不用相邻断面的空间距离：站序是现场量出来的里程，
		// 而空间距离在拐弯处会短于里程，用它算体积会系统性偏小。
		l := secs[i+1].Station - secs[i].Station
		res.SectionSteps = append(res.SectionSteps, l)
		prism += l / 2 * (res.SectionAreas[i] + res.SectionAreas[i+1])
	}
	res.VolumePrism = prism

	return res, nil
}

// Manifold 流形判据（ALG-21 有效性）。
//
// 为什么不用「边与边求交」判断自交：n 个三角形的两两求交是 O(n²)，一条 300 m
// 的巷道就有上万个面，算不动。闭合流形实体有个必要条件：每条边被恰好 2 个面引用。
// 出现 1 次是有开口，出现 3 次以上一定有面片重叠——两种病都能抓到，代价 O(n)。
type Manifold struct {
	IsClosed     bool
	OpenEdges    int
	NonManifold  int
	OpenEdgeList [][2]uint32
}

// CheckManifold 统计边-面邻接。
func CheckManifold(faces []SkinFace) Manifold {
	type edge struct{ a, b uint32 }
	cnt := make(map[edge]int, len(faces)*2)
	for _, f := range faces {
		k := len(f.Ring)
		for i := 0; i < k; i++ {
			a, b := f.Ring[i], f.Ring[(i+1)%k]
			if a == b {
				continue
			}
			if a > b {
				a, b = b, a
			}
			cnt[edge{a, b}]++
		}
	}
	var res Manifold
	for e, c := range cnt {
		switch {
		case c == 1:
			res.OpenEdges++
			// 最多留 32 条，够定位问题又不至于把错误信息撑爆。
			if len(res.OpenEdgeList) < 32 {
				res.OpenEdgeList = append(res.OpenEdgeList, [2]uint32{e.a, e.b})
			}
		case c > 2:
			res.NonManifold++
		}
	}
	sort.Slice(res.OpenEdgeList, func(i, j int) bool {
		if res.OpenEdgeList[i][0] != res.OpenEdgeList[j][0] {
			return res.OpenEdgeList[i][0] < res.OpenEdgeList[j][0]
		}
		return res.OpenEdgeList[i][1] < res.OpenEdgeList[j][1]
	})
	res.IsClosed = res.OpenEdges == 0 && res.NonManifold == 0
	return res
}

// dedupeClosedRing 去掉重复的末点（WKT 的环首尾重复，几何上是一个点）。
func dedupeClosedRing(r [][3]float64) [][3]float64 {
	if len(r) >= 2 {
		a, b := r[0], r[len(r)-1]
		if math.Abs(a[0]-b[0]) < 1e-9 && math.Abs(a[1]-b[1]) < 1e-9 && math.Abs(a[2]-b[2]) < 1e-9 {
			return r[:len(r)-1]
		}
	}
	return r
}

// resampleRing 沿轮廓按弧长等分取 n 个点（含起点、不含末点）。
func resampleRing(ring [][3]float64, n int) [][3]float64 {
	k := len(ring)
	if k == n {
		return append([][3]float64(nil), ring...)
	}
	// 累加段长（闭合：最后一点回到第一点）
	cum := make([]float64, k+1)
	for i := 0; i < k; i++ {
		cum[i+1] = cum[i] + dist3(ring[i], ring[(i+1)%k])
	}
	total := cum[k]
	if total <= 0 {
		// 全部点重合：交给上层按面积判失败。这里原样返回避免除零。
		return append([][3]float64(nil), ring...)
	}
	out := make([][3]float64, n)
	seg := 0
	for j := 0; j < n; j++ {
		s := total * float64(j) / float64(n)
		for seg < k-1 && cum[seg+1] < s {
			seg++
		}
		segLen := cum[seg+1] - cum[seg]
		t := 0.0
		if segLen > 1e-12 {
			t = (s - cum[seg]) / segLen
		}
		a, b := ring[seg], ring[(seg+1)%k]
		out[j] = [3]float64{
			a[0] + (b[0]-a[0])*t,
			a[1] + (b[1]-a[1])*t,
			a[2] + (b[2]-a[2])*t,
		}
	}
	return out
}

// alignRing 让 cur 的起点与 prev 对齐，避免相邻断面之间整体扭转。
//
// 做法：把 cur 循环平移 k 位，取「对应点距离之和」最小的那个 k。
// 这比「找最左下角」稳：断面形状变化时最左下角可能换到另一个顶点上，
// 而全局距离和不会。
func alignRing(prev, cur [][3]float64, ref string) [][3]float64 {
	n := len(cur)
	if n == 0 || len(prev) != n {
		return cur
	}
	// centroid 基准：先把首断面的起点挪到离质心最近的点上，后续仍按距离和跟。
	if ref == "centroid" {
		prev = rotateToNearest(prev, centroid(prev))
	}
	bestShift, bestCost := 0, math.Inf(1)
	for k := 0; k < n; k++ {
		var cost float64
		for j := 0; j < n; j++ {
			cost += dist3(prev[j], cur[(j+k)%n])
		}
		if cost < bestCost {
			bestCost, bestShift = cost, k
		}
	}
	if bestShift == 0 {
		return cur
	}
	out := make([][3]float64, n)
	for j := 0; j < n; j++ {
		out[j] = cur[(j+bestShift)%n]
	}
	return out
}

// rotateToNearest 把环旋转到「离 target 最近的点」作起点。
func rotateToNearest(ring [][3]float64, target [3]float64) [][3]float64 {
	n := len(ring)
	best, bestD := 0, math.Inf(1)
	for i := 0; i < n; i++ {
		if d := dist3(ring[i], target); d < bestD {
			bestD, best = d, i
		}
	}
	if best == 0 {
		return ring
	}
	out := make([][3]float64, n)
	for j := 0; j < n; j++ {
		out[j] = ring[(j+best)%n]
	}
	return out
}

func centroid(ring [][3]float64) [3]float64 {
	var c [3]float64
	for _, p := range ring {
		c[0] += p[0]
		c[1] += p[1]
		c[2] += p[2]
	}
	n := float64(len(ring))
	return [3]float64{c[0] / n, c[1] / n, c[2] / n}
}

// ringArea 多边形面积（Newell 法向的模长 / 2）。
//
// 用 Newell 而不是投影到某个轴平面做鞋带：巷道断面可以是倾斜的（沿倾斜巷道
// 放样），投影到 XY 会按 cos(倾角) 缩小面积，倾角 45° 时少 29%，而图形看着正常。
func ringArea(r [][3]float64) float64 {
	var nx, ny, nz float64
	n := len(r)
	for i := 0; i < n; i++ {
		a, b := r[i], r[(i+1)%n]
		nx += (a[1] - b[1]) * (a[2] + b[2])
		ny += (a[2] - b[2]) * (a[0] + b[0])
		nz += (a[0] - b[0]) * (a[1] + b[1])
	}
	return math.Sqrt(nx*nx+ny*ny+nz*nz) / 2
}

// signedVolume 三角面有向体积和（散度定理）。闭合且面朝外时为正。
func signedVolume(verts [][3]float64, faces []SkinFace) float64 {
	var v float64
	for _, f := range faces {
		if len(f.Ring) < 3 {
			continue
		}
		p0 := verts[f.Ring[0]]
		for i := 1; i+1 < len(f.Ring); i++ {
			p1 := verts[f.Ring[i]]
			p2 := verts[f.Ring[i+1]]
			v += dot3(p0, cross3(p1, p2))
		}
	}
	return v / 6
}

func countEdges(faces []SkinFace) int {
	type edge struct{ a, b uint32 }
	set := make(map[edge]struct{}, len(faces)*2)
	for _, f := range faces {
		k := len(f.Ring)
		for i := 0; i < k; i++ {
			a, b := f.Ring[i], f.Ring[(i+1)%k]
			if a == b {
				continue
			}
			if a > b {
				a, b = b, a
			}
			set[edge{a, b}] = struct{}{}
		}
	}
	return len(set)
}

func dist3(a, b [3]float64) float64 {
	dx, dy, dz := a[0]-b[0], a[1]-b[1], a[2]-b[2]
	return math.Sqrt(dx*dx + dy*dy + dz*dz)
}

func cross3(a, b [3]float64) [3]float64 {
	return [3]float64{
		a[1]*b[2] - a[2]*b[1],
		a[2]*b[0] - a[0]*b[2],
		a[0]*b[1] - a[1]*b[0],
	}
}

func dot3(a, b [3]float64) float64 { return a[0]*b[0] + a[1]*b[1] + a[2]*b[2] }

// PolyhedralWKT 把蒙皮结果写成 POLYHEDRALSURFACE Z，交给 SFCGAL 做体积/布尔。
//
// 为什么走 WKT 文本而不是二进制：SFCGAL 只认 geometry，PostGIS 没有「从 WKB
// 构造 polyhedral surface」的便捷入口；而这条链路的实体面数在万级，WKT 的
// 文本开销（约 40 字节/点）换来的是一次 ST_GeomFromText 调用，比按面 INSERT
// 再 ST_Collect 快得多。
func PolyhedralWKT(verts [][3]float64, faces []SkinFace) string {
	var b strings.Builder
	b.Grow(len(faces) * 64)
	b.WriteString("POLYHEDRALSURFACE Z(")
	for fi, f := range faces {
		if fi > 0 {
			b.WriteByte(',')
		}
		b.WriteString("((")
		for i, idx := range f.Ring {
			if i > 0 {
				b.WriteByte(',')
			}
			writeCoord3(&b, verts[idx])
		}
		// 环必须闭合：把首点再写一遍
		b.WriteByte(',')
		writeCoord3(&b, verts[f.Ring[0]])
		b.WriteString("))")
	}
	b.WriteByte(')')
	return b.String()
}

func writeCoord3(b *strings.Builder, p [3]float64) {
	b.WriteString(strconv.FormatFloat(p[0], 'f', 6, 64))
	b.WriteByte(' ')
	b.WriteString(strconv.FormatFloat(p[1], 'f', 6, 64))
	b.WriteByte(' ')
	b.WriteString(strconv.FormatFloat(p[2], 'f', 6, 64))
}

// ParsePolygonZWKT 解析 POLYGON Z 的外环（世界坐标）。
//
// 断面在库里是 POLYGON Z，蒙皮要用它的三维环。包里已有的 ParsePolygonWKT 只处理
// 二维，拿它读 Z 会静默把高程丢掉——断面全部塌到 z=0，实体变成一块平板，
// 体积还在算、还是正数，但完全不是那个东西。
func ParsePolygonZWKT(s string) ([][3]float64, error) {
	t := strings.TrimSpace(s)
	up := strings.ToUpper(t)
	if !strings.HasPrefix(up, "POLYGON") {
		return nil, fmt.Errorf("不是 POLYGON 的 WKT：%q", truncate(t, 40))
	}
	body := strings.TrimSpace(t[len("POLYGON"):])
	if body != "" && (body[0] == 'Z' || body[0] == 'z') {
		body = strings.TrimSpace(body[1:])
	}
	ring, err := firstRingBody(body)
	if err != nil {
		return nil, err
	}
	return parseCoordList3(ring)
}

// firstRingBody 从 "((x y z,...),(...))" 里取第一个环的内容（不含括号）。
func firstRingBody(body string) (string, error) {
	start := strings.Index(body, "((")
	if start < 0 {
		return "", errors.New("POLYGON 缺少双括号")
	}
	rest := body[start+2:]
	depth := 1
	for i := 0; i < len(rest); i++ {
		switch rest[i] {
		case '(':
			depth++
		case ')':
			depth--
			if depth == 0 {
				return rest[:i], nil
			}
		}
	}
	return "", errors.New("POLYGON 环括号不配对")
}

// parseCoordList3Raw 解析 "x y z, x y z, ..." 的坐标串，**不检查点数**。
//
// 之所以拆出 Raw 版本：POINT 只有 1 个坐标、LINESTRING 只有 2 个，
// 而环至少要 3 个。把"至少 3 点"塞进通用解析器，会让出口点与中线
// 那两个解析函数永远失败——错误信息还是"环只有 1 个点（至少 3 个）"，
// 看着像几何数据坏了，实际是解析器用错了。
func parseCoordList3Raw(s string) ([][3]float64, error) {
	parts := strings.Split(s, ",")
	pts := make([][3]float64, 0, len(parts))
	for _, p := range parts {
		if strings.TrimSpace(p) == "" {
			continue
		}
		fields := strings.Fields(strings.TrimSpace(p))
		if len(fields) < 3 {
			return nil, fmt.Errorf("坐标点缺少 Z 值：%q（断面必须是三维环）", truncate(p, 30))
		}
		var v [3]float64
		for i := 0; i < 3; i++ {
			f, err := strconv.ParseFloat(fields[i], 64)
			if err != nil {
				return nil, fmt.Errorf("坐标分量不是数字：%q", fields[i])
			}
			v[i] = f
		}
		pts = append(pts, v)
	}
	return pts, nil
}

// parseCoordList3 解析断面环：在 Raw 之上加"至少 3 点"的约束。
func parseCoordList3(s string) ([][3]float64, error) {
	pts, err := parseCoordList3Raw(s)
	if err != nil {
		return nil, err
	}
	if len(pts) < SkinMinRingPoints {
		return nil, fmt.Errorf("环只有 %d 个点（至少 %d 个）", len(pts), SkinMinRingPoints)
	}
	return pts, nil
}
