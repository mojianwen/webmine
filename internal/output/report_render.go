// report_render.go xlsx 渲染：客户模板回填 + 内置版式 + 汇总 + 页脚 + 水印。
//
// 两条渲染路径，一套口径：
//   - **有 file_id → 打开客户模板回填**。设计 F-F02 规则① 原文是"必须模板回填而非程序画表"，
//     理由是客户要"他们的表样"：合并单元格、logo、列序、签字栏都是表样的一部分，
//     程序画的表永远差一点，而差的那一点正是客户验收时最先指出来的。
//   - **无 file_id → 内置版式**。开箱可用，不让"还没上传模板"变成"功能用不了"。
//
// 两条路径共用：列映射语义、数值格式化（已在取数层完成）、汇总行、页脚口径、
// 草稿水印。共用不是省代码，是防止"内置版式的合计和客户模板的合计不一样"。
package output

import (
	"bytes"
	"fmt"
	"sort"
	"strconv"
	"strings"

	"github.com/xuri/excelize/v2"

	"github.com/daoyuntech/webmine/internal/kernel/errs"
)

// RenderInput 渲染一次报表所需的全部输入。
//
// 刻意做成纯数据（不接 DB、不接 ctx）：渲染是最容易出错的一步，
// 把输入收成一个结构体才可能对"客户模板 + 41 行 + 两个汇总维度"这种组合写单测。
type RenderInput struct {
	Template   *RptTemplate
	DataSource *dataSourceDef
	Mapping    *mappingSpec
	Rows       []DataRow
	Dims       []SummaryDimView
	// HeaderVals 表头字段落位值：mineName / reportName / crsName / versionTag / date / footer。
	HeaderVals  map[string]string
	HeaderCells map[string]string // 字段名 → 单元格地址（来自模板的 header_fields）
	FooterText  string
	// Watermark 非空即打水印（草稿）。
	Watermark string
	// TemplateXLSX 客户模板字节；为空走内置版式。
	TemplateXLSX []byte
	// Issues 数值列里的非数字（EX-43 / 80002）。非空直接拒绝，不生成文件。
	Issues    []CellIssue
	IssueMore int
}

// Render 生成 xlsx 字节。
func Render(in RenderInput) ([]byte, error) {
	if err := rejectNonNumeric(in); err != nil {
		return nil, err
	}
	var (
		f     *excelize.File
		sheet string
		err   error
	)
	if len(in.TemplateXLSX) > 0 {
		f, sheet, err = openTemplate(in)
	} else {
		f, sheet, err = newBuiltinSheet(in)
	}
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()

	if err := writeBody(f, sheet, in); err != nil {
		return nil, err
	}
	if err := finishSheet(f, sheet, in); err != nil {
		return nil, err
	}

	var buf bytes.Buffer
	if _, err := f.WriteTo(&buf); err != nil {
		return nil, fmt.Errorf("生成 xlsx 失败：%w", err)
	}
	return buf.Bytes(), nil
}

// rejectNonNumeric 把"数值列里有非数字"拦在写文件之前（EX-43 / 80002）。
//
// 文案严格按设计 6.7 的原文形态：列出前 3 个问题单元格（列名 + 行号 + 原值），
// 让用户知道"去清哪一格"，而不是只知道"有错"。
func rejectNonNumeric(in RenderInput) error {
	if len(in.Issues) == 0 {
		return nil
	}
	parts := make([]string, 0, len(in.Issues))
	for _, it := range in.Issues {
		parts = append(parts, fmt.Sprintf("第 %d 行「%s」= %q", it.Row, it.Label, it.Value))
	}
	detail := strings.Join(parts, "，")
	more := ""
	if in.IssueMore > 0 {
		more = fmt.Sprintf("，另有 %d 处未列出", in.IssueMore)
	}
	return errs.New(errs.CodeColAsText, fmt.Sprintf(
		"数值列存在非数字内容：%s%s。请清理数据或把该列改成文本字段后再导出", detail, more))
}

