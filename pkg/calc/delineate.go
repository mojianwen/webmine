// delineate.go 圈矿边界判定（ALG-08）。
//
// 依据《webMine 系统概要设计说明书》：
//   - 8.3 ALG-08 圈矿边界判定（米百分值 + 夹石剔除），BR-23，错误码 50020 / 50021 / 50023
//   - 5.5 表 45 res_segment / 表 46 res_segment_evidence
//
// 为什么必须放在 Go 而不是一条 SQL：夹石并入、品位回退、厚度折算、米百分值救回
// 四条规则互相纠缠（夹石并入后可能跌破工业品位；剔回夹石后可能又不满足最小可采），
// 写成 SQL 就是 200 行嵌套 CASE WHEN，且无法单测。这里做成纯函数，输入输出全是
// 值类型，圈矿任务与预演共用同一份实现——预演看到的数就是落库的数。
//
// 与设计算例的一处口径说明：
//
//	ALG-08 的算例写「ore_dip=90°（垂直孔穿水平矿体，T_seg = L）」，但 0004 迁移的
//	res_cutoff_scheme.ore_dip 有 CHECK (ore_dip > 0 AND ore_dip < 90)，取不到 90。
//	该算例里的 90° 实际是「孔轴与矿体法向的夹角 β」，不是矿体倾角 α。
//	所以本文件不直接吃 ore_dip，而是吃由 service 层算好的 **厚度折算系数**：
//
//		factor = |sin β| = |sin(ore_dip − 孔轴与水平面夹角)|
//		Tm = T_seg · factor
//
//	垂直孔穿水平矿体 → β=90° → factor=1 → Tm = T_seg，与算例完全一致；
//	factor 取 0 时按 1 处理（纯算法单测的默认口径）。
//	真厚度 → 垂直/水平厚度的换算属 ALG-10（块段计算），不在圈矿阶段做。
package calc

import (
	"fmt"
	"math"
	"sort"
)

// ===== 输入 =====

// DelineateScheme 圈矿方案（对应 res_cutoff_scheme 的指标部分）。
type DelineateScheme struct {
	ElementCode         string   // 判定元素
	CutoffGrade         float64  // 边界品位：单样达到它才可能进入矿体
	IndustrialGrade     float64  // 最低工业品位：矿段长度加权平均必须达到
	MinMinableThickness float64  // 最小可采厚度（m，真厚度）
	MaxInternalWaste    float64  // 夹石最大并入厚度（m）：≤ 并入，> 切断
	MinableByMerge      bool     // 薄段是否允许并入相邻段后重判
	Mode                string   // grade / lithology / combined
	LithCodes           []string // 岩性白名单（mode=lithology/combined 必填）
}

// DelineateSample 参与圈矿的单个样品（已过 ALG-06 组合、ALG-07 特高品位处理）。
type DelineateSample struct {
	SampleNo     string
	DepthFrom    float64
	DepthTo      float64
	GradeValue   *float64 // 处理后的品位（判定与加权都用它）
	GradeRaw     *float64 // 原始品位（separate 口径按它判定）
	LithCode     string
	TopgradeMode string // '' / cap / separate / exclude
}

// DelineateInput 圈矿输入。
type DelineateInput struct {
	Scheme  DelineateScheme
	Samples []DelineateSample // 按 DepthFrom 升序；函数内部会再排一次以防乱序
	// ThicknessFactor 沿孔长 → 真厚度的折算系数 |sin β|；0 按 1 处理。
	ThicknessFactor float64
}

// ===== 输出 =====

// SegmentEvidence 矿段理由链（对应 res_segment_evidence，kind 取值与 CHECK 一致）。
type SegmentEvidence struct {
	Seq        int
	Kind       string // start / end / waste / thickness / lithology / manual / table_out
	SampleNo   string
	DepthFrom  float64
	DepthTo    float64
	GradeValue *float64
	RuleValue  *float64
	Reason     string
}

