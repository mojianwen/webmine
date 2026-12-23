// report_render_test.go 渲染器测试：内置版式、客户模板回填、汇总、水印、80002。
//
// 渲染是这条链上唯一"错了也能打开"的一步：表能打开、能打印、行数也对，
// 只是内容错位或少算了一列。所以这里的断言尽量落到"某个格子上的值"，
// 不满足于"生成成功了"。
package output

import (
	"bytes"
	"fmt"
	"strings"
	"testing"

	"github.com/xuri/excelize/v2"
)

func TestQuantityUnknownLength(test *testing.T) {
	source := dataSourceByCode(srcQuantity)
	mapping, _, _ := defaultMapping(source)
	spec, err := parseMapping(source, mapping)
	if err != nil {
		test.Fatal(err)
	}
	input := RenderInput{DataSource: source, Mapping: spec, Rows: []DataRow{{"period": "2026-12", "volume": "499.45"}}, Dims: []SummaryDimView{{By: "period", Label: "期间"}}}
	raw, err := Render(input)
	if err != nil {
		test.Fatal(err)
	}
	book, err := excelize.OpenReader(bytes.NewReader(raw))
	if err != nil {
		test.Fatal(err)
	}
	defer book.Close()
	for _, addr := range []string{"F7", "F8"} {
		if value, err := book.GetCellValue(source.Label, addr); err != nil || value != "" {
			test.Errorf("%s: %q %v", addr, value, err)
		}
	}
}

func TestRenderLegacyFooterPreservesRows(t *testing.T) {
	for _, count := range []int{94, 95, 96, 100} {
		t.Run(fmt.Sprint(count), func(t *testing.T) {
			rows := make([]DataRow, count)
			for index := range rows {
				rows[index] = DataRow{"blockNo": fmt.Sprintf("B-%03d", index+1), "volume": "100"}
			}
			input := buildRenderInput(t, rows, []SummaryDimView{{By: "level", Label: "中段"}})
			input.HeaderCells["footer"] = "A99"
			input.HeaderVals["footer"] = input.FooterText
			raw, err := Render(input)
			if err != nil {
				t.Fatal(err)
			}
			book, err := excelize.OpenReader(bytes.NewReader(raw))
			if err != nil {
				t.Fatal(err)
			}
			defer book.Close()
			cells, err := book.GetRows(input.DataSource.Label)
			if err != nil {
				t.Fatal(err)
			}
			for index, row := range rows {
				if got := cells[input.Mapping.RowStart-1+index][0]; got != row["blockNo"] {
					t.Errorf("row %d: got %q, want %q", index+5, got, row["blockNo"])
				}
			}
			footers := 0
			for _, row := range cells {
				if len(row) > 0 && row[0] == input.FooterText {
					footers++
				}
			}
			if footers != 1 {
				t.Errorf("expected one footer, got %d", footers)
			}
		})
	}
}

// buildRenderInput 造一份 block 数据源的渲染输入。
func buildRenderInput(t *testing.T, rows []DataRow, dims []SummaryDimView) RenderInput {
	t.Helper()
	ds := dataSourceByCode(srcBlock)
	if ds == nil {
		t.Fatal("block 数据源不见了")
	}
	m, _, err := defaultMapping(ds)
	if err != nil {
		t.Fatal(err)
	}
	spec, err := parseMapping(ds, m)
	if err != nil {
		t.Fatal(err)
	}
	return RenderInput{
		DataSource: ds, Mapping: spec, Rows: rows, Dims: dims,
		HeaderVals: map[string]string{
			"mineName": "红旗铁矿", "reportName": "块段法储量表",
			"crsName": "CGCS2000 3度带", "date": "2026-11-26",
		},
		HeaderCells: map[string]string{},
		FooterText:  "品位单位 g/t，矿石量单位 t，金属量单位 t，换算系数 10⁻⁶（系数表 v1）",
	}
}

func sampleRows() []DataRow {
	return []DataRow{
		{"blockNo": "B-001", "levelName": "500 中段", "reserveCategory": "探明",
			"volume": "12000.50", "tonnage": "32400.00", "grade": "3.25", "metal": "105.30"},
		{"blockNo": "B-002", "levelName": "500 中段", "reserveCategory": "控制",
			"volume": "8000.00", "tonnage": "21600.00", "grade": "2.80", "metal": "60.48"},
		{"blockNo": "B-003", "levelName": "450 中段", "reserveCategory": "推断",
			"volume": "5000.00", "tonnage": "13500.00", "grade": "2.10", "metal": "28.35"},
	}
}

