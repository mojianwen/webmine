// balance.go 土方平衡（ALG-19）：给定高程平面求挖填量，并反解平衡标高。
//
// 口径（与 srf_balance、srf_volume_result 的 DDL 一致）：
//
//	clip（挖方）= ∫ max(T − H, 0) dA   地表高于设计面，要挖掉
//	fill（填方）= ∫ max(H − T, 0) dA   地表低于设计面，要填上
//	net        = clip − fill
//	平衡       = 让 |clip − fill| / (clip + fill) < tol 的那个 H
//
// 两条刻意的实现选择：
//
//  1. **三角形内部按符号精确切分**，不按重心符号"整块归一档"。
//     平衡标高附近，平面恰好穿过大量三角形；用重心符号判定会把"一半挖一半填"的
//     三角形整体算成挖或填，误差随三角形尺寸放大，直接表现为"求出来的标高不是平衡的"。
//     这里用线性函数在三角形上的闭式积分（∫max(d,0) 与 ∫max(−d,0)），只把"异号顶点"
//     那一角的相似三角形算作单侧，其余按有符号总量推出，几何上精确。
//
//  2. **不做 minThickness 过滤**（体积算量里有这一步）。
//     薄层过滤对"求差"是降噪，对"挖填分开统计"是引入偏差：挖侧被滤掉的薄层多于填侧，
//     平衡点就会系统性偏移。平衡算法宁可多算，也不能让两侧用不同口径。
//
// 性能纪律（设计 ALG-19 步骤 2）：**每次迭代复用同一张三角网**。
// 这里只在初始化时读一次 verts/faces，迭代中只做算术，不重建、不采样、不查库。
package calc

import (
	"errors"
	"math"
)

// BalanceStats 一个高程平面下的挖填量（m³）与参与计算的投影面积（m²）。
type BalanceStats struct {
	Clip float64 `json:"clip"`
	Fill float64 `json:"fill"`
	Area float64 `json:"area"`
}

// Net 净方量（挖 − 填）。
func (s BalanceStats) Net() float64 { return s.Clip - s.Fill }

// RelError 相对误差：|挖 − 填| / (挖 + 填)。
//
// 除以总量而不是除以挖方，是为了让"几乎全填"和"几乎全挖"两种极端情况也有一致的量纲；
// 总量为 0（范围内地形恰好水平于该标高）时误差定义为 0。
func (s BalanceStats) RelError() float64 {
	total := s.Clip + s.Fill
	if total <= 0 {
		return 0
	}
	return math.Abs(s.Clip-s.Fill) / total
}

// AreaIsFinite 投影面积是否为有限正值。
//
// 这一条不是洁癖：面积为 0 却算出体积，只可能是"三角网与计算范围根本没有交集"，
// 或者范围 WKT 退化成一条线。把这种结果落库，报表上会出现"挖填三百万方、
// 影响面积 0 平方米"的记录——比直接失败危险得多。
func (s BalanceStats) AreaIsFinite() bool {
	return s.Area > 0 && !math.IsNaN(s.Area) && !math.IsInf(s.Area, 0)
}

// BalanceResult 平衡求解结果。
type BalanceResult struct {
	// Elevation 求得的标高（未收敛时是迭代过程中最接近平衡的那个）
	Elevation float64      `json:"elevation"`
	Stats     BalanceStats `json:"stats"`
	// Error 相对误差（见 BalanceStats.RelError）
	Error float64 `json:"error"`
	// Iterations 实际迭代次数（指定标高模式为 0）
	Iterations int `json:"iterations"`
	// Converged 是否达到收敛阈值
	Converged bool `json:"converged"`
}

// PlaneCutFill 求某高程平面以上/以下的体积（可按多边形范围裁剪）。
//
// rings 为空时按整张三角网统计——调用方应在上层把范围收敛成 DTM 边界，
// 而不是依赖"空表示全部"这种隐式语义（容易在传错参数时静默算大）。
//
// 单次调用走这里的便捷入口；要反复按不同标高算（求平衡就是 30 次），
// 用 prepareCutFill 预筛一次再逐次调 at，能省掉 29 遍范围过滤。
func PlaneCutFill(verts [][3]float64, faces [][3]uint32, rings [][]Point2D, elevation float64) (BalanceStats, error) {
	m, err := prepareCutFill(verts, faces, rings)
	if err != nil {
		return BalanceStats{}, err
	}
	return m.at(elevation)
}

