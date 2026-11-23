// import_value_test.go 单元格文本转换与归一化的表驱动单测。
//
// 这一层的价值全在"边界"，所以测试也按边界组织：全角、千分位、单位后缀、
// 日期序列号、现场枚举写法（曲/直）、空值与非法值必须能区分开。
package geo

import (
	"strings"
	"testing"
)

func TestParseNumberText(t *testing.T) {
	cases := []struct {
		name    string
		in      string
		want    float64
		wantErr bool
	}{
		{name: "纯数字", in: "123.45", want: 123.45},
		{name: "整数", in: "262", want: 262},
		{name: "负倾角", in: "-86.4", want: -86.4},
		{name: "带单位m", in: "120.5m", want: 120.5},
		{name: "带单位米", in: "120.5 米", want: 120.5},
		{name: "带度数符号", in: "45°", want: 45},
		{name: "千分位", in: "1,234.5", want: 1234.5},
		{name: "全角数字", in: "１２３.５", want: 123.5},
		{name: "科学计数法", in: "1.2E3", want: 1200},
		{name: "百分号", in: "3.2%", want: 3.2},
		{name: "全角空格包裹", in: "\u300088.0\u3000", want: 88},
		{name: "零宽字符", in: "9\u200b1.5", want: 91.5},
		{name: "空串", in: "", wantErr: true},
		{name: "只有空白", in: "   ", wantErr: true},
		{name: "中文前缀", in: "约120", wantErr: true},
		{name: "乱码", in: "abc", wantErr: true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, err := parseNumberText(c.in)
			if c.wantErr {
				if err == nil {
					t.Fatalf("期望报错，实得 %v", got)
				}
				return
			}
			if err != nil {
				t.Fatalf("解析 %q 失败：%v", c.in, err)
			}
			if got != c.want {
				t.Fatalf("解析 %q = %v，期望 %v", c.in, got, c.want)
			}
		})
	}
}

func TestParseDateText(t *testing.T) {
	cases := []struct {
		in   string
		want string // 2006-01-02 格式，空表示 nil
		err  bool
	}{
		{in: "2020-01-02", want: "2020-01-02"},
		{in: "2020/1/2", want: "2020-01-02"},
		{in: "2020.1.2", want: "2020-01-02"},
		{in: "20200102", want: "2020-01-02"},
		{in: "2020年1月2日", want: "2020-01-02"},
		{in: "43831", want: "2020-01-01"}, // Excel 日期序列号
		{in: "", want: ""},
		{in: "不是日期", err: true},
	}
	for _, c := range cases {
		got, err := parseDateText(c.in)
		if c.err {
			if err == nil {
				t.Fatalf("解析 %q 应报错", c.in)
			}
			continue
		}
		if err != nil {
			t.Fatalf("解析 %q 失败：%v", c.in, err)
		}
		if c.want == "" {
			if got != nil {
				t.Fatalf("空值应返回 nil，实得 %v", got)
			}
			continue
		}
		if got == nil || got.Format("2006-01-02") != c.want {
			t.Fatalf("解析 %q = %v，期望 %s", c.in, got, c.want)
		}
	}
}

func TestNormalizeTrajectory(t *testing.T) {
	cases := []struct {
		in      string
		want    string
		wantErr bool
	}{
		{in: "", want: "min_curvature"},  // 空取数据库默认
		{in: "曲", want: "min_curvature"}, // 3DMine 写法
		{in: "直", want: "linear"},
		{in: "曲线", want: "min_curvature"},
		{in: "最小曲率法", want: "min_curvature"},
		{in: "tangent", want: "tangent"},
		{in: "正切法", want: "tangent"},
		{in: "折线", wantErr: true}, // 不认识的必须报错，不能原样写库撞 CHECK
	}
	for _, c := range cases {
		got, err := normalizeTrajectory(c.in)
		if c.wantErr {
			if err == nil {
				t.Fatalf("%q 应报错，实得 %q", c.in, got)
			}
			continue
		}
		if err != nil {
			t.Fatalf("%q 归一化失败：%v", c.in, err)
		}
		if got != c.want {
			t.Fatalf("%q = %q，期望 %q", c.in, got, c.want)
		}
	}
}

