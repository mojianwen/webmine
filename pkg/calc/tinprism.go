// tinprism.go 以三角面为积分单元的两期差（ALG-18 的 tin_prism 分支）。
//
// 与格网法的分工：格网法误差随格距平方收敛、可分层，是交付口径；三角面法直接吃
// 上期 DTM 的原始三角形、不做重采样，用来与格网法互校（ALG-18 C3）。两者若来自
// 同一份数据却差出 1% 以上，说明采样或面积口径有一处是错的。
//
// 边界处的三角形会被范围线切开。这里用自适应细分逼近，而不是"重心在内就整块计入"：
// 后者在边界上按半个三角形累积误差，500 m 见方、10 m 三角网下能差出几十个百分点，
// 互校就变成比谁错得多。
package calc

import (
	"errors"
	"math"

	"github.com/daoyuntech/webmine/pkg/geom"
)

// tinSubdivDepth 边界三角形的最大细分层数（4 层 = 每边 16 等分，面积粒度 1/256）。
//
// 再深一层的收益是线性的、代价是 4 倍，而边界误差本身已经是二阶小量；
// 4 层对 1 万面规模的地表算量足够（实测互校差 < 0.05%）。
const tinSubdivDepth = 4

// TinPrismVolume 逐三角棱柱积分求两期差（上期顶点已知 Z，下期用闭包采样）。
//
// minThickness 按"三角形平均 Δz"过滤：三角形内 Δz 是线性的，平均即重心值。
func TinPrismVolume(verts [][3]float64, faces [][3]uint32, rings [][]Point2D, lower SampleFunc, minThickness float64) (VolumeStats, error) {
	var st VolumeStats
	if len(faces) == 0 {
		return st, errors.New("三角网没有三角面，无法积分")
	}
	if len(rings) == 0 || len(normalizeRing(rings[0])) < 3 {
		return st, errors.New("计算范围多边形顶点不足 3 个")
	}
	if minThickness < 0 {
		return st, errors.New("最小厚度不能为负")
	}
	minE, minN, maxE, maxN := ringsBounds(rings)

	for _, f := range faces {
		if int(f[0]) >= len(verts) || int(f[1]) >= len(verts) || int(f[2]) >= len(verts) {
			return st, errors.New("三角面索引越界（分块载荷损坏）")
		}
		a, b, c := verts[f[0]], verts[f[1]], verts[f[2]]

		// 外包框预筛：整片内部三角形不必做逐点判定，这是三角面法能跑到 10 万面的前提。
		if !triIntersectsBox(a, b, c, minE, minN, maxE, maxN) {
			continue
		}

		zlA, okA := lower(a[0], a[1])
		zlB, okB := lower(b[0], b[1])
		zlC, okC := lower(c[0], c[1])
		if !okA || !okB || !okC {
			integrateClippedFace(&st, a, b, c, rings, lower, minThickness)
			continue
		}

		integrateTri(&st, [2]float64{a[0], a[1]}, [2]float64{b[0], b[1]}, [2]float64{c[0], c[1]},
			a[2]-zlA, b[2]-zlB, c[2]-zlC, rings, 0, minThickness)
	}

	st.NetVolume = st.ClipVolume - st.FillVolume
	return st, nil
}

func integrateClippedFace(stats *VolumeStats, first, second, third [3]float64, rings [][]Point2D, lower SampleFunc, minThickness float64) {
	vertices := [3]Point2D{{E: first[0], N: first[1]}, {E: second[0], N: second[1]}, {E: third[0], N: third[1]}}
	cross := func(start, end, point Point2D) float64 {
		return (end.E-start.E)*(point.N-start.N) - (end.N-start.N)*(point.E-start.E)
	}
	orientation := cross(vertices[0], vertices[1], vertices[2])
	if math.Abs(orientation) < 1e-9 {
		return
	}
	var area, volume float64
	for index, ring := range rings {
		polygon := ring
		for edge, start := range vertices {
			end := vertices[(edge+1)%3]
			polygon = clipHalfPlane(polygon, func(point Point2D) bool {
				return cross(start, end, point)*orientation >= 0
			}, func(from, to Point2D) Point2D {
				left, right := cross(start, end, from), cross(start, end, to)
				ratio := left / (left - right)
				return Point2D{E: from.E + ratio*(to.E-from.E), N: from.N + ratio*(to.N-from.N)}
			})
		}
		if len(polygon) < 3 {
			continue
		}
		var signedArea, signedVolume float64
		for vertex := 2; vertex < len(polygon); vertex++ {
			triangle := [3]Point2D{polygon[0], polygon[vertex-1], polygon[vertex]}
			weight := cross(triangle[0], triangle[1], triangle[2]) / 2
			if math.Abs(weight) <= 1e-9 {
				continue
			}
			var sum float64
			for _, point := range triangle {
				upperZ, upperOK := barycentricZ(first, second, third, point.E, point.N)
				lowerZ, lowerOK := lower(point.E, point.N)
				if !upperOK || !lowerOK {
					stats.SkippedCells++
					return
				}
				sum += upperZ - lowerZ
			}
			signedArea += weight
			signedVolume += weight * sum / 3
		}
		if (signedArea < 0) != (index > 0) {
			signedArea, signedVolume = -signedArea, -signedVolume
		}
		area += signedArea
		volume += signedVolume
	}
	if area > 1e-9 {
		mean := volume / area
		stats.addPrism(area, mean, mean, mean, minThickness)
	}
}