// DelineatedSegment 圈定出的矿段。
type DelineatedSegment struct {
	DepthFrom   float64
	DepthTo     float64
	Length      float64            // seg_length：沿孔长（含夹石段）
	WasteLength float64            // 段内夹石累计长度
	Grades      map[string]float64 // 长度加权品位，键为元素代号
	LithCode    string             // 主岩性（段内占比最大的岩性）
	Mode        string             // grade / lithology / combined
	ThinRich    bool               // 米百分值救回（thin_but_rich）
	Merged      bool               // 与相邻段合并过一次
	Evidence    []SegmentEvidence
}

// DelineateResult 圈矿结果。
type DelineateResult struct {
	Segments []DelineatedSegment
	// TableOut 表外矿：品位够但厚度/米百分值不达标，单列供报告提示，不参与储量。
	TableOut    []DelineatedSegment
	TotalORE    float64 // 圈入矿段的沿孔总长
	TotalWaste  float64 // 圈入矿段内的夹石总长
	SampleCount int
}

// ===== 内部结构 =====

// dItem 单个样品的分类结果。
type dItem struct {
	sample     DelineateSample
	length     float64
	isOre      bool
	noJoin     bool // exclude 样品：当废石且不允许并入夹石
	skipAvg    bool // separate 样品：参与圈定但不计入段平均品位
	forceWaste bool // 岩性白名单外：硬边界
}

// run 连续同类样品段（粗合并的第一层）。
type run struct {
	isOre  bool
	items  []dItem
	from   float64
	to     float64
	length float64
	noJoin bool // 该废石段里有 exclude 样品 → 整段不可并入
}

// block 候选矿段（可能含已并入/暂并入的夹石）。
type block struct {
	items       []dItem
	from        float64
	to          float64
	wasteLength float64
	pendingTail []dItem // 尾端暂并入的夹石（品位校验不过要剔回）
	pendingHead []dItem // 头端暂并入的夹石
	thinRich    bool
	merged      bool
}

// ===== 主流程（六步，顺序不可换）=====

// Delineate 按工业指标圈定矿段（ALG-08）。
//
// 返回错误只覆盖「指标组合非法」这一类（50020）；圈出 0 段不算错误，
// 由调用方按 Segments 为空给出 50021 的告警语义。
func Delineate(in DelineateInput) (*DelineateResult, error) {
	if err := ValidateDelineateScheme(in.Scheme); err != nil {
		return nil, err
	}
	factor := in.ThicknessFactor
	if factor <= 0 {
		factor = 1
	}

	res := &DelineateResult{SampleCount: len(in.Samples)}
	if len(in.Samples) == 0 {
		return res, nil
	}

	// ① 单样分类（ORE / WASTE，含 exclude 与 separate 的特殊口径）
	items := make([]dItem, len(in.Samples))
	for i, s := range in.Samples {
		items[i] = classify(s, in.Scheme)
	}
	// 按深度排序：上游 SQL 已保证有序，这里兜一层，避免乱序导致段长算错
	sort.SliceStable(items, func(i, j int) bool {
		return items[i].sample.DepthFrom < items[j].sample.DepthFrom
	})

	// ②③ 粗合并 + 夹石判定 → 候选段
	blocks := buildBlocks(items, in.Scheme.MaxInternalWaste)

	// ④⑤ 品位校验 + 厚度校验（含米百分值救回与一次合并）
	kept, tableOut := evaluateBlocks(blocks, in.Scheme, factor)

	// ⑥ 输出（含理由链）
	for i := range kept {
		res.Segments = append(res.Segments, finalizeSegment(kept[i], in.Scheme))
		res.TotalORE += kept[i].to - kept[i].from
		res.TotalWaste += kept[i].wasteLength
	}
	for i := range tableOut {
		res.TableOut = append(res.TableOut, finalizeSegment(tableOut[i], in.Scheme))
	}
	return res, nil
}

