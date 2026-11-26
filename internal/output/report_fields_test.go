// report_fields_test.go 字段字典与列映射解析的单元测试。
//
// 这一层全是纯函数，测起来便宜；而它们错了的后果很贵：
// 一个列映射解析错位，客户拿到的表"块段号"列是吨位，且能正常打开、能正常打印。
package output

import (
	"strings"
	"testing"
)

func TestSplitCell(t *testing.T) {
	cases := []struct {
		in       string
		col, row int
	}{
		{"A1", 1, 1},
		{"D5", 4, 5},
		{"Z1", 26, 1},
		{"AA1", 27, 1},
		{" ab12 ", 28, 12},
	}
	for _, c := range cases {
		col, row, err := splitCell(c.in)
		if err != nil {
			t.Fatalf("splitCell(%q) 报错：%v", c.in, err)
		}
		if col != c.col || row != c.row {
			t.Errorf("splitCell(%q) = (%d,%d)，期望 (%d,%d)", c.in, col, row, c.col, c.row)
		}
	}
	for _, bad := range []string{"", "5", "D", "D0", "$D$5", "第5行", "D5x"} {
		if _, _, err := splitCell(bad); err == nil {
			t.Errorf("splitCell(%q) 应该报错（这不是合法的 A1 引用）", bad)
		}
	}
}

func TestCellNameRoundTrip(t *testing.T) {
	for _, c := range [][2]int{{1, 1}, {4, 5}, {26, 2}, {27, 3}, {52, 9}, {703, 100}} {
		addr := cellName(c[0], c[1])
		col, row, err := splitCell(addr)
		if err != nil {
			t.Fatalf("cellName(%d,%d)=%q 解析失败：%v", c[0], c[1], addr, err)
		}
		if col != c[0] || row != c[1] {
			t.Errorf("cellName(%d,%d)=%q 回转成 (%d,%d)", c[0], c[1], addr, col, row)
		}
	}
}

func TestParseMapping(t *testing.T) {
	ds := dataSourceByCode(srcBlock)
	if ds == nil {
		t.Fatal("block 数据源不见了")
	}
	// 正常：行起点取最小行号，列按升序。
	spec, err := parseMapping(ds, map[string]string{
		"E5": "volume", "D5": "blockNo", "F5": "tonnage",
	})
	if err != nil {
		t.Fatalf("parseMapping 报错：%v", err)
	}
	if spec.RowStart != 5 {
		t.Errorf("行起点应为 5，实得 %d", spec.RowStart)
	}
	if len(spec.Cells) != 3 || spec.Cells[0].Col != 4 || spec.Cells[2].Col != 6 {
		t.Errorf("列顺序不对：%+v", spec.Cells)
	}

	// 同一列映射两次：必须报错，否则后写的静默覆盖前一个。
	if _, err := parseMapping(ds, map[string]string{"D5": "blockNo", "D6": "volume"}); err == nil {
		t.Error("同一列映射两个字段应该报错")
	}
	// 字段不属于该数据源。
	if _, err := parseMapping(ds, map[string]string{"D5": "holeNo"}); err == nil {
		t.Error("block 模板映射到 segment 的字段应该报错")
	}
	// 空映射合法（= 没有列映射，由上层报缺必需列）。
	if spec, err := parseMapping(ds, nil); err != nil || len(spec.Cells) != 0 {
		t.Errorf("空映射应返回空 spec，实得 %+v / %v", spec, err)
	}
}

func TestMissingRequired(t *testing.T) {
	ds := dataSourceByCode(srcBlock)
	// 只映射了块段号与体积：缺吨位、品位、金属量。
	spec, err := parseMapping(ds, map[string]string{"D5": "blockNo", "E5": "volume"})
	if err != nil {
		t.Fatal(err)
	}
	miss := ds.missingRequired(spec)
	labels := missingRequiredLabels(miss)
	for _, want := range []string{"吨位", "品位", "金属量"} {
		if !strings.Contains(labels, want) {
			t.Errorf("缺项应包含「%s」，实得「%s」", want, labels)
		}
	}
	if strings.Contains(labels, "块段号") || strings.Contains(labels, "体积") {
		t.Errorf("已映射的列不该出现在缺项里：%s", labels)
	}
}

func TestDefaultMappingCoversAllFields(t *testing.T) {
	for i := range dataSources {
		ds := &dataSources[i]
		m, rowStart, err := defaultMapping(ds)
		if err != nil {
			t.Fatalf("%s 生成默认映射失败：%v", ds.Code, err)
		}
		if rowStart != 5 {
			t.Errorf("%s 内置映射行起点应为 5，实得 %d", ds.Code, rowStart)
		}
		if len(m) != len(ds.Fields) {
			t.Errorf("%s 默认映射列数 %d ≠ 字段数 %d", ds.Code, len(m), len(ds.Fields))
		}
		spec, err := parseMapping(ds, m)
		if err != nil {
			t.Fatalf("%s 默认映射解析失败：%v", ds.Code, err)
		}
		if miss := ds.missingRequired(spec); len(miss) > 0 {
			t.Errorf("%s 默认映射竟然缺必需列：%s", ds.Code, missingRequiredLabels(miss))
		}
	}
}

func TestFmtNumKeepsGarbage(t *testing.T) {
	// 正常值按小数位规整
	if got := fmtNum("12450.123456", 2); got != "12450.12" {
		t.Errorf("fmtNum 应为 12450.12，实得 %q", got)
	}
	// 非数字原样返回：80002 的报错文案要引用它，返回 "0" 就变成"系统在编数"。
	if got := fmtNum("12.3t", 2); got != "12.3t" {
		t.Errorf("非数字应原样返回，实得 %q", got)
	}
	if got := fmtNum("<0.05", 2); got != "<0.05" {
		t.Errorf("区间值应原样返回，实得 %q", got)
	}
	if got := fmtNum("", 2); got != "" {
		t.Errorf("空值应为空串，实得 %q", got)
	}
}

func TestPickElement(t *testing.T) {
	if got := pickElement("Cu", []string{`{"Au":1.2,"Cu":0.3}`}); got != "Cu" {
		t.Errorf("显式指定应原样返回，实得 %q", got)
	}
	// 缺省取字典序最小：Cu < Pb < Zn，与 jsonb 的物理顺序无关。
	if got := pickElement("", []string{`{"Zn":1,"Pb":2,"Cu":3}`}); got != "Cu" {
		t.Errorf("缺省应取字典序最小键 Cu，实得 %q", got)
	}
	if got := pickElement("", nil); got != "" {
		t.Errorf("无数据时应返回空，实得 %q", got)
	}
}