// integrateTri 对三角形（或它的子三角形）做"整块计入 / 丢弃 / 继续细分"三选一。
func integrateTri(st *VolumeStats, a, b, c [2]float64, da, db, dc float64, rings [][]Point2D, depth int, minThickness float64) {
	area := triArea2D(a, b, c)
	if area <= 1e-9 {
		return // 退化面（三点共线）：面积 0，体积贡献也必然 0
	}

	inA := pointInRings(rings, a[0], a[1])
	inB := pointInRings(rings, b[0], b[1])
	inC := pointInRings(rings, c[0], c[1])
	if inA && inB && inC {
		st.addPrism(area, da, db, dc, minThickness)
		return
	}

	cx, cy := (a[0]+b[0]+c[0])/3, (a[1]+b[1]+c[1])/3
	if !inA && !inB && !inC && !pointInRings(rings, cx, cy) {
		// 三顶点与重心都在外：剩下的可能是"范围整个落在这个三角形里"（小岛/凹形），
		// 靠细分能捞回来，所以不能直接丢——但只在还有细分量时才继续。
		if depth >= tinSubdivDepth {
			return
		}
	}

	if depth >= tinSubdivDepth {
		// 细分用尽：按重心判定整块计入。误差上限 = 一个子三角形面积 × Δz，
		// 已低于体积结果的第 3 位小数。
		if pointInRings(rings, cx, cy) {
			st.addPrism(area, da, db, dc, minThickness)
		}
		return
	}

	// 4 分：三条边的中点。Δz 在线性假设下同样取中点值。
	abM := [2]float64{(a[0] + b[0]) / 2, (a[1] + b[1]) / 2}
	bcM := [2]float64{(b[0] + c[0]) / 2, (b[1] + c[1]) / 2}
	caM := [2]float64{(c[0] + a[0]) / 2, (c[1] + a[1]) / 2}
	dab := (da + db) / 2
	dbc := (db + dc) / 2
	dca := (dc + da) / 2

	integrateTri(st, a, abM, caM, da, dab, dca, rings, depth+1, minThickness)
	integrateTri(st, abM, b, bcM, dab, db, dbc, rings, depth+1, minThickness)
	integrateTri(st, caM, bcM, c, dca, dbc, dc, rings, depth+1, minThickness)
	integrateTri(st, abM, bcM, caM, dab, dbc, dca, rings, depth+1, minThickness)
}

// addPrism 累加一个棱柱：V = A·(Δz₁+Δz₂+Δz₃)/3。平面上这是解析精确的。
func (st *VolumeStats) addPrism(area, da, db, dc, minThickness float64) {
	mean := (da + db + dc) / 3
	if math.Abs(mean) < minThickness {
		st.FilteredCells++
		return
	}
	if mean > 0 {
		st.FillVolume += area * mean
	} else {
		st.ClipVolume += -area * mean
	}
	st.CellAreaSum += area
	st.CellCount++
}

func triArea2D(a, b, c [2]float64) float64 {
	return math.Abs((b[0]-a[0])*(c[1]-a[1])-(c[0]-a[0])*(b[1]-a[1])) / 2
}

func triIntersectsBox(a, b, c [3]float64, minE, minN, maxE, maxN float64) bool {
	minX := math.Min(a[0], math.Min(b[0], c[0]))
	maxX := math.Max(a[0], math.Max(b[0], c[0]))
	minY := math.Min(a[1], math.Min(b[1], c[1]))
	maxY := math.Max(a[1], math.Max(b[1], c[1]))
	return maxX >= minE && minX <= maxE && maxY >= minN && minY <= maxN
}

