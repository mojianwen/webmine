// topgrade.go 特高品位识别与处理（ALG-07），纯函数。
//
// 设计依据：《系统概要设计说明书》8.7 ALG-07 / BR-22 / F-B10。
//
// 必须分清两层（写错必崩）：
//   - 方案级 process_mode：用什么**手法**改这个值（6 种）；
//   - 样品级 topgrade_mode：这条样品在平均品位里**怎么算**（只有 3 种：cap/separate/exclude）。
//
// cap / separate / exclude 的差别不在"改不改 grade_value"，在"算不算进平均品位"。
// 布尔位 is_processed 表达不了，必须三值枚举——这就是 topgrade_mode 这一列存在的原因。
//
// 下游过滤的唯一正确写法（ALG-07 C7）：
//
//	WHERE topgrade_mode IS NULL OR topgrade_mode = 'cap'
package calc

import (
	"fmt"
	"math"
	"sort"
)

// TopgradeItem 参与特高品位处理的单个样品。
type TopgradeItem struct {
	SampleID int64
	Length   float64  // 样品长度（m）
	GradeRaw *float64 // 原始品位；nil 表示未检，跳过
}

// TopgradeScheme 特高品位方案参数。
type TopgradeScheme struct {
	Method         string  // multiple / percentile / fixed
	Multiple       float64 // multiple 法必填，典型 4~8
	Percentile     float64 // percentile 法必填，90~99.9
	ThresholdValue float64 // fixed 法必填
	ProcessMode    string  // none/truncate/replace_neighbor/distance_weighted/separate/exclude
}

// TopgradeItemResult 单样品处理结果。
type TopgradeItemResult struct {
	SampleID     int64    `json:"sampleId"`
	GradeRaw     *float64 `json:"gradeRaw"`
	GradeValue   *float64 `json:"gradeValue"`
	TopgradeMode *string  `json:"topgradeMode"` // cap / separate / exclude / nil
	IsProcessed  bool     `json:"isProcessed"`
	ProcessNote  string   `json:"processNote"`
}

// GradeStats 处理前后统计（报告必须两列对照打印，否则审计不认）。
type GradeStats struct {
	Mean          float64 `json:"mean"`
	Max           float64 `json:"max"`
	Min           float64 `json:"min"`
	Count         int     `json:"count"`
	Metal         float64 `json:"metal"` // Σ(L·g)，参与平均的样品
	SeparateCount int     `json:"separateCount"`
	ExcludeCount  int     `json:"excludeCount"`
}

// TopgradeResult 处理结果。
type TopgradeResult struct {
	GBase         float64              `json:"gBase"` // 基准均值（已剔除极值）
	GCap          float64              `json:"gCap"`  // 上限
	AffectedCount int                  `json:"affectedCount"`
	TotalCount    int                  `json:"totalCount"`
	BeforeStats   GradeStats           `json:"beforeStats"`
	AfterStats    GradeStats           `json:"afterStats"`
	Items         []TopgradeItemResult `json:"items"`
}

