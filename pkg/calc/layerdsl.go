// layerdsl.go 分层报量表达式（ALG-16 / BR-27~29）。
//
// 为什么用一行表达式而不是二十个输入框：现场的分层口径是"甲方说变就变"——
// 今天 20 m 一层、明天 10 m 一层、后天"1100 以上 50 m、以下 25 m"。做成表单
// 就要改前端改接口改库；做成表达式，前端只给一个文本框，后端一个解析器。
//
// 语法（EBNF，见 ALG-16）：
//
//	program   := stmt { ";" stmt }
//	stmt      := layerdef | aggregate
//	layerdef  := ["layer"] number number number      (* from step to *)
//	aggregate := "sum" "(" field ")" ["as" ident]
//	field     := net_volume | clip_volume | fill_volume | volume
//
// 空白与换行等价；; 分隔语句；# 到行尾为注释。
package calc

import (
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
)

// 分层相关上限（ALG-16 C2：层数 ≤ 200，防"步长 0.1"把库撑爆）。
const (
	maxLayerCount = 200
	// MaxLayerDSLLength 表达式长度上限，取值来自落库列 srf_volume_result.layer_dsl
	// 的 varchar(255)：这里放行更长的字符串，落库时也只会得到 22001（value too long）。
	// 超长写法基本只有"手写几千个层界"，用步距写法（中间那个数）就能表达同一件事。
	MaxLayerDSLLength = 255
)

// LayerSpec 解析后的分层方案。
type LayerSpec struct {
	Levels []float64 // 层界（升序，含首尾）：n 个界 = n-1 层
	Field  string    // 聚合字段，默认 net_volume
	DSL    string    // 原文（落 srf_volume_result.layer_dsl，便于回溯）
}

// LayerVolume 单层结果。
type LayerVolume struct {
	Seq          int
	From, To     float64
	IsLastClosed bool // 最后一层闭区间 [a,b]（BR-29）
	ClipVolume   float64
	FillVolume   float64
	NetVolume    float64
}

// LayerDSLError 带行列位置的语法/语义错误（EX-49 要求"错误提示必须带出错位置"）。
//
// Semantic 区分"表达式写错了"（步距≤0、区间重叠）与"写法不成句"（缺括号、非法字符）：
// 前者对应 60008，后者对应 60003，前端提示语完全不同。
type LayerDSLError struct {
	Line, Col int
	Msg       string
	Semantic  bool
}

func (e *LayerDSLError) Error() string {
	if e.Line <= 0 {
		return e.Msg + "；正确写法如 \"0 20 100 ; sum(net_volume)\""
	}
	return fmt.Sprintf("第 %d 行第 %d 列：%s；正确写法如 \"0 20 100 ; sum(net_volume)\"", e.Line, e.Col, e.Msg)
}

