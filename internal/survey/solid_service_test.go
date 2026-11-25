package survey

import (
	"strings"
	"testing"
)

// TestParsePgIntArray pg 数组文本解析。
//
// 这个函数只在"读出来给人看"的路径上，出错的症状是 merged_tunnel_ids 显示成空，
// 用户以为实体没关联巷道——不报错、不 panic，属于很难发现的那类。
func TestParsePgIntArray(t *testing.T) {
	cases := []struct {
		in   string
		want []int64
	}{
		{"{1,2}", []int64{1, 2}},
		{"{7}", []int64{7}},
		{"{}", []int64{}},
		{"", []int64{}},
		{"{ 3 , 4 }", []int64{3, 4}},
	}
	for _, c := range cases {
		got := parsePgIntArray(c.in)
		if len(got) != len(c.want) {
			t.Errorf("%q → %v，期望 %v", c.in, got, c.want)
			continue
		}
		for i := range got {
			if got[i] != c.want[i] {
				t.Errorf("%q → %v，期望 %v", c.in, got, c.want)
				break
			}
		}
	}
}

// TestCheckStationMonotonic 桩号必须严格递增（70002）。
// 相等也不行：两个断面同桩号等于零厚度，连出来的面片是退化的。
func TestCheckStationMonotonic(t *testing.T) {
	f := func(v float64) *float64 { return &v }
	ok := []SectionRingRow{
		{SectionNo: "A", Station: f(10)},
		{SectionNo: "B", Station: f(20)},
		{SectionNo: "C", Station: f(30)},
	}
	if msg := checkStationMonotonic(ok); msg != "" {
		t.Errorf("递增序列不应报错，实得 %q", msg)
	}
	eq := []SectionRingRow{
		{SectionNo: "A", Station: f(10)},
		{SectionNo: "B", Station: f(10)},
	}
	if msg := checkStationMonotonic(eq); msg == "" {
		t.Error("相同桩号必须报错")
	}
	rev := []SectionRingRow{
		{SectionNo: "A", Station: f(30)},
		{SectionNo: "B", Station: f(20)},
	}
	if msg := checkStationMonotonic(rev); msg == "" {
		t.Error("倒序桩号必须报错")
	}
}

// TestCheckSectionsClosed 断面必须闭合（70001）。
func TestCheckSectionsClosed(t *testing.T) {
	ok := []SectionRingRow{{SectionNo: "A", IsClosed: true}, {SectionNo: "B", IsClosed: true}}
	if msg := checkSectionsClosed(ok); msg != "" {
		t.Errorf("全闭合不应报错，实得 %q", msg)
	}
	bad := []SectionRingRow{{SectionNo: "A", IsClosed: true}, {SectionNo: "B", IsClosed: false}}
	if msg := checkSectionsClosed(bad); msg == "" {
		t.Error("有未闭合断面必须报错")
	}
}

// TestDedupeIDs 去重、排序、剔除非正数。
func TestDedupeIDs(t *testing.T) {
	got := dedupeIDs([]int64{3, 1, 3, 0, -2, 2})
	want := []int64{1, 2, 3}
	if len(got) != len(want) {
		t.Fatalf("得到 %v，期望 %v", got, want)
	}
	for i := range got {
		if got[i] != want[i] {
			t.Fatalf("得到 %v，期望 %v", got, want)
		}
	}
}

// TestBBoxWKT 包围盒取到全部顶点的极值。
func TestBBoxWKT(t *testing.T) {
	verts := [][3]float64{
		{0, 0, 1000}, {5, -3, 1001}, {-2, 4, 999},
	}
	wkt := bboxWKT(verts)
	// Polygon2DWKT 用 FormatFloat(-1) 输出最短表示，不补零
	want := "POLYGON((-2 -3, 5 -3, 5 4, -2 4, -2 -3))"
	if wkt != want {
		t.Errorf("bbox =\n  %s\n期望\n  %s", wkt, want)
	}
	// Z 不参与 bbox：sur_solid.bbox 是 geometry(Polygon,0)。
	// 900~1010 这一段高程若混进来，WKT 里会多出三组数字，下面这条直接抓住。
	if strings.Count(wkt, " ") > strings.Count(want, " ") {
		t.Errorf("bbox 里混进了 Z 坐标：%s", wkt)
	}
}

// TestSolidCodeOf 单巷道用 S-{id}；多巷道加后缀避免唯一索引冲突。
func TestSolidCodeOf(t *testing.T) {
	one := solidBuildItem{TraverseID: 42}
	if got := solidCodeOf(&one, false); got != "S-42" {
		t.Errorf("单巷道编号 = %q，期望 S-42", got)
	}
	two := solidBuildItem{TraverseID: 42}
	got := solidCodeOf(&two, true)
	if got == "S-42" {
		t.Error("多巷道时编号必须带后缀，否则唯一索引 (mine_id, code) 冲突")
	}
	if len(got) <= len("S-42") {
		t.Errorf("多巷道编号 %q 应比单巷道长", got)
	}
}

// TestBuildSolidRejects 参数校验（不需要数据库）。
func TestBuildSolidRejects(t *testing.T) {
	s := NewService(nil)
	cases := []struct {
		name string
		in   BuildSolidRequest
	}{
		{"空列表", BuildSolidRequest{}},
		{"全是非法 id", BuildSolidRequest{TraverseIDs: []int64{0, -1}}},
		{"重采样点数越界", BuildSolidRequest{TraverseIDs: []int64{1}, ResampleCount: 999}},
	}
	for _, c := range cases {
		if _, err := s.BuildSolid(nil, 1, 1, c.in); err == nil {
			t.Errorf("%s：应当报错", c.name)
		}
	}
}
