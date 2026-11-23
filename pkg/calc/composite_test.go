package calc

import (
	"math"
	"testing"
)

// mkItems 构造单元素样品序列：pairs = [][2]float64{{长度, 品位}}，深度累加。
func mkItems(pairs [][2]float64, lith string) []CompositeItem {
	out := make([]CompositeItem, 0, len(pairs))
	d := 0.0
	for _, p := range pairs {
		out = append(out, CompositeItem{
			DepthFrom: d, DepthTo: d + p[0], LithCode: lith,
			Grades: map[string]float64{"Au": p[1]},
		})
		d += p[0]
	}
	return out
}

func almostEq(a, b, tol float64) bool { return math.Abs(a-b) <= tol }

// TestComposite_DesignExample 设计 8.6 ALG-06 算例（唯一真值来源）。
//
// 样品：1.2/1.0/1.5/1.8/0.9 m，品位 1.0/1.4/0.8/1.2/1.6；
// composite_length=2.000、min_valid_length=1.000、tail_mode=merge_prev。
// 期望：[(2.000,1.1600),(2.000,0.9200),(2.400,1.3500)]，is_tail=[false,false,true]。
func TestComposite_DesignExample(t *testing.T) {
	items := mkItems([][2]float64{{1.2, 1.0}, {1.0, 1.4}, {1.5, 0.8}, {1.8, 1.2}, {0.9, 1.6}}, "L1")
	res, err := Composite(CompositeScheme{
		Mode:            "length",
		CompositeLength: 2.0,
		MinValidLength:  1.0,
		TailMode:        "merge_prev",
		AllowCrossLith:  true,
		ElementCodes:    []string{"Au"},
	}, items)
	if err != nil {
		t.Fatalf("组合失败：%v", err)
	}
	if len(res.Samples) != 3 {
		t.Fatalf("期望 3 段，实得 %d 段：%+v", len(res.Samples), res.Samples)
	}

	want := []struct {
		length, grade float64
		tail          bool
	}{
		{2.000, 1.1600, false},
		{2.000, 0.9200, false},
		{2.400, 1.3500, true},
	}
	for i, w := range want {
		got := res.Samples[i]
		if !almostEq(got.CompLength, w.length, 1e-4) {
			t.Errorf("第 %d 段长度 = %.6f，期望 %.4f", i+1, got.CompLength, w.length)
		}
		if !almostEq(got.Grades["Au"], w.grade, 1e-4) {
			t.Errorf("第 %d 段品位 = %.6f，期望 %.4f", i+1, got.Grades["Au"], w.grade)
		}
		if got.IsTail != w.tail {
			t.Errorf("第 %d 段 is_tail = %v，期望 %v", i+1, got.IsTail, w.tail)
		}
	}

	// 守恒：Σ(L·g) 前后一致（相对误差 ≤ 1e-9）
	before, after := res.MetalBefore["Au"], res.MetalAfter["Au"]
	if rel := math.Abs(after-before) / before; rel > 1e-9 {
		t.Errorf("金属量不守恒：前 %.6f 后 %.6f，相对误差 %.3e", before, after, rel)
	}
	if !almostEq(before, 7.4, 1e-6) {
		t.Errorf("组合前金属量 = %.6f，期望 7.4000", before)
	}
	// 长度守恒：Σcomp_length = Σsample_length
	sumLen := 0.0
	for _, s := range res.Samples {
		sumLen += s.CompLength
	}
	if !almostEq(sumLen, 6.4, 1e-6) {
		t.Errorf("Σ组合长度 = %.6f，期望 6.4000", sumLen)
	}
}

// TestComposite_MinValidLengthChanged 设计反例（必测）：
// 同一批数据，min_valid_length 由 1.0 改 0.3 → 段数 3 变 4。
func TestComposite_MinValidLengthChanged(t *testing.T) {
	items := mkItems([][2]float64{{1.2, 1.0}, {1.0, 1.4}, {1.5, 0.8}, {1.8, 1.2}, {0.9, 1.6}}, "L1")
	res, err := Composite(CompositeScheme{
		Mode: "length", CompositeLength: 2.0, MinValidLength: 0.3,
		TailMode: "merge_prev", AllowCrossLith: true, ElementCodes: []string{"Au"},
	}, items)
	if err != nil {
		t.Fatalf("组合失败：%v", err)
	}
	if len(res.Samples) != 4 {
		t.Fatalf("期望 4 段，实得 %d 段：%+v", len(res.Samples), res.Samples)
	}
	wantLen := []float64{2.0, 2.0, 2.0, 0.4}
	wantGrade := []float64{1.16, 0.92, 1.30, 1.60}
	for i := range wantLen {
		if !almostEq(res.Samples[i].CompLength, wantLen[i], 1e-4) {
			t.Errorf("第 %d 段长度 = %.4f，期望 %.4f", i+1, res.Samples[i].CompLength, wantLen[i])
		}
		if !almostEq(res.Samples[i].Grades["Au"], wantGrade[i], 1e-4) {
			t.Errorf("第 %d 段品位 = %.4f，期望 %.4f", i+1, res.Samples[i].Grades["Au"], wantGrade[i])
		}
	}
}

