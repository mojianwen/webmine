// section.go 断面法体积计算（ALG-12 四公式 / 五分支）。
//
// 依据《webMine 系统概要设计说明书》：
//   - 8.4 ALG-12 断面法四公式，BR-26，错误码 50011 / 50025 / 50026
//   - 5.5 表 55 res_section_calc / 表 56 res_section_calc_item
//   - C.3 F-C10（断面法计算）
//
// 为什么"四个公式"却有五个分支：
//
//	相邻两断面的形态只有四种关系——全等/近似（梯形）、相似缩放（截锥）、
//	一端尖灭、不平行（分段梯形）。但"一端尖灭"不是一个几何，是两个：
//	收敛于一条线（两壁夹成一线）是楔形 V = S·L/2；收敛于一个点
//	（三面同时收敛）是锥形 V = S·L/3。两者差 50%，同一条断面按错的那个算，
//	单段就差 1/3，几十个尖灭段直接让储量级别掉一档。所以 ③ 必须拆两支。
//
// cone 为什么不单独实现（这是本文件最重要的一条实现决策）：
//
//	frustum(S, 0, L) = (L/3)·(S + 0 + √0) = S·L/3，与 cone 恒等。
//	设计明确要求单测断言 |frustum(S,0,L) − cone(S,L)| ≤ 1e-9——若这条不成立，
//	说明截锥实现写错了（典型错法是把 √(S₁·S₂) 写成 |S₁−S₂|）。所以 cone 走
//	frustum 的实现路径，wedge 才需要单独写一个 S·L/2。
//
// 三条不可让渡的口径：
//
//	① 尖灭段默认 cone（C5）：S·L/3 是低估侧取值。储量宁可低估不可高估——
//	   低估只是保守，高估会误导开采设计。要改成 wedge 必须人工显式指定并写理由。
//	② 不平行优先于面积比（④ 先于 ①②）：γ > 5° 时两断面按最近点距离 L 无法
//	   代表走向间距，套梯形会系统性偏小（设计算例少 25%）。
//	③ 逐段累计 = 总集成（C1）：这是"逐段录错一行"的唯一防线，不通过就不许出报告。
package calc

import (
	"fmt"
	"math"
	"sort"
	"strings"
)

// ===== 常量（与 DB CHECK 逐字对齐）=====

// 断面法体积公式（ck_seccalc_item_formula 的五个取值，由 0014 迁移补齐 subdivided）。
const (
	FormulaTrapezoid  = "trapezoid"  // ① 梯形（平均断面）V = L(S₁+S₂)/2
	FormulaFrustum    = "frustum"    // ② 截锥（棱台）V = (L/3)(S₁+S₂+√(S₁S₂))
	FormulaWedge      = "wedge"      // ③a 楔形（尖灭于线）V = S·L/2
	FormulaCone       = "cone"       // ③b 锥形（尖灭于点）V = S·L/3
	FormulaSubdivided = "subdivided" // ④ 分段梯形（不平行）V = Σᵢ (S₁ᵢ+S₂ᵢ)/2·Lᵢ
)

// 公式策略（ck_seccalc_policy）。
const (
	PolicyAuto = "auto" // 按 BR-26 自动判
)

// 尖灭形态（不落库，由 formula 的 wedge / cone 体现）。
const (
	PinchoutLine  = "line"  // 尖灭于线 → wedge
	PinchoutPoint = "point" // 尖灭于点 → cone（默认口径）
)

// BR-26 的两道量化门槛。
const (
	// AreaRatioThreshold 面积比门槛：≤ 1.4 用梯形，> 1.4 用截锥。
	AreaRatioThreshold = 1.4
	// AngleThresholdDeg 夹角门槛：γ > 5° 用分段梯形。
	AngleThresholdDeg = 5.0
)

// ratioEpsilon 面积比判定的容差。
//
// 只吸收浮点表示噪声（1.4 在二进制里没有精确表示，1400/1000 得到的是
// 与字面量 1.4 同一个 double），不吸收真实的业务差异：1.4001 仍然判为截锥。
// 把容差放大到 1e-9 会让"1.4000000001"也走梯形，等于悄悄放宽了 BR-26。
const ratioEpsilon = 1e-12