func TestNormalizeCheckType(t *testing.T) {
	for in, want := range map[string]string{"内检": "internal", "外": "external", "internal": "internal", "外部检查": "external"} {
		got, err := normalizeCheckType(in)
		if err != nil {
			t.Fatalf("%q 应可识别：%v", in, err)
		}
		if got != want {
			t.Fatalf("%q = %q，期望 %q", in, got, want)
		}
	}
	if _, err := normalizeCheckType("抽检"); err == nil {
		t.Errorf("无法识别的检查类型应报错")
	}
	if _, err := normalizeCheckType(""); err == nil {
		t.Errorf("空检查类型应报错")
	}
}

func TestHeaderKey(t *testing.T) {
	// 同一列的不同写法必须归一到同一个键，否则映射会静默丢列
	same := []string{"工程号", " 工程号 ", "工程 号", "工 程 号"}
	for _, s := range same {
		if HeaderKey(s) != HeaderKey("工程号") {
			t.Fatalf("%q 的归一化键与「工程号」不一致：%q vs %q", s, HeaderKey(s), HeaderKey("工程号"))
		}
	}
	if HeaderKey("TFe") != HeaderKey("tfe") {
		t.Errorf("大小写不同的元素列应视为同一列")
	}
	if HeaderKey("孔号") == HeaderKey("孔深") {
		t.Errorf("不同列不能归一成同一个键")
	}
}

func TestParseGradeSpec(t *testing.T) {
	spec, err := ParseGradeSpec("grade:TFe")
	if err != nil {
		t.Fatalf("grade:TFe 应可解析：%v", err)
	}
	if spec.Element != "TFe" || spec.Unit != "%" {
		t.Fatalf("默认单位应为 %%，实得 %+v", spec)
	}

	spec, err = ParseGradeSpec("grade:Au@g/t")
	if err != nil {
		t.Fatalf("grade:Au@g/t 应可解析：%v", err)
	}
	if spec.Element != "Au" || spec.Unit != "g/t" {
		t.Fatalf("解析结果应为 Au@g/t，实得 %+v", spec)
	}

	bad := []string{"grade:", "grade:1Au", "grade:Au@xx", "TFe"}
	for _, s := range bad {
		if _, err := ParseGradeSpec(s); err == nil {
			t.Errorf("%q 应被拒绝", s)
		}
	}
}

func TestBuildMappingPlan(t *testing.T) {
	// 表头 -> 标准字段（含品位列）
	resolved := map[string]string{
		"工程号": "hole_no",
		"从":   "depth_from",
		"至":   "depth_to",
		"TFe": "grade:TFe",
		"Au":  "grade:Au@g/t",
	}
	plan, err := BuildMappingPlan(resolved)
	if err != nil {
		t.Fatalf("BuildMappingPlan 失败：%v", err)
	}
	if len(plan.Grades) != 2 {
		t.Fatalf("应识别出 2 个品位列，实得 %d：%v", len(plan.Grades), plan.Grades)
	}
	if plan.Grades["TFe"].Element != "TFe" || plan.Grades["Au"].Unit != "g/t" {
		t.Fatalf("品位规格解析错误：%+v", plan.Grades)
	}
	if len(plan.Fields) != 3 {
		t.Fatalf("普通字段应为 3 个，实得 %v", plan.Fields)
	}

	// 非法品位映射要在构建阶段就拒绝，而不是落库时炸
	if _, err := BuildMappingPlan(map[string]string{"TFe": "grade:"}); err == nil {
		t.Errorf("非法品位映射应报错")
	}
}

