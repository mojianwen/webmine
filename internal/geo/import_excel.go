// import_excel.go 主线2（导入）的 Excel 解析纯函数。
//
// 依据设计 F-B07（Excel 导入四步向导：上传→映射→校验→入库）。
// 刻意拆成纯函数（不碰 DB、不碰 gin），只做三件事：
//
//	①「字节流 → 页签 + 表头 + 数据行」的解析（含表头行定位与容错）；
//	②「源列名 → 标准字段名」映射的对齐与拆分（普通字段 / 品位列）；
//	③ 各目标表的必填字段清单。
//
// 设计取舍：
//   - Excel 解析用 excelize（纯 Go，无 CGO，Windows 构建无坑）；
//   - 表头不一定在第 1 行（现场导出常带一行标题），所以按「首个有效单元格≥2 的行」定位；
//   - 每行都保留 Excel 原始行号，错误提示才能指到用户能看见的那一行；
//   - 多页签全量解析、由调用方按名字取（旧实现只取第一页且静默丢弃其余，已修）。
package geo

import (
	"bytes"
	"fmt"
	"strconv"
	"strings"

	"github.com/xuri/excelize/v2"
)

// ExcelRow 一个数据行：Excel 行号 + 列名到单元格文本。
//
// 为什么带 No：错误提示要说「第 12 行」，而不是「第 11 个数据行」——
// 用户对着 Excel 数的是行号，含表头偏移。
type ExcelRow struct {
	No    int               `json:"no"`
	Cells map[string]string `json:"cells"`
}

// ExcelSheet 解析后的一个工作表。
type ExcelSheet struct {
	Name      string     `json:"name"`      // 工作表名
	HeaderRow int        `json:"headerRow"` // 表头所在行号（1-based，0 表示没找到）
	Headers   []string   `json:"headers"`   // 表头（去重、去空）
	Rows      []ExcelRow `json:"rows"`      // 数据行
}

// ExcelParseResult 一个 xlsx 文件的解析结果（全部页签）。
type ExcelParseResult struct {
	Sheets []ExcelSheet `json:"sheets"`
}

// maxExcelCells 单文件单元格上限（防解压炸弹，F-B07 规则③前置保护）。
const maxExcelCells = 200_000

// maxHeaderScanRows 表头行最多往下找几行（标题行 + 空行的合理上限）。
const maxHeaderScanRows = 8

// ole2Magic 老 .xls（Excel 97-2003）的 OLE2 复合文档文件头。
//
// excelize 只支持 OOXML（.xlsx/.xlsm），喂 .xls 会报「可能已加密或损坏」——
// 这句提示对现场毫无帮助（文件明明能打开）。提前按文件头识别，直接告诉用户
// 该做什么：另存为 .xlsx。
var ole2Magic = []byte{0xD0, 0xCF, 0x11, 0xE0, 0xA1, 0xB1, 0x1A, 0xE1}

// ParseExcel 解析 xlsx 字节流：逐个页签解析，表头按「首个有效单元格≥2 的行」定位。
//
// 返回 nil 表示文件解析失败（格式不支持/加密/损坏/无表头），错误信息面向用户。
func ParseExcel(data []byte) (*ExcelParseResult, error) {
	if len(data) == 0 {
		return nil, fmt.Errorf("文件为空，请重新导出后上传")
	}
	if bytes.HasPrefix(data, ole2Magic) {
		return nil, fmt.Errorf("这是 Excel 97-2003 的老 .xls 格式，当前只支持 .xlsx。" +
			"请用 Excel/WPS 打开后「文件 → 另存为 → Excel 工作簿(*.xlsx)」，保留全部页签再上传")
	}
	f, err := excelize.OpenReader(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("无法解析该文件：%v。请确认是 .xlsx 且未加密", err)
	}
	defer f.Close()

	sheets := f.GetSheetList()
	if len(sheets) == 0 {
		return nil, fmt.Errorf("工作簿没有工作表")
	}

	result := &ExcelParseResult{Sheets: make([]ExcelSheet, 0, len(sheets))}
	for _, name := range sheets {
		rows, err := f.GetRows(name)
		if err != nil {
			continue // 跳过无法读取的表（图表页、隐藏的异常页）
		}
		sh := buildSheet(name, rows)
		if len(sh.Headers) > 0 {
			result.Sheets = append(result.Sheets, sh)
		}
	}
	if len(result.Sheets) == 0 {
		return nil, fmt.Errorf("未找到有效表头行，请确认首行为列名且每行至少两列")
	}
	return result, nil
}

