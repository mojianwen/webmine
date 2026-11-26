// gradeline.go ALG-25 腰线与坡度校验（BR-34 / F-E07 / API-141 / PG-64）。
//
// 落点按设计 8.6：纯函数，不碰数据库、不碰 PostGIS。输入是**展点后**的点列
// （里程 Lᵢ、高程 Zᵢ），输出是逐段坡度、平均坡度、坡向、单调性与四处判据。
//
// 关于"残差"的一处设计文档内部矛盾，必须先说清（本文件采用的处置写在下面）：
//
//	设计 ALG-25 步骤 5 给的基准是「首末两点连线」：Ẑᵢ = Z₁ + i_avg·(Lᵢ − L₁)。
//	但同一条的反例 2（第三点抄成 100.310）算的是 100.310 − (100.000 + 0.005×50)，
//	其中 0.005 是**原始设计坡度**、也就是第一段坡度，而不是被污染的 i_avg
//	（i_avg 此时已是 0.0062）。两个写法算出来的残差一个是 0、一个是 +0.060。
//
//	这不是笔误可以忽略：按首末基准，**末点残差恒为 0**，于是"第三个点抄错一位"
//	这类最典型的错误永远检不出来（三点腰线里末点错表现为坡变了，而坡度可能仍在
//	15% 限内、也仍然单调，其余判据全部放行）。所以本文件同时算两种残差：
//
//	  ① Residual（首末坡线残差）：Zᵢ − Ẑᵢ，抓"中间点偏离直线"；
//	  ② Kink（折角偏差）：(iⱼ − iⱼ₋₁) × 段长，抓"某点处坡度突变"，等价于
//	     「用前一段坡度外推本段终点」的高差偏差——设计反例 2 的 0.060 m 正是这个量。
//
//	两者取大者判 70012，文案分别说明是"偏离坡线"还是"坡度突变"，因为用户
//	下一步的动作不同（前者核对那一点的高程，后者核对那一段的两个点）。
//
// 坡度一律用**小数**（0.005 = 5‰），不接受百分数。理由见设计 C4：
// 存 5 的话没人说得清是 5% 还是 5‰，而现场两种说法都有人用。
package calc

import (
	"errors"
	"fmt"
	"math"
)

// 腰线参数缺省值（设计 ALG-25 输入表）。
const (
	// DefaultGradeMaxSlope 常规坡度上限（15%）。运输巷道常取 0.005~0.03，
	// 所以这个值是"必须人工确认"的门槛，不是设计值。
	DefaultGradeMaxSlope = 0.15
	// DefaultGradeResidualTol 点到坡线的允许残差（m）。
	DefaultGradeResidualTol = 0.05
	// gradeZeroEps 坡度判零的容差。坡度是小数，1e-9 相当于 1e-6 ‰，
	// 远小于任何实测精度，只用来吸收浮点减法误差，不会把真实缓坡抹成 0。
	gradeZeroEps = 1e-9
)

// ErrGradeParam 腰线输入不成立（点数不足、里程非递增、总长为 0）。
//
// 单独一个哨兵而不是复用 ErrSectionParam：service 层要给不同的错误码
// （里程非递增是 70002，点数不足是参数错），混在一起就只能靠字符串匹配。
var ErrGradeParam = errors.New("腰线参数非法")

// GradePoint 展点后的一个腰线点：里程（沿中线弧长，m）与高程（m）。
type GradePoint struct {
	L float64 `json:"l"`
	Z float64 `json:"z"`
}

// GradeOptions 校验参数。零值取缺省。
type GradeOptions struct {
	// MaxSlope 允许的最大段坡度（小数，0.15 = 15%）。
	MaxSlope float64
	// TolResidual 允许残差（m）。
	TolResidual float64
}

func (o GradeOptions) withDefaults() GradeOptions {
	if o.MaxSlope <= 0 {
		o.MaxSlope = DefaultGradeMaxSlope
	}
	if o.TolResidual <= 0 {
		o.TolResidual = DefaultGradeResidualTol
	}
	return o
}

// GradeIssueKind 判据类型。用语义名而不是错误码：pkg/calc 不认识 internal 的
// errs 包（也不该认识），码由 service 层翻译。
type GradeIssueKind string

