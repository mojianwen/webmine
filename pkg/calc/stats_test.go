package calc

import (
	"math"
	"testing"
)

func fptr(v float64) *float64 { return &v }

// TestStats_Basic 基本统计：1,2,3,4,5。
func TestStats_Basic(t *testing.T) {
	vals := []StatValue{
		{Value: fptr(1)}, {Value: fptr(2)}, {Value: fptr(3)},
		{Value: fptr(4)}, {Value: fptr(5)},
	}
	res := ComputeStats(vals, false)

	if !almostEq(res.Stats.Mean, 3, 1e-9) {
		t.Errorf("均值 = %.6f，期望 3", res.Stats.Mean)
	}
	if !almostEq(res.Stats.Median, 3, 1e-9) {
		t.Errorf("中位数 = %.6f，期望 3", res.Stats.Median)
	}
	if !almostEq(res.Stats.Variance, 2.5, 1e-9) {
		t.Errorf("样本方差 = %.6f，期望 2.5", res.Stats.Variance)
	}
	if !almostEq(res.Stats.Std, math.Sqrt(2.5), 1e-9) {
		t.Errorf("标准差 = %.6f，期望 %.6f", res.Stats.Std, math.Sqrt(2.5))
	}
	if !almostEq(res.Stats.CV, math.Sqrt(2.5)/3, 1e-9) {
		t.Errorf("变化系数 = %.6f，期望 %.6f", res.Stats.CV, math.Sqrt(2.5)/3)
	}
	if res.Stats.Min != 1 || res.Stats.Max != 5 {
		t.Errorf("最小/最大 = %.1f/%.1f，期望 1/5", res.Stats.Min, res.Stats.Max)
	}
	if res.SampleCount != 5 || res.NullCount != 0 {
		t.Errorf("样本数/空值数 = %d/%d，期望 5/0", res.SampleCount, res.NullCount)
	}
}

// TestStats_NullCount 空值必须显式计数，且不当 0 参与。
func TestStats_NullCount(t *testing.T) {
	vals := []StatValue{
		{Value: fptr(2)}, {Value: nil}, {Value: fptr(4)}, {Value: nil},
	}
	res := ComputeStats(vals, false)
	if res.NullCount != 2 {
		t.Errorf("空值数 = %d，期望 2", res.NullCount)
	}
	if res.SampleCount != 2 {
		t.Errorf("有效样本 = %d，期望 2", res.SampleCount)
	}
	if !almostEq(res.Stats.Mean, 3, 1e-9) {
		t.Errorf("均值 = %.6f，期望 3（空值不能当 0，否则会变 1.5）", res.Stats.Mean)
	}
}

// TestStats_Weighted 长度加权：长样品品位低，加权均值应低于算术均值。
func TestStats_Weighted(t *testing.T) {
	// 算术均值 = (1+9)/2 = 5；加权：1×10m + 9×1m → (10+9)/11 = 1.7273
	vals := []StatValue{
		{Value: fptr(1), Length: 10},
		{Value: fptr(9), Length: 1},
	}
	arith := ComputeStats(vals, false)
	w := ComputeStats(vals, true)

	if !almostEq(arith.Stats.Mean, 5, 1e-9) {
		t.Errorf("算术均值 = %.4f，期望 5", arith.Stats.Mean)
	}
	if !almostEq(w.Stats.Mean, 19.0/11.0, 1e-9) {
		t.Errorf("加权均值 = %.6f，期望 %.6f", w.Stats.Mean, 19.0/11.0)
	}
	// 分位数不加权
	if !almostEq(w.Stats.P50, arith.Stats.P50, 1e-12) {
		t.Errorf("加权不改变分位数，期望 %.4f，实得 %.4f", arith.Stats.P50, w.Stats.P50)
	}
}

// TestStats_Percentile percentile_cont 线性插值口径。
func TestStats_Percentile(t *testing.T) {
	// 1..10，p10 位置 = 0.1×9 = 0.9 → 1 + 0.9×1 = 1.9
	vals := make([]StatValue, 0, 10)
	for i := 1; i <= 10; i++ {
		vals = append(vals, StatValue{Value: fptr(float64(i))})
	}
	res := ComputeStats(vals, false)
	if !almostEq(res.Stats.P10, 1.9, 1e-9) {
		t.Errorf("P10 = %.4f，期望 1.9", res.Stats.P10)
	}
	// p97.5 位置 = 0.975×9 = 8.775 → 9 + 0.775×1 = 9.775
	if !almostEq(res.Stats.P97_5, 9.775, 1e-9) {
		t.Errorf("P97.5 = %.4f，期望 9.775", res.Stats.P97_5)
	}
}

// TestStats_Empty 无有效样本不 panic、不返回 NaN。
func TestStats_Empty(t *testing.T) {
	res := ComputeStats([]StatValue{{Value: nil}}, false)
	if res.SampleCount != 0 || res.NullCount != 1 {
		t.Errorf("空数据集样本/空值 = %d/%d，期望 0/1", res.SampleCount, res.NullCount)
	}
	if res.Stats.Mean != 0 {
		t.Errorf("无样本均值应为 0，实得 %f", res.Stats.Mean)
	}
}

// TestStats_Histogram 直方图频数总和等于样本数。
func TestStats_Histogram(t *testing.T) {
	vals := make([]StatValue, 0, 100)
	for i := 0; i < 100; i++ {
		vals = append(vals, StatValue{Value: fptr(float64(i % 20))})
	}
	res := ComputeStats(vals, false)
	sum := 0
	for _, c := range res.Histogram.Counts {
		sum += c
	}
	if sum != 100 {
		t.Errorf("直方图频数合计 = %d，期望 100", sum)
	}
	if len(res.Histogram.Bins) < 5 || len(res.Histogram.Bins) > 20 {
		t.Errorf("箱数 = %d，期望 5~20", len(res.Histogram.Bins))
	}
}