// buildSheet 把原始行（[][]string）转成 ExcelSheet。
func buildSheet(name string, rows [][]string) ExcelSheet {
	sh := ExcelSheet{Name: name}
	headerIdx := findHeaderRow(rows)
	if headerIdx < 0 {
		return sh
	}
	sh.HeaderRow = headerIdx + 1

	// 表头：清洗 + 去重（按归一化键判重，重复列名加 _2 后缀）。
	seen := map[string]int{}
	for _, raw := range rows[headerIdx] {
		h := cleanCell(raw)
		if h == "" {
			continue
		}
		key := HeaderKey(h)
		if key == "" {
			continue
		}
		out := h
		if n, ok := seen[key]; ok {
			seen[key] = n + 1
			out = h + "_" + strconv.Itoa(n+1)
		} else {
			seen[key] = 1
		}
		sh.Headers = append(sh.Headers, out)
	}
	if len(sh.Headers) == 0 {
		return sh
	}

	cellCount := 0
	for i := headerIdx + 1; i < len(rows); i++ {
		row := rows[i]
		// 整行全空则跳过（常见尾部空行、分页空行）。
		if allEmpty(row) {
			continue
		}
		if cellCount+len(sh.Headers) > maxExcelCells {
			break
		}
		cellCount += len(sh.Headers)

		m := make(map[string]string, len(sh.Headers))
		for j, h := range sh.Headers {
			if j < len(row) {
				m[h] = cleanCell(row[j])
			} else {
				m[h] = ""
			}
		}
		sh.Rows = append(sh.Rows, ExcelRow{No: i + 1, Cells: m})
	}
	return sh
}

// findHeaderRow 定位表头行：前 maxHeaderScanRows 行里，第一个「有效单元格≥2」的非空行。
//
// 只有一列的行视为标题（如「XX铁矿钻孔数据」），跳过；
// 返回 -1 表示整块都没找到表头。
func findHeaderRow(rows [][]string) int {
	limit := len(rows)
	if limit > maxHeaderScanRows {
		limit = maxHeaderScanRows
	}
	for i := 0; i < limit; i++ {
		n := 0
		for _, c := range rows[i] {
			if cleanCell(c) != "" {
				n++
			}
		}
		if n >= 2 {
			return i
		}
	}
	return -1
}

func allEmpty(row []string) bool {
	for _, c := range row {
		if cleanCell(c) != "" {
			return false
		}
	}
	return true
}

// ===== 页签探测（导入向导第一步用）=====

// ExcelSheetInfo 单个页签的概要（不含数据行，避免把大文件整个吐给前端）。
type ExcelSheetInfo struct {
	Name               string   `json:"name"`
	HeaderRow          int      `json:"headerRow"`
	Headers            []string `json:"headers"`
	RowCount           int      `json:"rowCount"`
	SuggestedTableType string   `json:"suggestedTableType"`
	// SuggestedMapping 按内置别名表预填的映射（表头 -> 标准字段），前端反转后填进表单。
	SuggestedMapping map[string]string `json:"suggestedMapping,omitempty"`
}

// ExcelInspectResult 文件概览。
type ExcelInspectResult struct {
	Sheets []ExcelSheetInfo `json:"sheets"`
}

// InspectExcel 解析文件并返回每个页签的表头与行数，附带推荐的目标表类型。
//
// 与 ParseExcel 的区别：不返回数据行，用于「让用户先选页签」这一步。
func InspectExcel(data []byte) (*ExcelInspectResult, error) {
	parsed, err := ParseExcel(data)
	if err != nil {
		return nil, err
	}
	out := &ExcelInspectResult{Sheets: make([]ExcelSheetInfo, 0, len(parsed.Sheets))}
	for _, sh := range parsed.Sheets {
		tt := SuggestTableType(sh.Headers)
		info := ExcelSheetInfo{
			Name:               sh.Name,
			HeaderRow:          sh.HeaderRow,
			Headers:            sh.Headers,
			RowCount:           len(sh.Rows),
			SuggestedTableType: tt,
		}
		if tt != "" && tt != "composite" {
			info.SuggestedMapping = AutoMapping(tt, sh.Headers)
		}
		out.Sheets = append(out.Sheets, info)
	}
	return out, nil
}

// SheetByName 按名字取页签；name 为空时取第一个。
func SheetByName(res *ExcelParseResult, name string) (*ExcelSheet, error) {
	if res == nil || len(res.Sheets) == 0 {
		return nil, fmt.Errorf("文件里没有可导入的工作表")
	}
	if strings.TrimSpace(name) == "" {
		return &res.Sheets[0], nil
	}
	want := HeaderKey(name)
	for i := range res.Sheets {
		if HeaderKey(res.Sheets[i].Name) == want {
			return &res.Sheets[i], nil
		}
	}
	names := make([]string, 0, len(res.Sheets))
	for _, s := range res.Sheets {
		names = append(names, s.Name)
	}
	return nil, fmt.Errorf("文件里没有名为「%s」的工作表（现有：%s）", name, strings.Join(names, "、"))
}