const (
	// GradeNotIncreasing 里程非递增（70002）。
	GradeNotIncreasing GradeIssueKind = "not_increasing"
	// GradeNonMonotonic 出现驼峰，坡度反号（70006）。
	GradeNonMonotonic GradeIssueKind = "non_monotonic"
	// GradeSlopeExceeded 段坡度超限（70007）。**仅警告**：现场确有 16% 的斜坡道。
	GradeSlopeExceeded GradeIssueKind = "slope_exceeded"
	// GradeResidualExceeded 点不在同一条坡线上（70012）。拒绝保存。
	GradeResidualExceeded GradeIssueKind = "residual_exceeded"
)

// GradeIssue 一条判定结果。
type GradeIssue struct {
	Kind GradeIssueKind `json:"kind"`
	// Index 段序号或点序号（都是 1 起）。界面用它高亮对应位置。
	Index int `json:"index"`
	// Msg 给人看的话，含具体数字。
	Msg string `json:"msg"`
	// Blocking 是否阻断保存。70007 是 false，其余是 true。
	Blocking bool `json:"blocking"`
}

// GradeSegment 一段坡度。
type GradeSegment struct {
	Index int     `json:"index"` // 1 起
	L0    float64 `json:"l0"`
	L1    float64 `json:"l1"`
	Z0    float64 `json:"z0"`
	Z1    float64 `json:"z1"`
	DL    float64 `json:"dl"`
	DZ    float64 `json:"dz"`
	Slope float64 `json:"slope"` // 小数，有符号
}

// GradeResult ALG-25 的全部输出。
type GradeResult struct {
	Segments    []GradeSegment `json:"segments"`
	TotalLength float64        `json:"totalLength"`
	TotalRise   float64        `json:"totalRise"`

	// AvgSlope 总高差 / 总里程（C1）。**有符号**：下坡为负。
	//
	// 为什么不取绝对值再靠 Direction 表示方向：两个字段都有符号信息时，
	// "avg=+0.005 但 direction=down"这种自相矛盾根本构造不出来；
	// 存绝对值的话，前端任一处忘了看 Direction 就会把下坡画成上坡。
	AvgSlope float64 `json:"avgSlope"`
	// MaxSlope 逐段坡度的**绝对值**最大值。坡度没有负数意义上的"最大"。
	MaxSlope      float64 `json:"maxSlope"`
	MaxSlopeIndex int     `json:"maxSlopeIndex"`
	// Direction up / down / flat（按 AvgSlope 判，容差 gradeZeroEps）。
	Direction string `json:"direction"`
	// IsMonotonic 所有非零段同号。C3：为 true 时各段符号必须与 Direction 一致。
	IsMonotonic bool `json:"isMonotonic"`

	// Residuals 首末坡线残差（与输入点等长，首末恒 0）。
	Residuals        []float64 `json:"residuals"`
	MaxResidual      float64   `json:"maxResidual"`
	MaxResidualIndex int       `json:"maxResidualIndex"`

	// Kinks 折角偏差（与输入点等长，第 1 点恒 0）。
	Kinks        []float64 `json:"kinks"`
	MaxKink      float64   `json:"maxKink"`
	MaxKinkIndex int       `json:"maxKinkIndex"`

	Issues   []GradeIssue `json:"issues"`
	Warnings []string     `json:"warnings"`
}