// angleEpsilonDeg 夹角判定的容差（度）。同理，只吸收表示噪声。
const angleEpsilonDeg = 1e-9

// AllowedFormulas 允许出现的公式值（含空串表示跳过段）。
//
// 单测要点⑨靠它守：formula 字段一旦出现第六个值，报告页脚就统计不出来。
var AllowedFormulas = []string{
	FormulaTrapezoid, FormulaFrustum, FormulaWedge, FormulaCone, FormulaSubdivided,
}

// ===== 输入 / 输出 =====

// SubSegment 分段梯形的单段（公式 ④ 的 Σ 项）。
//
// 由服务层从两条断面的对应点连线切出：Area1/Area2 是切出的一对小面积，
// Distance 是该段的平均距离。pkg/calc 不做几何切分——那是 ST_* 的活。
type SubSegment struct {
	Area1    float64 `json:"area1"`
	Area2    float64 `json:"area2"`
	Distance float64 `json:"distance"`
}

// SectionSegment 一段（相邻两条断面之间）的计算输入。
//
// From/To 的 Exists/Measured 是 derive_pinchout_type 的唯一判据：
// 尖灭端"断面存在且有实测轮廓"→ 收敛于线；"断面根本不存在（纯外推）"
// → 形态不可判，按点处理（低估侧）。
type SectionSegment struct {
	Seq      int     `json:"seq"`
	FromNo   string  `json:"fromSectionNo"`
	ToNo     string  `json:"toSectionNo"`
	Area1    float64 `json:"area1"`
	Area2    float64 `json:"area2"`
	Distance float64 `json:"distance"` // L：两断面垂直距离（不是斜距）
	AngleDeg float64 `json:"angleDeg"` // γ：两断面夹角，取锐角 0~90

	FromExists   bool `json:"fromExists"`
	FromMeasured bool `json:"fromMeasured"`
	ToExists     bool `json:"toExists"`
	ToMeasured   bool `json:"toMeasured"`

	// SubSegments 公式 ④ 的分段数据。γ > 5° 时必须提供；
	// 空着不是"可以退化用梯形"，而是证据不足（见 CalcSection 的拒绝逻辑）。
	SubSegments []SubSegment `json:"subSegments"`

	IsExtrapolated  bool   `json:"isExtrapolated"`
	ReserveCategory string `json:"reserveCategory"`
}

// SectionItemResult 单段计算结果（落 res_section_calc_item 一行）。
type SectionItemResult struct {
	Seq       int     `json:"seq"`
	FromNo    string  `json:"fromSectionNo"`
	ToNo      string  `json:"toSectionNo"`
	Area1     float64 `json:"area1"`
	Area2     float64 `json:"area2"`
	AreaRatio float64 `json:"areaRatio"` // 0 = 不适用（有一端为 0，落库写 NULL）
	Distance  float64 `json:"distance"`
	AngleDeg  float64 `json:"angleDeg"`

	Formula     string  `json:"formula"` // 空串 = 跳过段
	Volume      float64 `json:"itemVolume"`
	CumVolume   float64 `json:"cumVolume"`
	SubSegments int     `json:"subSegmentCount"`

	Skipped         bool   `json:"skipped"`
	IsExtrapolated  bool   `json:"isExtrapolated"`
	ReserveCategory string `json:"reserveCategory"`
}

// SectionCalcResult 断面法汇总结论。
type SectionCalcResult struct {
	Items        []SectionItemResult
	TotalVolume  float64
	ExtrapVolume float64        // 其中外推段体积（total 的子集，报告要单列）
	Skipped      int            // 无矿段（两端面积都为 0）跳过的段数
	FormulaUsage map[string]int // 公式使用统计（报告页脚）
	PinchoutType map[int]string // seq → line/point，供审计核对尖灭口径
}

// ===== 五个公式（纯算术）=====

// TrapezoidVolume ① 梯形（平均断面）：V = L·(S₁+S₂)/2。
func TrapezoidVolume(s1, s2, l float64) float64 { return l * (s1 + s2) / 2 }

