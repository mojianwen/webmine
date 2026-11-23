package calc

import (
	"math"
	"testing"
)

// topgradeExampleItems 设计 8.7 ALG-07 算例：10 个等长（1.0 m）样品。
// 品位：1.0,1.2,0.9,1.1,1.3,1.0,1.1,1.2,1.0,45.0 → 原始均值 5.4800。
func topgradeExampleItems() []TopgradeItem {
	grades := []float64{1.0, 1.2, 0.9, 1.1, 1.3, 1.0, 1.1, 1.2, 1.0, 45.0}
	out := make([]TopgradeItem, 0, len(grades))
	for i, g := range grades {
		v := g
		out = append(out, TopgradeItem{SampleID: int64(i + 1), Length: 1.0, GradeRaw: &v})
	}
	return out
}

func TestTopgrade_BaseAndCap(t *testing.T) {
	res, err := Topgrade(TopgradeScheme{
		Method: "multiple", Multiple: 6, ProcessMode: "truncate",
	}, topgradeExampleItems())
	if err != nil {
		t.Fatalf("处理失败：%v", err)
	}
	// g_base = 9.80/9 = 1.0889（剔除 45.0 后）
	if !almostEq(res.GBase, 1.0889, 1e-4) {
		t.Errorf("g_base = %.6f，期望 1.0889", res.GBase)
	}
	// g_cap = 1.088888… × 6 = 6.5333
	if !almostEq(res.GCap, 6.5333, 1e-4) {
		t.Errorf("g_cap = %.6f，期望 6.5333", res.GCap)
	}
	// 原始均值 5.4800
	if !almostEq(res.BeforeStats.Mean, 5.4800, 1e-4) {
		t.Errorf("处理前均值 = %.4f，期望 5.4800", res.BeforeStats.Mean)
	}
	if res.AffectedCount != 1 || res.TotalCount != 10 {
		t.Errorf("受影响样品 = %d/%d，期望 1/10", res.AffectedCount, res.TotalCount)
	}
}

// TestTopgrade_ThreeModes 三模式六个数字（设计表"三模式的差别"逐项对账）。
func TestTopgrade_ThreeModes(t *testing.T) {
	cases := []struct {
		mode      string
		wantMean  float64
		wantMetal float64
		wantPart  int // 参与平均的样品数
		wantMode  string
	}{
		{"truncate", 1.6333, 16.3333, 10, "cap"},
		{"separate", 1.0889, 54.8000, 9, "separate"},
		{"exclude", 1.0889, 9.8000, 9, "exclude"},
	}
	for _, c := range cases {
		t.Run(c.mode, func(t *testing.T) {
			res, err := Topgrade(TopgradeScheme{
				Method: "multiple", Multiple: 6, ProcessMode: c.mode,
			}, topgradeExampleItems())
			if err != nil {
				t.Fatalf("%s 处理失败：%v", c.mode, err)
			}
			if !almostEq(res.AfterStats.Mean, c.wantMean, 1e-4) {
				t.Errorf("%s 处理后均值 = %.6f，期望 %.4f", c.mode, res.AfterStats.Mean, c.wantMean)
			}
			if !almostEq(res.AfterStats.Metal, c.wantMetal, 1e-4) {
				t.Errorf("%s 处理后金属量 = %.6f，期望 %.4f", c.mode, res.AfterStats.Metal, c.wantMetal)
			}
			if res.AfterStats.Count != c.wantPart {
				t.Errorf("%s 参与平均样品数 = %d，期望 %d", c.mode, res.AfterStats.Count, c.wantPart)
			}
			// 第六条：45.0 那条的 topgrade_mode
			last := res.Items[9]
			if last.TopgradeMode == nil || *last.TopgradeMode != c.wantMode {
				t.Errorf("%s 第 10 条 topgrade_mode = %v，期望 %s", c.mode, last.TopgradeMode, c.wantMode)
			}
			// 单测要点⑥：separate/exclude 的 grade_value 必须等于 grade_raw
			if c.mode != "truncate" {
				if last.GradeValue == nil || !almostEq(*last.GradeValue, 45.0, 1e-9) {
					t.Errorf("%s 的 grade_value 应保留原值 45.0，实得 %v", c.mode, last.GradeValue)
				}
			}
		})
	}
}

