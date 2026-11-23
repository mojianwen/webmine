// composite.go 样品长度加权与组合样（ALG-06），纯函数。
//
// 设计依据：《系统概要设计说明书》8.6 ALG-06 / BR-21 / F-B13。
//
// 为什么不能用 GROUP BY floor(depth/2)：样品长度不等长（0.8/1.5/1.2 m 混排），
// 按深度取整会把一段样品劈成两半、金属量凭空增减。正确做法是**按累计金属量守恒切分**
// （两指针法），切分点只由长度几何决定，与元素无关，多元素共用同一组切分点。
//
// 注意一处文档与数据库约束的矛盾（以约束为准）：
//   - ALG-06 正文写 tail_mode = merge_prev / keep / drop；
//   - 0003_geo 的 ck_comp_tail 只允许 merge_prev / separate / discard。
//
// 落库用约束值：separate ≡ keep（单独成段并标 is_tail），discard ≡ drop（丢弃并计数）。
package calc

import (
	"fmt"
	"math"
	"sort"
)

const (
	epsLen = 1e-9 // 长度比较容差
	epsRel = 1e-9 // 金属量守恒相对误差容差
)

// CompositeItem 参与组合的单个原始样品（已按 topgrade_mode 过滤后的数据）。
type CompositeItem struct {
	DepthFrom float64
	DepthTo   float64
	LithCode  string
	// Grades 各元素品位（原单位）。只应包含 scheme.ElementCodes 里的元素。
	Grades map[string]float64
}

// Length 样品长度 = depth_to − depth_from。
func (it CompositeItem) Length() float64 { return it.DepthTo - it.DepthFrom }

// CompositeScheme 组合方案参数（对应 geo_composite_scheme 一行）。
type CompositeScheme struct {
	Mode              string    // length（定长组合）；whole/segment 由调用方折算为 length 或分段调用
	CompositeLength   float64   // 设计组合长度（m）
	MinValidLength    float64   // 最小有效长度（残段接受阈值）
	TailMode          string    // merge_prev / separate / discard
	AllowCrossLith    bool      // false：岩性变化处强制断段
	AllowCrossSegment bool      // false：矿段边界处强制断段
	ElementCodes      []string  // 参与组合的元素
	SegmentBreaks     []float64 // 矿段边界深度（升序），allow_cross_segment=false 时生效
}

// CompositeSample 一段组合样结果（对应 geo_composite_sample 一行）。
type CompositeSample struct {
	DepthFrom   float64            `json:"depthFrom"`
	DepthTo     float64            `json:"depthTo"`
	CompLength  float64            `json:"compLength"`
	Grades      map[string]float64 `json:"grades"`
	SampleCount int                `json:"sampleCount"`
	IsTail      bool               `json:"isTail"`
	LithCode    string             `json:"lithCode"`
	// BreakReason 非空表示这段因岩性/矿段变化被"强制断段"（长度可能不足 composite_length）。
	BreakReason string `json:"breakReason,omitempty"`
}

// CompositeResult 组合结果 + 守恒校验所需的中间量。
type CompositeResult struct {
	Samples        []CompositeSample
	ShortTailCount int                // tail_mode=separate 且短于 MinValidLength 的段数
	DroppedLength  float64            // tail_mode=discard 丢弃的总长度
	MetalBefore    map[string]float64 // 组合前 Σ(L·g)
	MetalAfter     map[string]float64 // 组合后 Σ(L·g)
}