// FrustumVolume ② 截锥（棱台）：V = (L/3)·(S₁+S₂+√(S₁·S₂))。
//
// 取 S₂ = 0 时退化为 S₁·L/3，恰好等于锥形——所以 cone 不需要单独实现。
func FrustumVolume(s1, s2, l float64) float64 {
	return (l / 3) * (s1 + s2 + math.Sqrt(s1*s2))
}

// WedgeVolume ③a 楔形（尖灭于线）：V = S·L/2。
//
// 必须单独实现：它不是 frustum 的任何退化（frustum 退到 0 是 S·L/3）。
func WedgeVolume(s, l float64) float64 { return s * l / 2 }

// ConeVolume ③b 锥形（尖灭于点）：V = S·L/3。
//
// 实现上直接调 frustum(S, 0, L)，让"两条路径必须同值"成为结构性事实，
// 而不是靠两处代码碰巧写得一样（单测要点⑦ 正是守这一点）。
func ConeVolume(s, l float64) float64 { return FrustumVolume(s, 0, l) }

// SubdividedVolume ④ 分段梯形：V = Σᵢ (S₁ᵢ+S₂ᵢ)/2 · Lᵢ。
func SubdividedVolume(segs []SubSegment) float64 {
	var v float64
	for _, s := range segs {
		v += TrapezoidVolume(s.Area1, s.Area2, s.Distance)
	}
	return v
}

// ===== 公式选择（BR-26）=====

// DerivePinchoutType 判尖灭形态（ALG-12 步骤 3.1）。
//
// 判据只有一个：尖灭端有没有实测控制。
//
//	断面真实存在且 trace 有实测轮廓 → line（矿体沿走向还继续，两壁夹成一线）
//	断面不存在（纯外推）或未实测   → point（三面收敛的形态无法由数据判定）
//
// 判不出来时默认 point 是刻意的：point 对应 S·L/3，比 S·L/2 小 33%。
// 储量宁可低估不可高估——低估只是保守，高估会误导开采设计。
func DerivePinchoutType(seg SectionSegment) string {
	// 面积归零的那一端就是尖灭端。两端都为 0 时调用方应已判为跳过。
	if seg.Area1 <= 0 {
		if seg.FromExists && seg.FromMeasured {
			return PinchoutLine
		}
		return PinchoutPoint
	}
	if seg.ToExists && seg.ToMeasured {
		return PinchoutLine
	}
	return PinchoutPoint
}

// AreaRatioOf 面积比 max/min。任一端 ≤ 0（尖灭段）时返回 0 表示不适用。
func AreaRatioOf(s1, s2 float64) float64 {
	if s1 <= 0 || s2 <= 0 {
		return 0
	}
	if s1 >= s2 {
		return s1 / s2
	}
	return s2 / s1
}

