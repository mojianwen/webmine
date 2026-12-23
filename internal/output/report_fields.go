// report_fields.go 报表数据源的字段字典。
//
// 这张字典是三条规则的唯一出处：
//  1. **列映射能填什么**（PG-70 的下拉、保存时的取值校验）；
//  2. **哪些列是必需的**（EX-42 / 80001：模板缺必需列，保存时就拒，不等导出）；
//  3. **哪些列能累加**（summary_dims 分组小计时只加数值列，绝不加"品位"这种强度量）。
//
// 为什么必需列不取"全部字段"：客户的表样千差万别，有的不列面积、有的不列厚度，
// 但**没有哪张储量表能没有吨位和金属量**。必需列的判据是"缺了这张表就不成立"，
// 不是"缺了这一列不好看"。
package output

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
)

// 数据源代号（与 rpt_template.data_source 的白名单一致）。
const (
	srcBlock    = "block"
	srcSection  = "section"
	srcSegment  = "segment"
	srcQuality  = "quality"
	srcQuantity = "quantity"
)

// 字段类型。
const (
	kindText    = "text"    // 原样写字符串
	kindNumeric = "numeric" // 数值，按 Decimals 格式化；含非数字字符即 80002
	kindInt     = "int"     // 整数（工程数、样本数）
)

// fieldSpec 一个可选字段。
type fieldSpec struct {
	Key      string `json:"key"`
	Label    string `json:"label"`
	Kind     string `json:"kind"`
	Decimals int    `json:"decimals"`
	// Required 缺了这张表就不成立（保存模板时校验，80001）。
	Required bool `json:"required"`
	// Summable 汇总小计时累加。只对"量"成立——品位、体重、合格率是强度量，
	// 直接相加会得到"品位 380 g/t"这种一眼假的小计，现场看到就不敢用这张表了。
	Summable bool `json:"summable"`
	// Width 内置版式的列宽（字符数）。客户模板回填时用不到。
	Width float64 `json:"-"`
}

// dataSourceDef 一个数据源的定义。
type dataSourceDef struct {
	Code   string      `json:"code"`
	Label  string      `json:"label"`
	Fields []fieldSpec `json:"fields"`
	// Unit 表尾/表头提示的分单位说明（内置版式的副标题用）。
	Unit string `json:"unit"`
}

