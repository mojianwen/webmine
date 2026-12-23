package calc

import (
	"errors"
	"fmt"
	"math"
	"sort"

	"github.com/daoyuntech/webmine/pkg/geom"
)

// ===== 等高线（B-07）=====
//
// 算法：marching triangles。逐三角形与每个等高面求交，得到零散线段，
// 再按端点把线段串成折线。不引第三方几何库的理由见 pkg/dxf 的包注释（单文件 exe）。
//
// 三个容易做错、都踩过的点：
//
//  1. **顶点恰好落在等高面上时的分类**。用 `z >= z0 记为上方`（而不是"等于就跳过"）。
//     原因：三角形顶点只有上/下两种归属时，异号边数必为偶数（0 或 2），
//     每条穿越边一定成对出现；若把"等于"单独拿出来处理，就会出现**只有 1 个交点**
//     的退化三角形，那条线在此断开。解析算例（整数高程 + 整数等高距）几乎必然撞上。
//
//  2. **端点匹配要靠量化坐标**。相邻两个三角形算出的同一个交点，坐标会差 1e-12 量级
//     （插值顺序不同），用原始 float64 当 map key 永远接不上，结果是"每段都是一条独立短线"。
//     量化到 0.1 mm（1e-4 m）既能让它们相等，又远小于任何工程精度要求。
//
//  3. **层号必须每面单独预算**。2 万面 × 200 层全遍历是 400 万次判定；先按三角形自身的
//     z 范围算出它跨越的层号区间，总工作量就降到 O(面数 × 平均跨层数)，与总层数无关。

// ContourLine 一条等高线（同高程的连续折线）。
type ContourLine struct {
	Elevation float64      `json:"elevation"`
	Points    [][2]float64 `json:"points"`
	Closed    bool         `json:"closed"`
	// Index 是否计曲线（每 IndexEvery 条加粗/换色）。计曲线按高程是否能被
	// Interval*IndexEvery 整除判定，不用"第几条"计数——后者在不同区块上会错位。
	Index bool `json:"index"`
}

// ContourOptions 等高线生成参数。
type ContourOptions struct {
	Interval    float64 // 等高距（m），必须 > 0
	IndexEvery  int     // 每 N 条一条计曲线；<=0 取 5
	MinPoints   int     // 少于该点数的折线丢弃；<=0 取 2
	SimplifyTol float64 // 抽稀容差（m）；<=0 不抽稀
}

// ContourResult 一次等高线生成的完整结果。
type ContourResult struct {
	Interval      float64       `json:"interval"`
	IndexEvery    int           `json:"indexEvery"`
	ZMin          float64       `json:"zMin"`
	ZMax          float64       `json:"zMax"`
	Levels        []float64     `json:"levels"`
	Lines         []ContourLine `json:"lines"`
	TriangleCount int           `json:"triangleCount"`
	SegmentCount  int           `json:"segmentCount"`
	// DroppedLines 因点数不足被丢弃的碎线数（地形边界处的毛刺，如实报出来）
	DroppedLines int `json:"droppedLines"`
}

// tseg 一条待串的线段。
type tseg struct {
	a, b   [2]float64
	level  int
	closed bool
}

// ptKey 量化后的平面点，用作端点匹配的 map key。
type ptKey struct{ x, y int64 }

const contourQuantum = 1e4 // 0.1 mm

func keyOf(p [2]float64) ptKey {
	return ptKey{int64(math.Round(p[0] * contourQuantum)), int64(math.Round(p[1] * contourQuantum))}
}