// ===== 质量评分 =====

func TestQuality_Perfect(t *testing.T) {
	res := QualityScore(QualityInput{
		HoleCount: 10, HoleWithDepth: 10, HoleWithSurvey: 10,
		TotalDepth: 1000, SampleCovBase: 1000, SampleTotalLen: 1000,
		SampleCount: 100, SampleWithGrade: 100,
		SampleWithDensity: 100, SampleCompliant: 100,
	})
	if !almostEq(res.Score, 100, 1e-6) {
		t.Errorf("完美数据得分 = %.2f，期望 100", res.Score)
	}
	if len(res.Deductions) != 0 {
		t.Errorf("完美数据不应有扣分项，实得 %d 条", len(res.Deductions))
	}
	for dim, v := range res.Dims {
		if !almostEq(v, 100, 1e-6) {
			t.Errorf("%s = %.2f，期望 100", dim, v)
		}
	}
}

func TestQuality_Empty(t *testing.T) {
	res := QualityScore(QualityInput{HoleCount: 0})
	if res.Score != 0 {
		t.Errorf("空数据集得分 = %.2f，期望 0（不能返回 100）", res.Score)
	}
	if len(res.Deductions) == 0 {
		t.Error("空数据集应有说明性扣分项")
	}
}

func TestQuality_Partial(t *testing.T) {
	// 孔全有深度；测斜只有一半；样品只覆盖一半进尺；品位 80%；体重 50%；合规 90%
	res := QualityScore(QualityInput{
		HoleCount: 10, HoleWithDepth: 10, HoleWithSurvey: 5,
		TotalDepth: 1000, SampleCovBase: 1000, SampleTotalLen: 500,
		SampleCount: 100, SampleWithGrade: 80,
		SampleWithDensity: 50, SampleCompliant: 90,
	})
	// 期望总分 = (100+50+50+80+50+90)/6 = 420/6 = 70
	if !almostEq(res.Score, 70, 0.01) {
		t.Errorf("得分 = %.2f，期望 70", res.Score)
	}
	if !almostEq(res.Dims[DimDrilling], 100, 1e-9) {
		t.Errorf("进尺完整度 = %.2f，期望 100", res.Dims[DimDrilling])
	}
	if !almostEq(res.Dims[DimSurvey], 50, 1e-9) {
		t.Errorf("测斜完整度 = %.2f，期望 50", res.Dims[DimSurvey])
	}
	if len(res.Deductions) != 5 {
		t.Errorf("应有 5 条扣分（除进尺外都低于 100），实得 %d", len(res.Deductions))
	}
	// 扣分合计 ≈ 100 − 70
	var sum float64
	for _, d := range res.Deductions {
		sum += d.Points
	}
	if !almostEq(sum, 30, 0.02) {
		t.Errorf("扣分合计 = %.2f，期望 30", sum)
	}
}

func TestQuality_SampleCoverCapped(t *testing.T) {
	// 样品总长超过孔深（超采）→ 覆盖度封顶 100，不因"多采"扣分
	res := QualityScore(QualityInput{
		HoleCount: 1, HoleWithDepth: 1, HoleWithSurvey: 1,
		TotalDepth: 100, SampleCovBase: 100, SampleTotalLen: 130,
		SampleCount: 10, SampleWithGrade: 10,
		SampleWithDensity: 10, SampleCompliant: 10,
	})
	if !almostEq(res.Dims[DimSampleCov], 100, 1e-9) {
		t.Errorf("超采时覆盖度 = %.2f，期望 100（封顶）", res.Dims[DimSampleCov])
	}
}

func TestQuality_NoSampleCovBase(t *testing.T) {
	// 无矿体段编录 → 样品覆盖没有分母，该维退出评分，不按 0 分拖累总分
	res := QualityScore(QualityInput{
		HoleCount: 10, HoleWithDepth: 10, HoleWithSurvey: 10,
		TotalDepth: 1000, SampleTotalLen: 0,
		SampleCount: 100, SampleWithGrade: 100,
		SampleWithDensity: 100, SampleCompliant: 100,
	})
	if !almostEq(res.Score, 100, 1e-6) {
		t.Errorf("无评分分母时总分 = %.2f，期望 100（该维退出）", res.Score)
	}
	if _, ok := res.Dims[DimSampleCov]; ok {
		t.Errorf("无评分分母时不应写入样品覆盖维度")
	}
	if len(res.Deductions) != 1 || res.Deductions[0].Points != 0 {
		t.Errorf("应有一条 0 分说明项，实得 %+v", res.Deductions)
	}
}

func TestQuality_SampleCoverUsesOreBase(t *testing.T) {
	// 回归：分母必须是矿体段总长，不能再退回全孔深（南坪库 15.2% 的假扣分）
	res := QualityScore(QualityInput{
		HoleCount: 1, HoleWithDepth: 1, HoleWithSurvey: 1,
		TotalDepth: 1000, SampleCovBase: 100, SampleTotalLen: 100,
		SampleCount: 10, SampleWithGrade: 10,
		SampleWithDensity: 10, SampleCompliant: 10,
	})
	if !almostEq(res.Dims[DimSampleCov], 100, 1e-9) {
		t.Errorf("矿体段采满时覆盖度 = %.2f，期望 100（不能按全孔深算成 10）", res.Dims[DimSampleCov])
	}
}