// Topgrade 执行特高品位处理（ALG-07 六手法 + 三口径）。
func Topgrade(scheme TopgradeScheme, items []TopgradeItem) (*TopgradeResult, error) {
	if err := validateTopgradeScheme(scheme); err != nil {
		return nil, err
	}

	res := &TopgradeResult{
		TotalCount: len(items),
		Items:      make([]TopgradeItemResult, 0, len(items)),
	}

	// ---- 1. 算 g_base ----
	gBase, err := calcBase(scheme, items)
	if err != nil {
		return nil, err
	}
	res.GBase = gBase

	// ---- 2. 算 g_cap ----
	switch scheme.Method {
	case "multiple":
		res.GCap = gBase * scheme.Multiple
	case "percentile":
		res.GCap = gBase // percentile 法 gBase 即 g_p
	case "fixed":
		res.GCap = scheme.ThresholdValue
	}

	// ---- 3. 处理前统计 ----
	res.BeforeStats = statsOfRaw(items)

	// ---- 4. 逐样判定与处理 ----
	var separateCount, excludeCount int
	affected := 0
	for i, it := range items {
		ir := TopgradeItemResult{SampleID: it.SampleID, GradeRaw: it.GradeRaw}
		if it.GradeRaw == nil {
			ir.GradeValue = nil
			res.Items = append(res.Items, ir)
			continue
		}
		g := *it.GradeRaw

		// 未触发：原样参与平均
		if g <= res.GCap+1e-12 {
			v := g
			ir.GradeValue = &v
			res.Items = append(res.Items, ir)
			continue
		}

		// ---- 触发特高品位 ----
		affected++
		switch scheme.ProcessMode {
		case "none":
			v := g
			ir.GradeValue = &v
			ir.ProcessNote = fmt.Sprintf("topgrade:none (raw %.4f 超上限 %.4f，按方案不处理)", g, res.GCap)

		case "truncate":
			v := res.GCap
			mode := "cap"
			ir.GradeValue = &v
			ir.TopgradeMode = &mode
			ir.IsProcessed = true
			ir.ProcessNote = fmt.Sprintf("topgrade:cap %.4f (multiple×%.2f, base %.4f)", res.GCap, scheme.Multiple, gBase)

		case "replace_neighbor":
			// 邻近样品长度加权替代（前后各取一个有效样品；缺侧则用另一侧）
			rep := neighborValue(items, i)
			mode := "cap"
			ir.GradeValue = &rep
			ir.TopgradeMode = &mode
			ir.IsProcessed = true
			ir.ProcessNote = fmt.Sprintf("topgrade:replace_neighbor %.4f (raw %.4f, cap %.4f)", rep, g, res.GCap)

		case "distance_weighted":
			// 距离反比折算：用邻近品位按 1/d 加权
			rep := distanceWeightedValue(items, i)
			mode := "cap"
			ir.GradeValue = &rep
			ir.TopgradeMode = &mode
			ir.IsProcessed = true
			ir.ProcessNote = fmt.Sprintf("topgrade:distance_weighted %.4f (raw %.4f, cap %.4f)", rep, g, res.GCap)

		case "separate":
			// 单独处理不参与平均：grade_value 保留原值（C1：不清空，报告要能打印原值）
			v := g
			mode := "separate"
			ir.GradeValue = &v
			ir.TopgradeMode = &mode
			ir.IsProcessed = true
			ir.ProcessNote = fmt.Sprintf("topgrade:separate (raw %.4f, 单列计金属量，不入平均)", g)
			separateCount++

		case "exclude":
			v := g
			mode := "exclude"
			ir.GradeValue = &v
			ir.TopgradeMode = &mode
			ir.IsProcessed = true
			ir.ProcessNote = fmt.Sprintf("topgrade:exclude (raw %.4f, 整条剔除，不计金属量)", g)
			excludeCount++
		}
		res.Items = append(res.Items, ir)
	}
	res.AffectedCount = affected

	// ---- 5. 比例校验（C2：≤10%）----
	if res.TotalCount > 0 {
		ratio := float64(affected) / float64(res.TotalCount)
		if ratio > 0.10+1e-9 {
			return res, fmt.Errorf("受影响样品 %d/%d = %.1f%% 超过 10%% 上限，"+
				"说明上限设太低或品位整体偏高（可能是单位错）：请把 multiple 调大或改 percentile",
				affected, res.TotalCount, ratio*100)
		}
	}

	// ---- 6. 处理后统计 ----
	res.AfterStats = statsOfResult(items, res.Items, separateCount, excludeCount)

	// ---- 7. C3：处理后均值不得上升 ----
	if res.AfterStats.Count > 0 && res.BeforeStats.Count > 0 {
		if res.AfterStats.Mean > res.BeforeStats.Mean+1e-9 {
			return res, fmt.Errorf("处理后加权均值 %.4f 高于处理前 %.4f，g_cap 计算有误",
				res.AfterStats.Mean, res.BeforeStats.Mean)
		}
	}
	return res, nil
}

func validateTopgradeScheme(s TopgradeScheme) error {
	switch s.Method {
	case "multiple":
		if s.Multiple < 2 || s.Multiple > 20 {
			return fmt.Errorf("均值倍数必须在 2~20 之间（当前 %.2f），过小会误伤正常高品位、过大等于没处理", s.Multiple)
		}
	case "percentile":
		if s.Percentile < 90 || s.Percentile > 99.9 {
			return fmt.Errorf("分位数阈值必须在 90~99.9 之间（当前 %.2f）", s.Percentile)
		}
	case "fixed":
		if s.ThresholdValue <= 0 {
			return fmt.Errorf("固定阈值必须大于 0")
		}
	default:
		return fmt.Errorf("识别方法必须是 multiple / percentile / fixed")
	}
	switch s.ProcessMode {
	case "none", "truncate", "replace_neighbor", "distance_weighted", "separate", "exclude":
	default:
		return fmt.Errorf("处理手法必须是 none/truncate/replace_neighbor/distance_weighted/separate/exclude")
	}
	return nil
}

// calcBase 按方法算基准值 g_base。
//
// multiple 法必须"先剔除 ≥P98 极值再求均值"——否则 45 g/t 会把自己抬高，
// 用未剔除的均值 × 倍数会得到"越乘越高"的错误上限（设计反例：5.48×6=32.88 vs 正确 6.5333）。
func calcBase(s TopgradeScheme, items []TopgradeItem) (float64, error) {
	vals := make([]float64, 0, len(items))
	for _, it := range items {
		if it.GradeRaw != nil {
			vals = append(vals, *it.GradeRaw)
		}
	}
	if len(vals) == 0 {
		return 0, fmt.Errorf("没有有效品位数据，无法计算基准值")
	}
	sort.Float64s(vals)

	switch s.Method {
	case "percentile":
		return percentileCont(vals, s.Percentile), nil
	case "fixed":
		return s.ThresholdValue, nil
	default: // multiple
		// 剔除上 2%（至少 1 个，但至少留 1 个）
		cut := int(math.Ceil(float64(len(vals)) * 0.02))
		if cut < 1 {
			cut = 1
		}
		if cut >= len(vals) {
			cut = len(vals) - 1
		}
		kept := vals[:len(vals)-cut]
		// 用剩余样品的长度加权均值
		var sumLG, sumL float64
		keepSet := map[float64]int{}
		for _, v := range kept {
			keepSet[v]++
		}
		for _, it := range items {
			if it.GradeRaw == nil {
				continue
			}
			g := *it.GradeRaw
			if n, ok := keepSet[g]; ok && n > 0 {
				sumLG += it.Length * g
				sumL += it.Length
				keepSet[g] = n - 1
			}
		}
		if sumL <= 0 {
			// 回退到简单均值
			var s2 float64
			for _, v := range kept {
				s2 += v
			}
			return s2 / float64(len(kept)), nil
		}
		return sumLG / sumL, nil
	}
}