// Contours 从三角网生成等高线。
func Contours(verts [][3]float64, faces [][3]uint32, opt ContourOptions) (*ContourResult, error) {
	if len(verts) == 0 || len(faces) == 0 {
		return nil, errors.New("三角网为空，无法生成等高线")
	}
	if !(opt.Interval > 0) {
		return nil, errors.New("等高距必须大于 0")
	}
	if opt.IndexEvery <= 0 {
		opt.IndexEvery = 5
	}
	if opt.MinPoints <= 0 {
		opt.MinPoints = 2
	}

	zmin, zmax := math.Inf(1), math.Inf(-1)
	for _, v := range verts {
		zmin = math.Min(zmin, v[2])
		zmax = math.Max(zmax, v[2])
	}
	if !(zmax > zmin) {
		return nil, fmt.Errorf("地形高程无起伏（%g ~ %g），没有等高线可生成", zmin, zmax)
	}

	// 层号 k 对应高程 k*interval。用 k 而不是"累加高程"，避免浮点累积漂移
	// （累加 200 次后 1000 + 0.1*200 会变成 1020.000000000003）。
	k0 := int(math.Ceil(zmin / opt.Interval))
	k1 := int(math.Floor(zmax / opt.Interval))
	// 恰好从 zmin/zmax 整数倍起算时，端面上的线是退化的（整个面在同一高程），跳过
	if math.Abs(float64(k0)*opt.Interval-zmin) < 1e-9 {
		k0++
	}
	if math.Abs(float64(k1)*opt.Interval-zmax) < 1e-9 {
		k1--
	}
	if k1 < k0 {
		return nil, fmt.Errorf("高程范围 %.3f~%.3f 内没有落在整倍数 %g 上的等高面", zmin, zmax, opt.Interval)
	}
	nLevels := k1 - k0 + 1
	levels := make([]float64, nLevels)
	for i := 0; i < nLevels; i++ {
		levels[i] = float64(k0+i) * opt.Interval
	}

	perLevel := make([][]tseg, nLevels)
	segCount := 0

	for fi, f := range faces {
		if int(f[0]) >= len(verts) || int(f[1]) >= len(verts) || int(f[2]) >= len(verts) {
			return nil, fmt.Errorf("第 %d 个三角面索引越界（网格损坏）", fi)
		}
		a, b, c := verts[f[0]], verts[f[1]], verts[f[2]]
		tzmin := math.Min(a[2], math.Min(b[2], c[2]))
		tzmax := math.Max(a[2], math.Max(b[2], c[2]))
		if !(tzmax > tzmin) {
			continue // 水平三角面：不跨越任何等高面，只会贡献退化线
		}
		lo := int(math.Ceil(tzmin / opt.Interval))
		hi := int(math.Floor(tzmax / opt.Interval))
		if lo < k0 {
			lo = k0
		}
		if hi > k1 {
			hi = k1
		}
		if hi < lo {
			continue
		}
		for k := lo; k <= hi; k++ {
			z0 := levels[k-k0]
			pa, oka := crossPoint(a, b, z0)
			pb, okb := crossPoint(b, c, z0)
			pc, okc := crossPoint(c, a, z0)
			var pts [][2]float64
			if oka {
				pts = append(pts, pa)
			}
			if okb {
				pts = append(pts, pb)
			}
			if okc {
				pts = append(pts, pc)
			}
			// 正常是 2 个；3 个只可能出现在"顶点正好在等高面上"的退化情形，
			// 此时三点里有两点重合，取前两个即可。
			if len(pts) < 2 {
				continue
			}
			p, q := pts[0], pts[1]
			if keyOf(p) == keyOf(q) {
				continue // 两点重合，退化成点
			}
			perLevel[k-k0] = append(perLevel[k-k0], tseg{a: p, b: q, level: k - k0})
			segCount++
		}
	}

	out := &ContourResult{
		Interval: opt.Interval, IndexEvery: opt.IndexEvery,
		ZMin: zmin, ZMax: zmax, Levels: levels,
		Lines:         make([]ContourLine, 0, segCount/4),
		TriangleCount: len(faces), SegmentCount: segCount,
	}

	for li := 0; li < nLevels; li++ {
		segs := perLevel[li]
		if len(segs) == 0 {
			continue
		}
		z := levels[li]
		// 计曲线：高程能被 interval*IndexEvery 整除。用 k 判断更稳（避免浮点取模）
		isIndex := (k0+li)%opt.IndexEvery == 0
		lines, closedFlags, dropped := stitch(segs, opt)
		for i, pts := range lines {
			out.Lines = append(out.Lines, ContourLine{
				Elevation: z, Points: pts, Closed: closedFlags[i], Index: isIndex,
			})
		}
		out.DroppedLines += dropped
	}

	// 输出顺序：先按高程升序，同高程按点数降序（长线在前，方便 CAD 里看图）
	sort.SliceStable(out.Lines, func(i, j int) bool {
		if out.Lines[i].Elevation != out.Lines[j].Elevation {
			return out.Lines[i].Elevation < out.Lines[j].Elevation
		}
		return len(out.Lines[i].Points) > len(out.Lines[j].Points)
	})
	if out.Lines == nil {
		out.Lines = []ContourLine{}
	}
	return out, nil
}