// TestComposite_EqualLength 单测要点①：全等长样品 → 段段品位等于原样品。
func TestComposite_EqualLength(t *testing.T) {
	items := mkItems([][2]float64{{2.0, 1.0}, {2.0, 2.0}, {2.0, 3.0}, {2.0, 4.0}, {2.0, 5.0}}, "L1")
	res, err := Composite(CompositeScheme{
		Mode: "length", CompositeLength: 2.0, MinValidLength: 1.0,
		TailMode: "merge_prev", AllowCrossLith: true, ElementCodes: []string{"Au"},
	}, items)
	if err != nil {
		t.Fatalf("组合失败：%v", err)
	}
	if len(res.Samples) != 5 {
		t.Fatalf("期望 5 段，实得 %d", len(res.Samples))
	}
	for i, s := range res.Samples {
		if !almostEq(s.Grades["Au"], float64(i+1), 1e-9) {
			t.Errorf("第 %d 段品位 = %.6f，期望 %d", i+1, s.Grades["Au"], i+1)
		}
		if s.IsTail {
			t.Errorf("等长样品不应产生残段")
		}
	}
}

// TestComposite_LongSample 单测要点②：单样品 10 m、组合长度 2 → 5 段且品位全等。
func TestComposite_LongSample(t *testing.T) {
	items := mkItems([][2]float64{{10.0, 3.14}}, "L1")
	res, err := Composite(CompositeScheme{
		Mode: "length", CompositeLength: 2.0, MinValidLength: 1.0,
		TailMode: "merge_prev", AllowCrossLith: true, ElementCodes: []string{"Au"},
	}, items)
	if err != nil {
		t.Fatalf("组合失败：%v", err)
	}
	if len(res.Samples) != 5 {
		t.Fatalf("期望 5 段，实得 %d", len(res.Samples))
	}
	for i, s := range res.Samples {
		if !almostEq(s.Grades["Au"], 3.14, 1e-9) {
			t.Errorf("第 %d 段品位应等于原样品 3.14，实得 %.6f", i+1, s.Grades["Au"])
		}
	}
}

// TestComposite_TailModes 单测要点③：三种残段处理各一例。
func TestComposite_TailModes(t *testing.T) {
	// 2.0 + 2.0 + 0.6，min_valid=1.0 → 残段 0.6 低于阈值
	items := mkItems([][2]float64{{2.0, 1.0}, {2.0, 2.0}, {0.6, 5.0}}, "L1")

	// merge_prev：并入上一段 → 2 段，末段长度 2.6
	res, err := Composite(CompositeScheme{
		Mode: "length", CompositeLength: 2.0, MinValidLength: 1.0,
		TailMode: "merge_prev", AllowCrossLith: true, ElementCodes: []string{"Au"},
	}, items)
	if err != nil {
		t.Fatalf("merge_prev 失败：%v", err)
	}
	if len(res.Samples) != 2 || !almostEq(res.Samples[1].CompLength, 2.6, 1e-6) {
		t.Fatalf("merge_prev 期望 2 段、末段 2.6，实得 %d 段 %.4f", len(res.Samples), res.Samples[len(res.Samples)-1].CompLength)
	}
	// 末段品位 = (2.0×2.0 + 0.6×5.0)/2.6 = 7.0/2.6
	if !almostEq(res.Samples[1].Grades["Au"], 7.0/2.6, 1e-6) {
		t.Errorf("merge_prev 末段品位 = %.6f，期望 %.6f", res.Samples[1].Grades["Au"], 7.0/2.6)
	}

	// separate：单独成段 + is_tail + shortTailCount=1
	res2, err := Composite(CompositeScheme{
		Mode: "length", CompositeLength: 2.0, MinValidLength: 1.0,
		TailMode: "separate", AllowCrossLith: true, ElementCodes: []string{"Au"},
	}, items)
	if err != nil {
		t.Fatalf("separate 失败：%v", err)
	}
	if len(res2.Samples) != 3 {
		t.Fatalf("separate 期望 3 段，实得 %d", len(res2.Samples))
	}
	if !res2.Samples[2].IsTail || res2.ShortTailCount != 1 {
		t.Errorf("separate 末段应标 is_tail 且 shortTailCount=1，实得 tail=%v count=%d",
			res2.Samples[2].IsTail, res2.ShortTailCount)
	}

	// discard：丢弃，droppedLength=0.6
	res3, err := Composite(CompositeScheme{
		Mode: "length", CompositeLength: 2.0, MinValidLength: 1.0,
		TailMode: "discard", AllowCrossLith: true, ElementCodes: []string{"Au"},
	}, items)
	if err != nil {
		t.Fatalf("discard 失败：%v", err)
	}
	if len(res3.Samples) != 2 {
		t.Fatalf("discard 期望 2 段，实得 %d", len(res3.Samples))
	}
	if !almostEq(res3.DroppedLength, 0.6, 1e-6) {
		t.Errorf("discard droppedLength = %.4f，期望 0.6", res3.DroppedLength)
	}
}