// cutFillMesh 预筛过的三角网 + 裁剪范围。
//
// 为什么要有这一层：求平衡要按 30 个不同标高反复扫同一张网，而"哪些面落在
// 计算范围里"与标高无关。把这层判断提到迭代外面，既省时间又不改变任何数值——
// 纯几何预筛，算法口径完全一致。
type cutFillMesh struct {
	verts [][3]float64
	faces [][3]uint32
	// rings 为空表示不裁剪（此时 faces 是全部三角面）
	rings [][]Point2D
}

// prepareCutFill 校验三角网并按范围外包框预筛。
//
// 预筛只丢"外包框与范围外包框都不相交"的面：这类面对结果的贡献恒为 0，
// 丢它不会引入误差。反过来，**不做**"三个顶点都在范围内就整块计入"的捷径——
// 凹边界（或带内环的边界）上，三个顶点都在里面而某条边跨出范围是可能的，
// 那种捷径会让结果偏大且偏得毫无规律。
func prepareCutFill(verts [][3]float64, faces [][3]uint32, rings [][]Point2D) (*cutFillMesh, error) {
	if len(faces) == 0 {
		return nil, errors.New("三角网没有三角面，无法计算挖填")
	}
	if len(verts) == 0 {
		return nil, errors.New("三角网没有顶点")
	}
	// 索引越界一次性验完：放进迭代里就是白验 30 遍
	for _, f := range faces {
		if int(f[0]) >= len(verts) || int(f[1]) >= len(verts) || int(f[2]) >= len(verts) {
			return nil, errors.New("三角网索引越界（数据损坏）")
		}
	}

	m := &cutFillMesh{verts: verts, faces: faces}
	if len(rings) == 0 || len(normalizeRing(rings[0])) < 3 {
		return m, nil // 裁不掉就不裁
	}
	m.rings = rings

	minX, minY, maxX, maxY := ringsBounds(rings)
	if math.IsInf(minX, 0) || math.IsInf(maxX, 0) {
		return m, nil // 范围里没有有效顶点，按不裁剪处理（上层会因面积为 0 拒绝落库）
	}
	kept := make([][3]uint32, 0, len(faces))
	for _, f := range faces {
		a, b, c := verts[f[0]], verts[f[1]], verts[f[2]]
		fx0 := math.Min(a[0], math.Min(b[0], c[0]))
		fx1 := math.Max(a[0], math.Max(b[0], c[0]))
		fy0 := math.Min(a[1], math.Min(b[1], c[1]))
		fy1 := math.Max(a[1], math.Max(b[1], c[1]))
		if fx1 < minX || fx0 > maxX || fy1 < minY || fy0 > maxY {
			continue // 面在范围外，贡献恒为 0
		}
		kept = append(kept, f)
	}
	m.faces = kept
	return m, nil
}

// at 求某个设计面标高下的挖填量。只做算术，不重建任何几何。
func (m *cutFillMesh) at(elevation float64) (BalanceStats, error) {
	var st BalanceStats
	if len(m.rings) == 0 {
		for _, f := range m.faces {
			a, b, c := m.verts[f[0]], m.verts[f[1]], m.verts[f[2]]
			addTriCutFill(&st, [2]float64{a[0], a[1]}, [2]float64{b[0], b[1]}, [2]float64{c[0], c[1]},
				a[2]-elevation, b[2]-elevation, c[2]-elevation)
		}
		return st, nil
	}
	for _, f := range m.faces {
		a, b, c := m.verts[f[0]], m.verts[f[1]], m.verts[f[2]]
		integrateTriPlane(&st, [2]float64{a[0], a[1]}, [2]float64{b[0], b[1]}, [2]float64{c[0], c[1]},
			a[2]-elevation, b[2]-elevation, c[2]-elevation, m.rings, 0)
	}
	return st, nil
}

// ringsBounds 由 dtmvolume.go 提供（求全部环的外包框）：范围预筛与体积算量
// 用同一个实现，避免"两处外包框口径略有差别"这种没法查的问题。

