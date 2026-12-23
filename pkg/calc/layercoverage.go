// layercoverage.go 分层区间与实际高程范围的闭合校验（ALG-16 前置条件）。
//
// 为什么要有这一步：分层摊量是按"层界与柱体区间的重叠高度"分摊的，
// 层界之外的那部分柱体**不属于任何一层**，于是 Σ层 < 总方量。
// 现在的处置是在摊完之后用 CheckLayerSum 兜底报 60009，文案是
// "层内挖 x/总量挖 y"——用户看到两个数对不上，却不知道差在哪：
// 顶层写 1045、实际最高点 1049.9，少的那 1.71% 就在这 4.9 m 里。
//
// 所以把校验前移到摊量之前：直接算出"层界之外还有多少方量、差多少米"，
// 让人看到 60009 的时候就知道该把顶层改成多少。这不是把错误换了个说法，
// 是把"事后对不上账"变成"事前说得清缺多少"。
package calc

import (
	"fmt"
	"math"
)

// LayerGap 层界与实际高程范围的差集（挖/填分开，两者不能相抵）。
type LayerGap struct {
	ZMin, ZMax float64 // 柱体实际覆盖的高程范围（两期曲面的极值）
	From, To   float64 // 层界范围

	BelowClip, BelowFill float64 // 层界以下未被覆盖的挖/填方量
	AboveClip, AboveFill float64 // 层界以上未被覆盖的挖/填方量
}

// IsZero 层界完整覆盖实际高程范围。
func (g LayerGap) IsZero() bool {
	const eps = 1e-6
	return math.Abs(g.BelowClip)+math.Abs(g.BelowFill)+
		math.Abs(g.AboveClip)+math.Abs(g.AboveFill) <= eps
}

// Missing 未被任何一层摊到的方量（挖 + 填）。
func (g LayerGap) Missing() float64 { return g.BelowClip + g.BelowFill + g.AboveClip + g.AboveFill }

// CheckLayerCoverage 校验层界是否覆盖了所有柱体的高程区间。
//
// 容差按高程给 1 mm：层界是 numeric(12,3)，现场抄的高程也是毫米级；
// 拿浮点误差当"没覆盖"会让人为了 1e-9 m 去改表达式。
func CheckLayerCoverage(cells []VolumeCell, spec *LayerSpec) (LayerGap, bool) {
	var g LayerGap
	if spec == nil || len(spec.Levels) < 2 {
		return g, true
	}
	g.From, g.To = spec.Levels[0], spec.Levels[len(spec.Levels)-1]
	g.ZMin, g.ZMax = math.Inf(1), math.Inf(-1)

	const tol = 1e-3
	for _, c := range cells {
		zTop, zBot := c.ZUpper, c.ZLower
		isFill := zTop > zBot
		if !isFill {
			zTop, zBot = zBot, zTop
		}
		if zBot < g.ZMin {
			g.ZMin = zBot
		}
		if zTop > g.ZMax {
			g.ZMax = zTop
		}
		h := zTop - zBot
		if h <= 0 {
			continue
		}
		at := func(lo, hi float64) float64 {
			lap := math.Min(zTop, hi) - math.Max(zBot, lo)
			if lap <= 0 {
				return 0
			}
			return c.Area * lap
		}
		if zBot < g.From-tol {
			if isFill {
				g.BelowFill += at(zBot, math.Min(zTop, g.From))
			} else {
				g.BelowClip += at(zBot, math.Min(zTop, g.From))
			}
		}
		if zTop > g.To+tol {
			if isFill {
				g.AboveFill += at(math.Max(zBot, g.To), zTop)
			} else {
				g.AboveClip += at(math.Max(zBot, g.To), zTop)
			}
		}
	}
	if math.IsInf(g.ZMin, 1) {
		g.ZMin, g.ZMax = 0, 0
	}
	return g, g.IsZero()
}

// LayerCoverageError 把差集翻成一句能照着改的话（服务层直接用它回 60009）。
//
// 只报"最高的那一边"？不。上下都漏时必须两边都说：用户补了顶层、忘了底层，
// 下一轮还是同样的 60009，而错误文案一模一样，他会以为程序没改。
func LayerCoverageError(g LayerGap, total float64) string {
	side := func(name string, at float64, clip, fill float64) string {
		miss := clip + fill
		pct := 0.0
		if total > 0 {
			pct = miss / total * 100
		}
		kind := "挖"
		if fill > clip {
			kind = "填"
		}
		return fmt.Sprintf("%s %.3f m 以外还有 %.3f m³（%s，占 %.2f%%）",
			name, at, miss, kind, pct)
	}
	var parts []string
	if g.AboveClip+g.AboveFill > 0 {
		parts = append(parts, side("顶层", g.To, g.AboveClip, g.AboveFill))
	}
	if g.BelowClip+g.BelowFill > 0 {
		parts = append(parts, side("底层", g.From, g.BelowClip, g.BelowFill))
	}
	msg := "分层区间 [" + fmtNum(g.From) + ", " + fmtNum(g.To) + "] 没有覆盖实际高程 [" +
		fmtNum(g.ZMin) + ", " + fmtNum(g.ZMax) + "]："
	for i, p := range parts {
		if i > 0 {
			msg += "；"
		}
		msg += p
	}
	msg += fmt.Sprintf("。这部分方量不属于任何一层，会静默少算；请把层界写到 [%s, %s] 或更宽",
		fmtNum(g.ZMin), fmtNum(g.ZMax))
	return msg
}

func fmtNum(v float64) string { return fmt.Sprintf("%.3f", v) }