// dataSources 五个数据源。顺序固定（block→section→segment→quality→quantity），
// 前端下拉的顺序与"摘要里先讲哪张表"都依赖它。
var dataSources = []dataSourceDef{
	{
		Code:  srcBlock,
		Label: "块段法块段表",
		Unit:  "体积单位 m³，吨位单位 t，品位按元素单位，金属量单位 t",
		Fields: []fieldSpec{
			{Key: "blockNo", Label: "块段号", Kind: kindText, Required: true, Width: 16},
			{Key: "blockName", Label: "块段名称", Kind: kindText, Width: 20},
			{Key: "segmentNo", Label: "矿段号", Kind: kindText, Width: 14},
			{Key: "levelName", Label: "中段", Kind: kindText, Width: 14},
			{Key: "reserveCategory", Label: "储量类别", Kind: kindText, Width: 10},
			{Key: "areaType", Label: "面积类型", Kind: kindText, Width: 10},
			{Key: "area", Label: "面积(m²)", Kind: kindNumeric, Decimals: 2, Width: 12},
			{Key: "thicknessType", Label: "厚度类型", Kind: kindText, Width: 12},
			{Key: "thickness", Label: "厚度(m)", Kind: kindNumeric, Decimals: 3, Width: 10},
			{Key: "volume", Label: "体积(m³)", Kind: kindNumeric, Decimals: 2, Required: true, Summable: true, Width: 14},
			{Key: "density", Label: "体重(t/m³)", Kind: kindNumeric, Decimals: 4, Width: 11},
			{Key: "tonnage", Label: "吨位(t)", Kind: kindNumeric, Decimals: 2, Required: true, Summable: true, Width: 14},
			{Key: "grade", Label: "品位", Kind: kindNumeric, Decimals: 2, Required: true, Width: 12},
			{Key: "metal", Label: "金属量(t)", Kind: kindNumeric, Decimals: 4, Required: true, Summable: true, Width: 13},
			{Key: "holeCount", Label: "工程数", Kind: kindInt, Summable: true, Width: 8},
			{Key: "isExtrapolated", Label: "是否外推", Kind: kindText, Width: 10},
		},
	},
	{
		Code:  srcSection,
		Label: "断面法逐段计算表",
		Unit:  "面积单位 m²，间距单位 m，体积单位 m³",
		Fields: []fieldSpec{
			{Key: "seriesName", Label: "断面系列", Kind: kindText, Width: 16},
			{Key: "seq", Label: "序号", Kind: kindInt, Width: 6},
			{Key: "fromSection", Label: "起始断面", Kind: kindText, Required: true, Width: 12},
			{Key: "toSection", Label: "终止断面", Kind: kindText, Required: true, Width: 12},
			{Key: "area1", Label: "面积1(m²)", Kind: kindNumeric, Decimals: 2, Width: 12},
			{Key: "area2", Label: "面积2(m²)", Kind: kindNumeric, Decimals: 2, Width: 12},
			{Key: "areaRatio", Label: "面积比", Kind: kindNumeric, Decimals: 4, Width: 10},
			{Key: "distance", Label: "间距(m)", Kind: kindNumeric, Decimals: 3, Width: 10},
			{Key: "formula", Label: "计算公式", Kind: kindText, Width: 12},
			{Key: "volume", Label: "段体积(m³)", Kind: kindNumeric, Decimals: 2, Required: true, Summable: true, Width: 14},
			{Key: "cumVolume", Label: "累计体积(m³)", Kind: kindNumeric, Decimals: 2, Required: true, Width: 14},
			{Key: "reserveCategory", Label: "储量类别", Kind: kindText, Width: 10},
			{Key: "isExtrapolated", Label: "是否外推", Kind: kindText, Width: 10},
		},
	},
	{
		Code:  srcSegment,
		Label: "矿段圈定结果表",
		Unit:  "深度与长度单位 m，品位按元素单位",
		Fields: []fieldSpec{
			{Key: "holeNo", Label: "孔号", Kind: kindText, Required: true, Width: 14},
			{Key: "segmentNo", Label: "矿段号", Kind: kindText, Width: 14},
			{Key: "depthFrom", Label: "起始深度(m)", Kind: kindNumeric, Decimals: 3, Required: true, Width: 12},
			{Key: "depthTo", Label: "终止深度(m)", Kind: kindNumeric, Decimals: 3, Required: true, Width: 12},
			{Key: "length", Label: "长度(m)", Kind: kindNumeric, Decimals: 3, Required: true, Summable: true, Width: 10},
			{Key: "grade", Label: "品位", Kind: kindNumeric, Decimals: 3, Required: true, Width: 12},
			{Key: "wasteLength", Label: "夹石长度(m)", Kind: kindNumeric, Decimals: 3, Summable: true, Width: 12},
			{Key: "lithCode", Label: "岩性", Kind: kindText, Width: 12},
			{Key: "reserveCategory", Label: "储量类别", Kind: kindText, Width: 10},
			{Key: "delineateMode", Label: "圈定方式", Kind: kindText, Width: 12},
			{Key: "isBelowCutoff", Label: "低于边界品位", Kind: kindText, Width: 14},
		},
	},
	{
		Code:  srcQuality,
		Label: "内外检质量统计表",
		Unit:  "相对偏差单位 %，合格率单位 %",
		Fields: []fieldSpec{
			{Key: "checkType", Label: "检查类型", Kind: kindText, Required: true, Width: 10},
			{Key: "element", Label: "元素", Kind: kindText, Required: true, Width: 10},
			{Key: "sampleCount", Label: "样本数", Kind: kindInt, Required: true, Summable: true, Width: 10},
			{Key: "passCount", Label: "合格数", Kind: kindInt, Required: true, Summable: true, Width: 10},
			{Key: "passRate", Label: "合格率(%)", Kind: kindNumeric, Decimals: 2, Required: true, Width: 11},
			{Key: "avgRelError", Label: "平均相对偏差(%)", Kind: kindNumeric, Decimals: 2, Width: 16},
			{Key: "maxRelError", Label: "最大相对偏差(%)", Kind: kindNumeric, Decimals: 2, Width: 16},
		},
	},
	{
		Code:  srcQuantity,
		Label: "验收工程量表",
		Unit:  "断面面积单位 m²，长度单位 m，体积单位 m³",
		Fields: []fieldSpec{
			{Key: "period", Label: "期间", Kind: kindText, Required: true, Width: 10},
			{Key: "levelName", Label: "中段", Kind: kindText, Width: 14},
			{Key: "tunnelNo", Label: "巷道号", Kind: kindText, Width: 12},
			{Key: "tunnelName", Label: "巷道名称", Kind: kindText, Required: true, Width: 20},
			{Key: "sectionArea", Label: "断面面积(m²)", Kind: kindNumeric, Decimals: 2, Width: 13},
			{Key: "length", Label: "长度(m)", Kind: kindNumeric, Decimals: 3, Required: true, Summable: true, Width: 11},
			{Key: "volume", Label: "体积(m³)", Kind: kindNumeric, Decimals: 2, Required: true, Summable: true, Width: 14},
			{Key: "supportType", Label: "支护类型", Kind: kindText, Width: 12},
			{Key: "isClipped", Label: "已做岔口裁剪", Kind: kindText, Width: 14},
			{Key: "solidCode", Label: "实体编号", Kind: kindText, Width: 18},
			{Key: "solidId", Label: "实体ID", Kind: kindText, Width: 14},
			{Key: "quantityId", Label: "计量记录ID", Kind: kindText, Width: 16},
		},
	},
}