// integrateTriPlane 三角形与裁剪范围的求交，逐块调 addTriCutFill。
//
// 三段判断与 tinprism.go 的 integrateTri 同构（整块计入 / 丢弃 / 继续四分细分），
// 刻意没有合并成同一个函数：那边的累加器带 minThickness 过滤与"按重心符号归边"，
// 两者口径不同，混用会让其中一种悄悄失真。
func integrateTriPlane(st *BalanceStats, a, b, c [2]float64, da, db, dc float64, rings [][]Point2D, depth int) {
	area := triArea2D(a, b, c)
	if area <= 1e-9 {
		return // 退化面
	}

	inA := pointInRings(rings, a[0], a[1])
	inB := pointInRings(rings, b[0], b[1])
	inC := pointInRings(rings, c[0], c[1])
	if inA && inB && inC {
		addTriCutFill(st, a, b, c, da, db, dc)
		return
	}

	cx, cy := (a[0]+b[0]+c[0])/3, (a[1]+b[1]+c[1])/3
	if !inA && !inB && !inC && !pointInRings(rings, cx, cy) && depth >= tinSubdivDepth {
		return
	}
	if depth >= tinSubdivDepth {
		if pointInRings(rings, cx, cy) {
			addTriCutFill(st, a, b, c, da, db, dc)
		}
		return
	}

	abM := [2]float64{(a[0] + b[0]) / 2, (a[1] + b[1]) / 2}
	bcM := [2]float64{(b[0] + c[0]) / 2, (b[1] + c[1]) / 2}
	caM := [2]float64{(c[0] + a[0]) / 2, (c[1] + a[1]) / 2}
	dab := (da + db) / 2
	dbc := (db + dc) / 2
	dca := (dc + da) / 2

	integrateTriPlane(st, a, abM, caM, da, dab, dca, rings, depth+1)
	integrateTriPlane(st, abM, b, bcM, dab, db, dbc, rings, depth+1)
	integrateTriPlane(st, caM, bcM, c, dca, dbc, dc, rings, depth+1)
	integrateTriPlane(st, abM, bcM, caM, dab, dbc, dca, rings, depth+1)
}

// addTriCutFill 把一个三角形按与 z=0（即设计面）的相对高差 d 精确分解成挖/填。
//
// d 是线性的（三角形内 z 线性 → z−H 线性），所以两类积分都有闭式解：
//
//	∫ d dA = A·(d₁+d₂+d₃)/3                   有符号总量，线性函数必成立
//	单个正顶点 dk 时：∫max(d,0) dA = A·dk³ / (3(dk−da)(dk−db))
//	单个负顶点 dk 时：∫max(−d,0) dA = A·(−dk)³ / (3(dk−da)(dk−db))
//
// 另一侧不另算，直接用"有符号总量 − 已算的一侧"推出来，避免两套公式各自出错。
func addTriCutFill(st *BalanceStats, a, b, c [2]float64, d1, d2, d3 float64) {
	area := triArea2D(a, b, c)
	if area <= 0 {
		return
	}
	sum := area * (d1 + d2 + d3) / 3

	pos, neg := 0, 0
	for _, d := range [3]float64{d1, d2, d3} {
		switch {
		case d > 0:
			pos++
		case d < 0:
			neg++
		}
	}

	switch {
	case neg == 0: // 全在地面以上：整块挖
		st.Clip += sum
		st.Area += area
	case pos == 0: // 全在地面以下：整块填
		st.Fill += -sum
		st.Area += area
	case pos == 1: // 一个正顶点，其余为负
		dk, da, db := 0.0, 0.0, 0.0
		if d1 > 0 {
			dk, da, db = d1, d2, d3
		} else if d2 > 0 {
			dk, da, db = d2, d1, d3
		} else {
			dk, da, db = d3, d1, d2
		}
		clip := area * dk * dk * dk / (3 * (dk - da) * (dk - db))
		st.Clip += clip
		st.Fill += clip - sum // 等价于 ∫max(−d,0)
		st.Area += area
	default: // neg == 1：一个负顶点，其余为正
		dk, da, db := 0.0, 0.0, 0.0
		if d1 < 0 {
			dk, da, db = d1, d2, d3
		} else if d2 < 0 {
			dk, da, db = d2, d1, d3
		} else {
			dk, da, db = d3, d1, d2
		}
		ndk := -dk
		fill := area * ndk * ndk * ndk / (3 * (dk - da) * (dk - db))
		st.Fill += fill
		st.Clip += sum + fill // 等价于 ∫max(d,0)
		st.Area += area
	}
}

