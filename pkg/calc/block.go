// block.go 块段计算（ALG-10 三厚度与投影面积配对、ALG-15 储量汇总）。
//
// 依据《webMine 系统概要设计说明书》：
//   - 8.4 ALG-10 三厚度与投影面积配对，BR-18 / BR-19 / BR-20，错误码 50002 / 50022 / 50024
//   - 8.4 ALG-15 储量汇总与误差传播，BR-24
//   - 5.5 表 47 res_block / 表 49 res_block_calc / 表 48 res_calc_chain
//
// 为什么整章最贵：储量数字错了，前面所有采集与建模都白做。所以这里的三条口径
// 都写成纯函数并逐项对账设计算例，不把几何丢给 SQL 隐式转换：
//
//	① 三厚度同时输出（BR-18）：Tm、Tv = Tm/cosα、Th = Tm/sinα；
//	② 三面积互为派生但都留存：A_true = A_h/cosα、A_v = A_true·sinα；
//	③ 三对配对必须同体积（BR-19）：(A_h,Tv)、(A_v,Th)、(A_true,Tm)。
//
// 关于精度的一条硬规矩（ALG-10 约束 C5）：
//
//	吨位必须用**未舍入**的体积算。库里 volume 是 numeric(20,6)，先舍入再乘体重，
//	每个块段差 0.01 t，2 万块段汇总差 200 t，两法对比时会被当成"算法差异"。
//	因此本文件返回的 Volume 是 float64 全精度，落库舍入只影响存储，不影响 Tonnage。
package calc

import (
	"fmt"
	"math"
)

// 投影方式（与 res_calc_chain.projection_type / ck_chain_projection 一致）。
const (
	ProjectionHorizontal    = "horizontal"
	ProjectionVerticalLong  = "vertical_long"
	ProjectionVerticalCross = "vertical_cross"
)

// 厚度口径（与 res_calc_chain.thickness_type / ck_chain_thickness 一致）。
const (
	ThicknessTrue       = "true"
	ThicknessVertical   = "vertical"
	ThicknessHorizontal = "horizontal"
)

// 体积公式标签（落 res_calc_chain.volume_formula）。
//
// 0004 的 ck_chain_formula 原本只放行棱柱五分支（ALG-13 断面法/三角网法），
// 这三条是块段法（ALG-10 面积×配套厚度）的公式，由 0013 迁移加进白名单。
const (
	FormulaAhTv = "A_h*Tv"
	FormulaAvTh = "A_v*Th"
	FormulaAtTm = "A_t*Tm"
)

// DipEpsilon 倾角边界判定的容差（度）。
//
// α 逼近 0 或 90 时 Tv / Th 会趋于无穷：真正的边界不是"算出来很大"，而是
// 分母 cosα / sinα 触到 1e-9 以下。留 1e-9 是为了让 89.999999° 这种工程上
// 已经等于直立矿体的输入照样报错，而不是吐一个 1e12 的数让下游误以为是真实储量。
const DipEpsilon = 1e-9

// thicknessTolerance 三对体积一致性的相对容差（ALG-10 C1）。
const thicknessTolerance = 1e-9

// ===== 输入 / 输出 =====

// ThreeThickness 三厚度（单位 m，三者同时存在，不允许只算一个）。
//
// 命名为 ThreeThickness 而不是 Thickness：后者在 thickness.go 里已经是 BR-20
// 的换算函数名，同名会给调用方留下"到底该用哪个"的歧义。
type ThreeThickness struct {
	True       float64 // Tm 真厚度
	Vertical   float64 // Tv = Tm / cosα
	Horizontal float64 // Th = Tm / sinα
}

// Areas 三面积（单位 m²，互为派生但都要落库，便于查询与出图）。
type Areas struct {
	Horizontal float64 // A_h 水平投影面积
	Vertical   float64 // A_v 垂直纵投影面积
	True       float64 // A_t 真面积（垂直矿体面）
}