// TestComposite_MultiElementSameSplit 单测要点④：多元素共用同一组切分点。
func TestComposite_MultiElementSameSplit(t *testing.T) {
	items := []CompositeItem{
		{DepthFrom: 0, DepthTo: 1.2, LithCode: "L1", Grades: map[string]float64{"Au": 1.0, "Cu": 0.5}},
		{DepthFrom: 1.2, DepthTo: 2.2, LithCode: "L1", Grades: map[string]float64{"Au": 1.4, "Cu": 0.7}},
		{DepthFrom: 2.2, DepthTo: 3.7, LithCode: "L1", Grades: map[string]float64{"Au": 0.8, "Cu": 0.3}},
	}
	res, err := Composite(CompositeScheme{
		Mode: "length", CompositeLength: 2.0, MinValidLength: 1.0,
		TailMode: "merge_prev", AllowCrossLith: true,
		ElementCodes: []string{"Au", "Cu"},
	}, items)
	if err != nil {
		t.Fatalf("组合失败：%v", err)
	}
	// 两元素段数必须相同（同一组切分点）
	auLen, cuLen := 0.0, 0.0
	for _, s := range res.Samples {
		auLen += s.Grades["Au"] * s.CompLength
		cuLen += s.Grades["Cu"] * s.CompLength
	}
	// 组合前金属量：Au = 1.2×1.0+1.0×1.4+1.5×0.8 = 3.8；Cu = 1.2×0.5+1.0×0.7+1.5×0.3 = 1.75
	if !almostEq(auLen, 3.8, 1e-6) {
		t.Errorf("Au 金属量 = %.6f，期望 3.8", auLen)
	}
	if !almostEq(cuLen, 1.75, 1e-6) {
		t.Errorf("Cu 金属量 = %.6f，期望 1.75", cuLen)
	}
}

// TestComposite_BreakOnLith 单测要点⑤：allow_cross_lith=false 时岩性变化处断段。
func TestComposite_BreakOnLith(t *testing.T) {
	items := []CompositeItem{
		{DepthFrom: 0.0, DepthTo: 1.5, LithCode: "L1", Grades: map[string]float64{"Au": 1.0}},
		{DepthFrom: 1.5, DepthTo: 2.0, LithCode: "L2", Grades: map[string]float64{"Au": 2.0}},
		{DepthFrom: 2.0, DepthTo: 3.5, LithCode: "L2", Grades: map[string]float64{"Au": 3.0}},
	}
	res, err := Composite(CompositeScheme{
		Mode: "length", CompositeLength: 2.0, MinValidLength: 0.5,
		TailMode: "separate", AllowCrossLith: false, ElementCodes: []string{"Au"},
	}, items)
	if err != nil {
		t.Fatalf("组合失败：%v", err)
	}
	// 第一段在岩性变化处被强制断为 1.5 m（不足组合长度，但标 break_reason=lith）
	if !almostEq(res.Samples[0].CompLength, 1.5, 1e-6) {
		t.Errorf("首段长度 = %.4f，期望 1.5（岩性断点）", res.Samples[0].CompLength)
	}
	if res.Samples[0].BreakReason != "lith" {
		t.Errorf("首段 break_reason = %q，期望 lith", res.Samples[0].BreakReason)
	}
	// 第二段 2.0 m（L2 内部：0.5 + 1.5）
	if !almostEq(res.Samples[1].CompLength, 2.0, 1e-6) {
		t.Errorf("第二段长度 = %.4f，期望 2.0", res.Samples[1].CompLength)
	}
}

func TestComposite_InvalidParams(t *testing.T) {
	items := mkItems([][2]float64{{1.0, 1.0}}, "L1")
	if _, err := Composite(CompositeScheme{CompositeLength: 0, ElementCodes: []string{"Au"}}, items); err == nil {
		t.Error("组合长度 0 应报错")
	}
	if _, err := Composite(CompositeScheme{CompositeLength: 2, MinValidLength: 3, ElementCodes: []string{"Au"}}, items); err == nil {
		t.Error("最小有效长度大于组合长度应报错")
	}
	if _, err := Composite(CompositeScheme{CompositeLength: 2, ElementCodes: nil}, items); err == nil {
		t.Error("空元素清单应报错")
	}
}