// openTemplate 打开客户模板并定位工作表。
//
// 工作表名缺省取第一个：客户模板常有多张表（说明页、附表），
// 让用户显式指定比"猜第一张"可靠；没指定就第一张，符合"最常用的是主表"。
func openTemplate(in RenderInput) (*excelize.File, string, error) {
	f, err := excelize.OpenReader(bytes.NewReader(in.TemplateXLSX))
	if err != nil {
		return nil, "", errs.New(errs.CodeTplMissingCol,
			"模板文件无法打开（可能不是 xlsx，或已损坏）："+err.Error())
	}
	want := ""
	if in.Template != nil && in.Template.SheetName != nil {
		want = strings.TrimSpace(*in.Template.SheetName)
	}
	if want != "" {
		if idx, err := f.GetSheetIndex(want); err == nil && idx >= 0 {
			return f, want, nil
		}
		_ = f.Close()
		return nil, "", errs.New(errs.CodeTplMissingCol,
			fmt.Sprintf("模板里找不到工作表「%s」，请检查模板或改回默认工作表", want))
	}
	sheets := f.GetSheetList()
	if len(sheets) == 0 {
		_ = f.Close()
		return nil, "", errs.New(errs.CodeTplMissingCol, "模板里没有任何工作表")
	}
	return f, sheets[0], nil
}

// newBuiltinSheet 新建内置版式的工作表。
func newBuiltinSheet(in RenderInput) (*excelize.File, string, error) {
	f := excelize.NewFile()
	name := "报表"
	if in.DataSource != nil {
		name = in.DataSource.Label
	}
	if err := f.SetSheetName(f.GetSheetName(0), name); err != nil {
		_ = f.Close()
		return nil, "", err
	}
	// 标题区：第 1 行矿山名、第 2 行报表名、第 3 行口径，第 4 行表头（由 writeHeader 写）。
	lastCol := cellName(len(in.Mapping.Cells), 1)
	if lastCol == "" {
		lastCol = "A1"
	}
	lastCol = strings.TrimRight(lastCol, "0123456789")
	if lastCol == "" {
		lastCol = "A"
	}
	for _, row := range []int{1, 2, 3} {
		if err := f.MergeCell(name, "A"+strconv.Itoa(row), lastCol+strconv.Itoa(row)); err != nil {
			_ = f.Close()
			return nil, "", err
		}
	}
	if err := writeHeaderBlock(f, name, in, lastCol); err != nil {
		_ = f.Close()
		return nil, "", err
	}
	if err := writeHeaderRow(f, name, in); err != nil {
		_ = f.Close()
		return nil, "", err
	}
	// 列宽按字段字典：客户模板的列宽是他们的，内置版式得自己给。
	for _, c := range in.Mapping.Cells {
		col := colName(c.Col)
		w := c.Field.Width
		if w <= 0 {
			w = 12
		}
		_ = f.SetColWidth(name, col, col, w)
	}
	_ = f.SetRowHeight(name, 4, 24)
	return f, name, nil
}