// ValidateDelineateScheme 校验指标组合（50020 的唯一判定点）。
func ValidateDelineateScheme(s DelineateScheme) error {
	if s.CutoffGrade < 0 {
		return fmt.Errorf("边界品位 %.4f 为负值，请检查指标", s.CutoffGrade)
	}
	// 最低工业品位是「矿段平均下限」，小于边界品位时逻辑不成立（BR-23 / EX-26）
	if s.IndustrialGrade > 0 && s.IndustrialGrade < s.CutoffGrade {
		return fmt.Errorf("边界品位 %.4f 高于最低工业品位 %.4f，逻辑不成立，请检查",
			s.CutoffGrade, s.IndustrialGrade)
	}
	if s.MinMinableThickness <= 0 {
		return fmt.Errorf("最小可采厚度必须大于 0（当前 %.3f m）", s.MinMinableThickness)
	}
	if s.MaxInternalWaste < 0 {
		return fmt.Errorf("夹石最大并入厚度不能为负（当前 %.3f m）", s.MaxInternalWaste)
	}
	switch s.Mode {
	case "grade", "combined":
		if s.ElementCode == "" {
			return fmt.Errorf("按品位圈定时必须指定判定元素")
		}
	case "lithology":
		if len(s.LithCodes) == 0 {
			return fmt.Errorf("按岩性圈定时必须给出岩性白名单")
		}
	case "manual":
		// 手工圈定不走自动判定
		return fmt.Errorf("手工圈定请使用手工矿段接口，不经自动判定")
	default:
		return fmt.Errorf("圈定方式必须是 grade / lithology / combined / manual")
	}
	return nil
}

// classify 单样分类（步骤①）。
//
// 三条特殊口径（ALG-07 与 ALG-08 的衔接处，最容易写错）：
//   - topgrade_mode='exclude'：被特高品位剔除的样品当废石，且**不参与夹石并入**
//     （它本身就是"不要的数据"，并进来会污染矿段）；
//   - topgrade_mode='separate'：单独处理不参与平均，但仍按 grade_raw 归入 ORE
//     参与圈定，只是不计入段平均品位（ALG-07 C8）；
//   - 岩性模式：白名单外的样品是硬边界，无论品位多高都不进矿体。
func classify(s DelineateSample, scheme DelineateScheme) dItem {
	it := dItem{
		sample: s,
		length: s.DepthTo - s.DepthFrom,
	}
	if it.length < 0 {
		it.length = 0
	}

	grade := s.GradeValue
	if s.TopgradeMode == "separate" && s.GradeRaw != nil {
		grade = s.GradeRaw
	}

	switch s.TopgradeMode {
	case "exclude":
		it.isOre = false
		it.noJoin = true
		return it
	case "separate":
		it.skipAvg = true
	}

	if grade == nil {
		// 无品位：按废石处理（体检已把空品位报成 warn，这里不重复报错）
		it.isOre = false
		return it
	}

	// 岩性硬边界优先于品位：白名单外一律废石，且**不可作为夹石并入**
	// （设计 C4：合并不允许跨岩性；把另一种岩性当"夹石"并进来会污染矿段岩性与品位）
	if scheme.Mode == "lithology" || scheme.Mode == "combined" {
		if !containsCode(scheme.LithCodes, s.LithCode) {
			it.isOre = false
			it.forceWaste = true
			it.noJoin = true
			return it
		}
	}

	it.isOre = *grade >= scheme.CutoffGrade
	return it
}