// BuildGradeLine 按 ALG-25 计算腰线坡度指标并给出四处判据。
//
// 里程非递增是**硬错**（后续所有量都建立在"沿中线单调前进"上），直接返回
// *errs 之前先返回一个只有一条 issue 的结果，让调用方能一起展示。
func BuildGradeLine(pts []GradePoint, opt GradeOptions) (*GradeResult, error) {
	opt = opt.withDefaults()
	if len(pts) < 2 {
		return nil, fmt.Errorf("%w: 腰线至少需要 2 个点（当前 %d）", ErrGradeParam, len(pts))
	}

	// ① 里程严格递增。用 <= 而不是 <：两点同里程意味着垂直线段，
	// 段坡度是 ±Inf，后面每一个量都会变成 NaN 或 Inf，而 NaN 比较全 false，
	// 于是"全部判据都通过"——最坏的一种静默错误。
	for i := 1; i < len(pts); i++ {
		if pts[i].L <= pts[i-1].L {
			res := &GradeResult{
				Segments: []GradeSegment{}, Issues: []GradeIssue{}, Warnings: []string{},
			}
			res.Issues = append(res.Issues, GradeIssue{
				Kind:     GradeNotIncreasing,
				Index:    i + 1,
				Blocking: true,
				Msg: fmt.Sprintf("第 %d 点里程 %.3f m 未大于第 %d 点的 %.3f m：腰线点必须沿中线单调前进",
					i+1, pts[i].L, i, pts[i-1].L),
			})
			return res, fmt.Errorf("%w: 第 %d 点里程 %.3f 未大于前一点 %.3f",
				ErrGradeParam, i+1, pts[i].L, pts[i-1].L)
		}
	}

	n := len(pts)
	res := &GradeResult{
		Segments:      make([]GradeSegment, 0, n-1),
		Residuals:     make([]float64, n),
		Kinks:         make([]float64, n),
		Issues:        []GradeIssue{},
		Warnings:      []string{},
		TotalLength:   pts[n-1].L - pts[0].L,
		TotalRise:     pts[n-1].Z - pts[0].Z,
		MaxSlopeIndex: 1,
	}

	// ② 逐段坡度。
	for i := 1; i < n; i++ {
		dl := pts[i].L - pts[i-1].L
		dz := pts[i].Z - pts[i-1].Z
		seg := GradeSegment{
			Index: i, L0: pts[i-1].L, L1: pts[i].L,
			Z0: pts[i-1].Z, Z1: pts[i].Z, DL: dl, DZ: dz,
			Slope: dz / dl,
		}
		res.Segments = append(res.Segments, seg)
		if a := math.Abs(seg.Slope); a > res.MaxSlope {
			res.MaxSlope = a
			res.MaxSlopeIndex = i
		}
	}

	// ③ 平均坡度（C1）：总高差 / 总里程，不是各段算术平均。
	// 段长不等时两者不同：10 m@1% + 40 m@3% → 本节 0.026，段平均 0.02。
	res.AvgSlope = res.TotalRise / res.TotalLength

	// ④ 坡向。
	switch {
	case res.AvgSlope > gradeZeroEps:
		res.Direction = "up"
	case res.AvgSlope < -gradeZeroEps:
		res.Direction = "down"
	default:
		res.Direction = "flat"
	}

	// ⑤ 单调性：所有非零段同号。零段（水平）不参与投票。
	hasUp, hasDown := false, false
	for _, s := range res.Segments {
		switch {
		case s.Slope > gradeZeroEps:
			hasUp = true
		case s.Slope < -gradeZeroEps:
			hasDown = true
		}
	}
	res.IsMonotonic = !(hasUp && hasDown)

	// ⑥ 首末坡线残差。
	for i := 1; i < n-1; i++ {
		expect := pts[0].Z + res.AvgSlope*(pts[i].L-pts[0].L)
		res.Residuals[i] = pts[i].Z - expect
		if a := math.Abs(res.Residuals[i]); a > res.MaxResidual {
			res.MaxResidual = a
			res.MaxResidualIndex = i + 1
		}
	}

	// ⑦ 折角偏差：(iⱼ − iⱼ₋₁) × 段长。等价于"用前一段坡度外推本段终点"的高差偏差。
	// 首段没有前一段可比，第 1 点恒 0。
	//
	// 下标要对齐到"第 i+1 个点"（0-based i）：这个偏差是**本段终点**的偏差，
	// 不是本段起点——反例 2 里被抄错的是第三点，界面必须把它指到 3，
	// 指到 2（折角所在的顶点，它本身没错）会让人去核一个正确的点。
	for i := 2; i < n; i++ {
		prev := res.Segments[i-2].Slope
		cur := res.Segments[i-1].Slope
		res.Kinks[i] = (cur - prev) * (pts[i].L - pts[i-1].L)
		if a := math.Abs(res.Kinks[i]); a > res.MaxKink {
			res.MaxKink = a
			res.MaxKinkIndex = i + 1
		}
	}

	// ⑧ 坡度超限（70007）：仅警告，落 Issues 但不 Blocking。
	for _, s := range res.Segments {
		if math.Abs(s.Slope) > opt.MaxSlope+gradeZeroEps {
			msg := fmt.Sprintf("第 %d 段坡度 %s 超出常规 %s，请确认（现场确有超限设计的斜坡道）",
				s.Index, fmtSlopePct(s.Slope), fmtSlopePct(opt.MaxSlope))
			res.Issues = append(res.Issues, GradeIssue{
				Kind: GradeSlopeExceeded, Index: s.Index, Msg: msg, Blocking: false,
			})
			res.Warnings = append(res.Warnings, msg)
		}
	}

	// ⑨ 残差超限（70012）：两种残差取大者，文案说清是哪一种。
	if res.MaxResidual > opt.TolResidual+gradeZeroEps {
		idx := res.MaxResidualIndex
		r := res.Residuals[idx-1]
		res.Issues = append(res.Issues, GradeIssue{
			Kind: GradeResidualExceeded, Index: idx, Blocking: true,
			Msg: fmt.Sprintf("第 %d 点在里程 %.3f m 处较首末坡线%s %.0f mm（容差 %.0f mm）：请核对该点高程",
				idx, pts[idx-1].L, sideWord(r), math.Abs(r)*1000, opt.TolResidual*1000),
		})
	}
	if res.MaxKink > opt.TolResidual+gradeZeroEps {
		idx := res.MaxKinkIndex
		k := res.Kinks[idx-1]
		// 第 idx 点是折角的后一段终点：前段 = Segments[idx-3]（0-based），
		// 后段 = Segments[idx-2]。写成 idx-2/idx-1 会在最后一点越界——
		// 而"最后一点抄错"恰恰是最常见的情形。
		prev := res.Segments[idx-3]
		cur := res.Segments[idx-2]
		msg := fmt.Sprintf("第 %d 点处坡度由 %s 突变为 %s（该点较前段外推线%s %.0f mm，容差 %.0f mm）："+
			"腰线点不在同一条坡度线上，常见原因是抄错一位",
			idx, fmtSlopePct(prev.Slope), fmtSlopePct(cur.Slope),
			sideWord(k), math.Abs(k)*1000, opt.TolResidual*1000)
		res.Issues = append(res.Issues, GradeIssue{
			Kind: GradeResidualExceeded, Index: idx, Blocking: true, Msg: msg,
		})
	}

	// ⑩ 非单调（70006）：放在最后，文案要给出反向段的两个坡度与里程区间。
	if !res.IsMonotonic {
		for i := 1; i < len(res.Segments); i++ {
			a, b := res.Segments[i-1], res.Segments[i]
			if a.Slope*b.Slope < 0 && math.Abs(a.Slope) > gradeZeroEps && math.Abs(b.Slope) > gradeZeroEps {
				// 反向发生在两段之间那个点上（第 i 点，1 起 = i）；但要核对的是
				// **造成反向的那一端**，即后一段的终点（第 i+1 点，1 起 = i+2）。
				// 反例 1 里被改低的是第三点，所以 Index 必须指到 3 而不是驼峰顶点的 2——
				// 用户按 2 去核，看到的点是对的（它本来没错），会以为系统乱报。
				res.Issues = append(res.Issues, GradeIssue{
					Kind: GradeNonMonotonic, Index: i + 2, Blocking: true,
					Msg: fmt.Sprintf("腰线在 %.3f~%.3f m 段反向（%s → %s）：出现驼峰，"+
						"请核对第 %d 点高程",
						b.L0, b.L1, fmtSlopePct(a.Slope), fmtSlopePct(b.Slope), i+2),
				})
			}
		}
	}

	return res, nil
}

// Blocking 返回阻断性 issue（service 用它决定"是否拒绝保存"）。
func (r *GradeResult) Blocking() []GradeIssue {
	out := make([]GradeIssue, 0, len(r.Issues))
	for _, it := range r.Issues {
		if it.Blocking {
			out = append(out, it)
		}
	}
	return out
}

func sideWord(v float64) string {
	if v < 0 {
		return "低"
	}
	return "高"
}

// fmtSlopePct 把小数坡度写成百分比（0.005 → "0.50%"）。
//
// 界面上要不要用百分数：设计 C4 只规定**存储**用小数，展示允许带单位。这里统一
// 用百分数把"超 15%"的门槛对齐——用户脑子里的 15% 与存储的 0.15 是同一个量。
// 但千分数（‰）在坡度小的巷道上更好读，所以 PG-64 的统计栏另有 ‰ 版。
func fmtSlopePct(v float64) string {
	return fmt.Sprintf("%.2f%%", v*100)
}