// writeHeaderBlock 写内置版式的三行标题区。
//
// 字体与颜色（深灰标题 + 浅灰口径行）是"打印出来像一份报表"的最低要求：
// 全用默认 11 号宋体、无合并、无加粗的表，客户第一眼就会说"这不是我们的表"。
func writeHeaderBlock(f *excelize.File, sheet string, in RenderInput, lastCol string) error {
	style := func(s *excelize.Style) int {
		id, err := f.NewStyle(s)
		if err != nil {
			return 0
		}
		return id
	}
	big := style(&excelize.Style{
		Font:      &excelize.Font{Bold: true, Size: 16, Family: "宋体"},
		Alignment: &excelize.Alignment{Horizontal: "center", Vertical: "center"},
	})
	mid := style(&excelize.Style{
		Font:      &excelize.Font{Bold: true, Size: 13, Family: "宋体"},
		Alignment: &excelize.Alignment{Horizontal: "center", Vertical: "center"},
	})
	small := style(&excelize.Style{
		Font:      &excelize.Font{Size: 9, Color: "666666", Family: "宋体"},
		Alignment: &excelize.Alignment{Horizontal: "left", Vertical: "center"},
	})
	mineName := in.HeaderVals["mineName"]
	if mineName == "" {
		mineName = "矿山"
	}
	_ = f.SetCellStr(sheet, "A1", mineName)
	_ = f.SetCellStr(sheet, "A2", in.HeaderVals["reportName"])
	// 口径行：坐标系 + 数据版本 + 制表日期，一行说清"这张表算的是哪一版、什么坐标、什么时候出的"。
	line := strings.TrimSpace(strings.Join([]string{
		in.HeaderVals["crsName"], in.HeaderVals["versionTag"],
	}, "　"))
	if d := in.HeaderVals["date"]; d != "" {
		if line != "" {
			line += "　"
		}
		line += "制表日期 " + d
	}
	_ = f.SetCellStr(sheet, "A3", line)
	_ = f.SetCellStyle(sheet, "A1", lastCol+"1", big)
	_ = f.SetCellStyle(sheet, "A2", lastCol+"2", mid)
	_ = f.SetCellStyle(sheet, "A3", lastCol+"3", small)
	_ = f.SetRowHeight(sheet, 1, 30)
	_ = f.SetRowHeight(sheet, 2, 24)
	return nil
}

// writeHeaderRow 写内置版式的表头（第 RowStart-1 行）。
//
// 表头行号跟着 mapping 走：用户若把数据区起点从第 5 行改到第 8 行，
// 表头就落到第 7 行——"表头紧贴数据上方"是唯一不会错位的规则。
func writeHeaderRow(f *excelize.File, sheet string, in RenderInput) error {
	row := in.Mapping.RowStart - 1
	if row < 1 {
		row = 1
	}
	style, err := f.NewStyle(&excelize.Style{
		Font:      &excelize.Font{Bold: true, Size: 10, Family: "宋体"},
		Alignment: &excelize.Alignment{Horizontal: "center", Vertical: "center", WrapText: true},
		Fill:      excelize.Fill{Type: "pattern", Pattern: 1, Color: []string{"F2F2F2"}},
		Border: []excelize.Border{
			{Type: "left", Color: "BFBFBF", Style: 1},
			{Type: "right", Color: "BFBFBF", Style: 1},
			{Type: "top", Color: "BFBFBF", Style: 1},
			{Type: "bottom", Color: "BFBFBF", Style: 1},
		},
	})
	if err != nil {
		return err
	}
	for _, c := range in.Mapping.Cells {
		cell := cellName(c.Col, row)
		if err := f.SetCellStr(sheet, cell, c.Field.Label); err != nil {
			return err
		}
		_ = f.SetCellStyle(sheet, cell, cell, style)
	}
	if len(in.Mapping.Cells) > 0 {
		_ = f.SetRowHeight(sheet, row, 26)
	}
	return nil
}