// dataSourceByCode 按代号取数据源。
func dataSourceByCode(code string) *dataSourceDef {
	for i := range dataSources {
		if dataSources[i].Code == code {
			return &dataSources[i]
		}
	}
	return nil
}

// dataSourceCodes 合法代号（供报错文案列出可选值）。
func dataSourceCodes() []string {
	out := make([]string, 0, len(dataSources))
	for i := range dataSources {
		out = append(out, dataSources[i].Code)
	}
	return out
}

// field 取某数据源的一个字段。
func (d *dataSourceDef) field(key string) *fieldSpec {
	for i := range d.Fields {
		if d.Fields[i].Key == key {
			return &d.Fields[i]
		}
	}
	return nil
}

// requiredFields 该数据源的必需字段。
func (d *dataSourceDef) requiredFields() []fieldSpec {
	out := make([]fieldSpec, 0, 4)
	for i := range d.Fields {
		if d.Fields[i].Required {
			out = append(out, d.Fields[i])
		}
	}
	return out
}

// mappingSpec 解析后的列映射。
//
// rpt_template.mapping 的形态是 {"D5":"blockNo","E5":"area","F5":"tonnage"}：
// **键是表样上"数据区第一行"的单元格地址，值是该列的字段**。所以：
//   - 列 = 键的列号；
//   - 行起点 = 所有键里最小的行号；
//   - 数据第 i 行 → 地址 (col, rowStart+i)。
//
// 为什么不是"每个单元格一行数据"：那样映射表的行数就等于数据行数，数据一变映射就废了。
// 列映射只描述"哪一列放哪个字段"，行数由数据决定——这也是客户表样的真实结构。
type mappingSpec struct {
	// Cells 按列号升序，保证写列顺序稳定（两次导出字节级可比）。
	Cells []mappingCell
	// RowStart 数据区第一行的行号。
	RowStart int
}

// mappingCell 一列的映射。
type mappingCell struct {
	Cell  string
	Col   int
	Row   int
	Field *fieldSpec
}

// parseMapping 解析 mapping。
//
// 校验三件事（都是"客户表样填错了"的常见形态）：
//  1. 单元格地址非法（写成 "D" 或 "第5行"）；
//  2. 映射到不存在的字段（字段改名后的老模板）；
//  3. 同一列映射了两个字段（后写的会覆盖先写的，用户以为两列都有）。
func parseMapping(ds *dataSourceDef, raw map[string]string) (*mappingSpec, error) {
	if len(raw) == 0 {
		return &mappingSpec{}, nil
	}
	cells := make([]mappingCell, 0, len(raw))
	seenCol := map[int]string{}
	rowStart := 0
	for addr, key := range raw {
		col, row, err := splitCell(addr)
		if err != nil {
			return nil, err
		}
		f := ds.field(strings.TrimSpace(key))
		if f == nil {
			return nil, fmt.Errorf("列映射 %s 指向的字段「%s」不属于数据源「%s」", addr, key, ds.Code)
		}
		if prev, dup := seenCol[col]; dup {
			return nil, fmt.Errorf("第 %d 列被映射了两次（%s 与 %s）：后一个会覆盖前一个，请删掉一个", col, prev, addr)
		}
		seenCol[col] = addr
		if rowStart == 0 || row < rowStart {
			rowStart = row
		}
		cells = append(cells, mappingCell{Cell: addr, Col: col, Row: row, Field: f})
	}
	sort.Slice(cells, func(i, j int) bool { return cells[i].Col < cells[j].Col })
	return &mappingSpec{Cells: cells, RowStart: rowStart}, nil
}

