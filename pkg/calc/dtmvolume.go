// dtmvolume.go 两期 DTM 差的体积积分（ALG-18 格网分支）。
//
// 为什么用格网而不是"两个 TIN 直接做布尔"：两期点集的三角剖分拓扑必然不同
// （点数、位置都变），ST_3DDifference 会得到几十万个碎面，体积误差不可控。
// 格网逐格内插的误差与格距平方成正比，且能同时服务于"分层报量"——分层摊量
// 需要一个竖向柱体，格网天然就是柱。
//
// 本文件全部是纯函数：不连库、不读文件，几何输入是环坐标，高程输入是采样闭包。
// 这样体积算法可以脱离 PostGIS 单测（设计算例直接可跑）。
package calc

import (
	"errors"
	"fmt"
	"math"
	"sort"
)

// SampleFunc 采样某个曲面在 (x,y) 的高程；ok=false 表示该点不在有效三角网内。
//
// 用闭包而不是传"三角形数组"，是为了让格网法与三角面法共用同一套采样实现，
// 也让单测能直接给解析函数（比如 Z = 0.1x）而不必造网格。
type SampleFunc func(x, y float64) (float64, bool)

// VolumeOptions 体积积分参数（ALG-18 输入字段 grid_spacing / min_thickness）。
type VolumeOptions struct {
	GridSpacing  float64 // 格距（m）：设计范围 0.1~10
	MinThickness float64 // 最小厚度（m）：|Δz| 小于它按 0 计，避免 1 mm 噪声累加成几百方
}

// maxGridCells 单次积分的格数上限。
//
// 设计算例是 500 m×500 m、1 m 格距 = 25 万格。给到 200 万格是"1 km×2 km 也要能算"
// 的余量（每格 40 字节，约 80 MB）。再往上应该加格距，而不是把 worker 内存吃干。
const maxGridCells = 2000000

func (o VolumeOptions) normalize() (VolumeOptions, error) {
	if o.GridSpacing <= 0 {
		return o, errors.New("格距必须大于 0")
	}
	if o.GridSpacing < 0.1 || o.GridSpacing > 10 {
		return o, fmt.Errorf("格距 %.3f m 超出 0.1~10 m 的允许范围", o.GridSpacing)
	}
	if o.MinThickness < 0 {
		return o, errors.New("最小厚度不能为负")
	}
	return o, nil
}

// VolumeCell 一个参与积分的网格柱（分层摊量的最小单元）。
type VolumeCell struct {
	X, Y   float64 // 格心坐标（边缘格就是格心，哪怕格心落在范围外）
	Area   float64 // 折算后的有效面积（边缘格 = 格面积 × 交面积比）
	ZUpper float64 // 上期（新）曲面高程
	ZLower float64 // 下期（旧）曲面高程
}

// VolumeStats 体积积分结果（挖/填/净三者必须自洽，见 CheckVolumeConsistency）。
type VolumeStats struct {
	ClipVolume    float64 // 挖方：Δz<0 的格，取绝对值
	FillVolume    float64 // 填方：Δz>0 的格
	NetVolume     float64 // 填 − 挖（与 srf_volume_result.net_volume 生成列同口径）
	CellCount     int     // 参与计算的格数（已滤掉薄层与采样失败）
	EdgeCells     int     // 其中边缘折算格数
	FilteredCells int     // |Δz| < minThickness 被滤掉的格
	SkippedCells  int     // 两期任一采不到高程（洞/边界外）而跳过的格
	CellAreaSum   float64 // 折算面积之和（ALG-18 C2 用它和范围面积闭合）
}