// TestTopgrade_NoAffected 单测要点①：无超限样品。
func TestTopgrade_NoAffected(t *testing.T) {
	items := []TopgradeItem{}
	for i, g := range []float64{1.0, 1.1, 1.2, 2.0} {
		v := g
		items = append(items, TopgradeItem{SampleID: int64(i), Length: 1, GradeRaw: &v})
	}
	res, err := Topgrade(TopgradeScheme{Method: "multiple", Multiple: 6, ProcessMode: "truncate"}, items)
	if err != nil {
		t.Fatalf("处理失败：%v", err)
	}
	if res.AffectedCount != 0 {
		t.Errorf("不应有受影响样品，实得 %d", res.AffectedCount)
	}
	for i, ir := range res.Items {
		if ir.TopgradeMode != nil {
			t.Errorf("第 %d 条 topgrade_mode 应为 nil", i+1)
		}
		if ir.IsProcessed {
			t.Errorf("第 %d 条 is_processed 应为 false", i+1)
		}
		if !almostEq(*ir.GradeValue, *ir.GradeRaw, 1e-12) {
			t.Errorf("第 %d 条 grade_value 应等于 grade_raw", i+1)
		}
	}
}

// TestTopgrade_RatioExceeded 单测要点②：全部超限 → 比例 > 10% 报错。
func TestTopgrade_RatioExceeded(t *testing.T) {
	items := []TopgradeItem{}
	// 一半样品是极端值
	for i := 0; i < 10; i++ {
		g := 1.0
		if i%2 == 0 {
			g = 99.0
		}
		v := g
		items = append(items, TopgradeItem{SampleID: int64(i), Length: 1, GradeRaw: &v})
	}
	_, err := Topgrade(TopgradeScheme{Method: "multiple", Multiple: 2, ProcessMode: "truncate"}, items)
	if err == nil {
		t.Fatal("受影响比例超 10% 应报错")
	}
}

// TestTopgrade_MultipleBounds 单测要点③：multiple 边界 2/20 通过、1.9/20.1 报错。
func TestTopgrade_MultipleBounds(t *testing.T) {
	items := topgradeExampleItems()
	for _, m := range []float64{2, 20} {
		if _, err := Topgrade(TopgradeScheme{Method: "multiple", Multiple: m, ProcessMode: "truncate"}, items); err != nil {
			t.Errorf("multiple=%.1f 应通过，实得：%v", m, err)
		}
	}
	for _, m := range []float64{1.9, 20.1} {
		if _, err := Topgrade(TopgradeScheme{Method: "multiple", Multiple: m, ProcessMode: "truncate"}, items); err == nil {
			t.Errorf("multiple=%.1f 应报错", m)
		}
	}
}

// TestTopgrade_Percentile 单测要点④：percentile=95 时 g_cap = 第 95 百分位（线性插值口径）。
func TestTopgrade_Percentile(t *testing.T) {
	// 排序：0.9,1.0,1.0,1.0,1.1,1.1,1.2,1.2,1.3,45.0
	// p95 位置 = 0.95×(10-1) = 8.55 → 1.3 + 0.55×(45.0-1.3) = 1.3 + 24.035 = 25.335
	res, err := Topgrade(TopgradeScheme{
		Method: "percentile", Percentile: 95, ProcessMode: "truncate",
	}, topgradeExampleItems())
	if err != nil {
		t.Fatalf("处理失败：%v", err)
	}
	if !almostEq(res.GCap, 25.335, 1e-3) {
		t.Errorf("percentile=95 的 g_cap = %.4f，期望 25.335", res.GCap)
	}
}

// TestTopgrade_Fixed 固定阈值法：g_cap 直接用方案阈值。
func TestTopgrade_Fixed(t *testing.T) {
	res, err := Topgrade(TopgradeScheme{
		Method: "fixed", ThresholdValue: 10, ProcessMode: "truncate",
	}, topgradeExampleItems())
	if err != nil {
		t.Fatalf("处理失败：%v", err)
	}
	if !almostEq(res.GCap, 10, 1e-9) {
		t.Errorf("fixed 的 g_cap = %.4f，期望 10", res.GCap)
	}
	if !almostEq(res.AfterStats.Mean, (9.8+10)/10, 1e-6) {
		t.Errorf("fixed 截断后均值 = %.4f，期望 %.4f", res.AfterStats.Mean, (9.8+10)/10)
	}
}

