// import_value.go 导入链路的「单元格文本 → 业务值」转换与归一化。
//
// 单独成文件的原因：这一层全是纯函数，能被表驱动单测逐条钉死；而现场 Excel 的脏
// 数据形态无穷（全角数字、千分位、带单位、日期写成 20060102、枚举写成「曲」），
// 把它和解析、落库混在一起，出错时根本分不清是格式问题还是业务问题。
//
// 统一约定：任何转换失败都返回 *RowError（带标准字段名 + 可读原因），
// 由 service 层补上行号，最终原样展示给用户——绝不静默取 0。
package geo

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/xuri/excelize/v2"
)

// RowError 单行内的字段级错误。行号由调用方补，这里只描述「哪一列、为什么」。
type RowError struct {
	Field  string // 标准字段名（如 depth_max），便于前端定位
	Reason string // 面向用户的中文原因，含原始值
}

func (e *RowError) Error() string { return e.Reason }

func rowErr(field, format string, a ...any) *RowError {
	return &RowError{Field: field, Reason: fmt.Sprintf(format, a...)}
}

// ===== 文本清洗 =====

// zeroWidth 需要剔除的不可见字符（Excel 从网页/PDF 粘过来常带）。
const zeroWidth = "\u200b\u200c\u200d\ufeff"

// cleanCell 清洗单元格文本：去零宽字符、全角空格、首尾空白，内部连续空白压成一个。
//
// 不做全角转半角——中文列名要做全角转半角会破坏「（」「：」等字符，反而匹配不上；
// 数值的全角处理在 parseNumberText 里单独做。
func cleanCell(s string) string {
	s = strings.Map(func(r rune) rune {
		if strings.ContainsRune(zeroWidth, r) {
			return -1
		}
		if r == '\u3000' { // 全角空格
			return ' '
		}
		if r == '\u00a0' { // 不间断空格
			return ' '
		}
		return r
	}, s)
	return strings.Join(strings.Fields(s), " ")
}

// HeaderKey 表头归一化键：清洗 + 去掉全部空白 + 转小写。
//
// 映射里的「源列名」和实际表头都用它比较，这样「工程号」「工程 号」「工程号 」
// 视为同一列；大小写差异（TFe / tfe）也不会导致整列静默丢失。
func HeaderKey(s string) string {
	return strings.ToLower(strings.Join(strings.Fields(cleanCell(s)), ""))
}

// ===== 数值 =====

// errEmpty 空值的哨兵（由调用方决定「必填」还是「用默认值」）。
var errEmpty = fmt.Errorf("值为空")

// numUnitSuffixes 允许被剥掉的单位后缀（长的在前，避免 "m3" 先被 "m" 吃掉）。
var numUnitSuffixes = []string{"t/m3", "t/m³", "g/t", "kg/t", "g/m3", "ppm", "°", "度", "米", "m", "M", "%"}