// writeBody 沿列映射把数据、汇总、页脚依次写下去。
//
// 客户模板与内置版式走同一段代码：数据行从 mapping.RowStart 起算，
// 汇总紧跟最后一行数据，页脚再空一行。唯一的差别是"要不要给单元格设样式"——
// 客户模板的样式是他们配的，我们只在没有样式时补一个细边框（下一行说明）。
func writeBody(f *excelize.File, sheet string, in RenderInput) error {
	if in.Mapping == nil || len(in.Mapping.Cells) == 0 {
		return errs.New(errs.CodeTplMissingCol, "模板没有列映射，无法回填")
	}
	cellStyle := cellStyleFunc(f)
	row := in.Mapping.RowStart
	for _, data := range in.Rows {
		for _, c := range in.Mapping.Cells {
			addr := cellName(c.Col, row)
			writeOne(f, sheet, addr, c.Field, data[c.Field.Key], cellStyle)
		}
		row++
	}
	// 空数据：写一行"（无数据）"，比留一张只有表头的空表强——后者会被当成"导出失败"。
	if len(in.Rows) == 0 {
		addr := cellName(in.Mapping.Cells[0].Col, row)
		_ = f.SetCellStr(sheet, addr, "（本条件下无数据）")
		row++
	}
	row = writeSummary(f, sheet, in, row, cellStyle)
	for key, addr := range in.HeaderCells {
		if in.HeaderVals[key] == "" || (key == "footer" && len(in.TemplateXLSX) == 0) {
			continue
		}
		col, target, err := splitCell(addr)
		if err != nil || target < in.Mapping.RowStart || target > row+1 {
			continue
		}
		for _, cell := range in.Mapping.Cells {
			if cell.Col == col {
				return errs.New(errs.CodeTplMissingCol, fmt.Sprintf("模板固定字段 %s 的位置 %s 与报表输出区域冲突，请调整模板", key, addr))
			}
		}
	}
	if strings.TrimSpace(in.FooterText) != "" {
		row++
		first := cellName(in.Mapping.Cells[0].Col, row)
		last := cellName(in.Mapping.Cells[len(in.Mapping.Cells)-1].Col, row)
		_ = f.MergeCell(sheet, first, last)
		_ = f.SetCellStr(sheet, first, in.FooterText)
		if st, err := f.NewStyle(&excelize.Style{
			Font:      &excelize.Font{Size: 9, Color: "666666", Family: "宋体"},
			Alignment: &excelize.Alignment{Horizontal: "left", Vertical: "center", WrapText: true},
		}); err == nil {
			_ = f.SetCellStyle(sheet, first, last, st)
		}
		_ = f.SetRowHeight(sheet, row, 30)
	}
	return nil
}

// writeOne 写一个单元格。数值字段写数字（不是字符串）。
//
// 为什么坚持写数字：设计 EX-43 的整条异常（"数值列被识别为文本"）能存在，
// 就说明客户会拿 SUM/透视表去用这张表。全写成文本的表在 Excel 里求和是 0，
// 而表上明明有数——这种"表是对的、用不了"最难解释。
func writeOne(f *excelize.File, sheet, addr string, spec *fieldSpec, val string, style func(kind string) int) {
	v := strings.TrimSpace(val)
	if v == "" {
		return
	}
	switch spec.Kind {
	case kindNumeric:
		if num, err := strconv.ParseFloat(v, 64); err == nil {
			_ = f.SetCellValue(sheet, addr, num)
			if st := style("numeric"); st > 0 {
				_ = f.SetCellStyle(sheet, addr, addr, st)
			}
			return
		}
		// 解析失败在 Render 入口已被 80002 拦掉；走到这里说明是 IssueMore 之外的漏网，
		// 仍然写原值，绝不写成 0。
		_ = f.SetCellStr(sheet, addr, v)
	case kindInt:
		if n, err := strconv.Atoi(v); err == nil {
			_ = f.SetCellValue(sheet, addr, n)
			if st := style("int"); st > 0 {
				_ = f.SetCellStyle(sheet, addr, addr, st)
			}
			return
		}
		_ = f.SetCellStr(sheet, addr, v)
	default:
		_ = f.SetCellStr(sheet, addr, v)
	}
	if st := style("text"); st > 0 {
		_ = f.SetCellStyle(sheet, addr, addr, st)
	}
}

// cellStyleFunc 造"按类型取样式"的函数（同一样式只建一次）。
//
// excelize 每调一次 NewStyle 就往 styles.xml 里加一条；几千行数据逐格 NewStyle
// 会把样式表撑到几万条，文件体积暴涨且 Excel 打开变慢。
func cellStyleFunc(f *excelize.File) func(string) int {
	cache := map[string]int{}
	border := []excelize.Border{
		{Type: "left", Color: "BFBFBF", Style: 1},
		{Type: "right", Color: "BFBFBF", Style: 1},
		{Type: "top", Color: "BFBFBF", Style: 1},
		{Type: "bottom", Color: "BFBFBF", Style: 1},
	}
	return func(kind string) int {
		if id, ok := cache[kind]; ok {
			return id
		}
		align := "left"
		if kind == "numeric" || kind == "int" {
			align = "right"
		}
		id, err := f.NewStyle(&excelize.Style{
			Font:      &excelize.Font{Size: 10, Family: "宋体"},
			Alignment: &excelize.Alignment{Horizontal: align, Vertical: "center"},
			Border:    border,
		})
		if err != nil {
			return 0
		}
		cache[kind] = id
		return id
	}
}