// SuggestTableType 按表头猜目标表类型，猜不出返回空串。
//
// 判定顺序按「特征强度」排：
//
//	体重最硬（小体重/湿度只在体重表出现，而体重表常带「岩性」列，必须先判）；
//	其次岩性（岩性表的核心列，体重表已被上面吃掉）；
//	再测斜（方位角+倾角是强特征）、孔口（坐标/孔深）；
//	最后内检外检与「从/至」区间（最弱，容易被别的表同时命中）。
func SuggestTableType(headers []string) string {
	keys := make([]string, 0, len(headers))
	for _, h := range headers {
		keys = append(keys, HeaderKey(h))
	}
	has := func(subs ...string) bool {
		for _, k := range keys {
			for _, s := range subs {
				if strings.Contains(k, HeaderKey(s)) {
					return true
				}
			}
		}
		return false
	}

	switch {
	case has("体重", "小体重", "湿度"):
		return "density"
	case has("岩性"):
		return "lithology"
	case has("方位角", "倾角"):
		return "survey"
	case has("坐标", "孔深"):
		return "collar"
	case has("内检", "外检"):
		return "check"
	case has("从", "至"):
		return "sample"
	default:
		return ""
	}
}

// looksLikeElement 判断列名是否像元素代号（TFe / Au / Cu / TFe111）。
func looksLikeElement(header string) bool {
	return elementCodePattern.MatchString(cleanCell(header))
}

// ===== 字段映射应用 =====

// ApplyMapping 按映射方案把「源列名 → 单元格文本」转成「标准字段名 → 文本」。
//
// mapping 形如 {"钻孔号":"hole_no","孔深":"depth_max"}（源列名 -> 标准字段名）。
// 品位列写成 {"TFe":"grade:TFe"}，由 BuildMappingPlan 单独处理，这里会跳过。
// 未映射到的源列直接忽略（映射方案决定入库字段，与 F-B07 规则②一致）。
func ApplyMapping(row map[string]string, mapping map[string]string) map[string]string {
	out := make(map[string]string, len(mapping))
	for src, std := range mapping {
		if std == "" || strings.HasPrefix(strings.ToLower(std), gradeFieldPrefix) {
			continue
		}
		if v, ok := lookupCell(row, src); ok {
			out[std] = v
		}
	}
	return out
}

// lookupCell 按源列名取值：先精确匹配，再按归一化键兜底（容忍空格/大小写差异）。
func lookupCell(cells map[string]string, src string) (string, bool) {
	if v, ok := cells[src]; ok {
		return v, true
	}
	want := HeaderKey(src)
	if want == "" {
		return "", false
	}
	for k, v := range cells {
		if HeaderKey(k) == want {
			return v, true
		}
	}
	return "", false
}

// ResolveMapping 把映射里的源列名对齐到实际表头。
//
// 返回对齐后的映射（实际表头名 -> 标准字段/品位规格），以及「表头里找不到的源列名」。
// 后者是关键的错误提示来源：用户把「工程号」写成「工程编号」时，
// 只报「缺少必填字段 hole_no」会让人以为是映射值填错，其实是列名不存在。
func ResolveMapping(headers []string, mapping map[string]string) (map[string]string, []string) {
	byKey := make(map[string]string, len(headers))
	for _, h := range headers {
		byKey[HeaderKey(h)] = h
	}
	resolved := make(map[string]string, len(mapping))
	var missing []string
	for src, std := range mapping {
		if strings.TrimSpace(std) == "" {
			continue
		}
		key := HeaderKey(src)
		if h, ok := byKey[key]; ok {
			resolved[h] = std
			continue
		}
		missing = append(missing, src)
	}
	return resolved, missing
}

// ===== 品位列 =====

// gradeFieldPrefix 品位列的映射值前缀：{"TFe":"grade:TFe"} / {"金":"grade:Au@g/t"}。
const gradeFieldPrefix = "grade:"

// GradeSpec 品位列规格：元素代号 + 单位。
type GradeSpec struct {
	Element string // 元素代号（Au / TFe / Cu）
	Unit    string // 品位单位（默认 %，可写 grade:Au@g/t 显式指定）
}

// MappingPlan 映射拆分结果：普通字段与品位列分开，后续落库走两条路径。
type MappingPlan struct {
	Fields        map[string]string    // 标准字段名 -> 标准字段名（便于判必填）
	Grades        map[string]GradeSpec // 表头 -> 品位规格
	FieldByHeader map[string]string    // 表头 -> 标准字段
}