// BalanceOptions 平衡求解参数。
type BalanceOptions struct {
	// Tolerance 相对误差收敛阈值（surface.balanceTolerance，默认 0.005）
	Tolerance float64
	// MaxIterations 最大迭代次数（surface.balanceMaxIterations，默认 30）
	MaxIterations int
}

// DefaultBalanceOptions 设计默认值（见 sys_setting 的同名键）。
func DefaultBalanceOptions() BalanceOptions {
	return BalanceOptions{Tolerance: 0.005, MaxIterations: 30}
}

// SolveBalanceElevation 二分求平衡标高。
//
// 单调性：H 升高 → 地表相对设计面整体下沉 → 挖方单调**减**、填方单调**增**，
// 所以 (clip − fill) 关于 H 严格单调**递减**，二分安全（不存在多个平衡点）。
// 方向别写反：净方量为正（挖多于填）说明设计面偏低，要抬高下界。
// 每一步都复用同一张 mesh，不做任何几何重建。
//
// 未收敛时**不报错**：返回迭代过程中误差最小的那个标高 + Converged=false + 残差。
// 设计 EX-50 的要求是"输出最接近标高 + 残差"——把这个场景做成硬失败，
// 用户拿不到任何结果，反而不知道该把边界往哪调。
func SolveBalanceElevation(verts [][3]float64, faces [][3]uint32, rings [][]Point2D,
	opt BalanceOptions) (BalanceResult, error) {
	if opt.Tolerance <= 0 {
		opt.Tolerance = 0.005
	}
	if opt.MaxIterations <= 0 {
		opt.MaxIterations = 30
	}
	if len(faces) == 0 || len(verts) == 0 {
		return BalanceResult{}, errors.New("三角网为空，无法求平衡标高")
	}
	// 预筛一次，30 轮里反复用：范围过滤与标高无关，放进循环是纯浪费。
	mesh, err := prepareCutFill(verts, faces, rings)
	if err != nil {
		return BalanceResult{}, err
	}

	lo, hi := math.Inf(1), math.Inf(-1)
	for _, v := range verts {
		if v[2] < lo {
			lo = v[2]
		}
		if v[2] > hi {
			hi = v[2]
		}
	}
	if math.IsInf(lo, 0) || math.IsInf(hi, 0) {
		return BalanceResult{}, errors.New("三角网高程无效")
	}
	// 地形是水平面：任何标高都是"平衡"的（挖填都为 0），直接返回
	if hi-lo < 1e-9 {
		st, cerr := mesh.at(lo)
		if cerr != nil {
			return BalanceResult{}, cerr
		}
		return BalanceResult{Elevation: lo, Stats: st, Error: st.RelError(), Iterations: 0, Converged: true}, nil
	}

	best := BalanceResult{Elevation: (lo + hi) / 2, Error: math.Inf(1)}
	iterations := 0
	for i := 0; i < opt.MaxIterations; i++ {
		iterations = i + 1
		mid := (lo + hi) / 2
		st, cerr := mesh.at(mid)
		if cerr != nil {
			return BalanceResult{}, cerr
		}
		errRel := st.RelError()
		if errRel < best.Error {
			best = BalanceResult{Elevation: mid, Stats: st, Error: errRel}
		}
		if errRel <= opt.Tolerance {
			best.Iterations = iterations
			best.Converged = true
			return best, nil
		}
		// 区间收缩。净方量为正 = 挖多于填 = 设计面偏低 → 抬高下界；
		// 为负 = 填多于挖 = 设计面偏高 → 压低上界。
		// 注意"全填 / 全挖"这两种 clip 或 fill 恰为 0 的极端情形已经被同一判据覆盖
		// （净方量为负 / 为正），不需要额外分支——早先这里单列过两个分支，
		// 掩盖了方向写反的事实，反而让 TestSolveBalanceNotConverged 一路朝区间外跑。
		if st.Net() > 0 {
			lo = mid
		} else {
			hi = mid
		}
	}
	// 迭代耗尽：不报错，返回误差最小的那个标高 + 有限残差（EX-50）。
	// 这里的 Iterations 是"实际跑了几轮"，不是"最好那一轮是第几轮"——
	// 后者方向走偏时可能永远是 1，看起来像没迭代。
	best.Iterations = iterations
	return best, nil
}
