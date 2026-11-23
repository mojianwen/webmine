package surface

import (
	"strings"
	"testing"
)

func TestParseCASS(t *testing.T) {
	data := []byte("# CASS 导出\r\n" +
		"1,F1,100.5,200.5,101.2\r\n" +
		"2,F2,110.5,200.5,102.2\r\n" +
		"坏行\r\n")
	res, err := ParseCASS(data)
	if err != nil {
		t.Fatalf("解析失败：%v", err)
	}
	if len(res.Points) != 2 || res.Skipped != 1 {
		t.Fatalf("点数/跳行不对：%d/%d", len(res.Points), res.Skipped)
	}
	p := res.Points[0]
	if p.No != "1" || p.Code != "F1" || p.E != 100.5 || p.N != 200.5 || p.Z != 101.2 {
		t.Fatalf("首点解析不对：%+v", p)
	}
}

func TestParseRejectsNonUTF8(t *testing.T) {
	// 模拟 GBK 编码的"点号"：0xB5 0xE3 0xBA 0xC5
	data := []byte{0xB5, 0xE3, 0xBA, 0xC5, ',', '1', ',', '2', ',', '3', ',', '4', '\n'}
	_, err := ParseCASS(data)
	if err == nil || !strings.Contains(err.Error(), "UTF-8") {
		t.Fatalf("非 UTF-8 文件应给出明确提示，实得 %v", err)
	}
}

func TestParseCSVAutoHeader(t *testing.T) {
	data := []byte("\xEF\xBB\xBF点号,编码,东坐标,北坐标,高程\n" +
		"P1,,100,200,10\n" +
		"P2,,110,200,11\n" +
		"\n" + // 空行忽略
		"P3,,\n") // 字段不足，计为跳过
	res, err := ParseCSV(data, nil)
	if err != nil {
		t.Fatalf("解析失败：%v", err)
	}
	if len(res.Points) != 2 || res.Skipped != 1 {
		t.Fatalf("点数/跳行不对：%d/%d", len(res.Points), res.Skipped)
	}
	if res.Points[1].E != 110 || res.Points[1].N != 200 {
		t.Fatalf("列映射不对：%+v", res.Points[1])
	}
}

func TestParseCSVAmbiguousXYRequiresMapping(t *testing.T) {
	data := []byte("点号,X,Y,Z\nP1,100,200,10\n")
	_, err := ParseCSV(data, nil)
	if err == nil {
		t.Fatal("X/Y 表头不应自动猜轴向")
	}
	if !strings.Contains(err.Error(), "mapping") {
		t.Fatalf("错误信息应引导显式映射，实得 %v", err)
	}
}

func TestParseCSVExplicitMapping(t *testing.T) {
	// 这张表是 CAD 习惯：X=东坐标，Y=北坐标
	data := []byte("点号,X,Y,Z\nP1,100,200,10\n")
	res, err := ParseCSV(data, &ColumnMapping{No: "点号", E: "X", N: "Y", Z: "Z"})
	if err != nil {
		t.Fatalf("显式映射应通过：%v", err)
	}
	if res.Points[0].E != 100 || res.Points[0].N != 200 || res.Points[0].Z != 10 {
		t.Fatalf("映射结果不对：%+v", res.Points[0])
	}

	// 映射里写了表头不存在的列 → 报错并列出实际表头
	if _, err := ParseCSV(data, &ColumnMapping{No: "点号", E: "东", N: "北", Z: "Z"}); err == nil {
		t.Fatal("映射列不存在应报错")
	}
}

func TestParseCSVRejectsNaN(t *testing.T) {
	data := []byte("点号,东坐标,北坐标,高程\nP1,100,200,NaN\n")
	if _, err := ParseCSV(data, nil); err == nil {
		t.Fatal("NaN 高程应报错")
	}
}

func TestParseEmptyFile(t *testing.T) {
	if _, err := ParseCSV(nil, nil); err == nil {
		t.Fatal("空文件应报错")
	}
	if _, err := ParseCASS([]byte(" \n\n")); err == nil {
		t.Fatal("全空行应报错")
	}
}

func TestNormalizeHeader(t *testing.T) {
	cases := map[string]string{
		`"东坐标"`:    "东坐标",
		"\uFEFF高程": "高程",
		" East_N ": "eastn",
		"E":        "e",
	}
	for in, want := range cases {
		if got := normalizeHeader(in); got != want {
			t.Errorf("normalizeHeader(%q)=%q，期望 %q", in, got, want)
		}
	}
}