// buildBlocks 步骤②③：粗合并 + 夹石判定。
//
// 夹石规则（设计 ALG-08 步骤 3）：
//
//	waste_len ≤ max 且两侧都是候选段  → 并入（切断与否不影响，段内记 waste_length）
//	waste_len ≤ max 且只有一侧是候选段 → 暂并入，等第 4 步品位校验后决定去留
//	waste_len > max                    → 切断
//
// 「暂并入」是这套算法的关键：算例里尾端夹石长度恰好等于允许值，若只判"长度 ≤ 允许"
// 就直接并入，品位会从 2.2955 跌到 1.9259，整段报废或品位错报。
func buildBlocks(items []dItem, maxWaste float64) []block {
	runs := splitRuns(items)
	out := make([]block, 0, len(runs))
	curIdx := -1 // 当前打开的候选段下标；-1 表示已闭合
	var headItems []dItem
	var headFrom float64

	for i, r := range runs {
		if r.isOre {
			if curIdx < 0 {
				b := block{from: r.from, to: r.to}
				if len(headItems) > 0 {
					// 头端暂并入：把之前悬空的夹石装进这个段
					b.from = headFrom
					b.items = append(b.items, headItems...)
					b.pendingHead = append(b.pendingHead, headItems...)
					for _, it := range headItems {
						b.wasteLength += it.length
					}
					headItems = nil
				}
				b.items = append(b.items, r.items...)
				out = append(out, b)
				curIdx = len(out) - 1
			} else {
				cur := &out[curIdx]
				cur.items = append(cur.items, r.items...)
				if r.to > cur.to {
					cur.to = r.to
				}
			}
			continue
		}

		// ---- 废石段 ----
		nextOre := i+1 < len(runs) && runs[i+1].isOre
		joinable := r.length <= maxWaste+1e-9 && !r.noJoin

		if !joinable {
			// 切断：本段闭合，悬空的头端夹石也随之中断（它落在矿段之外）
			curIdx = -1
			headItems = nil
			continue
		}
		if curIdx >= 0 && nextOre {
			// 两侧都是候选段 → 直接并入，记夹石长度
			cur := &out[curIdx]
			cur.items = append(cur.items, r.items...)
			cur.wasteLength += r.length
			if r.to > cur.to {
				cur.to = r.to
			}
			continue
		}
		if curIdx >= 0 {
			// 尾端单侧候选 → 暂并入，留待品位校验回退；之后没有矿段，本段闭合
			cur := &out[curIdx]
			cur.items = append(cur.items, r.items...)
			cur.wasteLength += r.length
			cur.pendingTail = append(cur.pendingTail, r.items...)
			if r.to > cur.to {
				cur.to = r.to
			}
			curIdx = -1
			continue
		}
		if nextOre {
			// 头端单侧候选 → 暂并入下一个候选段
			headItems = append([]dItem{}, r.items...)
			headFrom = r.from
		}
		// 两侧都没有候选段：该废石段被前后切断，直接跳过
	}
	return out
}

// evaluateBlocks 步骤④⑤：品位校验 + 厚度校验 + 一次合并。
func evaluateBlocks(blocks []block, scheme DelineateScheme, factor float64) ([]block, []block) {
	var kept, tableOut []block
	consumed := make([]bool, len(blocks))

	for i := range blocks {
		if consumed[i] {
			continue
		}
		fixed, ok, thinRich, needMerge := evalBlock(blocks[i], scheme, factor)
		if ok {
			fixed.thinRich = thinRich
			kept = append(kept, fixed)
			continue
		}
		// 合并尝试：只在「厚度不足且开了 minable_by_merge」时做，且每个段最多合并一次
		if needMerge && scheme.MinableByMerge {
			if merged, j := tryMerge(blocks, consumed, i, scheme, factor); merged != nil {
				merged.merged = true
				kept = append(kept, *merged)
				consumed[j] = true
				continue
			}
		}
		// 不够格：够品位但厚度不足 → 表外矿；否则丢弃
		if g := gradeOf(fixed, scheme); g >= scheme.CutoffGrade-1e-9 && scheme.CutoffGrade > 0 {
			tableOut = append(tableOut, fixed)
		}
	}
	return kept, tableOut
}

// evalBlock 单段校验：先品位、后厚度。
//
// 返回：修正后的段（品位不足时可能已剔回暂并入的夹石、边界随之收回）、
// 是否圈入、是否米百分值救回、是否值得尝试与相邻段合并。
func evalBlock(b block, scheme DelineateScheme, factor float64) (block, bool, bool, bool) {
	g := gradeOf(b, scheme)

	// ④ 品位校验：不足时先把「暂并入」的夹石剔回，重算
	if scheme.IndustrialGrade > 0 && g < scheme.IndustrialGrade-1e-9 {
		if len(b.pendingTail) > 0 || len(b.pendingHead) > 0 {
			b2 := dropPending(b)
			if g2 := gradeOf(b2, scheme); g2 >= scheme.IndustrialGrade-1e-9 {
				ok, thin := checkThickness(b2, g2, scheme, factor)
				return b2, ok, thin, false
			}
		}
		// 仍不足 → 整段丢弃；只有"厚度不足"才值得尝试合并
		return b, false, false, thicknessOf(b, factor) < scheme.MinMinableThickness
	}

	ok, thin := checkThickness(b, g, scheme, factor)
	return b, ok, thin, !ok && thicknessOf(b, factor) < scheme.MinMinableThickness
}