// ParseLayerDSL 解析分层表达式。
//
// 语义约束（违反报 *LayerDSLError，由接入层翻译成 60003/60008）：
// 步距 > 0、终点 > 起点、各段区间不重叠不倒序、层数 ≤ 200、
// sum 最多一次且必须出现在所有层界之后（BR-29）。
func ParseLayerDSL(s string) (*LayerSpec, error) {
	if strings.TrimSpace(s) == "" {
		return nil, semErr(0, 0, "分层表达式为空")
	}
	if len(s) > MaxLayerDSLLength {
		// 归为语义错（60008）而不是参数必填（10001）：同一个字段写错时，
		// 错误码必须一致，否则前端没法按 code 给出统一的提示文案。
		// 长度上限跟着落库列（varchar(255)）走，见 MaxLayerDSLLength 的说明。
		return nil, semErr(0, 0, fmt.Sprintf(
			"分层表达式过长（%d 字符，上限 %d）：请用步距写法表达同样的分层，如 1100 20 1200",
			len(s), MaxLayerDSLLength))
	}

	lx := &dslLexer{src: s, line: 1, col: 1}
	spec := &LayerSpec{Field: "net_volume", DSL: s}

	type segment struct{ from, step, to float64 }
	var segs []segment
	sumSeen := false
	expectEnd := false // 出现过 sum 之后不允许再有层界

	for {
		t := lx.next()
		if t.kind == ltEOF {
			break
		}
		if t.kind == ltSemi {
			continue
		}
		if t.kind != ltIdent && t.kind != ltNumber {
			return nil, dslErr(t, "这里应该是层界（如 1100 20 1200）或 sum(...)")
		}

		// sum(field) [as ident]
		if t.kind == ltIdent && strings.EqualFold(t.text, "sum") {
			if sumSeen {
				return nil, semErr(t.line, t.col, "sum 只能出现一次（一次表达式 = 一套层界 + 一种聚合）")
			}
			if p := lx.next(); p.kind != ltLParen {
				return nil, dslErr(p, "sum 后面要紧跟括号，如 sum(net_volume)")
			}
			f := lx.next()
			if f.kind != ltIdent {
				return nil, dslErr(f, "sum() 里要写字段名：net_volume/clip_volume/fill_volume/volume")
			}
			field := strings.ToLower(f.text)
			switch field {
			case "net_volume", "clip_volume", "fill_volume", "volume":
				spec.Field = field
			default:
				return nil, semErr(f.line, f.col, fmt.Sprintf("未知聚合字段 %q（可选 net_volume/clip_volume/fill_volume/volume）", f.text))
			}
			if r := lx.next(); r.kind != ltRParen {
				return nil, dslErr(r, "sum(...) 缺少右括号")
			}
			// 可选的 as 别名：语法上允许，但不影响计算（层名由层界决定）。
			if a := lx.peek(); a.kind == ltIdent && strings.EqualFold(a.text, "as") {
				lx.next()
				if id := lx.next(); id.kind != ltIdent {
					return nil, dslErr(id, "as 后面要跟一个名字")
				}
			}
			sumSeen = true
			expectEnd = true
			continue
		}

		if expectEnd {
			return nil, semErr(t.line, t.col, "sum(...) 必须放在所有层界之后")
		}

		// ["layer"] from step to
		if t.kind == ltIdent {
			if !strings.EqualFold(t.text, "layer") {
				return nil, semErr(t.line, t.col, fmt.Sprintf("无法识别的关键字 %q（只支持 layer 与 sum）", t.text))
			}
			t = lx.next()
			if t.kind != ltNumber {
				return nil, dslErr(t, "layer 后面要跟三个数字：起点 步距 终点")
			}
		}
		from := t.num
		step, err := lx.expectNumber("缺步距，正确写法如 1100 20 1200")
		if err != nil {
			return nil, err
		}
		to, err := lx.expectNumber("缺终点，正确写法如 1100 20 1200")
		if err != nil {
			return nil, err
		}
		if step <= 0 {
			return nil, semErr(t.line, t.col, fmt.Sprintf("步距必须大于 0（当前 %.3f）", step))
		}
		if to <= from {
			return nil, semErr(t.line, t.col, fmt.Sprintf("终点必须大于起点（当前 %.3f → %.3f）", from, to))
		}
		segs = append(segs, segment{from: from, step: step, to: to})
	}

	if len(segs) == 0 {
		return nil, semErr(0, 0, "分层表达式里没有任何层界（至少要一段 起点 步距 终点）")
	}
	if len(segs) > 1 {
		sort.Slice(segs, func(i, j int) bool { return segs[i].from < segs[j].from })
		for i := 1; i < len(segs); i++ {
			if segs[i].from < segs[i-1].to-1e-9 {
				return nil, semErr(0, 0, fmt.Sprintf("第 %d 段 [%.3f, %.3f] 与前面的 [%.3f, %.3f] 重叠",
					i+1, segs[i].from, segs[i].to, segs[i-1].from, segs[i-1].to))
			}
		}
	}

	var levels []float64
	for i, sg := range segs {
		cur := sg.from
		levels = append(levels, cur)
		for cur+sg.step <= sg.to+1e-9 {
			cur += sg.step
			levels = append(levels, roundFloat(cur, 6))
		}
		// 不能被步距整除时补上终点，最后一层因此可能短于步距（ALG-16 语义）。
		if math.Abs(levels[len(levels)-1]-sg.to) > 1e-9 {
			levels = append(levels, sg.to)
		}
		if len(levels) > maxLayerCount+1 {
			return nil, semErr(0, 0, fmt.Sprintf("第 %d 段展开后层数超过上限 %d（请加大步距）", i+1, maxLayerCount))
		}
	}
	sort.Float64s(levels)

	// 去重：两段在端点相接（100 与 100）会产生重复层界。
	uniq := levels[:0]
	for i, v := range levels {
		if i > 0 && math.Abs(v-uniq[len(uniq)-1]) < 1e-9 {
			continue
		}
		uniq = append(uniq, v)
	}
	if len(uniq) < 2 {
		return nil, semErr(0, 0, "分层表达式展开后不足一层")
	}
	if len(uniq)-1 > maxLayerCount {
		return nil, semErr(0, 0, fmt.Sprintf("分层展开后有 %d 层，超过上限 %d", len(uniq)-1, maxLayerCount))
	}
	spec.Levels = uniq
	return spec, nil
}

