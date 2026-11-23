// pointset.go 点集的去重与异常点标记（M4 / F-D01 规则①②）。
//
// 依据《webMine 系统概要设计说明书》：
//   - 8.5 ALG-17 前置：平面重复点检查（"重复点距离"），2D 投影重合会让 Delaunay 退化；
//   - F-D01 规则①：去重规则必须显式选择并记录（highest/lowest/average/first）。
//
// 为什么在 Go 里做而不是 SQL：
//
//	去重是"带邻域判定的合并"，不是几何运算。用 SQL 的 ST_SnapToGrid + DISTINCT ON
//	只能处理"同一网格内的重复"，跨网格边界的两点（相距 0.005 m 却落在不同格）
//	会被漏掉；而"逐点查 9 个邻格"的语义在这里一行就能写清，也便于单测钉死。
//
// 复杂度 O(n)（每个点最多查 9 个桶），5 万点导入在毫秒级完成。
package calc

import "math"

// DedupeRule 去重规则（与 srf_point_set.dedupe_rule 的 CHECK 取值一致）。
const (
	DedupeHighest = "highest"
	DedupeLowest  = "lowest"
	DedupeAverage = "average"
	DedupeFirst   = "first"
)

// SurfacePoint 点集导入的中间结构（解析结果，尚未落库）。
type SurfacePoint struct {
	No        string  `json:"no"`
	Code      string  `json:"code,omitempty"`
	E         float64 `json:"e"`
	N         float64 `json:"n"`
	Z         float64 `json:"z"`
	IsAnomaly bool    `json:"isAnomaly"`
	Anomaly   string  `json:"anomaly,omitempty"`
}

// DedupeOptions 去重参数。
type DedupeOptions struct {
	Rule string  // highest/lowest/average/first
	Dist float64 // 平面重复判定距离（m），<=0 表示不去重
}

// DedupeStats 去重统计（落 srf_point_set.point_count / valid_count 与导入响应）。
type DedupeStats struct {
	Input  int     `json:"input"`
	Output int     `json:"output"`
	Merged int     `json:"merged"`
	Rule   string  `json:"rule"`
	Dist   float64 `json:"dist"`
}

// DedupeSurfacePoints 按平面距离合并重复点。
//
// 合并语义（与设计 F-D01 规则①一致）：
//   - 平面位置保留**首次出现**的点（点号/编码也取首次）；
//   - 高程按规则取最高 / 最低 / 平均；
//   - first 等价于"只去掉重复点，保留第一条"。
//
// 顺序保持输入顺序（输出是原切片的子序列，首次出现的相对次序不变），
// 这样"导入第 N 行"在报错与预览里仍然可对得上。
func DedupeSurfacePoints(in []SurfacePoint, opt DedupeOptions) ([]SurfacePoint, DedupeStats) {
	stats := DedupeStats{Input: len(in), Output: len(in), Rule: opt.Rule, Dist: opt.Dist}
	if len(in) == 0 {
		return []SurfacePoint{}, stats
	}
	if opt.Dist <= 0 {
		out := make([]SurfacePoint, len(in))
		copy(out, in)
		return out, stats
	}

	type cell struct{ x, y int64 }
	out := make([]SurfacePoint, 0, len(in))
	buckets := make(map[cell][]int, len(in))
	sums := make([]float64, 0, len(in)) // average 规则的累加器（与 out 同长）
	counts := make([]int, 0, len(in))
	merged := 0

	for _, p := range in {
		cx, cy := int64(math.Floor(p.E/opt.Dist)), int64(math.Floor(p.N/opt.Dist))
		hit := -1
	found:
		for dx := int64(-1); dx <= 1; dx++ {
			for dy := int64(-1); dy <= 1; dy++ {
				for _, idx := range buckets[cell{cx + dx, cy + dy}] {
					dxm, dym := out[idx].E-p.E, out[idx].N-p.N
					if dxm*dxm+dym*dym <= opt.Dist*opt.Dist {
						hit = idx
						break found
					}
				}
			}
		}

		if hit >= 0 {
			merged++
			switch opt.Rule {
			case DedupeHighest:
				if p.Z > out[hit].Z {
					out[hit].Z = p.Z
				}
			case DedupeLowest:
				if p.Z < out[hit].Z {
					out[hit].Z = p.Z
				}
			case DedupeAverage:
				sums[hit] += p.Z
				counts[hit]++
				out[hit].Z = sums[hit] / float64(counts[hit])
			default: // first：位置与高程都不动
			}
			continue
		}

		idx := len(out)
		out = append(out, p)
		sums = append(sums, p.Z)
		counts = append(counts, 1)
		buckets[cell{cx, cy}] = append(buckets[cell{cx, cy}], idx)
	}

	stats.Output = len(out)
	stats.Merged = merged
	return out, stats
}

// MarkPointAnomalies 就地标记异常点，返回异常点数。
//
// 一期只做两类**可解释**的判定（不做"邻域突变"统计：矿区台阶与陡坎天然突变，
// 自动判定会产生大量误报，反而让人关掉这个功能）：
//   - 高程为 0 / 非有限值：绝大多数是"缺测写成 0"的占位；
//   - 超出调用方给的 zMin/zMax 围栏（可空）：例如把 48 km 外的测试孔挡在外面。
//
// 异常点照常入库（保留原始值可追溯），但构网时排除——排除数量会写进构网统计。
func MarkPointAnomalies(pts []SurfacePoint, zMin, zMax *float64) int {
	n := 0
	for i := range pts {
		p := &pts[i]
		p.IsAnomaly = false
		p.Anomaly = ""
		switch {
		case math.IsNaN(p.Z) || math.IsInf(p.Z, 0):
			p.IsAnomaly, p.Anomaly = true, "高程不是有限数值"
		case math.Abs(p.Z) < 1e-9:
			p.IsAnomaly, p.Anomaly = true, "高程为 0（疑似缺测占位）"
		case zMin != nil && p.Z < *zMin:
			p.IsAnomaly, p.Anomaly = true, "高程低于围栏下限"
		case zMax != nil && p.Z > *zMax:
			p.IsAnomaly, p.Anomaly = true, "高程高于围栏上限"
		}
		if p.IsAnomaly {
			n++
		}
	}
	return n
}