// splitCell 解析 "D5" → (4, 5)。
//
// 不用 excelize 的 CellNameToCoordinates：它把 "$D$5" 这种带绝对引用的写法也当合法，
// 而 mapping 里出现 $ 说明是从公式里复制过来的，用户八成不是想映射这一格。
func splitCell(addr string) (col, row int, err error) {
	s := strings.ToUpper(strings.TrimSpace(addr))
	if s == "" {
		return 0, 0, fmt.Errorf("列映射单元格地址为空")
	}
	i := 0
	for i < len(s) && s[i] >= 'A' && s[i] <= 'Z' {
		col = col*26 + int(s[i]-'A'+1)
		i++
	}
	if col == 0 || i == len(s) {
		return 0, 0, fmt.Errorf("列映射单元格地址「%s」不合法（应为 D5 这种「列字母+行号」）", addr)
	}
	n, convErr := strconv.Atoi(s[i:])
	if convErr != nil || n <= 0 {
		return 0, 0, fmt.Errorf("列映射单元格地址「%s」不合法（应为 D5 这种「列字母+行号」）", addr)
	}
	if col > 16384 || n > 1048576 {
		return 0, 0, fmt.Errorf("列映射单元格「%s」超出 xlsx 的行列上限", addr)
	}
	return col, n, nil
}

// coveredFields mapping 覆盖到的字段键集合。
func (m *mappingSpec) coveredFields() map[string]bool {
	out := make(map[string]bool, len(m.Cells))
	for _, c := range m.Cells {
		out[c.Field.Key] = true
	}
	return out
}

// missingRequired 缺了哪些必需字段（EX-42 / 80001）。
//
// 返回字段本身而不是错误：调用方要按场景组织文案——保存模板时说"保存即拒"，
// 导出时补一句"请补齐映射后再导出"（设计 6.7 的原文）。
func (d *dataSourceDef) missingRequired(m *mappingSpec) []fieldSpec {
	covered := m.coveredFields()
	out := make([]fieldSpec, 0, 4)
	for _, f := range d.requiredFields() {
		if !covered[f.Key] {
			out = append(out, f)
		}
	}
	return out
}

// missingRequiredLabels 缺项的中文列表（进错误文案）。
func missingRequiredLabels(miss []fieldSpec) string {
	if len(miss) == 0 {
		return ""
	}
	parts := make([]string, 0, len(miss))
	for _, f := range miss {
		parts = append(parts, f.Label)
	}
	return strings.Join(parts, "、")
}

// ===== 枚举值的中文文案 =====
//
// 为什么不在 SQL 里 CASE WHEN：同一套文案预览、导出、图例三处都用，
// 写在 SQL 里就得复制三份，改一处漏两处。

var (
	categoryText = map[string]string{
		"measured":  "探明",
		"indicated": "控制",
		"inferred":  "推断",
	}
	areaTypeText = map[string]string{
		"horizontal":     "水平面积",
		"vertical_long":  "纵剖面面积",
		"vertical_cross": "横剖面面积",
		"true":           "真面积",
	}
	thicknessSourceText = map[string]string{
		"measured_avg": "实测平均",
		"dip_convert":  "视厚换算",
		"manual":       "人工指定",
		"extrapolated": "外推",
	}
	checkTypeText = map[string]string{
		"internal": "内检",
		"external": "外检",
	}
	delineateModeText = map[string]string{
		"grade":     "按品位",
		"lithology": "按岩性",
		"manual":    "人工",
		"combined":  "联合",
	}
	sectionFormulaText = map[string]string{
		"trapezoid": "梯形",
		"frustum":   "截锥",
		"wedge":     "楔形",
		"cone":      "锥形",
	}
	tunnelTypeText = map[string]string{
		"drift": "平巷", "crosscut": "穿脉", "raise": "天井",
		"shaft": "竖井", "inclined": "斜井", "chamber": "硐室",
	}
)

// textOf 查文案，查不到原样返回（宁可显示英文代号，也不要显示空白）。
func textOf(dict map[string]string, v string) string {
	if v == "" {
		return ""
	}
	if s, ok := dict[v]; ok {
		return s
	}
	return v
}

// yesNo 布尔值的中文。
func yesNo(b bool) string {
	if b {
		return "是"
	}
	return "否"
}