// checkThickness 步骤⑤：厚度校验 + 米百分值救回。
func checkThickness(b block, g float64, scheme DelineateScheme, factor float64) (bool, bool) {
	t := thicknessOf(b, factor)
	if t >= scheme.MinMinableThickness-1e-9 {
		return true, false
	}
	// 米百分值准则：厚度不够、品位来补（T·g_avg ≥ T_min·g_工业）
	if t*g >= scheme.MinMinableThickness*scheme.IndustrialGrade-1e-9 {
		return true, true
	}
	return false, false
}

// tryMerge 与相邻块段合并一次后重判（最多 1 次，防死循环）。
func tryMerge(blocks []block, consumed []bool, i int, scheme DelineateScheme, factor float64) (*block, int) {
	// 优先并后段（与设计算例的"尾端并入"方向一致）
	if i+1 < len(blocks) && !consumed[i+1] {
		m := mergeTwo(blocks[i], blocks[i+1])
		if _, ok, _, _ := evalBlock(m, scheme, factor); ok {
			return &m, i + 1
		}
	}
	if i-1 >= 0 && !consumed[i-1] {
		m := mergeTwo(blocks[i-1], blocks[i])
		if _, ok, _, _ := evalBlock(m, scheme, factor); ok {
			return &m, i - 1
		}
	}
	return nil, 0
}

func mergeTwo(a, b block) block {
	out := block{
		items:       append(append([]dItem{}, a.items...), b.items...),
		from:        math.Min(a.from, b.from),
		to:          math.Max(a.to, b.to),
		wasteLength: a.wasteLength + b.wasteLength,
	}
	return out
}

// dropPending 剔回暂并入的夹石（尾端优先，其次头端），边界随之收回。
func dropPending(b block) block {
	out := block{from: b.from, to: b.to, items: b.items, wasteLength: b.wasteLength}
	if len(b.pendingTail) > 0 {
		out.items = removeItems(out.items, b.pendingTail)
		out.wasteLength -= sumLen(b.pendingTail)
		if len(out.items) > 0 {
			out.to = out.items[len(out.items)-1].sample.DepthTo
		}
	}
	if len(b.pendingHead) > 0 {
		out.items = removeItems(out.items, b.pendingHead)
		out.wasteLength -= sumLen(b.pendingHead)
		if len(out.items) > 0 {
			out.from = out.items[0].sample.DepthFrom
		}
	}
	out.wasteLength = math.Max(0, out.wasteLength)
	if out.to < out.from {
		out.to = out.from
	}
	return out
}

// gradeOf 段长度加权品位（排除 separate 样品，ALG-07 C8）。
func gradeOf(b block, scheme DelineateScheme) float64 {
	var sumLG, sumL float64
	for _, it := range b.items {
		if it.skipAvg || it.sample.GradeValue == nil {
			continue
		}
		sumLG += it.length * *it.sample.GradeValue
		sumL += it.length
	}
	if sumL <= 0 {
		return 0
	}
	return sumLG / sumL
}

func thicknessOf(b block, factor float64) float64 { return (b.to - b.from) * factor }