// GridCells 在重叠区铺规则格网并逐格求差（ALG-18 处理逻辑 2~7 步）。
//
// rings[0] 是外环，其余为内环（洞）。格心在内按整格计；格心在外但与范围相交的
// 边缘格按"格面积 × 交面积比"折算——不做这一步，边缘一圈会系统性少算，
// 500 m 见方、1 m 格距下少算量可达几百万分之一到千分之一，且随周长线性增长。
func GridCells(rings [][]Point2D, opts VolumeOptions, upper, lower SampleFunc) ([]VolumeCell, VolumeStats, error) {
	opt, err := opts.normalize()
	if err != nil {
		return nil, VolumeStats{}, err
	}
	if len(rings) == 0 || len(normalizeRing(rings[0])) < 3 {
		return nil, VolumeStats{}, errors.New("计算范围多边形顶点不足 3 个")
	}
	minE, minN, maxE, maxN := ringsBounds(rings)
	if maxE-minE <= 0 || maxN-minN <= 0 {
		return nil, VolumeStats{}, errors.New("计算范围面积为 0")
	}

	s := opt.GridSpacing
	nx := int(math.Ceil((maxE - minE) / s))
	ny := int(math.Ceil((maxN - minN) / s))
	if nx <= 0 || ny <= 0 {
		return nil, VolumeStats{}, errors.New("计算范围小于一个格距，无法铺格网")
	}
	if int64(nx)*int64(ny) > maxGridCells {
		area := (maxE - minE) * (maxN - minN)
		suggest := math.Sqrt(area / float64(maxGridCells))
		return nil, VolumeStats{}, fmt.Errorf(
			"格网规模 %d 格超过上限 %d 格（范围约 %.0f m²），请把格距加大到 %.2f m 以上",
			nx*ny, maxGridCells, area, suggest)
	}

	// 只对"边界穿过的格"做多边形裁剪：整片内部格不必裁剪，整片外部格直接跳过。
	// 边界格数量是 O(周长/格距)，与面积无关，这是格网法还能跑得动的关键。
	edge := boundaryCells(rings, minE, minN, s, nx, ny)

	cells := make([]VolumeCell, 0, nx*ny/2)
	var st VolumeStats
	for j := 0; j < ny; j++ {
		y := minN + (float64(j)+0.5)*s
		xs := scanlineCrossings(rings, y)
		for i := 0; i < nx; i++ {
			x := minE + (float64(i)+0.5)*s

			var area float64
			isEdge := false
			switch {
			case insideIntervals(xs, x):
				area = s * s
			case edge[[2]int{i, j}]:
				area = clipArea(rings, x-s/2, y-s/2, x+s/2, y+s/2)
				if area <= 0 {
					continue
				}
				isEdge = true
			default:
				continue
			}

			zu, ok := upper(x, y)
			if !ok {
				st.SkippedCells++
				continue
			}
			zl, ok := lower(x, y)
			if !ok {
				st.SkippedCells++
				continue
			}
			dz := zu - zl
			if math.Abs(dz) < opt.MinThickness {
				st.FilteredCells++
				continue
			}

			st.CellAreaSum += area
			if isEdge {
				st.EdgeCells++
			}
			if dz > 0 {
				st.FillVolume += dz * area // 新地表更高 = 填
			} else {
				st.ClipVolume += -dz * area // 新地表更低 = 挖
			}
			cells = append(cells, VolumeCell{X: x, Y: y, Area: area, ZUpper: zu, ZLower: zl})
		}
	}

	st.CellCount = len(cells)
	// 净方量口径跟随数据库生成列：net = 挖 − 填（净出方为正）。
	// ALG-18 正文写的是 fill−clip，与 srf_volume_result.net_volume 的生成列定义相反；
	// 以已落库的 DDL 为准，否则插进去的数值与读回来的数值符号不一致。
	st.NetVolume = st.ClipVolume - st.FillVolume
	return cells, st, nil
}

// CheckVolumeConsistency 校验挖/填/净三者自洽（ALG-18 C1）。
//
// 设计要求"严格相等"，这里给 1e-9 的相对容差：净方量是生成列算出来的，
// 浮点累加顺序不同会差最后几位，卡死在 0 只会制造假失败。
func CheckVolumeConsistency(st VolumeStats) error {
	diff := math.Abs(st.ClipVolume - st.FillVolume - st.NetVolume)
	scale := math.Max(1, math.Abs(st.FillVolume)+math.Abs(st.ClipVolume))
	if diff/scale > 1e-9 {
		return fmt.Errorf("挖填净不自洽：挖 %.6f 填 %.6f 净 %.6f（差 %.9f）",
			st.ClipVolume, st.FillVolume, st.NetVolume, diff)
	}
	return nil
}