// TestTopgrade_ReverseExample 设计反例（必测）：g_base 误用原始均值 5.48 → 上限 32.88。
// 正确实现必须得到 6.5333 而不是 32.88。
func TestTopgrade_ReverseExample(t *testing.T) {
	res, err := Topgrade(TopgradeScheme{Method: "multiple", Multiple: 6, ProcessMode: "truncate"}, topgradeExampleItems())
	if err != nil {
		t.Fatalf("处理失败：%v", err)
	}
	if almostEq(res.GCap, 32.88, 1e-3) {
		t.Fatalf("g_cap = 32.88 说明用了未剔除极值的原始均值（设计反例），实现有误")
	}
	if !almostEq(res.GCap, 6.5333, 1e-4) {
		t.Errorf("g_cap = %.4f，期望 6.5333", res.GCap)
	}
}

// TestTopgrade_NilGrade 空品位样品跳过，不参与统计也不打标。
func TestTopgrade_NilGrade(t *testing.T) {
	items := []TopgradeItem{
		{SampleID: 1, Length: 1, GradeRaw: nil},
		{SampleID: 2, Length: 1, GradeRaw: ptrF(2.0)},
	}
	res, err := Topgrade(TopgradeScheme{Method: "fixed", ThresholdValue: 10, ProcessMode: "truncate"}, items)
	if err != nil {
		t.Fatalf("处理失败：%v", err)
	}
	if res.Items[0].GradeValue != nil || res.Items[0].TopgradeMode != nil {
		t.Errorf("空品位样品应保持 nil")
	}
	if res.BeforeStats.Count != 1 {
		t.Errorf("有效样品数 = %d，期望 1", res.BeforeStats.Count)
	}
}

// TestTopgrade_NoneMode 手法 none：超限也不改值、不打标（"没处理就是没处理，不许打标"）。
func TestTopgrade_NoneMode(t *testing.T) {
	res, err := Topgrade(TopgradeScheme{Method: "multiple", Multiple: 6, ProcessMode: "none"}, topgradeExampleItems())
	if err != nil {
		t.Fatalf("处理失败：%v", err)
	}
	last := res.Items[9]
	if last.TopgradeMode != nil {
		t.Errorf("none 手法不应打 topgrade_mode，实得 %v", *last.TopgradeMode)
	}
	if last.IsProcessed {
		t.Errorf("none 手法 is_processed 应为 false")
	}
	if !almostEq(*last.GradeValue, 45.0, 1e-9) {
		t.Errorf("none 手法应保留原值 45.0")
	}
}

// TestTopgrade_DownstreamFilter 单测要点⑦：下游过滤口径。
//
// 正确写法 WHERE topgrade_mode IS NULL OR = 'cap'：
//   - separate 数据上必须排除该样品；
//   - cap 数据上必须包含该样品。
func TestTopgrade_DownstreamFilter(t *testing.T) {
	filter := func(ir TopgradeItemResult) bool {
		return ir.TopgradeMode == nil || *ir.TopgradeMode == "cap"
	}

	capRes, _ := Topgrade(TopgradeScheme{Method: "multiple", Multiple: 6, ProcessMode: "truncate"}, topgradeExampleItems())
	if !filter(capRes.Items[9]) {
		t.Error("cap 模式下 45.0 那条应通过下游过滤（参与平均）")
	}

	sepRes, _ := Topgrade(TopgradeScheme{Method: "multiple", Multiple: 6, ProcessMode: "separate"}, topgradeExampleItems())
	if filter(sepRes.Items[9]) {
		t.Error("separate 模式下 45.0 那条不应通过下游过滤")
	}

	// 用 is_processed 过滤会错：cap 与 separate 都是 true，无法区分
	if !sepRes.Items[9].IsProcessed || !capRes.Items[9].IsProcessed {
		t.Fatal("两者 is_processed 都应为 true（说明布尔位无法表达口径差异，必须用 topgrade_mode）")
	}
}

func ptrF(v float64) *float64 { return &v }

var _ = math.Abs
