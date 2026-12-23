package calc

import (
	"math"
	"strings"
	"testing"
)

// TestCheckLayerCoverageFull 层界完整覆盖时不报差集。
func TestCheckLayerCoverageFull(t *testing.T) {
	cells := []VolumeCell{
		{Area: 100, ZUpper: 1049.9, ZLower: 945.1},
		{Area: 100, ZUpper: 1000, ZLower: 1010}, // 挖方柱
	}
	spec, err := ParseLayerDSL("940 22 1050")
	if err != nil {
		t.Fatalf("解析失败：%v", err)
	}
	gap, ok := CheckLayerCoverage(cells, spec)
	if !ok {
		t.Fatalf("940~1050 应完整覆盖 945.1~1049.9，实得差集 %+v", gap)
	}
	if math.Abs(gap.Missing()) > 1e-9 {
		t.Errorf("完整覆盖时缺失量应为 0，实得 %.6f", gap.Missing())
	}
}

// TestCheckLayerCoverageTopShort 顶层低于最高点：缺的量必须算得出来、
// 说得清在哪一侧（缺陷 10 的回归用例）。
func TestCheckLayerCoverageTopShort(t *testing.T) {
	// 一整柱：1000 填到 1050，面积 100 → 填方 5000 m³
	cells := []VolumeCell{{Area: 100, ZUpper: 1050, ZLower: 1000}}
	spec, err := ParseLayerDSL("1000 15 1045") // 顶层 1045，差 5 m
	if err != nil {
		t.Fatalf("解析失败：%v", err)
	}
	gap, ok := CheckLayerCoverage(cells, spec)
	if ok {
		t.Fatal("顶层 1045 < 最高点 1050，应判为未覆盖")
	}
	if math.Abs(gap.AboveFill-500) > 1e-9 {
		t.Errorf("1045 以上应缺 500 m³ 填方，实得 %.6f", gap.AboveFill)
	}
	if math.Abs(gap.BelowClip)+math.Abs(gap.BelowFill) > 1e-9 {
		t.Errorf("底层已覆盖，不应有下方缺口：%+v", gap)
	}
	// 高程范围必须报"柱体真实覆盖的区间"：min(柱底)、max(柱顶)。
	// 写成 min(柱顶)/max(柱底) 会得到"1050~1000"这种反过来的区间，
	// 文案会变成"层界 [1000,1045] 没覆盖实际高程 [1050,1000]"——一眼假。
	if gap.ZMin != 1000 || gap.ZMax != 1050 {
		t.Errorf("实际高程范围应为 [1000, 1050]，实得 [%.3f, %.3f]", gap.ZMin, gap.ZMax)
	}
	msg := LayerCoverageError(gap, 5000)
	for _, want := range []string{"顶层 1045.000", "500.000 m³", "10.00%", "1049"} {
		if !strings.Contains(msg, want) && !(want == "1049" && strings.Contains(msg, "1050")) {
			t.Errorf("错误文案应包含 %q，实得：%s", want, msg)
		}
	}
}

// TestCheckLayerCoverageBottomShort 底层高于最低点：同样要说清缺多少。
func TestCheckLayerCoverageBottomShort(t *testing.T) {
	cells := []VolumeCell{{Area: 100, ZUpper: 950, ZLower: 1000}} // 挖方 5000
	spec, err := ParseLayerDSL("960 20 1000")
	if err != nil {
		t.Fatalf("解析失败：%v", err)
	}
	gap, ok := CheckLayerCoverage(cells, spec)
	if ok {
		t.Fatal("底层 960 > 最低点 950，应判为未覆盖")
	}
	if math.Abs(gap.BelowClip-1000) > 1e-9 {
		t.Errorf("960 以下应缺 1000 m³ 挖方，实得 %.6f", gap.BelowClip)
	}
	msg := LayerCoverageError(gap, 5000)
	if !strings.Contains(msg, "底层 960.000") {
		t.Errorf("文案应点名底层，实得：%s", msg)
	}
}

// TestCheckLayerCoverageMissingMatchesSum 差集量 + 层内量 = 总方量。
// 这一条是"缺的就是这些"的算术证明：差集没算漏，也没重复。
func TestCheckLayerCoverageMissingMatchesSum(t *testing.T) {
	cells := []VolumeCell{
		{Area: 50, ZUpper: 1049, ZLower: 941},
		{Area: 80, ZUpper: 1000, ZLower: 1020},
	}
	spec, _ := ParseLayerDSL("950 25 1040")
	total := 0.0
	for _, c := range cells {
		total += c.Area * math.Abs(c.ZUpper-c.ZLower)
	}
	gap, ok := CheckLayerCoverage(cells, spec)
	if ok {
		t.Fatal("应判为未覆盖")
	}
	layers := ApportionLayers(cells, spec)
	layered := 0.0
	for _, l := range layers {
		layered += l.ClipVolume + l.FillVolume
	}
	if d := math.Abs(layered + gap.Missing() - total); d > 1e-6 {
		t.Errorf("层内 %.3f + 缺口 %.3f 应等于总量 %.3f，差 %.6f", layered, gap.Missing(), total, d)
	}
}