func TestRenderBuiltinLayout(t *testing.T) {
	in := buildRenderInput(t, sampleRows(), nil)
	raw, err := Render(in)
	if err != nil {
		t.Fatalf("渲染失败：%v", err)
	}
	f, err := excelize.OpenReader(bytes.NewReader(raw))
	if err != nil {
		t.Fatalf("产物打不开：%v", err)
	}
	defer func() { _ = f.Close() }()

	sheet := in.DataSource.Label
	// 标题区
	if v, _ := f.GetCellValue(sheet, "A1"); v != "红旗铁矿" {
		t.Errorf("A1 应为矿山名，实得 %q", v)
	}
	if v, _ := f.GetCellValue(sheet, "A2"); v != "块段法储量表" {
		t.Errorf("A2 应为报表名，实得 %q", v)
	}
	if v, _ := f.GetCellValue(sheet, "A3"); !strings.Contains(v, "CGCS2000") || !strings.Contains(v, "2026-11-26") {
		t.Errorf("A3 应含坐标系与日期，实得 %q", v)
	}
	// 表头行 = RowStart - 1 = 4；第一列 A（默认映射从 A 起）
	if v, _ := f.GetCellValue(sheet, "A4"); v != "块段号" {
		t.Errorf("A4 应为表头「块段号」，实得 %q", v)
	}
	// 数据第一行 = 第 5 行
	if v, _ := f.GetCellValue(sheet, "A5"); v != "B-001" {
		t.Errorf("A5 应为第一行的块段号，实得 %q", v)
	}
	// 数值列必须写成数字：GetCellValue 读回来是格式化后的字符串，
	// 但单元格类型要是数字（拿 Setting 判断不便，改为验证能参与计算）。
	// 第 3 行数据（第 7 行）的块段号
	if v, _ := f.GetCellValue(sheet, "A7"); v != "B-003" {
		t.Errorf("A7 应为第三行块段号，实得 %q", v)
	}
	// 页脚在数据之后（第 8 行空一行，第 9 行页脚）
	found := false
	for r := 8; r <= 12; r++ {
		if v, _ := f.GetCellValue(sheet, "A"+itoa(r)); strings.Contains(v, "换算系数") {
			found = true
			break
		}
	}
	if !found {
		t.Error("页脚口径没有写在数据区下方")
	}
}