// SelectFormula 选公式（policy = auto 时按 BR-26 自动判）。
//
// 伪代码与设计逐行对应：
//
//	if S1 <= 0 and S2 <= 0:  skip
//	elif S1 <= 0 or S2 <= 0: pinchout → line ? wedge : cone
//	elif γ > 5°:             subdivided      # 不平行优先于面积比
//	elif ratio <= 1.4:       trapezoid
//	else:                    frustum
//
// 返回的 formula 为空串表示跳过。
func SelectFormula(seg SectionSegment, policy string) (formula, pinchout string, err error) {
	if !isFinite(seg.Area1) || !isFinite(seg.Area2) {
		return "", "", fmt.Errorf("断面 %s→%s 的面积不是有限数值（%v / %v）",
			seg.FromNo, seg.ToNo, seg.Area1, seg.Area2)
	}
	if seg.Area1 < 0 || seg.Area2 < 0 {
		return "", "", fmt.Errorf("断面 %s→%s 的面积为负（%v / %v）：面积由多边形算出，不可能为负，请检查轮廓数据",
			seg.FromNo, seg.ToNo, seg.Area1, seg.Area2)
	}
	// 无矿段：两端都没有面积。此时不产生体积，也不参与公式统计。
	if seg.Area1 <= 0 && seg.Area2 <= 0 {
		return "", "", nil
	}

	pinchout = ""
	if seg.Area1 <= 0 || seg.Area2 <= 0 {
		pinchout = DerivePinchoutType(seg)
	}

	if policy == "" || policy == PolicyAuto {
		switch {
		case pinchout != "":
			if pinchout == PinchoutLine {
				return FormulaWedge, pinchout, nil
			}
			return FormulaCone, pinchout, nil
		case seg.AngleDeg > AngleThresholdDeg+angleEpsilonDeg:
			return FormulaSubdivided, pinchout, nil
		case AreaRatioOf(seg.Area1, seg.Area2) <= AreaRatioThreshold+ratioEpsilon:
			return FormulaTrapezoid, pinchout, nil
		default:
			return FormulaFrustum, pinchout, nil
		}
	}

	// 人工锁定：允许覆盖 auto 的判断，但不允许拿尖灭专用公式去套非尖灭段。
	// 理由：wedge/cone 只有一个面积入参，对两端都有面积的段取哪个都是暗箱操作。
	switch policy {
	case FormulaTrapezoid, FormulaFrustum, FormulaSubdivided:
		return policy, pinchout, nil
	case FormulaWedge, FormulaCone:
		if pinchout == "" {
			return "", "", fmt.Errorf(
				"断面 %s→%s 两端都有面积（%v / %v），无法按 %s 计算：楔形/锥形只适用于一端尖灭的段",
				seg.FromNo, seg.ToNo, seg.Area1, seg.Area2, policy)
		}
		return policy, pinchout, nil
	default:
		return "", "", fmt.Errorf("公式策略 %q 非法（auto / trapezoid / frustum / wedge / cone / subdivided）", policy)
	}
}

// ===== 主入口 =====

// CalcSection 逐段积分（ALG-12 步骤 1~5）。
//
// policy = auto 时按 BR-26 自动判；否则人工锁定（调用方必须已校验 override 理由，
// 见 internal/reserve/section_validate.go 的 50026 判定）。
//
// 关于 γ > 5° 但没给分段数据：这里**报错而不是退化用梯形**。
// 设计算例写得很清楚——两断面夹角 18° 时直接套首末两段梯形得 16250，
// 比正确值 21750 少 25%。悄悄退化等于把系统性偏差藏进储量，
// 而报告上"公式：梯形"看起来完全正常。
func CalcSection(segs []SectionSegment, policy string) (*SectionCalcResult, error) {
	if len(segs) == 0 {
		return nil, fmt.Errorf("没有任何断面段可积分：至少需要 2 条断面（1 段）")
	}
	res := &SectionCalcResult{
		Items:        make([]SectionItemResult, 0, len(segs)),
		FormulaUsage: make(map[string]int, 5),
		PinchoutType: make(map[int]string, 2),
	}
	var cum float64

	for i, seg := range segs {
		if !isFinite(seg.Distance) || seg.Distance <= 0 {
			return nil, fmt.Errorf("断面 %s→%s 的间距 L 必须大于 0（当前 %v m）：间距取两断面位置线的垂直距离，不是斜距",
				seg.FromNo, seg.ToNo, seg.Distance)
		}
		formula, pinchout, err := SelectFormula(seg, policy)
		if err != nil {
			return nil, err
		}
		item := SectionItemResult{
			Seq:             seg.Seq,
			FromNo:          seg.FromNo,
			ToNo:            seg.ToNo,
			Area1:           seg.Area1,
			Area2:           seg.Area2,
			AreaRatio:       AreaRatioOf(seg.Area1, seg.Area2),
			Distance:        seg.Distance,
			AngleDeg:        seg.AngleDeg,
			Formula:         formula,
			IsExtrapolated:  seg.IsExtrapolated,
			ReserveCategory: seg.ReserveCategory,
		}
		if item.Seq == 0 {
			item.Seq = i + 1
		}
		if pinchout != "" {
			res.PinchoutType[item.Seq] = pinchout
		}

		if formula == "" {
			// 无矿段：体积 0，累计不变，进跳过计数（不进公式统计）。
			item.Skipped = true
			item.CumVolume = cum
			res.Skipped++
			res.Items = append(res.Items, item)
			continue
		}

		vol, err := segmentVolume(seg, formula)
		if err != nil {
			return nil, err
		}
		if !isFinite(vol) {
			return nil, fmt.Errorf("断面 %s→%s 按 %s 算出的体积不是有限数值（%v），请检查面积与间距",
				seg.FromNo, seg.ToNo, formula, vol)
		}
		cum += vol
		item.Volume = vol
		item.CumVolume = cum
		item.SubSegments = len(seg.SubSegments)
		res.FormulaUsage[formula]++
		res.TotalVolume += vol
		if seg.IsExtrapolated {
			res.ExtrapVolume += vol
		}
		res.Items = append(res.Items, item)
	}

	if err := CheckItemSums(res); err != nil {
		return nil, err
	}
	return res, nil
}