// ApportionLayers 把逐格柱体按层界精确分摊（ALG-16 步骤 5）。
//
// 每层重叠高度 overlap = min(zTop,b) − max(zBot,a)，按 overlap/柱高 分摊。
// 挖柱只摊 clip、填柱只摊 fill——这样某层不会出现"挖填互相抵消"的荒谬数，
// 设计里"异号柱先按基准面切两段"的要求在这里天然满足（单柱的 Δz 只有一个符号）。
//
// 绝不能"按总体积平均分"：各层挖填比例差得远时平均分会错 30%（ALG-16 C4）。
func ApportionLayers(cells []VolumeCell, spec *LayerSpec) []LayerVolume {
	if spec == nil || len(spec.Levels) < 2 {
		return nil
	}
	out := make([]LayerVolume, len(spec.Levels)-1)
	for i := range out {
		out[i] = LayerVolume{
			Seq: i + 1, From: spec.Levels[i], To: spec.Levels[i+1],
			IsLastClosed: i == len(spec.Levels)-2,
		}
	}

	for _, c := range cells {
		if math.Abs(c.ZUpper-c.ZLower) < 1e-12 {
			continue
		}
		// 新地表更高 → 填；新地表更低 → 挖（与 GridCells 的 dz 判定同口径）。
		zTop, zBot := c.ZUpper, c.ZLower
		isFill := zTop > zBot
		if !isFill {
			zTop, zBot = zBot, zTop
		}
		h := zTop - zBot
		vol := c.Area * h

		// 层界升序，柱体区间也升序：从第一个可能相交的层开始扫到最后一个，
		// 中间的层大量不相交，但层数 ≤ 200，直接全扫比二分更好读。
		for i := range out {
			lap := math.Min(zTop, out[i].To) - math.Max(zBot, out[i].From)
			if lap <= 0 {
				continue
			}
			v := vol * lap / h
			if isFill {
				out[i].FillVolume += v
			} else {
				out[i].ClipVolume += v
			}
		}
	}
	for i := range out {
		out[i].NetVolume = out[i].ClipVolume - out[i].FillVolume
	}
	return out
}

// CheckLayerSum 校验 Σ层 = 总方量（ALG-16 C1，相对误差 ≤ 1e-9）。
func CheckLayerSum(layers []LayerVolume, st VolumeStats) error {
	var clip, fill float64
	for _, l := range layers {
		clip += l.ClipVolume
		fill += l.FillVolume
	}
	scale := math.Max(1, math.Abs(st.ClipVolume)+math.Abs(st.FillVolume))
	if math.Abs(clip-st.ClipVolume)/scale > 1e-9 || math.Abs(fill-st.FillVolume)/scale > 1e-9 {
		return fmt.Errorf("分层摊量总和不等于总方量：层内挖 %.6f/填 %.6f，总量挖 %.6f/填 %.6f",
			clip, fill, st.ClipVolume, st.FillVolume)
	}
	return nil
}

