package geo

import (
	"testing"
)

// ===== Excel 解析纯函数 =====

func TestApplyMapping(t *testing.T) {
	row := map[string]string{"钻孔号": "ZK001", "东坐标": "123.4", "北坐标": "456.7", "备注": "忽略我"}
	mapping := map[string]string{"钻孔号": "hole_no", "东坐标": "collar_e", "北坐标": "collar_n"}

	got := ApplyMapping(row, mapping)
	if got["hole_no"] != "ZK001" {
		t.Errorf("hole_no = %q，期望 ZK001", got["hole_no"])
	}
	if got["collar_e"] != "123.4" {
		t.Errorf("collar_e = %q，期望 123.4", got["collar_e"])
	}
	if _, ok := got["备注"]; ok {
		t.Errorf("未映射的源列「备注」不应出现在结果里")
	}
	// 映射里指向空标准字段的项应被跳过
	mapping["备注"] = ""
	got2 := ApplyMapping(row, mapping)
	if _, ok := got2[""]; ok {
		t.Errorf("空标准字段不应产生键")
	}
}

func TestMissingRequiredFields(t *testing.T) {
	mapping := map[string]string{"孔号": "hole_no", "东": "collar_e"}
	missing := MissingRequiredFields(mapping, RequiredCollarFields)
	// collar_e 有，但 collar_n / collar_z / depth_max 缺
	if len(missing) != 3 {
		t.Fatalf("期望缺 3 个必填字段，实际 %d：%v", len(missing), missing)
	}
	for _, want := range []string{"collar_n", "collar_z", "depth_max"} {
		if !contains(missing, want) {
			t.Errorf("缺失列表应包含 %s，实际 %v", want, missing)
		}
	}
}

func TestRequiredFieldsForTable(t *testing.T) {
	if len(RequiredFieldsForTable("collar")) != 5 {
		t.Errorf("collar 必填字段应为 5 个")
	}
	if len(RequiredFieldsForTable("survey")) != 4 {
		t.Errorf("survey 必填字段应为 4 个")
	}
	// sample_no 可自动生成（孔号_自深_至深），必填只剩孔号与区间两端
	if len(RequiredFieldsForTable("sample")) != 3 {
		t.Errorf("sample 必填字段应为 3 个，实际 %v", RequiredFieldsForTable("sample"))
	}
	if len(RequiredFieldsForTable("lithology")) != 3 {
		t.Errorf("lithology 必填字段应为 3 个，实际 %v", RequiredFieldsForTable("lithology"))
	}
	if len(RequiredFieldsForTable("density")) != 1 {
		t.Errorf("density 必填字段应为 1 个（体重值），实际 %v", RequiredFieldsForTable("density"))
	}
	if len(RequiredFieldsForTable("check")) != 4 {
		t.Errorf("check 必填字段应为 4 个，实际 %v", RequiredFieldsForTable("check"))
	}
	if RequiredFieldsForTable("composite") != nil {
		t.Errorf("composite 是组合计算的产物，不接受直接导入，应返回 nil")
	}
}

// ===== CASS 点位解析 =====

func TestParseCass(t *testing.T) {
	data := []byte("1,,3821000.123,512345.678,123.45\n2,DLDW,3821001.0,512346.0,124.0\n\n# 注释行\n")
	res, err := ParseCass(data)
	if err != nil {
		t.Fatalf("ParseCass 失败：%v", err)
	}
	if len(res.Points) != 2 {
		t.Fatalf("期望 2 个点位，实际 %d", len(res.Points))
	}
	// CASS 约定：第3列 Y（北）、第4列 X（东）→ N=3821000.123, E=512345.678
	p0 := res.Points[0]
	if p0.Code != "1" || p0.N != 3821000.123 || p0.E != 512345.678 || p0.Z != 123.45 {
		t.Errorf("点位0 解析错误：%+v", p0)
	}
	p1 := res.Points[1]
	if p1.Field != "DLDW" {
		t.Errorf("点位1 特征编码应为 DLDW，实际 %q", p1.Field)
	}
}

func TestCassDeclaredCoordinates(test *testing.T) {
	for _, text := range []string{"点号,编码,E,N,Z\nP1,,512345,3821000,100", "点号,编码,N,E,Z\nP1,,3821000,512345,100"} {
		parsed, err := ParseCass([]byte(text))
		if err != nil {
			test.Fatal(err)
		}
		rows := cassToRows(parsed)
		if len(rows) != 1 || parsed.Points[0].E != 512345 || parsed.Points[0].N != 3821000 {
			test.Fatalf("coordinates: %+v", rows)
		}
	}
}

func TestGradeHeaderUnit(test *testing.T) {
	for header, expected := range map[string]string{"Au(g/t)": "grade:Au@g/t", "Cu（%）": "grade:Cu@%", "Ag[ppm]": "grade:Ag@ppm"} {
		if got := AutoMapping("sample", []string{header})[header]; got != expected {
			test.Errorf("%s: got %q want %q", header, got, expected)
		}
	}
}

func TestParseCassEmpty(t *testing.T) {
	if _, err := ParseCass([]byte("")); err == nil {
		t.Errorf("空文件应报错")
	}
	if _, err := ParseCass([]byte("# 只有注释\n// 和空行\n")); err == nil {
		t.Errorf("无有效点位应报错")
	}
}

// ===== DXF 解析 =====

func TestParseDXFPoints(t *testing.T) {
	dxf := `0
SECTION
0
ENTITIES
0
POINT
8
HOLE
10
123.5
20
456.5
30
78.0
0
POINT
8
HOLE
10
200.0
20
300.0
30
0.0
0
ENDSEC
0
EOF
`
	res, err := ParseDXF([]byte(dxf))
	if err != nil {
		t.Fatalf("ParseDXF 失败：%v", err)
	}
	if len(res.Points) != 2 {
		t.Fatalf("期望 2 个点，实际 %d", len(res.Points))
	}
	if res.Points[0].X != 123.5 || res.Points[0].Y != 456.5 || res.Points[0].Z != 78.0 {
		t.Errorf("点0 坐标错误：%+v", res.Points[0])
	}
	if res.Points[0].Layer != "HOLE" {
		t.Errorf("点0 图层应为 HOLE，实际 %q", res.Points[0].Layer)
	}
}

func TestParseDXFBinaryRejected(t *testing.T) {
	binary := make([]byte, 24)
	copy(binary, "AutoCAD Binary DXF")
	if _, err := ParseDXF(binary); err == nil {
		t.Errorf("二进制 DXF 应报错提示转 ASCII")
	}
}

func TestParseDXFNoEntity(t *testing.T) {
	dxf := "0\nSECTION\n0\nENDSEC\n0\nEOF\n"
	if _, err := ParseDXF([]byte(dxf)); err == nil {
		t.Errorf("无 POINT/LINE 图元应报错")
	}
}

func contains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}