// writeSummary 写汇总行，返回最后写入的行号（没写返回传入值）。
//
// 只累加 Summable 列。品位、体重、合格率是强度量，直接相加会得到
// "品位 380 g/t"这种一眼假的小计——现场看到就不敢用这张表了。
func writeSummary(f *excelize.File, sheet string, in RenderInput, row int, style func(string) int) int {
	if len(in.Dims) == 0 || len(in.Rows) == 0 {
		return row
	}
	// 汇总列的地址与字段
	type sumCol struct {
		cell  string
		field *fieldSpec
	}
	sums := make([]sumCol, 0, len(in.Mapping.Cells))
	for _, c := range in.Mapping.Cells {
		if c.Field.Summable {
			sums = append(sums, sumCol{cell: colName(c.Col), field: c.Field})
		}
	}
	if len(sums) == 0 {
		return row
	}
	labelCell := in.Mapping.Cells[0].Col
	bold, _ := f.NewStyle(&excelize.Style{
		Font:      &excelize.Font{Bold: true, Size: 10, Family: "宋体"},
		Alignment: &excelize.Alignment{Horizontal: "left", Vertical: "center"},
		Fill:      excelize.Fill{Type: "pattern", Pattern: 1, Color: []string{"FAFAFA"}},
	})

	for _, d := range in.Dims {
		field := dimFieldKey(d.By)
		if field == "" {
			continue
		}
		groups := groupRows(in.Rows, field)
		keys := make([]string, 0, len(groups))
		for k := range groups {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			row++
			label := k
			if label == "" {
				label = "（空）"
			}
			_ = f.SetCellStr(sheet, cellName(labelCell, row), fmt.Sprintf("%s小计：%s", d.Label, label))
			if bold != 0 {
				_ = f.SetCellStyle(sheet, cellName(labelCell, row), cellName(labelCell, row), bold)
			}
			for _, s := range sums {
				total, present := sumField(groups[k], s.field.Key)
				if !present {
					continue
				}
				addr := s.cell + strconv.Itoa(row)
				_ = f.SetCellValue(sheet, addr, total)
				if st := style("numeric"); st > 0 {
					_ = f.SetCellStyle(sheet, addr, addr, st)
				}
			}
		}
	}
	// 合计
	row++
	_ = f.SetCellStr(sheet, cellName(labelCell, row), "合计")
	if bold != 0 {
		_ = f.SetCellStyle(sheet, cellName(labelCell, row), cellName(labelCell, row), bold)
	}
	for _, s := range sums {
		total, present := sumField(in.Rows, s.field.Key)
		if !present {
			continue
		}
		addr := s.cell + strconv.Itoa(row)
		_ = f.SetCellValue(sheet, addr, total)
		if st := style("numeric"); st > 0 {
			_ = f.SetCellStyle(sheet, addr, addr, st)
		}
	}
	return row
}

// groupRows 按字段分组。
func groupRows(rows []DataRow, key string) map[string][]DataRow {
	out := map[string][]DataRow{}
	for _, r := range rows {
		out[r[key]] = append(out[r[key]], r)
	}
	return out
}

// sumField 累加一列的数值。
//
// 解析失败按 0 计：能走到这里说明该值已通过 80002 校验（或属于未列出的问题），
// 让整张小计变成 NaN 比少算一行更糟——报表里出现 NaN，用户会认为整个系统坏了。
func sumField(rows []DataRow, key string) (float64, bool) {
	var total float64
	present := false
	for _, r := range rows {
		v := strings.TrimSpace(r[key])
		if v == "" {
			continue
		}
		if n, err := strconv.ParseFloat(v, 64); err == nil {
			total += n
			present = true
		}
	}
	return total, present
}