func TestSuggestTableType(t *testing.T) {
	cases := []struct {
		name    string
		headers []string
		want    string
	}{
		{"定位表", []string{"工程号", "开孔坐标E", "开孔坐标N", "开孔坐标R", "最大孔深", "轨迹类型"}, "collar"},
		{"测斜表", []string{"工程号", "深度", "方位角", "倾角"}, "survey"},
		{"化验表", []string{"工程号", "从", "至", "样长", "TFe"}, "sample"},
		{"岩性表", []string{"工程号", "从", "至", "岩性描述"}, "lithology"},
		{"体重表", []string{"样品号", "岩性", "小体重", "湿度"}, "density"},
		{"内外检表", []string{"样品号", "内检结果", "原分析结果"}, "check"},
		{"认不出", []string{"备注", "说明"}, ""},
	}
	for _, c := range cases {
		if got := SuggestTableType(c.headers); got != c.want {
			t.Errorf("%s：SuggestTableType = %q，期望 %q", c.name, got, c.want)
		}
	}
}

// 空值、非法值必须能被区分：前者可给默认值，后者必须报错（不能静默取 0）。
func TestNumberFieldDistinguishesEmptyFromInvalid(t *testing.T) {
	cells := map[string]string{
		"empty":   "",
		"invalid": "abc",
		"ok":      "12.5",
	}

	if _, err := numberField(cells, "empty", "孔深"); err == nil {
		t.Error("必填字段为空应报错")
	} else if !strings.Contains(err.Error(), "不能为空") {
		t.Errorf("空值错误提示应说明「不能为空」，实得 %v", err)
	}

	if _, err := numberField(cells, "invalid", "孔深"); err == nil {
		t.Error("非法数字应报错")
	} else if !strings.Contains(err.Error(), "不是有效数字") {
		t.Errorf("非法值错误提示应说明「不是有效数字」，实得 %v", err)
	}

	// 可选字段：空值取默认，非法值仍然报错
	if v, err := numberFieldDefault(cells, "empty", "倾角", -90); err != nil || v != -90 {
		t.Errorf("空值应用默认 -90，实得 %v / %v", v, err)
	}
	if _, err := numberFieldDefault(cells, "invalid", "倾角", -90); err == nil {
		t.Error("可选字段的非法值也必须报错，不能悄悄用默认值")
	}
}

// 核心回归：旧实现里 mustF 解析失败静默返回 0，导致「孔深 abc」被当成 0 落库。
func TestPrepareCollarRejectsInvalidDepth(t *testing.T) {
	plan := MappingPlan{
		Fields:        map[string]string{},
		Grades:        map[string]GradeSpec{},
		FieldByHeader: map[string]string{"孔号": "hole_no", "东": "collar_e", "北": "collar_n", "高": "collar_z", "深": "depth_max"},
	}
	row := ExcelRow{No: 7, Cells: map[string]string{
		"孔号": "ZK1", "东": "100", "北": "200", "高": "300", "深": "abc",
	}}
	_, err := prepareRow("collar", row, plan)
	if err == nil {
		t.Fatal("孔深非法应报错")
	}
	re := errField(err)
	if re != "depth_max" {
		t.Errorf("错误应定位到 depth_max，实得 %q（原因：%s）", re, errReason(err))
	}

	row.Cells["深"] = ""
	_, err = prepareRow("collar", row, plan)
	if err == nil || !strings.Contains(errReason(err), "不能为空") {
		t.Errorf("孔深为空应提示「不能为空」，实得 %v", err)
	}
}

func TestPrepareSampleAutoSampleNo(t *testing.T) {
	plan := MappingPlan{
		Fields:        map[string]string{},
		Grades:        map[string]GradeSpec{},
		FieldByHeader: map[string]string{"工程号": "hole_no", "从": "depth_from", "至": "depth_to"},
	}
	row := ExcelRow{No: 2, Cells: map[string]string{"工程号": "ZK46", "从": "27.3", "至": "30.06"}}
	pr, err := prepareRow("sample", row, plan)
	if err != nil {
		t.Fatalf("样品行解析失败：%v", err)
	}
	if pr.SampleNo != "ZK46_27.300_30.060" {
		t.Errorf("样品号应自动生成 ZK46_27.300_30.060，实得 %q", pr.SampleNo)
	}
}