// ===== 多边形工具（射线法/裁剪，与 ST_Contains/ST_Intersection 同口径）=====

// ringsBounds 所有环的外包框。
func ringsBounds(rings [][]Point2D) (minE, minN, maxE, maxN float64) {
	minE, minN = math.Inf(1), math.Inf(1)
	maxE, maxN = math.Inf(-1), math.Inf(-1)
	for _, r := range rings {
		for _, p := range r {
			minE = math.Min(minE, p.E)
			minN = math.Min(minN, p.N)
			maxE = math.Max(maxE, p.E)
			maxN = math.Max(maxN, p.N)
		}
	}
	return
}

// pointInRings 判点是否落在范围内（外环内且不在任何内环内）。
func pointInRings(rings [][]Point2D, x, y float64) bool {
	if len(rings) == 0 || !pointInRing(Point2D{E: x, N: y}, rings[0]) {
		return false
	}
	for _, hole := range rings[1:] {
		if pointInRing(Point2D{E: x, N: y}, hole) {
			return false
		}
	}
	return true
}

// scanlineCrossings 求水平线 y 与所有环的交点 x（含内环，奇偶规则自动处理洞）。
//
// 半开区间判据 (a.N > y) != (b.N > y)：顶点正好落在扫描线上时只算一次，
// 否则"两段共用一个顶点"会被数成两次，区间配对整错。
func scanlineCrossings(rings [][]Point2D, y float64) []float64 {
	var xs []float64
	for _, r := range rings {
		p := normalizeRing(r)
		n := len(p)
		for k := 0; k < n; k++ {
			a, b := p[k], p[(k+1)%n]
			if (a.N > y) == (b.N > y) {
				continue
			}
			xs = append(xs, a.E+(y-a.N)*(b.E-a.E)/(b.N-a.N))
		}
	}
	sort.Float64s(xs)
	return xs
}

// insideIntervals 判 x 是否落在排序后的成对区间 [x0,x1), [x2,x3) … 内。
func insideIntervals(xs []float64, x float64) bool {
	for k := 0; k+1 < len(xs); k += 2 {
		if x >= xs[k] && x < xs[k+1] {
			return true
		}
	}
	return false
}

// boundaryCells 标记"被范围边界穿过"的格（沿每条边按 s/2 步长采样，再向外扩一圈）。
//
// 步长取 s/2：斜线穿越时相邻采样点的格索引最多跳 1，外扩一圈能把跳过的角格补回来。
func boundaryCells(rings [][]Point2D, minE, minN, s float64, nx, ny int) map[[2]int]bool {
	out := make(map[[2]int]bool)
	mark := func(i, j int) {
		for dj := -1; dj <= 1; dj++ {
			for di := -1; di <= 1; di++ {
				ii, jj := i+di, j+dj
				if ii >= 0 && ii < nx && jj >= 0 && jj < ny {
					out[[2]int{ii, jj}] = true
				}
			}
		}
	}
	cellOf := func(x, y float64) (int, int) {
		return int(math.Floor((x - minE) / s)), int(math.Floor((y - minN) / s))
	}
	for _, r := range rings {
		p := normalizeRing(r)
		n := len(p)
		for k := 0; k < n; k++ {
			a, b := p[k], p[(k+1)%n]
			steps := int(math.Ceil(math.Hypot(b.E-a.E, b.N-a.N) / (s / 2)))
			if steps < 1 {
				steps = 1
			}
			for t := 0; t <= steps; t++ {
				f := float64(t) / float64(steps)
				mark(cellOf(a.E+(b.E-a.E)*f, a.N+(b.N-a.N)*f))
			}
		}
	}
	return out
}