// ===== 词法 =====

type ltokKind int

const (
	ltEOF ltokKind = iota
	ltNumber
	ltIdent
	ltLParen
	ltRParen
	ltSemi
)

type ltok struct {
	kind      ltokKind
	num       float64
	text      string
	line, col int
}

type dslLexer struct {
	src       string
	pos       int
	line, col int
	peeked    *ltok
}

func (l *dslLexer) peek() ltok {
	if l.peeked == nil {
		t := l.scan()
		l.peeked = &t
	}
	return *l.peeked
}

func (l *dslLexer) next() ltok {
	if l.peeked != nil {
		t := *l.peeked
		l.peeked = nil
		return t
	}
	return l.scan()
}

func (l *dslLexer) scan() ltok {
	for l.pos < len(l.src) {
		ch := l.src[l.pos]
		switch {
		case ch == ' ' || ch == '\t' || ch == '\r' || ch == '\n':
			l.advance(ch)
			continue
		case ch == '#':
			for l.pos < len(l.src) && l.src[l.pos] != '\n' {
				l.advance(l.src[l.pos])
			}
			continue
		}
		break
	}
	if l.pos >= len(l.src) {
		return ltok{kind: ltEOF, line: l.line, col: l.col}
	}

	startLine, startCol := l.line, l.col
	ch := l.src[l.pos]
	switch ch {
	case '(':
		l.advance(ch)
		return ltok{kind: ltLParen, text: "(", line: startLine, col: startCol}
	case ')':
		l.advance(ch)
		return ltok{kind: ltRParen, text: ")", line: startLine, col: startCol}
	case ';':
		l.advance(ch)
		return ltok{kind: ltSemi, text: ";", line: startLine, col: startCol}
	}

	// 数字（允许前导负号与小数）
	if isDigit(ch) || ch == '-' || ch == '.' {
		start := l.pos
		if ch == '-' {
			l.advance(ch)
		}
		for l.pos < len(l.src) && (isDigit(l.src[l.pos]) || l.src[l.pos] == '.') {
			l.advance(l.src[l.pos])
		}
		raw := l.src[start:l.pos]
		v, err := strconv.ParseFloat(raw, 64)
		if err != nil {
			return ltok{kind: ltIdent, text: raw, line: startLine, col: startCol}
		}
		return ltok{kind: ltNumber, num: v, text: raw, line: startLine, col: startCol}
	}

	// 标识符：字母/下划线开头
	start := l.pos
	for l.pos < len(l.src) && (isIdentChar(l.src[l.pos])) {
		l.advance(l.src[l.pos])
	}
	if start == l.pos {
		l.advance(ch)
		return ltok{kind: ltIdent, text: string(ch), line: startLine, col: startCol}
	}
	return ltok{kind: ltIdent, text: l.src[start:l.pos], line: startLine, col: startCol}
}

func (l *dslLexer) advance(ch byte) {
	if ch == '\n' {
		l.line++
		l.col = 1
	} else {
		l.col++
	}
	l.pos++
}

func (l *dslLexer) expectNumber(hint string) (float64, error) {
	t := l.next()
	if t.kind != ltNumber {
		return 0, dslErr(t, hint)
	}
	return t.num, nil
}

func semErr(line, col int, msg string) error {
	return &LayerDSLError{Line: line, Col: col, Msg: msg, Semantic: true}
}

func dslErr(t ltok, msg string) error {
	return &LayerDSLError{Line: t.line, Col: t.col, Msg: msg}
}

func isDigit(ch byte) bool { return ch >= '0' && ch <= '9' }

func isIdentChar(ch byte) bool {
	return ch >= 'a' && ch <= 'z' || ch >= 'A' && ch <= 'Z' || ch >= '0' && ch <= '9' || ch == '_'
}

// roundFloat 按小数位四舍五入（层界落库是 numeric(12,3)，避免 1100.0000000001）。
func roundFloat(v float64, decimals int) float64 {
	p := math.Pow(10, float64(decimals))
	return math.Round(v*p) / p
}
