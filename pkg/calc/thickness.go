// Package calc 几何口径纯计算（不连库、不读环境变量）。
//
// 依据《webMine 系统概要设计说明书》3.4.6 / 2.2：
//   - 领域层禁止任何 IO，输入由应用层组装、输出由应用层落库（BR-11）。
//   - 厚度换算（BR-20：Tv=Tm/cosα、Th=Tm/sinα）属几何口径，实现于此。
//   - 三厚度必须同时输出（BR-18）：只算一个就会逼着调用方自己补另两个，
//     而补法一旦不一致，块段法与断面法就永远对不上。
package calc

import (
	"fmt"
	"math"
)

// ThicknessResult 厚度换算结果。
type ThicknessResult struct {
	Vertical   float64 `json:"vertical"`   // 垂直厚度 Tv = Tm/cosα
	True       float64 `json:"true"`       // 真厚度，输入
	Horizontal float64 `json:"horizontal"` // 水平厚度 Th = Tm/sinα
}

// Thickness 由真厚度换算三厚度（BR-20）。alphaRad 为矿体倾角，单位**弧度**。
//
// 调用方若手上是度，用 ThicknessFromDegrees —— 它会把角度边界挡在外面并给出
// 带度数文案的错误；本函数只做纯换算，仍会拒绝非法弧度（NaN / Inf / 0 / π/2）。
//
// 为什么必须报错而不是返回 Inf：α→0 时 Th=Tm/sinα→∞、α→90 时 Tv→∞。
// Inf 会一路传染到吨位，最后只在报告里显示成 NaN，谁都查不出是哪一步坏的。
func Thickness(trueThickness, alphaRad float64) (ThicknessResult, error) {
	if math.IsNaN(trueThickness) || math.IsInf(trueThickness, 0) {
		return ThicknessResult{}, fmt.Errorf("真厚度必须是有限数值（当前 %v）", trueThickness)
	}
	if trueThickness <= 0 {
		return ThicknessResult{}, fmt.Errorf("真厚度必须大于 0（当前 %v m）", trueThickness)
	}
	if math.IsNaN(alphaRad) || math.IsInf(alphaRad, 0) {
		return ThicknessResult{}, fmt.Errorf("矿体倾角必须是有限数值（当前 %v 弧度）", alphaRad)
	}
	cos, sin := math.Cos(alphaRad), math.Sin(alphaRad)
	// 用 1e-9 而不是 ==0：89.999999° 这类输入在工程上已经等于直立矿体，
	// 放过去只会得到一个 1e12 量级的"厚度"。
	if math.Abs(cos) < 1e-9 || math.Abs(sin) < 1e-9 {
		return ThicknessResult{}, fmt.Errorf(
			"矿体倾角 %v° 使 cosα 或 sinα 为 0，垂直/水平厚度无穷大", alphaRad*180/math.Pi)
	}
	return ThicknessResult{
		True:       trueThickness,
		Vertical:   trueThickness / cos,
		Horizontal: trueThickness / sin,
	}, nil
}

// VerticalToThickness 由垂直厚度 Tv 反推三厚度（近垂直孔口径，B 方案）。
//
// 与 Thickness 相反：输入是垂直厚度（近垂直孔的沿孔实测长 ≈ 垂直厚度），
// 真厚度 Tm = Tv·cosα、水平厚度 Th = Tm/sinα。三者仍同时输出、仍满足
// Tv = Tm/cosα、Th = Tm/sinα 的同一组关系——只是解的方向反了。
func VerticalToThickness(verticalThickness, alphaRad float64) (ThicknessResult, error) {
	if math.IsNaN(verticalThickness) || math.IsInf(verticalThickness, 0) {
		return ThicknessResult{}, fmt.Errorf("垂直厚度必须是有限数值（当前 %v）", verticalThickness)
	}
	if verticalThickness <= 0 {
		return ThicknessResult{}, fmt.Errorf("垂直厚度必须大于 0（当前 %v m）", verticalThickness)
	}
	if math.IsNaN(alphaRad) || math.IsInf(alphaRad, 0) {
		return ThicknessResult{}, fmt.Errorf("矿体倾角必须是有限数值（当前 %v 弧度）", alphaRad)
	}
	cos, sin := math.Cos(alphaRad), math.Sin(alphaRad)
	if math.Abs(cos) < 1e-9 || math.Abs(sin) < 1e-9 {
		return ThicknessResult{}, fmt.Errorf(
			"矿体倾角 %v° 使 cosα 或 sinα 为 0，垂直/水平厚度无穷大", alphaRad*180/math.Pi)
	}
	trueThickness := verticalThickness * cos
	return ThicknessResult{
		True:       trueThickness,
		Vertical:   verticalThickness,
		Horizontal: trueThickness / sin,
	}, nil
}

// ThicknessFromVerticalDegrees 以度为单位、由垂直厚度反推三厚度（近垂直孔入口）。
func ThicknessFromVerticalDegrees(verticalThickness, alphaDeg float64) (ThicknessResult, error) {
	if math.IsNaN(alphaDeg) || math.IsInf(alphaDeg, 0) {
		return ThicknessResult{}, fmt.Errorf("矿体倾角必须是有限数值（当前 %v）", alphaDeg)
	}
	if alphaDeg <= 0 || alphaDeg >= 90 {
		return ThicknessResult{}, fmt.Errorf(
			"矿体倾角必须严格介于 0° 与 90° 之间（当前 %v°）：0° 时水平厚度无穷大，90° 时垂直厚度无穷大", alphaDeg)
	}
	return VerticalToThickness(verticalThickness, alphaDeg*math.Pi/180)
}

// ThicknessFromDegrees 以度为单位的三厚度换算（业务层入口）。
func ThicknessFromDegrees(trueThickness, alphaDeg float64) (ThicknessResult, error) {
	if math.IsNaN(alphaDeg) || math.IsInf(alphaDeg, 0) {
		return ThicknessResult{}, fmt.Errorf("矿体倾角必须是有限数值（当前 %v）", alphaDeg)
	}
	if alphaDeg <= 0 || alphaDeg >= 90 {
		return ThicknessResult{}, fmt.Errorf(
			"矿体倾角必须严格介于 0° 与 90° 之间（当前 %v°）：0° 时水平厚度无穷大，90° 时垂直厚度无穷大", alphaDeg)
	}
	return Thickness(trueThickness, alphaDeg*math.Pi/180)
}