// percentileCont 线性插值分位数（PostgreSQL percentile_cont 口径）。
func percentileCont(sorted []float64, p float64) float64 {
	n := len(sorted)
	if n == 0 {
		return 0
	}
	if n == 1 {
		return sorted[0]
	}
	pos := (p / 100) * float64(n-1)
	lo := int(math.Floor(pos))
	hi := int(math.Ceil(pos))
	if lo < 0 {
		lo = 0
	}
	if hi >= n {
		hi = n - 1
	}
	if lo == hi {
		return sorted[lo]
	}
	frac := pos - float64(lo)
	return sorted[lo]*(1-frac) + sorted[hi]*frac
}

// neighborValue 邻近样品长度加权平均（前后各一个有效样品）。
func neighborValue(items []TopgradeItem, idx int) float64 {
	var sumLG, sumL float64
	for _, j := range []int{idx - 1, idx + 1} {
		if j < 0 || j >= len(items) {
			continue
		}
		if items[j].GradeRaw == nil {
			continue
		}
		sumLG += items[j].Length * (*items[j].GradeRaw)
		sumL += items[j].Length
	}
	if sumL <= 0 {
		// 无邻居可用 → 退回本样品原值（不会更糟）
		if items[idx].GradeRaw != nil {
			return *items[idx].GradeRaw
		}
		return 0
	}
	return sumLG / sumL
}

// distanceWeightedValue 距离反比加权（1/d，d 用样品中心距近似）。
func distanceWeightedValue(items []TopgradeItem, idx int) float64 {
	center := func(it TopgradeItem, i int) float64 {
		// 无显式深度，用累计长度近似位置
		d := 0.0
		for k := 0; k < i; k++ {
			d += items[k].Length
		}
		return d + it.Length/2
	}
	c0 := center(items[idx], idx)

	var sumWG, sumW float64
	for j := range items {
		if j == idx || items[j].GradeRaw == nil {
			continue
		}
		d := math.Abs(center(items[j], j) - c0)
		if d < 1e-9 {
			d = 1e-9
		}
		w := 1.0 / d
		sumWG += w * (*items[j].GradeRaw)
		sumW += w
	}
	if sumW <= 0 {
		if items[idx].GradeRaw != nil {
			return *items[idx].GradeRaw
		}
		return 0
	}
	return sumWG / sumW
}

// statsOfRaw 原始数据统计（全部样品）。
func statsOfRaw(items []TopgradeItem) GradeStats {
	var sumLG, sumL float64
	st := GradeStats{}
	first := true
	for _, it := range items {
		if it.GradeRaw == nil {
			continue
		}
		g := *it.GradeRaw
		st.Count++
		sumLG += it.Length * g
		sumL += it.Length
		if first {
			st.Max, st.Min = g, g
			first = false
		} else {
			if g > st.Max {
				st.Max = g
			}
			if g < st.Min {
				st.Min = g
			}
		}
	}
	if sumL > 0 {
		st.Mean = sumLG / sumL
		st.Metal = sumLG
	}
	return st
}

// statsOfResult 处理后统计：只统计"参与平均"的样品（cap + 未触发），
// separate 单独计数并计金属量，exclude 既不参与平均也不计金属量（ALG-07 C8/C3）。
func statsOfResult(items []TopgradeItem, results []TopgradeItemResult, separateCount, excludeCount int) GradeStats {
	st := GradeStats{SeparateCount: separateCount, ExcludeCount: excludeCount}
	var sumLG, sumL float64
	first := true
	for i, ir := range results {
		if ir.GradeValue == nil {
			continue
		}
		mode := ""
		if ir.TopgradeMode != nil {
			mode = *ir.TopgradeMode
		}
		g := *ir.GradeValue
		L := items[i].Length

		switch mode {
		case "exclude":
			continue // 不计金属量、不参与平均
		case "separate":
			st.Metal += L * g // 金属量单列并入总量
			continue
		default: // cap 或未触发
			st.Count++
			sumLG += L * g
			sumL += L
			if first {
				st.Max, st.Min = g, g
				first = false
			} else {
				if g > st.Max {
					st.Max = g
				}
				if g < st.Min {
					st.Min = g
				}
			}
		}
	}
	if sumL > 0 {
		st.Mean = sumLG / sumL
		st.Metal += sumLG
	}
	return st
}