// finalizeSegment 把内部 block 转成对外结构（含理由链）。
func finalizeSegment(b block, scheme DelineateScheme) DelineatedSegment {
	seg := DelineatedSegment{
		DepthFrom:   b.from,
		DepthTo:     b.to,
		Length:      math.Max(0, b.to-b.from),
		WasteLength: b.wasteLength,
		Grades:      map[string]float64{},
		ThinRich:    b.thinRich,
		Merged:      b.merged,
		Mode:        scheme.Mode,
	}

	// 主岩性：段内长度占比最大的岩性；顺便算长度加权品位
	lithLen := map[string]float64{}
	var sumLG, sumL float64
	for _, it := range b.items {
		if it.sample.LithCode != "" {
			lithLen[it.sample.LithCode] += it.length
		}
		if it.skipAvg || it.sample.GradeValue == nil {
			continue
		}
		sumLG += it.length * *it.sample.GradeValue
		sumL += it.length
	}
	best, bestLen := "", 0.0
	for k, v := range lithLen {
		if v > bestLen {
			best, bestLen = k, v
		}
	}
	seg.LithCode = best
	if sumL > 0 {
		seg.Grades[scheme.ElementCode] = sumLG / sumL
	}

	// 理由链：夹石 → 起点 → 终点 → 厚度（或合并）→ 夹石汇总
	seq := 0
	add := func(kind, sampleNo string, from, to float64, grade, rule *float64, reason string) {
		seq++
		seg.Evidence = append(seg.Evidence, SegmentEvidence{
			Seq: seq, Kind: kind, SampleNo: sampleNo,
			DepthFrom: from, DepthTo: to, GradeValue: grade, RuleValue: rule, Reason: reason,
		})
	}

	var wasteSeen float64
	for _, it := range b.items {
		if it.isOre {
			continue
		}
		wasteSeen += it.length
		add("waste", it.sample.SampleNo, it.sample.DepthFrom, it.sample.DepthTo,
			it.sample.GradeValue, float64ptr(b.wasteLength),
			fmt.Sprintf("夹石 %.3f m 并入（段内累计 %.3f m）", it.length, wasteSeen))
	}
	if len(b.items) > 0 {
		first := b.items[0]
		add("start", first.sample.SampleNo, first.sample.DepthFrom, first.sample.DepthTo,
			first.sample.GradeValue, nil, "矿段起点样品判定达标")
		last := b.items[len(b.items)-1]
		add("end", last.sample.SampleNo, last.sample.DepthFrom, last.sample.DepthTo,
			last.sample.GradeValue, nil, "矿段终点样品判定不达标或到孔底")
	}
	if seg.ThinRich {
		add("thickness", "", b.from, b.to, nil, float64ptr(seg.Length),
			fmt.Sprintf("厚度 %.3f m 不足但米百分值达标（薄而富，按米百分值圈入）", seg.Length))
	}
	if seg.Merged {
		add("thickness", "", b.from, b.to, nil, nil, "厚度不足，与相邻矿段合并后重判通过")
	}
	if seg.WasteLength > 0 {
		add("waste", "", b.from, b.to, nil, float64ptr(seg.WasteLength),
			fmt.Sprintf("段内夹石累计 %.3f m，未达切断阈值", seg.WasteLength))
	}
	return seg
}

// ===== 小工具 =====

func splitRuns(items []dItem) []run {
	var runs []run
	for _, it := range items {
		if len(runs) == 0 || runs[len(runs)-1].isOre != it.isOre {
			runs = append(runs, run{isOre: it.isOre, from: it.sample.DepthFrom, to: it.sample.DepthTo})
		}
		r := &runs[len(runs)-1]
		r.items = append(r.items, it)
		r.length += it.length
		if it.sample.DepthTo > r.to {
			r.to = it.sample.DepthTo
		}
		if !it.isOre && it.noJoin {
			r.noJoin = true
		}
	}
	return runs
}

func containsCode(codes []string, code string) bool {
	for _, c := range codes {
		if c == code {
			return true
		}
	}
	return false
}

func sumLen(items []dItem) float64 {
	var s float64
	for _, it := range items {
		s += it.length
	}
	return s
}

func removeItems(all, drop []dItem) []dItem {
	mark := make(map[string]bool, len(drop))
	for _, d := range drop {
		mark[d.sample.SampleNo+"|"+fmt.Sprintf("%.3f", d.sample.DepthFrom)] = true
	}
	out := make([]dItem, 0, len(all))
	for _, it := range all {
		if mark[it.sample.SampleNo+"|"+fmt.Sprintf("%.3f", it.sample.DepthFrom)] {
			continue
		}
		out = append(out, it)
	}
	return out
}

func float64ptr(v float64) *float64 { return &v }
