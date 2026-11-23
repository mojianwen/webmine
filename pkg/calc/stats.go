// stats.go 品位统计指标（F-B11 基本统计 / F-B12 分区统计），纯函数。
//
// 设计依据：5.4 表 42 geo_stat_result 字段注释 / F-B11 规则①（空值必须显式标注）。
//
// 口径约定：
//   - 默认**不加权**（算术统计）；长度加权需显式选择（is_weighted=true）。
//   - 空品位单独计数 null_count，绝不当作 0 参与统计——这是"均值被拉低"的常见根源。
//   - 分位数用 percentile_cont 线性插值口径（与 PostgreSQL 一致）。
package calc

import (
	"math"
	"sort"
)

// StatValue 单个统计样本：品位 + 可选长度权重。
type StatValue struct {
	Value  *float64 // nil = 未检（计入 NullCount，不参与计算）
	Length float64  // 长度（m），加权时用；非加权可填 0
}

// Stats 统计量（对应 geo_stat_result.stats 的 jsonb 键）。
type Stats struct {
	Mean     float64 `json:"mean"`
	Median   float64 `json:"median"`
	Std      float64 `json:"std"`
	Variance float64 `json:"variance"`
	CV       float64 `json:"cv"` // 变化系数 = Std/Mean，地质上衡量品位均匀程度
	Min      float64 `json:"min"`
	Max      float64 `json:"max"`
	P10      float64 `json:"p10"`
	P25      float64 `json:"p25"`
	P50      float64 `json:"p50"`
	P75      float64 `json:"p75"`
	P90      float64 `json:"p90"`
	P97_5    float64 `json:"p97_5"`
}

// Histogram 直方图（供前端画分布曲线）。
type Histogram struct {
	Bins   []float64 `json:"bins"`   // 分箱上界
	Counts []int     `json:"counts"` // 各箱频数
}

// StatResult 一次统计的完整结果。
type StatResult struct {
	Stats       Stats     `json:"stats"`
	Histogram   Histogram `json:"histogram"`
	SampleCount int       `json:"sampleCount"` // 有效样本数
	NullCount   int       `json:"nullCount"`   // 空值数（显式标注）
	IsWeighted  bool      `json:"isWeighted"`
}

// ComputeStats 计算统计量。
//
// weighted=true 时均值/标准差按长度加权（样品长度不同时更符合地质实际），
// 分位数始终保持不加权（分位数的加权口径在行业里没有共识，强行加会误导）。
func ComputeStats(values []StatValue, weighted bool) StatResult {
	res := StatResult{IsWeighted: weighted}

	vals := make([]float64, 0, len(values))
	wts := make([]float64, 0, len(values))
	for _, v := range values {
		if v.Value == nil {
			res.NullCount++
			continue
		}
		vals = append(vals, *v.Value)
		w := v.Length
		if w <= 0 {
			w = 1
		}
		wts = append(wts, w)
	}
	res.SampleCount = len(vals)
	if len(vals) == 0 {
		return res
	}

	sorted := make([]float64, len(vals))
	copy(sorted, vals)
	sort.Float64s(sorted)

	res.Stats.Min = sorted[0]
	res.Stats.Max = sorted[len(sorted)-1]

	if weighted && len(wts) == len(vals) {
		var sw, swx float64
		for i, v := range vals {
			sw += wts[i]
			swx += wts[i] * v
		}
		if sw > 0 {
			res.Stats.Mean = swx / sw
			// 加权方差：Σw(x−μ)² / Σw
			var swd float64
			for i, v := range vals {
				d := v - res.Stats.Mean
				swd += wts[i] * d * d
			}
			res.Stats.Variance = swd / sw
		}
	} else {
		var sum float64
		for _, v := range vals {
			sum += v
		}
		res.Stats.Mean = sum / float64(len(vals))
		var sd float64
		for _, v := range vals {
			d := v - res.Stats.Mean
			sd += d * d
		}
		// 样本方差（n−1），n=1 时置 0
		if len(vals) > 1 {
			res.Stats.Variance = sd / float64(len(vals)-1)
		}
	}
	res.Stats.Std = math.Sqrt(res.Stats.Variance)
	if res.Stats.Mean != 0 {
		res.Stats.CV = res.Stats.Std / res.Stats.Mean
	}

	res.Stats.Median = percentileCont(sorted, 50)
	res.Stats.P50 = res.Stats.Median
	res.Stats.P10 = percentileCont(sorted, 10)
	res.Stats.P25 = percentileCont(sorted, 25)
	res.Stats.P75 = percentileCont(sorted, 75)
	res.Stats.P90 = percentileCont(sorted, 90)
	res.Stats.P97_5 = percentileCont(sorted, 97.5)

	res.Histogram = buildHistogram(sorted, res.Stats.Min, res.Stats.Max)
	return res
}

// buildHistogram 等宽分箱（Sturges 公式，箱数限制在 5~20）。
func buildHistogram(sorted []float64, min, max float64) Histogram {
	n := len(sorted)
	if n == 0 {
		return Histogram{}
	}
	if max-min < 1e-12 {
		// 全等值：单箱
		return Histogram{Bins: []float64{max}, Counts: []int{n}}
	}
	k := int(math.Ceil(math.Log2(float64(n)) + 1)) // Sturges
	if k < 5 {
		k = 5
	}
	if k > 20 {
		k = 20
	}
	width := (max - min) / float64(k)
	bins := make([]float64, k)
	counts := make([]int, k)
	for i := 0; i < k; i++ {
		bins[i] = min + width*float64(i+1)
	}
	for _, v := range sorted {
		idx := int((v - min) / width)
		if idx >= k {
			idx = k - 1
		}
		if idx < 0 {
			idx = 0
		}
		counts[idx]++
	}
	return Histogram{Bins: bins, Counts: counts}
}

// GroupStat 一个分区的统计结果（分区统计用）。
type GroupStat struct {
	ZoneCode string     `json:"zoneCode"`
	Result   StatResult `json:"result"`
}

// ZoneInput 分区统计的输入：分区取值 + 该区内样本。
type ZoneInput struct {
	ZoneCode string
	Values   []StatValue
}

// ComputeZoneStats 按分区批量统计（F-B12）。
func ComputeZoneStats(zones []ZoneInput, weighted bool) []GroupStat {
	out := make([]GroupStat, 0, len(zones))
	for _, z := range zones {
		out = append(out, GroupStat{ZoneCode: z.ZoneCode, Result: ComputeStats(z.Values, weighted)})
	}
	return out
}
