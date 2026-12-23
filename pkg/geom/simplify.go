// simplify.go 断面简化：删掉"可由相邻断面线性插值代替"的中间断面。
//
// 为什么需要它——SFCGAL 的 CG_MakeSolid 耗时随面数**超线性**恶化
// （2026-12-05 实测：650 面 4 分 38 秒、98 面 1.5 秒、6 面 1 毫秒），
// 而一次交叉裁剪要跑 4 次 CG_MakeSolid（求交 2 次 + 差集 2 次），
// 于是"一对 10 分钟"，100 条就是十几个小时。
//
// 而井下巷道的断面表往往每 5 m 一条：等截面直段上的中间断面**不提供任何
// 形状信息**——它们落在两端断面顶点的连线上，删掉几何一个毫米都不差，
// 面数却从 650 降到 20 量级。
//
// 与"共面合并"的区别（2026-12-05 踩过的坑，别改回去）：
// 合并会把相邻断面的四边形拼成一个大多边形，而 CGAL 用**精确有理数**校验
// "面内所有点严格共面"。浮点算出来的斜顶板必然差 1e-6 量级，于是
// CG_3DDifference 直接抛 "Polygon 0 is invalid: points don't lie in the same
// plane"，整条裁剪链 70010 死信——三角化也没用（面数没变，一样慢）。
// 简化不动面的结构：面还是四边形，4 点两两同高天然严格共面，只是数量少了。
package geom

import "math"

// SectSimplifyTolM 断面简化的几何容差（米）。
//
// 1 mm：比业务验收容差（0.5%，4 m 断面上约 20 mm）紧一个数量级，
// 比坐标本身的有效位数（6 位小数 = 1 µm）松三个数量级。
// 简化带来的体积误差 ≈ 容差 × 断面周长 × 段长，对 400 m 主巷约 0.1% 量级。
const SectSimplifyTolM = 1e-3

// SimplifySections 在容差内删除中间断面，返回简化后的序列与被删条数。
//
// 保留规则：
//   - 首末断面一定保留（删了实体端点就移位，体积与端盖都对不上）；
//   - 只在"点数一致"的相邻断面之间比较（点数不同的先交给 Skin 的重采样统一）；
//   - 桩号与坐标一起插值比较：桩号也是几何的一部分，否则中间断面会被
//     错误地"压"到端点桩号上，相邻段长度变号。
//
// 贪心策略：从当前保留的断面 i 出发，取能"一口气跨过去"的最远断面 j
// （中间所有断面都在容差内），保留 j 再继续。这是经典的线段简化，
// 对等截面直段能一路跨到末端，对转折/变坡点会自动停下（插值偏差超标）。
func SimplifySections(secs []SkinSection, tol float64) ([]SkinSection, int) {
	if len(secs) <= 2 || tol <= 0 {
		return secs, 0
	}
	keep := make([]int, 0, len(secs))
	keep = append(keep, 0)
	for i := 0; i < len(secs)-1; {
		j := len(secs) - 1
		for j > i+1 && !sectInterpolable(secs, i, j, tol) {
			j--
		}
		keep = append(keep, j)
		i = j
	}
	if len(keep) == len(secs) {
		return secs, 0
	}
	out := make([]SkinSection, 0, len(keep))
	for _, k := range keep {
		out = append(out, secs[k])
	}
	return out, len(secs) - len(keep)
}

// sectInterpolable 判断 secs[i] 与 secs[j] 之间的所有断面能否被线性插值代替。
//
// 桩号必须严格递增（Skin 已保证），所以 w 一定落在 (0,1)。
func sectInterpolable(secs []SkinSection, i, j int, tol float64) bool {
	si, sj := secs[i], secs[j]
	n := len(si.Ring)
	if n < 3 || len(sj.Ring) != n {
		return false
	}
	dStation := sj.Station - si.Station
	if dStation <= 0 {
		return false
	}
	tol2 := tol * tol
	for k := i + 1; k < j; k++ {
		sk := secs[k]
		if len(sk.Ring) != n {
			return false
		}
		w := (sk.Station - si.Station) / dStation
		for idx := 0; idx < n; idx++ {
			a, b, p := si.Ring[idx], sj.Ring[idx], sk.Ring[idx]
			for d := 0; d < 3; d++ {
				want := a[d] + (b[d]-a[d])*w
				diff := p[d] - want
				if diff*diff > tol2 {
					return false
				}
			}
		}
	}
	return true
}

// SectDistanceMax 返回两组等点数断面环之间的最大点距（用于告警文案/诊断）。
func SectDistanceMax(a, b [][3]float64) float64 {
	if len(a) != len(b) || len(a) == 0 {
		return math.Inf(1)
	}
	worst := 0.0
	for i := range a {
		d := 0.0
		for k := 0; k < 3; k++ {
			diff := a[i][k] - b[i][k]
			d += diff * diff
		}
		worst = math.Max(worst, math.Sqrt(d))
	}
	return worst
}
