// import_excel_test.go 解析层与映射对齐的单测。
//
// 覆盖的都是「静默出错」的高危点：
//   - 表头不在第一行（现场导出带标题行）→ 找不到表头就整列丢失；
//   - 重复列名 → map 键互相覆盖；
//   - 映射里的源列名与实际表头有空格/大小写差异 → 该列永远读不到值；
//   - 品位列被当成普通字段 → 多个元素只剩一个。
package geo

import (
	"bytes"
	"testing"

	"github.com/xuri/excelize/v2"
)

type testSheet struct {
	name string
	rows [][]any
}

// buildTestWorkbook 用 excelize 造一个多页签 xlsx。
func buildTestWorkbook(t *testing.T, sheets []testSheet) []byte {
	t.Helper()
	f := excelize.NewFile()
	defer f.Close()

	if len(sheets) == 0 {
		t.Fatal("至少需要一个页签")
	}
	if sheets[0].name != "Sheet1" {
		if err := f.SetSheetName("Sheet1", sheets[0].name); err != nil {
			t.Fatalf("重命名首个页签失败：%v", err)
		}
	}
	for i, s := range sheets {
		if i > 0 {
			if _, err := f.NewSheet(s.name); err != nil {
				t.Fatalf("新建页签 %s 失败：%v", s.name, err)
			}
		}
		for r, row := range s.rows {
			cell, _ := excelize.CoordinatesToCellName(1, r+1)
			if err := f.SetSheetRow(s.name, cell, &row); err != nil {
				t.Fatalf("写 %s 第 %d 行失败：%v", s.name, r+1, err)
			}
		}
	}
	var buf bytes.Buffer
	if err := f.Write(&buf); err != nil {
		t.Fatalf("序列化 xlsx 失败：%v", err)
	}
	return buf.Bytes()
}

func TestParseExcelMultiSheet(t *testing.T) {
	data := buildTestWorkbook(t, []testSheet{
		{name: "定位表", rows: [][]any{
			{"某某铁矿钻孔数据"}, // 标题行：只有一列，应被跳过
			{"工程号", "开孔坐标E", "开孔坐标N", "开孔坐标R", "最大孔深", "轨迹类型"},
			{"ZK1", 2490.16, 5037.93, 304, 262.261, "曲"},
		}},
		{name: "测斜表", rows: [][]any{
			{"工程号", "深度", "方位角", "倾角"},
			{"ZK1", 0, 131.29, -86.4},
			{"ZK1", 91.3, 125.33, -80.7},
		}},
		{name: "空页签", rows: [][]any{
			{"只有一列"},
		}},
	})

	parsed, err := ParseExcel(data)
	if err != nil {
		t.Fatalf("ParseExcel 失败：%v", err)
	}
	// 空页签没有有效表头，应被过滤；剩下两个
	if len(parsed.Sheets) != 2 {
		t.Fatalf("应解析出 2 个有效页签，实得 %d", len(parsed.Sheets))
	}

	loc := parsed.Sheets[0]
	if loc.Name != "定位表" {
		t.Fatalf("首个页签应为定位表，实得 %q", loc.Name)
	}
	// 标题行被跳过，表头在第 2 行
	if loc.HeaderRow != 2 {
		t.Fatalf("表头应在第 2 行，实得 %d", loc.HeaderRow)
	}
	if len(loc.Headers) != 6 {
		t.Fatalf("表头应有 6 列，实得 %v", loc.Headers)
	}
	if len(loc.Rows) != 1 {
		t.Fatalf("应有 1 行数据，实得 %d", len(loc.Rows))
	}
	// 行号必须是 Excel 里的真实行号（含表头偏移），错误提示才对得上
	if loc.Rows[0].No != 3 {
		t.Fatalf("数据行号应为 3，实得 %d", loc.Rows[0].No)
	}
	if loc.Rows[0].Cells["轨迹类型"] != "曲" {
		t.Fatalf("单元格取值错误：%q", loc.Rows[0].Cells["轨迹类型"])
	}

	survey := parsed.Sheets[1]
	if len(survey.Rows) != 2 {
		t.Fatalf("测斜表应有 2 行，实得 %d", len(survey.Rows))
	}
}

func TestParseExcelDedupHeaders(t *testing.T) {
	data := buildTestWorkbook(t, []testSheet{
		{name: "S", rows: [][]any{
			{"孔号", "品位", "品位", "  "}, // 重名列 + 空列
			{"ZK1", 1.0, 2.0, "x"},
		}},
	})
	parsed, err := ParseExcel(data)
	if err != nil {
		t.Fatalf("ParseExcel 失败：%v", err)
	}
	headers := parsed.Sheets[0].Headers
	// 空表头列被跳过；第三个「品位」加 _2 后缀
	if len(headers) != 3 {
		t.Fatalf("应保留 3 列，实得 %v", headers)
	}
	if headers[2] != "品位_2" {
		t.Fatalf("重复列名应加 _2 后缀，实得 %q", headers[2])
	}
}