// Composite 执行组合样计算（ALG-06 两指针法）。
//
// 调用方必须已完成：① 按 depth_from 升序；② topgrade_mode 过滤
// （只取 NULL 或 'cap'）；③ 剔除 sample_length ≤ 0 的行。
// 本函数仍做防御性排序与过滤，但过滤口径由调用方负责（见 ALG-07 C7）。
func Composite(scheme CompositeScheme, items []CompositeItem) (*CompositeResult, error) {
	if scheme.CompositeLength <= 0 {
		return nil, fmt.Errorf("组合长度必须大于 0")
	}
	if scheme.MinValidLength <= 0 {
		scheme.MinValidLength = 0.5 * scheme.CompositeLength
	}
	if scheme.MinValidLength > scheme.CompositeLength {
		return nil, fmt.Errorf("最小有效长度（%.3f）不能大于组合长度（%.3f）",
			scheme.MinValidLength, scheme.CompositeLength)
	}
	switch scheme.TailMode {
	case "merge_prev", "separate", "discard":
	case "keep": // 兼容文档用词
		scheme.TailMode = "separate"
	case "drop":
		scheme.TailMode = "discard"
	default:
		return nil, fmt.Errorf("残段处理方式必须是 merge_prev / separate / discard")
	}

	// 防御性排序 + 剔除无效长度
	valid := make([]CompositeItem, 0, len(items))
	for _, it := range items {
		if it.Length() > epsLen {
			valid = append(valid, it)
		}
	}
	sort.SliceStable(valid, func(i, j int) bool { return valid[i].DepthFrom < valid[j].DepthFrom })
	if len(valid) == 0 {
		return &CompositeResult{}, nil
	}

	elements := scheme.ElementCodes
	if len(elements) == 0 {
		return nil, fmt.Errorf("元素清单不能为空")
	}

	res := &CompositeResult{
		Samples:     make([]CompositeSample, 0),
		MetalBefore: map[string]float64{},
		MetalAfter:  map[string]float64{},
	}

	// 组合前金属量
	for _, it := range valid {
		for _, e := range elements {
			res.MetalBefore[e] += it.Length() * it.Grades[e]
		}
	}

	// 累加-切分状态
	bl := 0.0
	bm := map[string]float64{}
	segFrom := 0.0 // 当前段涵盖的样品深度起点
	count := 0     // 当前段参与的样品数
	lith := ""
	segUsed := map[int]bool{} // 当前段涉及的样品索引（用于 sample_count 去重）

	flush := func(reason string) {
		if bl <= epsLen {
			return
		}
		g := map[string]float64{}
		for _, e := range elements {
			g[e] = bm[e] / bl
			res.MetalAfter[e] += bm[e]
		}
		res.Samples = append(res.Samples, CompositeSample{
			DepthFrom:   segFrom,
			DepthTo:     segFrom + bl,
			CompLength:  bl,
			Grades:      g,
			SampleCount: count,
			IsTail:      false,
			LithCode:    lith,
			BreakReason: reason,
		})
		segFrom += bl
		bl = 0
		bm = map[string]float64{}
		count = 0
		segUsed = map[int]bool{}
	}

	for idx, it := range valid {
		// 断点判定：岩性变化 / 矿段边界
		if bl > epsLen {
			if !scheme.AllowCrossLith && idx > 0 && it.LithCode != valid[idx-1].LithCode {
				flush("lith")
			}
			if !scheme.AllowCrossSegment && crossesBreak(scheme.SegmentBreaks, it) {
				flush("segment")
			}
		}
		if bl <= epsLen {
			segFrom = it.DepthFrom
			lith = it.LithCode
		}

		rest := it.Length()
		cursor := it.DepthFrom
		for rest > epsLen {
			need := scheme.CompositeLength - bl
			take := math.Min(need, rest)

			bl += take
			for _, e := range elements {
				bm[e] += take * it.Grades[e]
			}
			if !segUsed[idx] {
				segUsed[idx] = true
				count++
			}
			rest -= take
			cursor += take

			if bl >= scheme.CompositeLength-epsLen {
				flush("")
			}
		}
		_ = cursor
	}

	// 残余段处理
	if bl > epsLen {
		tailLen := bl
		switch {
		case tailLen >= scheme.MinValidLength-epsLen:
			// 达到最小有效长度 → 直接成段（标 is_tail）
			emitTail(res, elements, bm, tailLen, segFrom, count, lith)
		case scheme.TailMode == "merge_prev":
			// 并入上一段：长度可超过 composite_length（允许，报告标 is_tail）
			mergePrev(res, elements, bm, tailLen)
		case scheme.TailMode == "separate":
			emitTail(res, elements, bm, tailLen, segFrom, count, lith)
			res.ShortTailCount++
		default: // discard
			res.DroppedLength += tailLen
		}
	}

	// 守恒校验（C1/C2）
	for _, e := range elements {
		before := res.MetalBefore[e]
		after := res.MetalAfter[e]
		if before > epsLen {
			if rel := math.Abs(after-before) / before; rel > epsRel {
				// discard 模式允许差值 = 丢弃段的金属量，此处仅提示不 fail
				if scheme.TailMode != "discard" {
					return nil, fmt.Errorf("元素 %s 金属量守恒校验失败（组合前 %.6f，组合后 %.6f，相对误差 %.3e）",
						e, before, after, rel)
				}
			}
		}
	}
	return res, nil
}

// emitTail 残余段独立成段（标 is_tail）。
func emitTail(res *CompositeResult, elements []string, bm map[string]float64,
	tailLen, segFrom float64, count int, lith string) {
	g := map[string]float64{}
	for _, e := range elements {
		g[e] = bm[e] / tailLen
		res.MetalAfter[e] += bm[e]
	}
	res.Samples = append(res.Samples, CompositeSample{
		DepthFrom:   segFrom,
		DepthTo:     segFrom + tailLen,
		CompLength:  tailLen,
		Grades:      g,
		SampleCount: count,
		IsTail:      true,
		LithCode:    lith,
	})
}

// mergePrev 残余段并入上一段（长度相加、金属量相加后重算品位）。
func mergePrev(res *CompositeResult, elements []string, bm map[string]float64, tailLen float64) {
	if len(res.Samples) == 0 {
		// 没有上一段可并（只有一个不足最小长度的残段）→ 单独成段兜底
		g := map[string]float64{}
		for _, e := range elements {
			g[e] = bm[e] / tailLen
			res.MetalAfter[e] += bm[e]
		}
		res.Samples = append(res.Samples, CompositeSample{
			DepthFrom: 0, DepthTo: tailLen, CompLength: tailLen,
			Grades: g, SampleCount: 1, IsTail: true,
		})
		return
	}
	prev := &res.Samples[len(res.Samples)-1]
	newLen := prev.CompLength + tailLen
	for _, e := range elements {
		// 上一段已有金属量 = L_prev · g_prev；加上残段金属量后重算
		prevMetal := prev.CompLength * prev.Grades[e]
		prev.Grades[e] = (prevMetal + bm[e]) / newLen
		res.MetalAfter[e] += bm[e]
	}
	prev.CompLength = newLen
	prev.DepthTo = prev.DepthFrom + newLen
	prev.IsTail = true
	prev.SampleCount++
}

// crossesBreak 判断样品区间内是否跨过矿段边界。
func crossesBreak(breaks []float64, it CompositeItem) bool {
	for _, b := range breaks {
		if b > it.DepthFrom+epsLen && b < it.DepthTo-epsLen {
			return true
		}
	}
	return false
}