// crossPoint 求边 (p,q) 与等高面 z0 的交点平面坐标。
// 分类规则 "z >= z0 记为上方"，见文件头第 1 点：这让顶点恰好落在等高面上时
// 仍能成对出现交点。
func crossPoint(p, q [3]float64, z0 float64) ([2]float64, bool) {
	upP := p[2] >= z0
	upQ := q[2] >= z0
	if upP == upQ {
		return [2]float64{}, false
	}
	dz := q[2] - p[2]
	if math.Abs(dz) < 1e-15 {
		return [2]float64{}, false
	}
	t := (z0 - p[2]) / dz
	// 边界外溢（浮点误差导致 t 微负/微超 1）：夹回端点，避免出现"离三角形 1e-16 外"的点
	if t < 0 {
		t = 0
	} else if t > 1 {
		t = 1
	}
	return [2]float64{p[0] + t*(q[0]-p[0]), p[1] + t*(q[1]-p[1])}, true
}

// stitch 把同一高程上的零散线段串成折线。
//
// 闭合信息**必须在串线时确定**，不能事后用"首尾距离"猜：闭合线会去掉重复的末点，
// 之后首尾是相邻的两个不同点，距离等于边长（远大于任何容差），事后判断必然得出
// Closed=false。这是本节唯一的坑。
func stitch(segs []tseg, opt ContourOptions) (lines [][][2]float64, closed []bool, dropped int) {
	adj := make(map[ptKey][]int, len(segs)*2)
	for i := range segs {
		ka, kb := keyOf(segs[i].a), keyOf(segs[i].b)
		adj[ka] = append(adj[ka], i)
		adj[kb] = append(adj[kb], i)
	}
	used := make([]bool, len(segs))

	for i := range segs {
		if used[i] {
			continue
		}
		used[i] = true
		pts := [][2]float64{segs[i].a, segs[i].b}
		isLoop := false

		// 向两端延伸。用闭包而不是两个函数，是因为两端逻辑完全对称，
		// 只有"取哪一端"不同；写两遍必然会有一边先改后忘。
		extend := func(tail bool) {
			for {
				var cur [2]float64
				if tail {
					cur = pts[len(pts)-1]
				} else {
					cur = pts[0]
				}
				kc := keyOf(cur)
				next := -1
				for _, j := range adj[kc] {
					if !used[j] {
						next = j
						break
					}
				}
				if next < 0 {
					return
				}
				used[next] = true
				other := segs[next].a
				if keyOf(segs[next].a) == kc {
					other = segs[next].b
				}
				if tail {
					if keyOf(other) != kc {
						pts = append(pts, other)
					}
				} else {
					if keyOf(other) != kc {
						pts = append([][2]float64{other}, pts...)
					}
				}
				// 接回起点 → 闭环，停止延伸
				if len(pts) > 2 && keyOf(pts[0]) == keyOf(pts[len(pts)-1]) {
					isLoop = true
					return
				}
			}
		}
		extend(true)
		extend(false)

		// 首尾重合 → 闭线，去掉重复的末点（闭合信息已在上面记下）
		if len(pts) > 2 && keyOf(pts[0]) == keyOf(pts[len(pts)-1]) {
			pts = pts[:len(pts)-1]
			isLoop = true
		}
		if opt.SimplifyTol > 0 && len(pts) > 2 {
			pts = simplifyOpen(pts, opt.SimplifyTol)
		}
		if len(pts) < opt.MinPoints {
			dropped++
			continue
		}
		lines = append(lines, pts)
		closed = append(closed, isLoop)
	}
	return lines, closed, dropped
}