func TestParseExcelRejectsNonOOXML(t *testing.T) {
	// 老 .xls（OLE2 文件头）要给出「另存为 .xlsx」这种能照做的提示，
	// 而不是 excelize 那句「可能已加密或损坏」
	ole2 := []byte{0xD0, 0xCF, 0x11, 0xE0, 0xA1, 0xB1, 0x1A, 0xE1, 0x00, 0x00}
	_, err := ParseExcel(ole2)
	if err == nil {
		t.Fatal("老 .xls 格式应报错")
	}
	if !bytes.Contains([]byte(err.Error()), []byte("另存为")) {
		t.Errorf("老 .xls 的提示应引导用户另存为 .xlsx，实得：%v", err)
	}

	if _, err := ParseExcel([]byte("not an excel file")); err == nil {
		t.Fatal("非 Excel 内容应报错")
	}
	if _, err := ParseExcel(nil); err == nil {
		t.Fatal("空文件应报错")
	}
}

func TestResolveMappingToleratesHeaderNoise(t *testing.T) {
	headers := []string{" 工程号 ", "开孔坐标 E", "tfe"}
	mapping := map[string]string{
		"工程号":   "hole_no",   // 表头带空格，仍应命中
		"开孔坐标E": "collar_e",  // 表头带空格，仍应命中
		"TFe":   "grade:TFe", // 大小写不同，仍应命中
	}
	resolved, missing := ResolveMapping(headers, mapping)
	if len(missing) != 0 {
		t.Fatalf("不应有未命中的源列，实得 %v", missing)
	}
	// 命中后应回填成「实际表头名 -> 标准字段」
	if resolved[" 工程号 "] != "hole_no" {
		t.Fatalf("应对齐到实际表头，实得 %v", resolved)
	}
	if resolved["tfe"] != "grade:TFe" {
		t.Fatalf("元素列应按实际表头对齐，实得 %v", resolved)
	}
}

func TestResolveMappingReportsMissingColumns(t *testing.T) {
	// 用户把「工程号」写成「工程编号」：必须明确说列不存在，
	// 而不是只报「缺少必填字段 hole_no」（那会让人以为是映射值填错）
	_, missing := ResolveMapping([]string{"工程号", "孔深"}, map[string]string{"工程编号": "hole_no"})
	if len(missing) != 1 || missing[0] != "工程编号" {
		t.Fatalf("应报告「工程编号」不存在，实得 %v", missing)
	}
}

func TestApplyMappingSkipsGradeColumns(t *testing.T) {
	row := map[string]string{"工程号": "ZK1", "TFe": "30.5"}
	got := ApplyMapping(row, map[string]string{
		"工程号": "hole_no",
		"TFe": "grade:TFe", // 品位列由 BuildMappingPlan 单独处理
	})
	if got["hole_no"] != "ZK1" {
		t.Fatalf("hole_no 应取到值，实得 %v", got)
	}
	if len(got) != 1 {
		t.Fatalf("品位列不应进入普通字段映射，实得 %v", got)
	}
}

func TestSheetByName(t *testing.T) {
	res := &ExcelParseResult{Sheets: []ExcelSheet{
		{Name: "定位表"}, {Name: "测斜表"}, {Name: "化验表"},
	}}
	sh, err := SheetByName(res, "测斜表")
	if err != nil || sh.Name != "测斜表" {
		t.Fatalf("按名字取页签失败：%v / %v", sh, err)
	}
	// 空名字取第一个
	sh, err = SheetByName(res, "")
	if err != nil || sh.Name != "定位表" {
		t.Fatalf("空名字应取第一个页签，实得 %v / %v", sh, err)
	}
	// 名字不存在：错误里要列出实际页签，方便用户改
	_, err = SheetByName(res, "样品表")
	if err == nil {
		t.Fatal("不存在的页签应报错")
	}
	if !bytes.Contains([]byte(err.Error()), []byte("定位表")) {
		t.Fatalf("错误提示应列出实际页签名，实得 %v", err)
	}
}

func TestAutoMappingUsesBuiltinAliases(t *testing.T) {
	headers := []string{"工程号", "开孔坐标E", "开孔坐标N", "开孔坐标R", "最大孔深", "轨迹类型"}
	m := AutoMapping("collar", headers)
	want := map[string]string{
		"工程号": "hole_no", "开孔坐标E": "collar_e", "开孔坐标N": "collar_n",
		"开孔坐标R": "collar_z", "最大孔深": "depth_max", "轨迹类型": "trajectory_method",
	}
	for h, std := range want {
		if m[h] != std {
			t.Errorf("自动映射 %q 应为 %q，实得 %q", h, std, m[h])
		}
	}

	// 化验表：元素列自动识别成品位列，样长等无关列不映射
	sm := AutoMapping("sample", []string{"工程号", "从", "至", "样长", "TFe", "Au"})
	if sm["TFe"] != "grade:TFe" || sm["Au"] != "grade:Au" {
		t.Errorf("元素列应识别为品位列，实得 %v", sm)
	}
	if _, ok := sm["样长"]; ok {
		t.Errorf("样长是生成列，不应被映射，实得 %v", sm)
	}
}