// BlockGeomInput 块段几何输入。
//
// ThicknessTrue 是主输入（矿段实测/折算得到）；面积三选一即可，
// 因为 res_block 的三个面积列都允许为空，用户可能只画了水平投影。
//
// ThicknessIsVertical 为真时，ThicknessTrue 字段改读作「垂直厚度 Tv」：
// 近垂直孔（|孔倾角|≥80°）的沿孔实测长本身就是垂直厚度，若仍按真厚度
// 走 Tv=Tm/cosα 会把垂直厚度放大 1/cosα 倍（α=55° 时放大 1.74 倍，
// 出现「垂直厚度 > 孔内穿过长度」的物理不可能值）。此标志让该场景
// 改走「由 Tv 反推 Tm=Tv·cosα、Th=Tm/sinα」，三厚度仍自洽。
type BlockGeomInput struct {
	OreDipDeg           float64 // 矿体倾角 α（度），必须 0 < α < 90
	ThicknessTrue       float64 // Tm（m）；ThicknessIsVertical 为真时读作 Tv
	ThicknessIsVertical bool    // true：ThicknessTrue 实为垂直厚度，反推 Tm/Th
	Density             float64 // 体重（t/m³），必须 > 0

	AreaHorizontal float64 // A_h（m²）
	AreaVertical   float64 // A_v（m²）
	AreaTrue       float64 // A_t（m²）
}

// BlockGeomResult 块段几何计算结果。
//
// Volume 是未舍入值，Tonnage 由它算出——这是 ALG-10 C5 的全部意义所在。
type BlockGeomResult struct {
	Thickness ThreeThickness
	Areas     Areas

	// Pairs 三对配对体积，用于一致性校验与报告"三种表达同一个 V"。
	Pairs [3]float64

	Volume  float64 // m³（未舍入）
	Tonnage float64 // t = Volume × Density（未舍入体积）
}

// Pairing 面积口径与厚度口径的配套结果（落 res_block_calc.area_type / thickness_used）。
type Pairing struct {
	AreaType      string
	ThicknessType string
	Formula       string
}

// PairingOf 由投影方式推出面积口径，并校验厚度口径是否配套。
//
// 对照表（设计 6.2.4 D5，与 DB 的 ck_blockcalc_pairing 同口径）：
//
//	projection_type     thickness_type   面积列                 厚度列
//	horizontal          vertical         area_horizontal        thickness_vertical
//	vertical_long       horizontal       area_vertical          thickness_horizontal
//	vertical_cross      horizontal       area_vertical          thickness_horizontal
//	（真厚度，投影无意义） true             area_true              thickness_true
//
// 配错不是"报个警告"，而是体积会错 30%~200% 且从结果上看不出来——所以这里直接拒绝。
func PairingOf(projectionType, thicknessType string) (Pairing, error) {
	// 真厚度自成一路：面积取真面积，厚度取真厚度，与投影方式无关。
	if thicknessType == ThicknessTrue {
		switch projectionType {
		case ProjectionHorizontal, ProjectionVerticalLong, ProjectionVerticalCross, "":
		default:
			return Pairing{}, fmt.Errorf("投影方式 %q 非法（horizontal / vertical_long / vertical_cross）", projectionType)
		}
		return Pairing{AreaType: ThicknessTrue, ThicknessType: ThicknessTrue, Formula: FormulaAtTm}, nil
	}

	switch projectionType {
	case ProjectionHorizontal:
		if thicknessType != ThicknessVertical {
			return Pairing{}, fmt.Errorf("选了水平投影面积（A_h），就必须配垂直厚度（Tv），不能配 %q", thicknessType)
		}
		return Pairing{AreaType: ProjectionHorizontal, ThicknessType: ThicknessVertical, Formula: FormulaAhTv}, nil
	case ProjectionVerticalLong, ProjectionVerticalCross:
		if thicknessType != ThicknessHorizontal {
			return Pairing{}, fmt.Errorf("选了垂直纵投影面积（A_v），就必须配水平厚度（Th），不能配 %q", thicknessType)
		}
		return Pairing{AreaType: projectionType, ThicknessType: ThicknessHorizontal, Formula: FormulaAvTh}, nil
	default:
		return Pairing{}, fmt.Errorf("投影方式 %q 非法（horizontal / vertical_long / vertical_cross）", projectionType)
	}
}

// ThicknessFromTrue 由真厚度换算三厚度（BR-20 的度入口）。
//
// 底层换算在 thickness.go 的 Thickness()，这里只把度转弧度并把错误文案说清：
// α→0（水平矿体）时 Th→∞，α→90（直立矿体）时 Tv→∞，两种情况都必须报错而不是算出 Inf。
func ThicknessFromTrue(tm, dipDeg float64) (ThreeThickness, error) {
	r, err := ThicknessFromDegrees(tm, dipDeg)
	if err != nil {
		return ThreeThickness{}, err
	}
	return ThreeThickness{True: r.True, Vertical: r.Vertical, Horizontal: r.Horizontal}, nil
}