// segmentVolume 按已选定的公式算一段体积。
func segmentVolume(seg SectionSegment, formula string) (float64, error) {
	switch formula {
	case FormulaTrapezoid:
		return TrapezoidVolume(seg.Area1, seg.Area2, seg.Distance), nil
	case FormulaFrustum:
		return FrustumVolume(seg.Area1, seg.Area2, seg.Distance), nil
	case FormulaWedge:
		return WedgeVolume(nonZeroArea(seg), seg.Distance), nil
	case FormulaCone:
		return ConeVolume(nonZeroArea(seg), seg.Distance), nil
	case FormulaSubdivided:
		if len(seg.SubSegments) == 0 {
			return 0, fmt.Errorf(
				"断面 %s→%s 夹角 γ=%v° 超过 %v°，必须按对应点分段计算（subdivided），但未提供分段数据："+
					"直接套梯形会系统性偏小（设计算例 18° 时少 25%%），不做自动退化",
				seg.FromNo, seg.ToNo, seg.AngleDeg, AngleThresholdDeg)
		}
		for i, sub := range seg.SubSegments {
			if sub.Distance <= 0 {
				return 0, fmt.Errorf("断面 %s→%s 的第 %d 分段距离必须大于 0（当前 %v）",
					seg.FromNo, seg.ToNo, i+1, sub.Distance)
			}
			if sub.Area1 < 0 || sub.Area2 < 0 {
				return 0, fmt.Errorf("断面 %s→%s 的第 %d 分段面积为负（%v / %v）",
					seg.FromNo, seg.ToNo, i+1, sub.Area1, sub.Area2)
			}
		}
		return SubdividedVolume(seg.SubSegments), nil
	default:
		return 0, fmt.Errorf("未知公式 %q", formula)
	}
}

// nonZeroArea 取尖灭段中非零的那一侧面积。
func nonZeroArea(seg SectionSegment) float64 {
	if seg.Area1 > 0 {
		return seg.Area1
	}
	return seg.Area2
}

// CheckItemSums 校验 Σ 逐段 = 总集成（ALG-12 C1）。
//
// 这是"逐段录错一行"的唯一防线：明细与合计对不上时，报告里的计算书附录
// 和总量会互相矛盾，而审核抽查恰恰是逐段核对——被发现就等于整份报告作废。
func CheckItemSums(res *SectionCalcResult) error {
	if res == nil {
		return fmt.Errorf("断面法结果为空")
	}
	var sum, extrap float64
	var counted int
	for _, it := range res.Items {
		if it.Skipped {
			continue
		}
		counted++
		sum += it.Volume
		if it.IsExtrapolated {
			extrap += it.Volume
		}
		if !allowedFormula(it.Formula) {
			return fmt.Errorf("第 %d 段（%s→%s）的公式 %q 不在允许取值内（%s）",
				it.Seq, it.FromNo, it.ToNo, it.Formula, strings.Join(AllowedFormulas, " / "))
		}
	}
	if !nearlyEqual(sum, res.TotalVolume, 1e-9) {
		return fmt.Errorf("逐段累计 %v 与总集成 %v 不一致（相对差 %g > 1e-9）：这是实现错误，不是数据问题",
			sum, res.TotalVolume, relDiff(sum, res.TotalVolume))
	}
	if !nearlyEqual(extrap, res.ExtrapVolume, 1e-9) {
		return fmt.Errorf("逐段外推体积 %v 与单列的外推体积 %v 不一致（相对差 %g）",
			extrap, res.ExtrapVolume, relDiff(extrap, res.ExtrapVolume))
	}
	// 公式统计之和 = 非跳过段数：少统计一类，报告页脚就会与明细行数矛盾。
	var usageSum int
	for _, n := range res.FormulaUsage {
		usageSum += n
	}
	if usageSum != counted {
		return fmt.Errorf("公式使用统计合计 %d 段，与非跳过段数 %d 不一致", usageSum, counted)
	}
	return nil
}