// clipArea 格与范围的交面积（外环减去内环），即 ALG-18 的"格面积 × 交面积比"分子。
func clipArea(rings [][]Point2D, x0, y0, x1, y1 float64) float64 {
	if len(rings) == 0 {
		return 0
	}
	area := math.Abs(polyArea2D(clipRingByBox(rings[0], x0, y0, x1, y1)))
	for _, hole := range rings[1:] {
		area -= math.Abs(polyArea2D(clipRingByBox(hole, x0, y0, x1, y1)))
	}
	if area < 0 {
		return 0
	}
	return area
}

// clipRingByBox Sutherland–Hodgman：用轴对齐矩形（凸窗口）裁剪任意环。
//
// 窗口是凸的，所以被裁对象即使是凹多边形也能得到正确面积（会多出零宽度的
// 连接边，但不影响面积）。这正是"格心在外的边缘格"要的东西：只要面积。
func clipRingByBox(ring []Point2D, x0, y0, x1, y1 float64) []Point2D {
	p := normalizeRing(ring)
	p = clipByVertical(p, x0, true)
	p = clipByVertical(p, x1, false)
	p = clipByHorizontal(p, y0, true)
	p = clipByHorizontal(p, y1, false)
	return p
}

func clipByVertical(ring []Point2D, x float64, keepGreater bool) []Point2D {
	return clipHalfPlane(ring, func(p Point2D) bool {
		if keepGreater {
			return p.E >= x
		}
		return p.E <= x
	}, func(a, b Point2D) Point2D { return crossAtX(a, b, x) })
}

func clipByHorizontal(ring []Point2D, y float64, keepGreater bool) []Point2D {
	return clipHalfPlane(ring, func(p Point2D) bool {
		if keepGreater {
			return p.N >= y
		}
		return p.N <= y
	}, func(a, b Point2D) Point2D { return crossAtY(a, b, y) })
}

func clipHalfPlane(ring []Point2D, inside func(Point2D) bool, cut func(a, b Point2D) Point2D) []Point2D {
	if len(ring) == 0 {
		return nil
	}
	out := make([]Point2D, 0, len(ring)+2)
	n := len(ring)
	for i := 0; i < n; i++ {
		cur, prev := ring[i], ring[(i+n-1)%n]
		curIn, prevIn := inside(cur), inside(prev)
		switch {
		case curIn && prevIn:
			out = append(out, cur)
		case curIn && !prevIn:
			out = append(out, cut(prev, cur), cur)
		case !curIn && prevIn:
			out = append(out, cut(prev, cur))
		}
	}
	return out
}

func crossAtX(a, b Point2D, x float64) Point2D {
	if b.E == a.E {
		return Point2D{E: x, N: a.N}
	}
	t := (x - a.E) / (b.E - a.E)
	return Point2D{E: x, N: a.N + t*(b.N-a.N)}
}

func crossAtY(a, b Point2D, y float64) Point2D {
	if b.N == a.N {
		return Point2D{E: a.E, N: y}
	}
	t := (y - a.N) / (b.N - a.N)
	return Point2D{E: a.E + t*(b.E-a.E), N: y}
}

// polyArea2D 环的有向面积（首尾重合点会被去掉）。
func polyArea2D(p []Point2D) float64 {
	p = normalizeRing(p)
	if len(p) < 3 {
		return 0
	}
	sum := 0.0
	for i := 0; i < len(p); i++ {
		j := (i + 1) % len(p)
		sum += p[i].E*p[j].N - p[j].E*p[i].N
	}
	return sum / 2
}

// RingsArea 范围面积（外环减内环，取绝对值）。
func RingsArea(rings [][]Point2D) float64 {
	if len(rings) == 0 {
		return 0
	}
	a := math.Abs(polyArea2D(rings[0]))
	for _, hole := range rings[1:] {
		a -= math.Abs(polyArea2D(hole))
	}
	if a < 0 {
		return 0
	}
	return a
}