// BuildMappingPlan 拆分映射：普通字段归 Fields，grade: 前缀归 Grades。
//
// 元素代号与单位都在这里校验，避免脏映射到落库阶段才炸。
func BuildMappingPlan(resolved map[string]string) (MappingPlan, error) {
	plan := MappingPlan{
		Fields:        make(map[string]string, len(resolved)),
		Grades:        make(map[string]GradeSpec, 2),
		FieldByHeader: make(map[string]string, len(resolved)),
	}
	for header, std := range resolved {
		raw := strings.TrimSpace(std)
		if raw == "" {
			continue
		}
		if !strings.HasPrefix(strings.ToLower(raw), gradeFieldPrefix) {
			plan.Fields[raw] = raw
			plan.FieldByHeader[header] = raw
			continue
		}
		spec, err := ParseGradeSpec(raw)
		if err != nil {
			return plan, fmt.Errorf("列「%s」的品位映射 %q 非法：%w", header, raw, err)
		}
		plan.Grades[header] = *spec
	}
	return plan, nil
}

// ParseGradeSpec 解析 grade:元素[@单位]。
func ParseGradeSpec(raw string) (*GradeSpec, error) {
	s := strings.TrimSpace(raw)
	if !strings.HasPrefix(strings.ToLower(s), gradeFieldPrefix) {
		return nil, fmt.Errorf("必须以 %s 开头", gradeFieldPrefix)
	}
	body := s[len(gradeFieldPrefix):]
	element, unit := body, "%"
	if i := strings.Index(body, "@"); i >= 0 {
		element = strings.TrimSpace(body[:i])
		unit = strings.TrimSpace(body[i+1:])
	}
	if element == "" {
		return nil, fmt.Errorf("缺少元素代号（形如 grade:TFe 或 grade:Au@g/t）")
	}
	if !elementCodePattern.MatchString(element) {
		return nil, fmt.Errorf("元素代号 %q 不合法（字母开头、字母数字、≤16 位）", element)
	}
	if unit != "" && !gradeUnits[unit] {
		return nil, fmt.Errorf("品位单位 %q 不在 g/t、%%、g/m3、kg/t、ppm 之内", unit)
	}
	if unit == "" {
		unit = "%"
	}
	return &GradeSpec{Element: element, Unit: unit}, nil
}

// ===== 必填字段 =====

// RequiredCollarFields 孔口表（collar）导入的必填标准字段。
// F-B07 规则①：孔号必填；坐标、孔深为空间定位必填。
var RequiredCollarFields = []string{"hole_no", "collar_e", "collar_n", "collar_z", "depth_max"}

// RequiredSurveyFields 测斜表（survey）导入的必填标准字段。
var RequiredSurveyFields = []string{"hole_no", "depth", "azimuth", "dip"}

// RequiredSampleFields 样品表（sample）导入的必填标准字段。
//
// 注意：sample_no 不在必填之列——现场化验表普遍没有样品号列，
// 导入时按「孔号_自深_至深」自动生成（见 service.autoSampleNo）。
var RequiredSampleFields = []string{"hole_no", "depth_from", "depth_to"}

// RequiredLithologyFields 岩性表（lithology）导入的必填标准字段。
var RequiredLithologyFields = []string{"hole_no", "depth_from", "depth_to"}

// RequiredDensityFields 体重表（density）导入的必填标准字段。
// 按岩性平均的体重没有孔号，所以 hole_no 不强制。
var RequiredDensityFields = []string{"density_value"}

// RequiredCheckFields 内外检表（check）导入的必填标准字段。
var RequiredCheckFields = []string{"sample_no", "check_type", "orig_grade", "check_grade"}

// RequiredFieldsForTable 返回指定表类型的必填字段清单。
//
// composite（组合样）返回 nil：它是组合计算的产物，不接受直接导入，
// service 层会对该类型给出明确拒绝理由，而不是让它静默失败。
func RequiredFieldsForTable(tableType string) []string {
	switch tableType {
	case "collar":
		return RequiredCollarFields
	case "survey":
		return RequiredSurveyFields
	case "sample":
		return RequiredSampleFields
	case "lithology":
		return RequiredLithologyFields
	case "density":
		return RequiredDensityFields
	case "check":
		return RequiredCheckFields
	default:
		return nil
	}
}

// MissingRequiredFields 返回给定映射中缺失的必填标准字段。
// 返回空表示映射覆盖了全部必填字段（用于 F-B07 规则①的映射完整性检查）。
func MissingRequiredFields(mapping map[string]string, required []string) []string {
	covered := make(map[string]bool, len(mapping))
	for _, std := range mapping {
		covered[std] = true
	}
	var missing []string
	for _, req := range required {
		if !covered[req] {
			missing = append(missing, req)
		}
	}
	return missing
}