// toHalfWidthDigits 把全角数字与全角符号转半角（只动与数值有关的字符）。
func toHalfWidthDigits(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		switch {
		case r >= '０' && r <= '９':
			b.WriteRune(r - '０' + '0')
		case r == '．':
			b.WriteRune('.')
		case r == '－':
			b.WriteRune('-')
		case r == '＋':
			b.WriteRune('+')
		case r == '，':
			b.WriteRune(',')
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

// parseNumberText 把单元格文本解析为 float64。
//
// 容忍：全角数字、千分位（1,234.5）、常见单位后缀（120.5m / 3.2% / 45°）、
// 科学计数法（1.2E3）。空值返回 errEmpty，非法值返回可读错误。
func parseNumberText(raw string) (float64, error) {
	s := toHalfWidthDigits(cleanCell(raw))
	if s == "" {
		return 0, errEmpty
	}
	s = strings.ReplaceAll(s, ",", "")
	// 剥单位后缀：只剥白名单，避免把 "1.2E3" 这类合法数值改坏
	for _, suf := range numUnitSuffixes {
		if len(s) > len(suf) && strings.HasSuffix(s, suf) {
			s = strings.TrimSpace(strings.TrimSuffix(s, suf))
			break
		}
	}
	v, err := strconv.ParseFloat(s, 64)
	if err != nil {
		return 0, fmt.Errorf("「%s」不是有效数字", cleanCell(raw))
	}
	return v, nil
}

// numberField 读取必填数值字段；空值与非法值都给出带字段名的错误。
func numberField(cells map[string]string, field, label string) (float64, error) {
	v, err := parseNumberText(cells[field])
	if err == errEmpty {
		return 0, rowErr(field, "%s 不能为空", label)
	}
	if err != nil {
		return 0, rowErr(field, "%s %v", label, err)
	}
	return v, nil
}

// numberFieldDefault 读取可选数值字段：空值用默认值，非法值仍然报错（不静默吞掉）。
func numberFieldDefault(cells map[string]string, field, label string, def float64) (float64, error) {
	if HeaderKey(cells[field]) == "" {
		return def, nil
	}
	v, err := parseNumberText(cells[field])
	if err == errEmpty {
		return def, nil
	}
	if err != nil {
		return 0, rowErr(field, "%s %v", label, err)
	}
	return v, nil
}

// optionalNumber 读取可空数值：空值返回 nil。
func optionalNumber(cells map[string]string, field, label string) (*float64, error) {
	if HeaderKey(cells[field]) == "" {
		return nil, nil
	}
	v, err := parseNumberText(cells[field])
	if err == errEmpty {
		return nil, nil
	}
	if err != nil {
		return nil, rowErr(field, "%s %v", label, err)
	}
	return &v, nil
}

// ===== 日期 =====

// dateLayouts 现场常见日期写法（按命中概率排序）。
var dateLayouts = []string{
	"2006-01-02", "2006/01/02", "2006.01.02", "2006-1-2", "2006/1/2", "2006.1.2",
	"2006年1月2日", "20060102", "2006-01-02 15:04:05", "2006/01/02 15:04:05",
}

// parseDateText 解析日期文本；空值返回 nil。
//
// 兼容 Excel 日期序列号（单元格没设日期格式时 GetRows 会吐 43831 这种数字）。
// 只接受 1900-2100 区间内的序列号，避免把普通数字误判成日期。
func parseDateText(raw string) (*time.Time, error) {
	s := toHalfWidthDigits(cleanCell(raw))
	if s == "" {
		return nil, nil
	}
	for _, layout := range dateLayouts {
		if t, err := time.ParseInLocation(layout, s, time.Local); err == nil {
			return &t, nil
		}
	}
	if serial, err := strconv.ParseFloat(s, 64); err == nil && serial >= 1 && serial <= 80000 {
		// excelize 的 1900 基准；序列号 1 = 1900-01-01
		if t, err := excelize.ExcelDateToTime(serial, false); err == nil {
			if t.Year() >= 1900 && t.Year() <= 2100 {
				return &t, nil
			}
		}
	}
	return nil, fmt.Errorf("「%s」不是可识别的日期（支持 2020-01-01 / 2020/1/1 / 20200101）", cleanCell(raw))
}

// dateField 读取可选日期字段。
func dateField(cells map[string]string, field, label string) (*time.Time, error) {
	if HeaderKey(cells[field]) == "" {
		return nil, nil
	}
	t, err := parseDateText(cells[field])
	if err != nil {
		return nil, rowErr(field, "%s %v", label, err)
	}
	return t, nil
}

// ===== 枚举归一化 =====

// trajectoryAliases 轨迹插值方法的现场写法 → 数据库枚举。
//
// 「曲」是 3DMine 的写法（按测斜点把孔迹弯成曲线），对应最小曲率法；
// 「直」表示不按测斜点弯曲，对应直线法。
var trajectoryAliases = map[string]string{
	"linear":        "linear",
	"直线":            "linear",
	"直线法":           "linear",
	"直":             "linear",
	"直线插值":          "linear",
	"min_curvature": "min_curvature",
	"最小曲率":          "min_curvature",
	"最小曲率法":         "min_curvature",
	"曲":             "min_curvature",
	"曲线":            "min_curvature",
	"曲率":            "min_curvature",
	"弯曲":            "min_curvature",
	"tangent":       "tangent",
	"正切":            "tangent",
	"正切法":           "tangent",
	"切线":            "tangent",
	"切线法":           "tangent",
}

// normalizeTrajectory 归一化轨迹插值方法：空值取数据库默认 min_curvature，
// 无法识别时给出明确错误（而不是把「曲」原样写库撞 CHECK 23514）。
func normalizeTrajectory(raw string) (string, error) {
	s := cleanCell(raw)
	if s == "" {
		return "min_curvature", nil
	}
	if v, ok := trajectoryAliases[strings.ToLower(s)]; ok {
		return v, nil
	}
	return "", rowErr("trajectory_method",
		"轨迹插值方法「%s」无法识别（可用：直线/曲/linear/min_curvature/tangent）", s)
}

// checkTypeAliases 内检/外检的现场写法 → 数据库枚举。
var checkTypeAliases = map[string]string{
	"internal": "internal",
	"内检":       "internal",
	"内部检查":     "internal",
	"内":        "internal",
	"external": "external",
	"外检":       "external",
	"外部检查":     "external",
	"外":        "external",
}

// normalizeCheckType 归一化内检/外检类型。
func normalizeCheckType(raw string) (string, error) {
	s := cleanCell(raw)
	if s == "" {
		return "", rowErr("check_type", "检查类型不能为空（内检 internal / 外检 external）")
	}
	if v, ok := checkTypeAliases[strings.ToLower(s)]; ok {
		return v, nil
	}
	return "", rowErr("check_type", "检查类型「%s」无法识别（可用：内检 / 外检）", s)
}

// densityModeAliases 体重取值方式的现场写法 → 数据库枚举。
var densityModeAliases = map[string]string{
	"sample": "sample", "实测": "sample", "样品": "sample", "小体重": "sample",
	"lith_avg": "lith_avg", "岩性平均": "lith_avg", "按岩性": "lith_avg",
	"mine_avg": "mine_avg", "全矿平均": "mine_avg", "全矿": "mine_avg",
	"manual": "manual", "手工": "manual", "经验值": "manual",
}

// normalizeDensityMode 归一化体重取值方式；空值取 sample。
func normalizeDensityMode(raw string) (string, error) {
	s := cleanCell(raw)
	if s == "" {
		return "sample", nil
	}
	if v, ok := densityModeAliases[strings.ToLower(s)]; ok {
		return v, nil
	}
	return "", rowErr("value_mode", "体重取值方式「%s」无法识别（可用：实测/岩性平均/全矿平均/手工）", s)
}

// ===== 孔别推断 =====

// inferHoleType 由开孔倾角推断孔别。
//
// 原始表格（3DMine 定位表）没有「孔别」列，但数据库 ck_hole_vertical_dip 要求
// 直孔倾角必须 −90°，所以不能像旧代码那样一律写 inclined。
func inferHoleType(dip float64) string {
	if dip == -90 {
		return "vertical"
	}
	return "inclined"
}