// ThicknessFromVertical 由垂直厚度 Tv 反推三厚度（近垂直孔口径的度入口）。
//
// 底层在 thickness.go 的 VerticalToThickness()。输入是垂直厚度（近垂直孔的
// 沿孔实测长 ≈ 垂直厚度），反推 Tm=Tv·cosα、Th=Tm/sinα。三厚度仍满足
// Tv=Tm/cosα、Th=Tm/sinα 的同一组关系，只是解的方向反了。
func ThicknessFromVertical(tv, dipDeg float64) (ThreeThickness, error) {
	r, err := ThicknessFromVerticalDegrees(tv, dipDeg)
	if err != nil {
		return ThreeThickness{}, err
	}
	return ThreeThickness{True: r.True, Vertical: r.Vertical, Horizontal: r.Horizontal}, nil
}

// checkDip 校验矿体倾角严格介于 0 与 90 之间。
func checkDip(dipDeg float64) error {
	if !isFinite(dipDeg) {
		return fmt.Errorf("矿体倾角必须是有限数值（当前 %v）", dipDeg)
	}
	if dipDeg <= DipEpsilon || dipDeg >= 90-DipEpsilon {
		return fmt.Errorf("矿体倾角必须严格介于 0° 与 90° 之间（当前 %v°）：0° 时水平厚度无穷大，90° 时垂直厚度无穷大", dipDeg)
	}
	return nil
}

// AreasFrom 由任一已知面积推出三面积。
//
// 优先级：A_h > A_v > A_t（业务上水平投影最常用，其次垂直纵投影）。
// 三个面积全为空时报错——没有面积就没有体积，不能默认 0 蒙过去。
func AreasFrom(in BlockGeomInput) (Areas, error) {
	if err := checkDip(in.OreDipDeg); err != nil {
		return Areas{}, err
	}
	rad := in.OreDipDeg * math.Pi / 180
	cos, sin := math.Cos(rad), math.Sin(rad)
	if math.Abs(cos) < DipEpsilon || math.Abs(sin) < DipEpsilon {
		return Areas{}, fmt.Errorf("矿体倾角 %v° 使 cosα 或 sinα 为 0，投影面积无穷大", in.OreDipDeg)
	}

	switch {
	case in.AreaHorizontal > 0:
		// A_t = A_h / cosα；A_v = A_t · sinα = A_h · tanα
		at := in.AreaHorizontal / cos
		return Areas{Horizontal: in.AreaHorizontal, Vertical: at * sin, True: at}, nil
	case in.AreaVertical > 0:
		// A_t = A_v / sinα；A_h = A_t · cosα = A_v / tanα
		at := in.AreaVertical / sin
		return Areas{Horizontal: at * cos, Vertical: in.AreaVertical, True: at}, nil
	case in.AreaTrue > 0:
		return Areas{Horizontal: in.AreaTrue * cos, Vertical: in.AreaTrue * sin, True: in.AreaTrue}, nil
	default:
		return Areas{}, fmt.Errorf("三投影面积全为空：块段必须至少有一个面积（水平/垂直纵/真面积）")
	}
}

// CalcBlockGeom 块段几何计算主入口（ALG-10 步骤 1~4）。
//
// 返回的三对体积必须相等（相对误差 ≤ 1e-9）；不相等说明 α 用错或面积取错，
// 此时返回错误而不是"取其中一个"——取哪个都会把错误藏进储量里。
func CalcBlockGeom(in BlockGeomInput) (*BlockGeomResult, error) {
	if !isFinite(in.Density) || in.Density <= 0 {
		return nil, fmt.Errorf("体重必须大于 0（当前 %v t/m³）", in.Density)
	}
	var th ThreeThickness
	var err error
	if in.ThicknessIsVertical {
		th, err = ThicknessFromVertical(in.ThicknessTrue, in.OreDipDeg)
	} else {
		th, err = ThicknessFromTrue(in.ThicknessTrue, in.OreDipDeg)
	}
	if err != nil {
		return nil, err
	}
	ar, err := AreasFrom(in)
	if err != nil {
		return nil, err
	}

	res := &BlockGeomResult{Thickness: th, Areas: ar}
	// 三对配对：同一个体积的三种表达（BR-19 / ALG-10 步骤 3）。
	res.Pairs = [3]float64{
		ar.Horizontal * th.Vertical, // ① A_h × Tv
		ar.Vertical * th.Horizontal, // ② A_v × Th
		ar.True * th.True,           // ③ A_t × Tm
	}
	if err := checkPairConsistency(res.Pairs); err != nil {
		return nil, err
	}
	res.Volume = res.Pairs[0]
	res.Tonnage = res.Volume * in.Density
	return res, nil
}