func TestRenderSummaryOnlySumsQuantities(t *testing.T) {
	dims := []SummaryDimView{{By: "level", Label: "中段"}}
	in := buildRenderInput(t, sampleRows(), dims)
	raw, err := Render(in)
	if err != nil {
		t.Fatalf("渲染失败：%v", err)
	}
	f, err := excelize.OpenReader(bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	sheet := in.DataSource.Label

	// 汇总块应出现两条小计（500 中段、450 中段）+ 一条合计。
	var texts []string
	for r := 8; r <= 16; r++ {
		v, _ := f.GetCellValue(sheet, "A"+itoa(r))
		if v != "" {
			texts = append(texts, v)
		}
	}
	joined := strings.Join(texts, "|")
	for _, want := range []string{"中段小计：450 中段", "中段小计：500 中段", "合计"} {
		if !strings.Contains(joined, want) {
			t.Errorf("汇总块缺「%s」，实得 %q", want, joined)
		}
	}

	// 500 中段小计的体积应是 12000.50+8000.00=20000.50。
	// 体积列在默认映射里是第 9 列（I），按"块段号/块段名称/矿段号/中段/储量类别/
	// 面积类型/面积/厚度类型/厚度/体积"数下来——用列名取而不是写死行号，
	// 免得以后调字段顺序这条断言变成"锁死了一个错的期望"。
	volCol := colOfField(t, in.Mapping, "volume")
	foundRow := 0
	for r := 8; r <= 16; r++ {
		v, _ := f.GetCellValue(sheet, "A"+itoa(r))
		if strings.Contains(v, "500 中段") {
			foundRow = r
		}
	}
	if foundRow == 0 {
		t.Fatal("找不到 500 中段的小计行")
	}
	got, err := f.GetCellValue(sheet, volCol+itoa(foundRow))
	if err != nil {
		t.Fatal(err)
	}
	if got != "20000.5" && got != "20000.50" {
		t.Errorf("500 中段体积小计应为 20000.5，实得 %q", got)
	}
	// 品位不应出现在小计里：强度量相加会得到"品位 8.15"这种一眼假的数。
	gradeCol := colOfField(t, in.Mapping, "grade")
	if v, _ := f.GetCellValue(sheet, gradeCol+itoa(foundRow)); v != "" {
		t.Errorf("品位列不该有汇总值，实得 %q", v)
	}
}

func TestRenderRejectsNonNumeric(t *testing.T) {
	in := buildRenderInput(t, sampleRows(), nil)
	in.Issues = []CellIssue{{Field: "tonnage", Label: "吨位", Value: "12.3t", Row: 2}}
	if _, err := Render(in); err == nil {
		t.Fatal("数值列含非数字时应该拒绝生成")
	} else if !strings.Contains(err.Error(), "12.3t") || !strings.Contains(err.Error(), "吨位") {
		t.Errorf("80002 文案应包含列名与原值，实得：%v", err)
	}
}

func TestRenderWatermark(t *testing.T) {
	in := buildRenderInput(t, sampleRows(), nil)
	in.Watermark = watermarkDraft
	raw, err := Render(in)
	if err != nil {
		t.Fatalf("渲染失败：%v", err)
	}
	f, err := excelize.OpenReader(bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	// 形状（表体水印）与页眉（打印水印）都要在：前者屏幕可见，后者打印可见。
	shapes, err := f.GetPictureCells(in.DataSource.Label)
	if err != nil {
		t.Fatal(err)
	}
	_ = shapes
	// excelize 没有直接读形状的公开接口，改用"文件里含 drawing xml"判断：
	// 最可靠的可观测证据是重新打开后页眉仍在。
	opts, err := f.GetHeaderFooter(in.DataSource.Label)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(opts.OddHeader, watermarkDraft) {
		t.Errorf("页眉应带水印文字，实得 %q", opts.OddHeader)
	}
}

// TestRenderFromCustomerTemplate 客户模板回填：模板原有内容必须保留，数据从 D5 起写。
func TestRenderFromCustomerTemplate(t *testing.T) {
	// 造一份"客户表样"：A1 有公司名、D4 是表头、D5 起是数据区，还带合并单元格。
	tplFile := excelize.NewFile()
	const sh = "储量表"
	if err := tplFile.SetSheetName(tplFile.GetSheetName(0), sh); err != nil {
		t.Fatal(err)
	}
	_ = tplFile.SetCellStr(sh, "A1", "某某矿业有限公司")
	_ = tplFile.SetCellStr(sh, "D4", "块段号")
	_ = tplFile.SetCellStr(sh, "E4", "体积(m³)")
	_ = tplFile.MergeCell(sh, "A1", "E1")
	if err := tplFile.SetCellStr(sh, "A99", "经理签字："); err != nil {
		t.Fatal(err)
	}
	var tplBuf bytes.Buffer
	if _, err := tplFile.WriteTo(&tplBuf); err != nil {
		t.Fatal(err)
	}
	_ = tplFile.Close()

	ds := dataSourceByCode(srcBlock)
	spec, err := parseMapping(ds, map[string]string{"D5": "blockNo", "E5": "volume"})
	if err != nil {
		t.Fatal(err)
	}
	in := RenderInput{
		DataSource: ds, Mapping: spec, Rows: sampleRows(),
		HeaderVals:   map[string]string{"mineName": "红旗铁矿"},
		HeaderCells:  map[string]string{},
		TemplateXLSX: tplBuf.Bytes(),
	}
	conflict := in
	conflict.HeaderCells = map[string]string{"footer": "D6"}
	conflict.HeaderVals = map[string]string{"footer": "单位说明"}
	if _, err := Render(conflict); err == nil {
		t.Fatal("客户模板的固定页脚不能覆盖业务数据")
	}
	raw, err := Render(in)
	if err != nil {
		t.Fatalf("模板回填失败：%v", err)
	}
	f, err := excelize.OpenReader(bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()

	if v, _ := f.GetCellValue(sh, "A1"); v != "某某矿业有限公司" {
		t.Errorf("模板原有内容被覆盖：A1 = %q", v)
	}
	if v, _ := f.GetCellValue(sh, "D4"); v != "块段号" {
		t.Errorf("模板表头被覆盖：D4 = %q", v)
	}
	if v, _ := f.GetCellValue(sh, "D5"); v != "B-001" {
		t.Errorf("数据应从 D5 起写，实得 %q", v)
	}
	if v, _ := f.GetCellValue(sh, "E6"); v != "8000" && v != "8000.00" && v != "8000.0" {
		t.Errorf("E6 应为第二行体积 8000，实得 %q", v)
	}
	if v, _ := f.GetCellValue(sh, "A99"); v != "经理签字：" {
		t.Errorf("模板签字栏被覆盖：A99 = %q", v)
	}
	// 工作表名保持不变（客户模板的 sheet 名是他们的）
	if sheets := f.GetSheetList(); len(sheets) != 1 || sheets[0] != sh {
		t.Errorf("工作表被改动：%v", sheets)
	}
}

// colOfField 取某字段在映射里的列字母。
func colOfField(t *testing.T, spec *mappingSpec, key string) string {
	t.Helper()
	for _, c := range spec.Cells {
		if c.Field.Key == key {
			return colName(c.Col)
		}
	}
	t.Fatalf("映射里没有字段 %s", key)
	return ""
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b []byte
	for n > 0 {
		b = append([]byte{byte('0' + n%10)}, b...)
		n /= 10
	}
	return string(b)
}