// allowedFormula 判定公式是否在白名单内（空串已由 Skipped 分支排除）。
func allowedFormula(f string) bool {
	for _, a := range AllowedFormulas {
		if a == f {
			return true
		}
	}
	return false
}

// ===== 报告页脚（ALG-12 C6 / BR-19）=====

// FormulaUsageText 生成"本报告断面法口径"那一行（设计 C6 固定文案模板）。
//
// 为什么必须打印：没有这一行，两个矿的储量数字就没法比，也没法复核——
// 公式选择是报告结论的一部分，不是实现细节。设计原文照抄如下：
//
//	本报告断面法口径：梯形 142 段 / 截锥 38 段 / 楔形(线尖灭) 9 段 /
//	锥形(点尖灭) 21 段 / 分段梯形 6 段；面积比门槛 1.4，夹角门槛 5°，
//	尖灭默认口径=锥形(S·L/3)。
//
// 计数为 0 的公式不打印（"楔形 0 段"对复核没有信息量，而尖灭默认口径
// 已经在句尾声明）。一段都没有时退化为一句明确的"无有效段"。
func FormulaUsageText(usage map[string]int) string {
	type label struct {
		formula string
		text    string
	}
	order := []label{
		{FormulaTrapezoid, "梯形"},
		{FormulaFrustum, "截锥"},
		{FormulaWedge, "楔形(线尖灭)"},
		{FormulaCone, "锥形(点尖灭)"},
		{FormulaSubdivided, "分段梯形"},
	}
	parts := make([]string, 0, len(order))
	for _, o := range order {
		if n := usage[o.formula]; n > 0 {
			parts = append(parts, fmt.Sprintf("%s %d 段", o.text, n))
		}
	}
	if len(parts) == 0 {
		return "本报告断面法口径：无有效计算段（全部断面面积为 0 或数据不足）"
	}
	return fmt.Sprintf("本报告断面法口径：%s；面积比门槛 %g，夹角门槛 %g°，尖灭默认口径=锥形(S·L/3)。",
		strings.Join(parts, " / "), AreaRatioThreshold, AngleThresholdDeg)
}

// ===== 小工具 =====

// AngleBetweenAzimuths 两断面方位角之差取锐角（0~90°）。
//
// 断面夹角 γ 必须取锐角：方位 10° 与 190° 是同一条线的正反方向，
// 差 180° 但夹角为 0°。不归一化会把"平行断面"判成"垂直断面"，
// 进而把整批段都推给 subdivided——而 subdivided 缺分段数据会直接拒绝计算，
// 用户看到的是"算不出来"，根因却是一个 180° 的取模问题。
func AngleBetweenAzimuths(a, b float64) float64 {
	d := math.Mod(math.Abs(a-b), 360)
	if d > 180 {
		d = 360 - d
	}
	if d > 90 {
		d = 180 - d
	}
	return d
}

// SortedFormulaNames 返回 usage 中出现过的公式名（固定顺序），便于日志与测试比对。
func SortedFormulaNames(usage map[string]int) []string {
	out := make([]string, 0, len(usage))
	for _, f := range AllowedFormulas {
		if usage[f] > 0 {
			out = append(out, f)
		}
	}
	// 理论上不会有白名单外的键（CheckItemSums 已拦），但 map 允许它们存在，
	// 这里补一遍以免统计时静默丢键。
	extra := make([]string, 0, 2)
	for k, v := range usage {
		if v > 0 && !allowedFormula(k) {
			extra = append(extra, k)
		}
	}
	sort.Strings(extra)
	return append(out, extra...)
}