// checkPairConsistency 三对体积一致性（ALG-10 约束 C1）。
//
// 分母用三者的绝对值最大者：避免接近 0 时相对误差被放大成"不相等"。
func checkPairConsistency(p [3]float64) error {
	for i, v := range p {
		if !isFinite(v) {
			return fmt.Errorf("第 %d 对体积不是有限数值（%v），请检查倾角与面积", i+1, v)
		}
	}
	scale := math.Max(math.Abs(p[0]), math.Max(math.Abs(p[1]), math.Abs(p[2])))
	if scale == 0 {
		// 面积或厚度为 0：体积为 0 是合法结果（块段可以是尖灭块），不做一致性判定。
		return nil
	}
	for i := 0; i < 3; i++ {
		for j := i + 1; j < 3; j++ {
			if math.Abs(p[i]-p[j])/scale > thicknessTolerance {
				return fmt.Errorf(
					"三对配对体积不一致：A_h×Tv=%v、A_v×Th=%v、A_t×Tm=%v（相对差 %g > %g），请检查倾角 α 与面积是否取自同一投影面",
					p[0], p[1], p[2], math.Abs(p[i]-p[j])/scale, thicknessTolerance)
			}
		}
	}
	return nil
}

// ===== ALG-15 储量汇总 =====

// ReserveItem 参与汇总的单条块段结果。
type ReserveItem struct {
	BlockNo        string
	Category       string  // measured / indicated / inferred
	LevelID        int64   // 中段（0 表示未分中段）
	Tonnage        float64 // t
	MetalMass      float64 // 金属量（落库单位）
	IsExtrapolated bool    // 外推块段：不计入主表，报告附表
	IsValid        bool    // false 的行不参与汇总
	TonnageSigma   float64 // 吨位误差（t），可选
	MetalMassSigma float64 // 金属量误差，可选
}

// CategoryTotal 分类别小计。
type CategoryTotal struct {
	Category   string
	BlockCount int
	Tonnage    float64
	MetalMass  float64
	AvgGrade   float64
}

// LevelTotal 按中段小计。
type LevelTotal struct {
	LevelID    int64
	BlockCount int
	Tonnage    float64
	MetalMass  float64
	AvgGrade   float64
}

// ReserveSummary ALG-15 汇总结果。
type ReserveSummary struct {
	BlockCount    int
	TotalTonnage  float64
	TotalMetal    float64
	AvgGrade      float64 // 金属量加权：M / T，绝不 Σgᵢ/n
	TonnageSigma  float64 // 方和根
	MetalSigma    float64
	ByCategory    []CategoryTotal
	ByLevel       []LevelTotal
	Extrapolated  int     // 外推块段条数（单列，不进主表）
	ExtrapolatedT float64 // 外推吨位
}