// ringArea2D 鞋带公式（带符号）。
func ringArea2D(pts [][2]float64) float64 {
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

// simplifyOpen Douglas-Peucker 抽稀（开折线），端点保留。
func simplifyOpen(pts [][2]float64, tol float64) [][2]float64 {
	if len(pts) < 3 {
		return pts
	}
	keep := make([]bool, len(pts))
	keep[0], keep[len(pts)-1] = true, true
	var rec func(lo, hi int)
	rec = func(lo, hi int) {
		if hi-lo < 2 {
			return
		}
		maxD, idx := -1.0, -1
		for i := lo + 1; i < hi; i++ {
			d := pointSegDist(pts[i], pts[lo], pts[hi])
			if d > maxD {
				maxD, idx = d, i
			}
		}
		if maxD > tol && idx > 0 {
			keep[idx] = true
			rec(lo, idx)
			rec(idx, hi)
		}
	}
	rec(0, len(pts)-1)
	out := make([][2]float64, 0, len(pts))
	for i, k := range keep {
		if k {
			out = append(out, pts[i])
		}
	}
	return out
}

// pointSegDist 点到线段的最短距离（平面）。
func pointSegDist(p, a, b [2]float64) float64 {
	dx, dy := b[0]-a[0], b[1]-a[1]
	l2 := dx*dx + dy*dy
	if l2 < 1e-18 {
		return math.Hypot(p[0]-a[0], p[1]-a[1])
	}
	t := ((p[0]-a[0])*dx + (p[1]-a[1])*dy) / l2
	if t < 0 {
		t = 0
	} else if t > 1 {
		t = 1
	}
	return math.Hypot(p[0]-(a[0]+t*dx), p[1]-(a[1]+t*dy))
}

// ===== 剖面（B-07）=====

// ProfilePoint 剖面上的一点：Dist 为沿剖切线的累计距离，Z 为地形高程。
type ProfilePoint struct {
	Dist float64 `json:"dist"`
	Z    float64 `json:"z"`
}

// SectionProfile 一条剖切线切出来的地形剖面。
type SectionProfile struct {
	P0       [2]float64     `json:"p0"`
	P1       [2]float64     `json:"p1"`
	Length   float64        `json:"length"`
	ZMin     float64        `json:"zMin"`
	ZMax     float64        `json:"zMax"`
	Points   []ProfilePoint `json:"points"`
	Covered  float64        `json:"covered"`  // 落在 DTM 覆盖范围内的长度（m）
	OutRange float64        `json:"outRange"` // 超出的长度（m）
}

// SectionInput 剖切线参数。
type SectionInput struct {
	P0 [2]float64 // 起点 (E, N)
	P1 [2]float64 // 终点 (E, N)
	// SimplifyTol 抽稀容差（m），<=0 取 0.05。剖面线穿过的三角形可能上千个，
	// 不抽稀的话 DXF 里一条剖面几百个点，人眼看不出差别、文件却大一圈。
	SimplifyTol float64
}

// Section 沿 P0→P1 切三角网，返回地形剖面线。
//
// 为什么只取"三角形边界上的交点"就够：三角形内部是平面，剖面线在单个三角形内
// 就是一段直线，把边界交点按距离排序连起来即为精确剖面（不是近似）。
//
// 剖切线两端不在 DTM 范围内时不报错：返回已覆盖部分并给 OutRange，
// 让人知道"这条线有 120 m 超出了地形边界"，而不是整张图导不出来。
func Section(verts [][3]float64, faces [][3]uint32, in SectionInput) (*SectionProfile, error) {
	if len(verts) == 0 || len(faces) == 0 {
		return nil, errors.New("三角网为空，无法切剖面")
	}
	dx := in.P1[0] - in.P0[0]
	dy := in.P1[1] - in.P0[1]
	length := math.Hypot(dx, dy)
	if length < 1e-6 {
		return nil, errors.New("剖切线长度为零（起点与终点重合）")
	}
	tol := in.SimplifyTol
	if tol <= 0 {
		tol = 0.05
	}

	type hit struct {
		t float64
		z float64
	}
	hits := make([]hit, 0, 256)

	for fi, f := range faces {
		if int(f[0]) >= len(verts) || int(f[1]) >= len(verts) || int(f[2]) >= len(verts) {
			return nil, fmt.Errorf("第 %d 个三角面索引越界（网格损坏）", fi)
		}
		a, b, c := verts[f[0]], verts[f[1]], verts[f[2]]
		// 快速排除：三角形包围盒与剖切线包围盒不相交
		if math.Min(a[0], math.Min(b[0], c[0])) > math.Max(in.P0[0], in.P1[0]) ||
			math.Max(a[0], math.Max(b[0], c[0])) < math.Min(in.P0[0], in.P1[0]) ||
			math.Min(a[1], math.Min(b[1], c[1])) > math.Max(in.P0[1], in.P1[1]) ||
			math.Max(a[1], math.Max(b[1], c[1])) < math.Min(in.P0[1], in.P1[1]) {
			continue
		}
		edges := [3][2][3]float64{{a, b}, {b, c}, {c, a}}
		for _, e := range edges {
			t, u, ok := segSeg(in.P0, in.P1, [2]float64{e[0][0], e[0][1]}, [2]float64{e[1][0], e[1][1]})
			if !ok {
				continue
			}
			z := e[0][2] + u*(e[1][2]-e[0][2])
			hits = append(hits, hit{t: t, z: z})
		}
	}

	sort.Slice(hits, func(i, j int) bool { return hits[i].t < hits[j].t })

	// 合并在同一位置的多条记录（剖面线穿过三角形共享边时，两个三角形各产生一次）。
	// t 容差 1e-9 对应 1 mm 量级的误判风险，可忽略；z 取平均是因为地形连续，
	// 两侧三角形在边界上的高程应当相同，差得明显说明网格有裂缝，平均是最小伤害选择。
	merged := make([]hit, 0, len(hits))
	for _, h := range hits {
		if n := len(merged); n > 0 && math.Abs(merged[n-1].t-h.t) < 1e-9 {
			merged[n-1].z = (merged[n-1].z + h.z) / 2
			continue
		}
		merged = append(merged, h)
	}

	// 端点补齐：起点/终点若在三角形内部，边界交点里不会有它们，
	// 不补的话剖面线会从第一个交点开始，丢掉起始的一小段地形。
	sampler, sErr := TinSampler(tinOf(verts, faces), 0)
	z0, ok0 := 0.0, false
	z1, ok1 := 0.0, false
	if sErr == nil {
		z0, ok0 = sampler(in.P0[0], in.P0[1])
		z1, ok1 = sampler(in.P1[0], in.P1[1])
	}
	if ok0 && (len(merged) == 0 || merged[0].t > 1e-9) {
		merged = append([]hit{{t: 0, z: z0}}, merged...)
	}
	if ok1 && (len(merged) == 0 || merged[len(merged)-1].t < 1-1e-9) {
		merged = append(merged, hit{t: 1, z: z1})
	}
	if len(merged) == 0 {
		return nil, errors.New("剖切线与地形没有交点（线位于 DTM 覆盖范围之外）")
	}

	pts := make([][2]float64, 0, len(merged))
	out := &SectionProfile{P0: in.P0, P1: in.P1, Length: length}
	for _, h := range merged {
		pts = append(pts, [2]float64{h.t * length, h.z})
	}
	// 两端都没覆盖到的长度：用在范围内的 t 区间长度估算
	tMin, tMax := merged[0].t, merged[len(merged)-1].t
	out.Covered = (tMax - tMin) * length
	out.OutRange = length - out.Covered
	if out.OutRange < 1e-6 {
		out.OutRange = 0
	}

	if tol > 0 && len(pts) > 2 {
		pts = simplifyOpen(pts, tol)
	}
	if sErr != nil {
		return nil, sErr
	}
	dense := make([][2]float64, 0, len(pts))
	for index, point := range pts {
		if index > 0 {
			previous := pts[index-1][0]
			span := point[0] - previous
			steps := math.Ceil(span / 5)
			if steps > 1000000 || len(dense) > 1000000 {
				return nil, errors.New("剖面过长，请缩短剖切线")
			}
			for step := 1; step < int(steps); step++ {
				distance := previous + float64(step)*span/steps
				fraction := distance / length
				if elevation, covered := sampler(in.P0[0]+fraction*dx, in.P0[1]+fraction*dy); covered {
					dense = append(dense, [2]float64{distance, elevation})
				}
			}
		}
		dense = append(dense, point)
	}
	pts = dense
	out.Points = make([]ProfilePoint, 0, len(pts))
	out.ZMin, out.ZMax = math.Inf(1), math.Inf(-1)
	for _, p := range pts {
		out.Points = append(out.Points, ProfilePoint{Dist: p[0], Z: p[1]})
		out.ZMin = math.Min(out.ZMin, p[1])
		out.ZMax = math.Max(out.ZMax, p[1])
	}
	if len(out.Points) < 2 {
		return nil, errors.New("剖面有效点不足 2 个，无法成图")
	}
	return out, nil
}

// tinOf 组一份 TriMesh 给采样器用。
func tinOf(verts [][3]float64, faces [][3]uint32) geom.TriMesh {
	return geom.TriMesh{Vertices: verts, Faces: faces}
}

// segSeg 求线段 P0P1 与线段 AB 的交，返回 (t, u) 与是否相交。
// t 沿 P0P1，u 沿 AB，均在 [0,1]。
func segSeg(p0, p1, a, b [2]float64) (t, u float64, ok bool) {
	dx, dy := p1[0]-p0[0], p1[1]-p0[1]
	ex, ey := b[0]-a[0], b[1]-a[1]
	den := dx*ey - dy*ex
	if math.Abs(den) < 1e-12 {
		return 0, 0, false // 平行或共线：共线情形由相邻边覆盖，不单独处理
	}
	wx, wy := a[0]-p0[0], a[1]-p0[1]
	t = (wx*ey - wy*ex) / den
	u = (wx*dy - wy*dx) / den
	const eps = 1e-9
	if t < -eps || t > 1+eps || u < -eps || u > 1+eps {
		return 0, 0, false
	}
	return math.Max(0, math.Min(1, t)), math.Max(0, math.Min(1, u)), true
}
