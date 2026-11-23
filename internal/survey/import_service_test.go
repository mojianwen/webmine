package survey

import (
	"strings"
	"testing"
)

// TestParseOffsetCSVHeader 中文表头的支距表（现场最常见的导出形态）。
func TestParseOffsetCSVHeader(t *testing.T) {
	csv := "\ufeff站序,步距,左距,右距,上高,下高\n" +
		"1,5.0,1.2,1.2,1.4,1.0\n" +
		"2,10.0,1.25,1.15,1.4,1.05\n"
	rows, err := parseOffsetCSV([]byte(csv), 0)
	if err != nil {
		t.Fatalf("解析失败：%v", err)
	}
	if len(rows) != 2 {
		t.Fatalf("行数 = %d，期望 2", len(rows))
	}
	r := rows[0]
	if r.line != 2 {
		t.Errorf("首条数据的行号 = %d，期望 2（含表头）", r.line)
	}
	if r.req.StationSeq != 1 || r.req.StepDist != 5 || r.req.LeftDist != 1.2 ||
		r.req.UpHeight != 1.4 || r.req.DownHeight != 1.0 {
		t.Errorf("首行解析结果不对：%+v", r.req)
	}
}

// TestParseOffsetCSVNoHeader 无表头时按固定列序读（另一半现场表的形态）。
func TestParseOffsetCSVNoHeader(t *testing.T) {
	csv := "1,5.0,1.2,1.2,1.4,1.0\n2,10.0,1.2,1.2,1.4,1.0\n"
	rows, err := parseOffsetCSV([]byte(csv), 0)
	if err != nil {
		t.Fatalf("解析失败：%v", err)
	}
	if len(rows) != 2 {
		t.Fatalf("行数 = %d，期望 2（首行应被当成数据）", len(rows))
	}
	if rows[0].req.StationSeq != 1 || rows[0].req.DownHeight != 1.0 {
		t.Errorf("无表头首行解析不对：%+v", rows[0].req)
	}
}

// TestParseOffsetCSVTab 制表符分隔（从 Excel 直接复制粘贴的形态）。
func TestParseOffsetCSVTab(t *testing.T) {
	csv := "站序\t步距\t左距\t右距\t上高\t下高\n1\t5.0\t1.2\t1.2\t1.4\t1.0\n"
	rows, err := parseOffsetCSV([]byte(csv), 0)
	if err != nil {
		t.Fatalf("解析失败：%v", err)
	}
	if len(rows) != 1 || rows[0].req.StepDist != 5 {
		t.Fatalf("制表符解析不对：%+v", rows)
	}
}

// TestParseOffsetCSVBadRow 单行缺列只算这一行失败，不整批中断。
func TestParseOffsetCSVBadRow(t *testing.T) {
	csv := "站序,步距,左距,右距,上高,下高\n" +
		"1,5.0,1.2,1.2,1.4,1.0\n" +
		"2,10.0,abc,1.2,1.4,1.0\n" +
		"3,15.0,1.2,1.2,1.4,1.0\n"
	rows, err := parseOffsetCSV([]byte(csv), 0)
	if err != nil {
		t.Fatalf("解析失败：%v", err)
	}
	if len(rows) != 3 {
		t.Fatalf("行数 = %d，期望 3（坏行也要占位，便于报行号）", len(rows))
	}
	if rows[1].err == "" {
		t.Error("第 3 行左距为 abc，应带解析错误")
	}
	if !strings.Contains(rows[1].err, "左距") {
		t.Errorf("错误文案应指出是左距：%q", rows[1].err)
	}
	if rows[2].err != "" {
		t.Errorf("第 4 行正常，不该带错误：%q", rows[2].err)
	}
}

// TestParseOffsetCSVEmpty 空文件与只有表头。
func TestParseOffsetCSVEmpty(t *testing.T) {
	if _, err := parseOffsetCSV([]byte("   \n"), 0); err == nil {
		t.Error("空文件应报错")
	}
	rows, err := parseOffsetCSV([]byte("站序,步距,左距,右距,上高,下高\n"), 0)
	if err != nil {
		t.Fatalf("只有表头不该在解析层报错：%v", err)
	}
	if len(rows) != 0 {
		t.Errorf("只有表头时应为 0 行，实得 %d", len(rows))
	}
}

// TestParseOffsetCSVRowLimit 行数上限（超过就整批拒绝，不截断——截断会静默少算）。
func TestParseOffsetCSVRowLimit(t *testing.T) {
	var b strings.Builder
	b.WriteString("站序,步距,左距,右距,上高,下高\n")
	for i := 1; i <= 5; i++ {
		b.WriteString("1,5.0,1.2,1.2,1.4,1.0\n")
	}
	if _, err := parseOffsetCSV([]byte(b.String()), 3); err == nil {
		t.Error("超过行数上限应报错")
	}
}