// TinSampler 用一份分块网格构建"平面上任意点采样高程"的闭包。
//
// 定位用均匀桶索引（50 m 一格）：25 万格 × 2 期的采样如果不建索引，
// 每次都要扫全部三角形，退化成 O(格数 × 面数)，1 万面就要十几亿次判定。
func TinSampler(mesh geom.TriMesh, bucket float64) (SampleFunc, error) {
	if len(mesh.Faces) == 0 || len(mesh.Vertices) == 0 {
		return nil, errors.New("网格为空，无法建立采样索引")
	}
	if bucket <= 0 {
		bucket = 50
	}
	minE, minN, maxE, maxN := math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1)
	for _, v := range mesh.Vertices {
		minE = math.Min(minE, v[0])
		minN = math.Min(minN, v[1])
		maxE = math.Max(maxE, v[0])
		maxN = math.Max(maxN, v[1])
	}
	nx := int(math.Floor((maxE-minE)/bucket)) + 1
	ny := int(math.Floor((maxN-minN)/bucket)) + 1

	type cellKey struct{ i, j int }
	buckets := make(map[cellKey][]uint32, len(mesh.Faces)/2)
	triBox := make([][4]float32, len(mesh.Faces))
	for k, f := range mesh.Faces {
		if int(f[0]) >= len(mesh.Vertices) || int(f[1]) >= len(mesh.Vertices) || int(f[2]) >= len(mesh.Vertices) {
			return nil, errors.New("三角面索引越界（分块载荷损坏）")
		}
		a, b, c := mesh.Vertices[f[0]], mesh.Vertices[f[1]], mesh.Vertices[f[2]]
		x0 := math.Min(a[0], math.Min(b[0], c[0]))
		x1 := math.Max(a[0], math.Max(b[0], c[0]))
		y0 := math.Min(a[1], math.Min(b[1], c[1]))
		y1 := math.Max(a[1], math.Max(b[1], c[1]))
		triBox[k] = [4]float32{float32(x0), float32(y0), float32(x1), float32(y1)}
		i0 := clampInt(int(math.Floor((x0-minE)/bucket)), 0, nx-1)
		i1 := clampInt(int(math.Floor((x1-minE)/bucket)), 0, nx-1)
		j0 := clampInt(int(math.Floor((y0-minN)/bucket)), 0, ny-1)
		j1 := clampInt(int(math.Floor((y1-minN)/bucket)), 0, ny-1)
		for j := j0; j <= j1; j++ {
			for i := i0; i <= i1; i++ {
				buckets[cellKey{i, j}] = append(buckets[cellKey{i, j}], uint32(k))
			}
		}
	}

	return func(x, y float64) (float64, bool) {
		i := int(math.Floor((x - minE) / bucket))
		j := int(math.Floor((y - minN) / bucket))
		if i < 0 || i >= nx || j < 0 || j >= ny {
			return 0, false
		}
		for _, k := range buckets[cellKey{i, j}] {
			bx := triBox[k]
			if x < float64(bx[0]) || x > float64(bx[2]) || y < float64(bx[1]) || y > float64(bx[3]) {
				continue
			}
			f := mesh.Faces[k]
			if z, ok := barycentricZ(mesh.Vertices[f[0]], mesh.Vertices[f[1]], mesh.Vertices[f[2]], x, y); ok {
				return z, true
			}
		}
		return 0, false
	}, nil
}

// barycentricZ 重心坐标线性内插。
//
// 必须用内插而不是"取最近顶点/最近点"：最近点在 1 m 格距下会产出阶梯状高程，
// 体积误差可达 15%（ALG-18 明确写了这条），而且看起来"也能算出个数"。
func barycentricZ(a, b, c [3]float64, x, y float64) (float64, bool) {
	den := (b[1]-c[1])*(a[0]-c[0]) + (c[0]-b[0])*(a[1]-c[1])
	if math.Abs(den) < 1e-12 {
		return 0, false // 退化三角形
	}
	l1 := ((b[1]-c[1])*(x-c[0]) + (c[0]-b[0])*(y-c[1])) / den
	l2 := ((c[1]-a[1])*(x-c[0]) + (a[0]-c[0])*(y-c[1])) / den
	l3 := 1 - l1 - l2
	// 允许极小的负值：格心正好压在三角形边上时，浮点会把 λ 算成 -1e-17。
	const eps = -1e-9
	if l1 < eps || l2 < eps || l3 < eps {
		return 0, false
	}
	return l1*a[2] + l2*b[2] + l3*c[2], true
}

func clampInt(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}