// Summarize 汇总块段结果（ALG-15 步骤 1~6）。
//
// 三条硬规矩：
//   - 只统计 IsValid = true；外推块段单列，不计入主表；
//   - 平均品位用金属量加权（Σgᵢ/n 会差 4.7%，算例见设计）；
//   - 误差用方和根，不是 σ 简单相加（那是"最坏情况"，会把 ±0.5% 累加成 ±5%）。
func Summarize(items []ReserveItem) ReserveSummary {
	var out ReserveSummary
	catIdx := make(map[string]int, 3)
	lvlIdx := make(map[int64]int, 8)

	for _, it := range items {
		if !it.IsValid {
			continue
		}
		if it.IsExtrapolated {
			out.Extrapolated++
			out.ExtrapolatedT += it.Tonnage
			// 外推量不进主表，但仍要出现在按类别/中段的明细里会重复计，
			// 故这里直接跳过后续累加（设计 ALG-15 步骤 1）。
			continue
		}
		out.BlockCount++
		out.TotalTonnage += it.Tonnage
		out.TotalMetal += it.MetalMass
		out.TonnageSigma = math.Hypot(out.TonnageSigma, it.TonnageSigma)
		out.MetalSigma = math.Hypot(out.MetalSigma, it.MetalMassSigma)

		ci, ok := catIdx[it.Category]
		if !ok {
			ci = len(out.ByCategory)
			catIdx[it.Category] = ci
			out.ByCategory = append(out.ByCategory, CategoryTotal{Category: it.Category})
		}
		out.ByCategory[ci].BlockCount++
		out.ByCategory[ci].Tonnage += it.Tonnage
		out.ByCategory[ci].MetalMass += it.MetalMass

		li, ok := lvlIdx[it.LevelID]
		if !ok {
			li = len(out.ByLevel)
			lvlIdx[it.LevelID] = li
			out.ByLevel = append(out.ByLevel, LevelTotal{LevelID: it.LevelID})
		}
		out.ByLevel[li].BlockCount++
		out.ByLevel[li].Tonnage += it.Tonnage
		out.ByLevel[li].MetalMass += it.MetalMass
	}

	out.AvgGrade = safeDivFloat(out.TotalMetal, out.TotalTonnage)
	for i := range out.ByCategory {
		out.ByCategory[i].AvgGrade = safeDivFloat(out.ByCategory[i].MetalMass, out.ByCategory[i].Tonnage)
	}
	for i := range out.ByLevel {
		out.ByLevel[i].AvgGrade = safeDivFloat(out.ByLevel[i].MetalMass, out.ByLevel[i].Tonnage)
	}
	return out
}

// CheckSummarySums 校验 Σ分类别 = 总量（ALG-15 步骤 4，相对误差 ≤ 1e-9）。
//
// 这类"分项和等于合计"的检查看着多余，实际上最能抓住"漏了一类"或"重复计"的
// 汇总 bug——报告中表格合计与明细对不上，是第一类被专家退回的错。
func CheckSummarySums(s ReserveSummary) error {
	var t, m float64
	for _, c := range s.ByCategory {
		t += c.Tonnage
		m += c.MetalMass
	}
	if !nearlyEqual(t, s.TotalTonnage, 1e-9) {
		return fmt.Errorf("分类别吨位之和 %v 与总量 %v 不一致（相对差 %g）", t, s.TotalTonnage, relDiff(t, s.TotalTonnage))
	}
	if !nearlyEqual(m, s.TotalMetal, 1e-9) {
		return fmt.Errorf("分类别金属量之和 %v 与总量 %v 不一致（相对差 %g）", m, s.TotalMetal, relDiff(m, s.TotalMetal))
	}
	return nil
}

// MetalMassOf 金属量 = 吨位 × 品位 × 换算系数。
//
// 系数必须从 prj_unit_factor 查表传入，禁止硬编码——单位方案一改，历史报告的
// 金属量就得跟着变口径（BR-21/BR-22）。
func MetalMassOf(tonnage, grade, factor float64) float64 {
	if !isFinite(tonnage) || !isFinite(grade) || !isFinite(factor) {
		return 0
	}
	return tonnage * grade * factor
}

// ===== 小工具 =====

func NormalProjection(holeDip, holeAzimuth, oreDip, oreDipDirection float64) float64 {
	inclination, dip := deg2rad(holeDip), deg2rad(oreDip)
	azimuthDelta := deg2rad(holeAzimuth - oreDipDirection)
	return math.Abs(math.Sin(inclination)*math.Cos(dip) + math.Cos(inclination)*math.Sin(dip)*math.Cos(azimuthDelta))
}

func isFinite(v float64) bool {
	return !math.IsNaN(v) && !math.IsInf(v, 0)
}

func safeDivFloat(a, b float64) float64 {
	if b == 0 || !isFinite(a) || !isFinite(b) {
		return 0
	}
	return a / b
}

func nearlyEqual(a, b, tol float64) bool {
	if a == b {
		return true
	}
	scale := math.Max(math.Abs(a), math.Abs(b))
	if scale == 0 {
		return true
	}
	return math.Abs(a-b)/scale <= tol
}

func relDiff(a, b float64) float64 {
	scale := math.Max(math.Abs(a), math.Abs(b))
	if scale == 0 {
		return 0
	}
	return math.Abs(a-b) / scale
}
