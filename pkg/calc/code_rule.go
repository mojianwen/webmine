package calc

import (
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
)

// 编号规则（ALG-26）的纯渲染部分。
//
// 为什么单独抽出来：取号的并发安全靠一条 `UPDATE ... SET current_seq = current_seq + N RETURNING`
// 保证（在 repo 层），但"模板怎么渲染、补零几位、溢出怎么报"是纯字符串逻辑，
// 必须能脱离数据库测——现场最常出问题的恰恰是模板写错（漏 {seq}、变量名拼错）。

// ErrTemplateNoSeq 模板缺 {seq}（ALG-26 约束 C2：缺了所有记录会同号）。
var ErrTemplateNoSeq = errors.New("code_rule: 模板必须包含 {seq}，否则生成的编号会全部相同")

// ErrUnknownVar 模板里出现未提供的变量（30607）。
var ErrUnknownVar = errors.New("code_rule: 模板中存在未提供的变量")

// RenderCode 按模板渲染编号（ALG-26）。
//
// seq 按 width 左补零；超出宽度时**不截断、不回绕**，按原样输出并返回告警
// （回绕会产生重复号，比"位数变长"危险得多）。
// vars 提供 {level} {year} {type} 等其余占位符。
func RenderCode(tpl string, seq int64, width int, vars map[string]string) (string, []string, error) {
	if !strings.Contains(tpl, "{seq}") {
		return "", nil, ErrTemplateNoSeq
	}
	if width <= 0 {
		width = 3
	}

	seqText := strconv.FormatInt(seq, 10)
	var warnings []string
	if len(seqText) > width {
		warnings = append(warnings, fmt.Sprintf(
			"序号已超出 %d 位（当前 %s），请调整 seqWidth", width, seqText))
	} else {
		seqText = strings.Repeat("0", width-len(seqText)) + seqText
	}

	out := tpl
	// 先替换 {seq}，再处理其它占位符，避免变量值里恰好含 "{seq}" 被二次替换
	out = strings.ReplaceAll(out, "{seq}", seqText)

	// 未知变量检测：扫描所有 {xxx}，逐个核查
	for _, name := range templateVars(out) {
		if name == "seq" {
			continue
		}
		val, ok := vars[name]
		if !ok {
			return "", warnings, fmt.Errorf("%w：{%s}", ErrUnknownVar, name)
		}
		out = strings.ReplaceAll(out, "{"+name+"}", val)
	}
	return out, warnings, nil
}

// templateVars 取出模板里未替换的 {name} 变量名（去重、顺序稳定）。
func templateVars(s string) []string {
	seen := map[string]bool{}
	var out []string
	for {
		i := strings.Index(s, "{")
		if i < 0 {
			break
		}
		j := strings.Index(s[i:], "}")
		if j < 0 {
			break
		}
		name := s[i+1 : i+j]
		if name != "" && !seen[name] {
			seen[name] = true
			out = append(out, name)
		}
		s = s[i+j+1:]
	}
	sort.Strings(out)
	return out
}

// PeriodKey 计算流水号周期标识（ALG-26 reset_scope）。
//
//   - mine  ：不重置，返回空串
//   - year  ：按年，返回 "2026"
//   - level ：按中段，返回中段代号
//
// 设计勘误 4 指出表上缺 last_period 列，精确判断"周期是否变了"需要该列；
// 未加列前只能由调用方把 updated_at 的年份一起传进来近似判断（见 NeedsReset）。
func PeriodKey(scope, levelCode string, year int) string {
	switch scope {
	case "year":
		return strconv.Itoa(year)
	case "level":
		return levelCode
	default:
		return ""
	}
}

// NeedsReset 判断取号前是否需要把水位归 1。
// lastPeriod 为上一次写号时的周期标识（未加 last_period 列时由 updated_at 推出）。
func NeedsReset(scope, current, lastPeriod string) bool {
	if scope == "mine" || current == "" {
		return false
	}
	return lastPeriod != "" && lastPeriod != current
}
