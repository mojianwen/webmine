// Package calc 几何口径纯计算（不连库、不读环境变量）。
//
// 依据《webMine 系统概要设计说明书》3.4.6 / 2.2：
//   - 领域层禁止任何 IO，输入由应用层组装、输出由应用层落库（BR-11）。
//   - 厚度换算（BR-20：Tv=Tm/cosα、Th=Tm/sinα）属几何口径，实现于此。
//   - 一期为骨架：函数占位，实现与单测待 M3 阶段填充。
package calc

// ThicknessResult 厚度换算结果。
type ThicknessResult struct {
	Vertical float64 `json:"vertical"`  // 垂直厚度 Tv = Tm/cosα
	True     float64 `json:"true"`      // 真厚度，输入
	Horizontal float64 `json:"horizontal"` // 水平厚度 Th = Tm/sinα
}

// Thickness 厚度换算（骨架：α 需传弧度；α→0 时 Th→∞、α→90 时 Tv→∞，调用方需校验）。
func Thickness(trueThickness, alphaRad float64) ThicknessResult {
	return ThicknessResult{True: trueThickness}
}