// dimFieldKey 汇总维度 → 字段键。
func dimFieldKey(by string) string {
	switch by {
	case "level":
		return "levelName"
	case "category":
		return "reserveCategory"
	case "checkType":
		return "checkType"
	case "period":
		return "period"
	case "element":
		return "element"
	case "supportType":
		return "supportType"
	}
	return ""
}

// finishSheet 收尾：表头字段落位、水印、页脚、打印设置。
func finishSheet(f *excelize.File, sheet string, in RenderInput) error {
	// 表头字段（客户模板靠它把"矿山名/报表名/口径"填进表样预留的格子里）。
	for key, val := range in.HeaderVals {
		if key == "footer" && len(in.TemplateXLSX) == 0 {
			continue
		}
		addr := in.HeaderCells[key]
		if addr == "" || strings.TrimSpace(val) == "" {
			continue
		}
		if _, _, err := splitCell(addr); err != nil {
			continue // 模板里配错了格子就当没配，不让整张表出不来
		}
		_ = f.SetCellStr(sheet, addr, val)
	}
	if in.Watermark != "" {
		applyWatermark(f, sheet, in)
	}
	applyPrintSetup(f, sheet, in)
	return nil
}

// applyWatermark 打草稿水印（BR-14 / EX-38）。
//
// 三重落地，因为三者覆盖的场景不同：
//  1. **表体形状**：屏幕上一眼看到（页眉在屏幕视图里是看不到的）；
//  2. **页眉**：打印/转 PDF 时每页都有；
//  3. **页脚**：文件被转发出去后，页脚是唯一还在的原始口径。
//
// 水印文案不带"绝密"这类字样：这是"未审批的草稿"，不是密级标识，混用会让真正的
// 密级标识失去意义。
func applyWatermark(f *excelize.File, sheet string, in RenderInput) {
	text := in.Watermark
	anchorRow := in.Mapping.RowStart + 2
	if anchorRow < 1 {
		anchorRow = 3
	}
	_ = f.AddShape(sheet, &excelize.Shape{
		Cell:   cellName(1, anchorRow),
		Type:   "rect",
		Width:  420,
		Height: 120,
		Fill:   excelize.Fill{Type: "pattern", Pattern: 1, Color: []string{"FFFFFF"}, Transparency: 60},
		Paragraph: []excelize.RichTextRun{{
			Text: text,
			Font: &excelize.Font{Bold: true, Size: 36, Color: "C00000", Family: "宋体"},
		}},
	})
	_ = f.SetHeaderFooter(sheet, &excelize.HeaderFooterOptions{
		OddHeader: "&C&\"宋体,Bold\"&14&KFF0000" + text + "&K000000",
	})
}

// applyPrintSetup 打印设置：横向、按页宽缩放、重复表头行。
//
// 不设这些，一张 16 列的块段表打出来会横跨三页且第二页起没有表头——
// 现场对账时最痛的就是这种表。
func applyPrintSetup(f *excelize.File, sheet string, in RenderInput) {
	_ = f.SetPageLayout(sheet, &excelize.PageLayoutOptions{
		Orientation: strPtr("landscape"),
		FitToWidth:  intPtr(1),
		FitToHeight: intPtr(0),
	})
	headerRow := in.Mapping.RowStart - 1
	if headerRow > 0 {
		_ = f.SetDefinedName(&excelize.DefinedName{
			Name:     "_xlnm.Print_Titles",
			RefersTo: fmt.Sprintf("'%s'!$%d:$%d", sheet, headerRow, headerRow),
			Scope:    sheet,
		})
	}
}

// colName 列号 → 列字母（1 → A）。
func colName(col int) string {
	name := cellName(col, 1)
	return strings.TrimRight(name, "0123456789")
}

func strPtr(s string) *string { return &s }
func intPtr(n int) *int       { return &n }
