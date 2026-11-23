package calc

import (
	"math"
	"testing"
	"time"
)

// ===== 设计算例（ALG-08 表 361/362）=====

// alg08Samples 单孔 6 个样品（0~5.4 m），垂直孔穿水平矿体（factor=1）。
// 品位：4.0 / 0.2 / 2.6 / 0.1 / 3.2 / 0.3
func alg08Samples() []DelineateSample {
	raw := []struct {
		from, to, grade float64
	}{
		{0.0, 0.8, 4.0},
		{0.8, 1.4, 0.2},
		{1.4, 3.0, 2.6},
		{3.0, 3.6, 0.1},
		{3.6, 4.4, 3.2},
		{4.4, 5.4, 0.3},
	}
	out := make([]DelineateSample, 0, len(raw))
	for i, r := range raw {
		g := r.grade
		out = append(out, DelineateSample{
			SampleNo:   string(rune('1' + i)),
			DepthFrom:  r.from,
			DepthTo:    r.to,
			GradeValue: &g,
			GradeRaw:   &g,
			LithCode:   "MAG",
		})
	}
	return out
}

func alg08Scheme() DelineateScheme {
	return DelineateScheme{
		ElementCode:         "Au",
		CutoffGrade:         1.0,
		IndustrialGrade:     2.0,
		MinMinableThickness: 1.0,
		MaxInternalWaste:    1.0,
		MinableByMerge:      true,
		Mode:                "grade",
	}
}

// TestDelineate_Alg08Example 设计算例逐项对账。
//
// 这个算例的价值：尾端夹石长度恰好等于允许值（1.0 m），若实现只判"长度 ≤ 允许"
// 就并入，品位会掉到 1.9259（< 工业品位 2.0），整段报废或品位错报。
// 必须"先暂并入、后按品位回退"。
func TestDelineate_Alg08Example(t *testing.T) {
	res, err := Delineate(DelineateInput{Scheme: alg08Scheme(), Samples: alg08Samples()})
	if err != nil {
		t.Fatalf("圈矿失败：%v", err)
	}
	if len(res.Segments) != 1 {
		t.Fatalf("应圈出 1 段，实得 %d 段：%+v", len(res.Segments), res.Segments)
	}
	seg := res.Segments[0]
	if math.Abs(seg.DepthFrom-0) > 1e-9 || math.Abs(seg.DepthTo-4.4) > 1e-6 {
		t.Errorf("段边界应为 [0, 4.4]，实得 [%.4f, %.4f]", seg.DepthFrom, seg.DepthTo)
	}
	if math.Abs(seg.Length-4.4) > 1e-3 {
		t.Errorf("seg_length 应为 4.400，实得 %.4f", seg.Length)
	}
	if math.Abs(seg.WasteLength-1.2) > 1e-6 {
		t.Errorf("waste_length 应为 1.200（两段内部夹石），实得 %.4f", seg.WasteLength)
	}
	if g := seg.Grades["Au"]; math.Abs(g-2.2955) > 1e-4 {
		t.Errorf("段加权品位应为 2.2955，实得 %.6f", g)
	}
	if seg.ThinRich {
		t.Error("本段厚度充足，不应标记薄而富")
	}
	// 理由链必须能回答"为什么起点在这里、为什么尾端夹石被剔回"
	if len(seg.Evidence) == 0 {
		t.Fatal("应生成理由链")
	}
	var hasStart, hasEnd, hasWaste bool
	for _, e := range seg.Evidence {
		switch e.Kind {
		case "start":
			hasStart = true
		case "end":
			hasEnd = true
		case "waste":
			hasWaste = true
		}
	}
	if !hasStart || !hasEnd || !hasWaste {
		t.Errorf("理由链应含 start/end/waste，实得 %+v", seg.Evidence)
	}
}

// TestDelineate_AllORE 单测要点①：全 ORE → 一段。
func TestDelineate_AllORE(t *testing.T) {
	samples := make([]DelineateSample, 3)
	for i := range samples {
		g := 3.0
		samples[i] = DelineateSample{
			SampleNo:  string(rune('A' + i)),
			DepthFrom: float64(i), DepthTo: float64(i + 1),
			GradeValue: &g, GradeRaw: &g, LithCode: "MAG",
		}
	}
	res, err := Delineate(DelineateInput{Scheme: alg08Scheme(), Samples: samples})
	if err != nil {
		t.Fatalf("圈矿失败：%v", err)
	}
	if len(res.Segments) != 1 || math.Abs(res.Segments[0].Length-3) > 1e-9 {
		t.Fatalf("全 ORE 应圈出 1 段 3 m，实得 %+v", res.Segments)
	}
	if res.Segments[0].WasteLength != 0 {
		t.Errorf("无夹石，waste_length 应为 0")
	}
}

// TestDelineate_AllWASTE 单测要点②：全 WASTE → 0 段（50021 由调用方给）。
func TestDelineate_AllWASTE(t *testing.T) {
	samples := make([]DelineateSample, 3)
	for i := range samples {
		g := 0.1
		samples[i] = DelineateSample{
			SampleNo:  string(rune('A' + i)),
			DepthFrom: float64(i), DepthTo: float64(i + 1),
			GradeValue: &g, GradeRaw: &g, LithCode: "MAG",
		}
	}
	res, err := Delineate(DelineateInput{Scheme: alg08Scheme(), Samples: samples})
	if err != nil {
		t.Fatalf("全废石不该报错（0 段由调用方转 50021）：%v", err)
	}
	if len(res.Segments) != 0 {
		t.Fatalf("应 0 段，实得 %d", len(res.Segments))
	}
}

// TestDelineate_WasteEqualLimit 单测要点③：夹石恰好 = 上限 → 并入（用 ≤）。
func TestDelineate_WasteEqualLimit(t *testing.T) {
	// ORE 1.0m(4.0) / WASTE 1.0m(0.1) / ORE 1.0m(4.0)：夹石 1.0 = 上限
	grades := []float64{4.0, 0.1, 4.0}
	res := runSimple(t, grades, []float64{0, 1, 2}, alg08Scheme())
	if len(res.Segments) != 1 {
		t.Fatalf("夹石等于上限应并入成 1 段，实得 %d 段", len(res.Segments))
	}
	if math.Abs(res.Segments[0].WasteLength-1.0) > 1e-9 {
		t.Errorf("waste_length 应为 1.0，实得 %.3f", res.Segments[0].WasteLength)
	}
}

// TestDelineate_WasteOverLimit 单测要点④：夹石 +0.001 → 切断成两段。
func TestDelineate_WasteOverLimit(t *testing.T) {
	grades := []float64{4.0, 0.1, 4.0}
	from := []float64{0, 1, 2.001}
	res := runSimple(t, grades, from, alg08Scheme())
	if len(res.Segments) != 2 {
		t.Fatalf("夹石 1.001 > 上限 1.0 应切断成 2 段，实得 %d 段", len(res.Segments))
	}
}

// TestDelineate_HeadWasteRetreat 单测要点⑥：头端夹石并入后品位不足 → 回退。
func TestDelineate_HeadWasteRetreat(t *testing.T) {
	// 头端 1.0m(0.1) + ORE 1.0m(2.2)
	// 含头端：0.1+2.2 = 1.15 < 2.0，剔回头端：2.2 ≥ 2.0 ✓
	grades := []float64{0.1, 2.2}
	res := runSimple(t, grades, []float64{0, 1}, alg08Scheme())
	if len(res.Segments) != 1 {
		t.Fatalf("应圈出 1 段，实得 %d", len(res.Segments))
	}
	seg := res.Segments[0]
	if math.Abs(seg.DepthFrom-1.0) > 1e-9 {
		t.Errorf("头端夹石应被剔回，段起点应为 1.0，实得 %.3f", seg.DepthFrom)
	}
	if math.Abs(seg.WasteLength) > 1e-9 {
		t.Errorf("剔回后 waste_length 应为 0，实得 %.3f", seg.WasteLength)
	}
}

// TestDelineate_ThinRichRescued 米百分值救回：0.8 m / 4.0 → T·g = 3.2 ≥ 1.0×2.0。
func TestDelineate_ThinRichRescued(t *testing.T) {
	res := runSimpleSamples(t, []DelineateSample{mkSample("A", 0, 0.8, 4.0, "MAG")}, alg08Scheme())
	if len(res.Segments) != 1 {
		t.Fatalf("薄而富应被米百分值救回，实得 %d 段", len(res.Segments))
	}
	if !res.Segments[0].ThinRich {
		t.Error("应标记 thin_rich")
	}
}

// TestDelineate_ThinPoorDropped 薄且不富 → 不圈入（够品位则进表外矿）。
func TestDelineate_ThinPoorDropped(t *testing.T) {
	// 0.8 m / 2.2 → T·g = 1.76 < 2.0；且 2.2 > 边界 1.0 → 表外矿
	res := runSimpleSamples(t, []DelineateSample{mkSample("A", 0, 0.8, 2.2, "MAG")}, alg08Scheme())
	if len(res.Segments) != 0 {
		t.Fatalf("薄且不富不应圈入，实得 %d 段", len(res.Segments))
	}
	if len(res.TableOut) != 1 {
		t.Errorf("够品位但厚度不足应进表外矿，实得 %d 条", len(res.TableOut))
	}
}

// TestDelineate_MergeOnceNoLoop 单测要点⑦：多段互可合并时不死循环（最多合并 1 次）。
func TestDelineate_MergeOnceNoLoop(t *testing.T) {
	// 5 个薄段（0.4 m / 3.0），每段 T·g = 1.2 ≥ 2.0? 1.2 < 2.0 → 靠合并
	// 合并后 0.8 m / 3.0 → 2.4 ≥ 2.0 ✓
	grades := []float64{3.0, 0.1, 3.0, 0.1, 3.0, 0.1, 3.0, 0.1, 3.0}
	from := []float64{0, 0.4, 0.5, 0.9, 1.0, 1.4, 1.5, 1.9, 2.0}
	done := make(chan *DelineateResult, 1)
	go func() {
		res, err := Delineate(DelineateInput{
			Scheme:  alg08Scheme(),
			Samples: buildSamples(grades, from),
		})
		if err != nil {
			done <- nil
			return
		}
		done <- res
	}()
	select {
	case res := <-done:
		if res == nil {
			t.Fatal("圈矿失败")
		}
		// 只要不挂起、结果段数有限即可（合并上限 1 次是设计约束，不是段数约束）
		if len(res.Segments) > 5 {
			t.Errorf("段数不应超过输入矿段数，实得 %d", len(res.Segments))
		}
	case <-timeoutAfter(t):
		t.Fatal("圈矿出现死循环（合并未设上限）")
	}
}

// TestDelineate_InvalidScheme 指标非法 → 50020 语义。
func TestDelineate_InvalidScheme(t *testing.T) {
	cases := []struct {
		name string
		mut  func(*DelineateScheme)
	}{
		{"边界品位高于工业品位", func(s *DelineateScheme) { s.CutoffGrade, s.IndustrialGrade = 2.0, 1.0 }},
		{"最小可采厚度为 0", func(s *DelineateScheme) { s.MinMinableThickness = 0 }},
		{"夹石厚度为负", func(s *DelineateScheme) { s.MaxInternalWaste = -1 }},
		{"缺少判定元素", func(s *DelineateScheme) { s.ElementCode = "" }},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			s := alg08Scheme()
			c.mut(&s)
			if _, err := Delineate(DelineateInput{Scheme: s, Samples: alg08Samples()}); err == nil {
				t.Fatal("应报指标组合非法")
			}
		})
	}
}

// TestDelineate_LithologyHardBoundary 岩性模式：白名单外是硬边界，品位再高也不进矿体。
func TestDelineate_LithologyHardBoundary(t *testing.T) {
	s := alg08Scheme()
	s.Mode = "combined"
	s.LithCodes = []string{"MAG"}
	samples := []DelineateSample{
		mkSample("A", 0, 1, 5.0, "MAG"),
		mkSample("B", 1, 2, 9.0, "SLT"), // 高品位但岩性不在白名单
		mkSample("C", 2, 3, 5.0, "MAG"),
	}
	res, err := Delineate(DelineateInput{Scheme: s, Samples: samples})
	if err != nil {
		t.Fatalf("圈矿失败：%v", err)
	}
	if len(res.Segments) != 2 {
		t.Fatalf("岩性硬边界应把矿体切成 2 段，实得 %d 段：%+v", len(res.Segments), res.Segments)
	}
}

// TestDelineate_ExcludeBlocksJoin exclude 样品当废石且不可并入（即便长度小于上限）。
func TestDelineate_ExcludeBlocksJoin(t *testing.T) {
	s := alg08Scheme()
	g1, g2 := 5.0, 5.0
	samples := []DelineateSample{
		{SampleNo: "A", DepthFrom: 0, DepthTo: 1, GradeValue: &g1, GradeRaw: &g1, LithCode: "MAG"},
		// 0.5 m 的 exclude 样品：长度小于夹石上限，但它是被剔除的数据，不能并进来
		{SampleNo: "B", DepthFrom: 1, DepthTo: 1.5, GradeValue: &g2, GradeRaw: &g2, LithCode: "MAG", TopgradeMode: "exclude"},
		{SampleNo: "C", DepthFrom: 1.5, DepthTo: 2.5, GradeValue: &g1, GradeRaw: &g1, LithCode: "MAG"},
	}
	res, err := Delineate(DelineateInput{Scheme: s, Samples: samples})
	if err != nil {
		t.Fatalf("圈矿失败：%v", err)
	}
	if len(res.Segments) != 2 {
		t.Fatalf("exclude 样品应切断矿段，实得 %d 段", len(res.Segments))
	}
}

// ===== 辅助 =====

func runSimple(t *testing.T, grades, from []float64, s DelineateScheme) *DelineateResult {
	t.Helper()
	return runSimpleSamples(t, buildSamples(grades, from), s)
}

func runSimpleSamples(t *testing.T, samples []DelineateSample, s DelineateScheme) *DelineateResult {
	t.Helper()
	res, err := Delineate(DelineateInput{Scheme: s, Samples: samples})
	if err != nil {
		t.Fatalf("圈矿失败：%v", err)
	}
	return res
}

// buildSamples 按 1 m 等长样品造数据（from 给出起点，决定夹石长度）。
func buildSamples(grades, from []float64) []DelineateSample {
	out := make([]DelineateSample, len(grades))
	for i := range grades {
		g := grades[i]
		end := from[i] + 1
		if i+1 < len(from) {
			end = from[i+1]
		}
		out[i] = DelineateSample{
			SampleNo: string(rune('A' + i)), DepthFrom: from[i], DepthTo: end,
			GradeValue: &g, GradeRaw: &g, LithCode: "MAG",
		}
	}
	return out
}

func mkSample(no string, from, to float64, grade float64, lith string) DelineateSample {
	g := grade
	return DelineateSample{
		SampleNo: no, DepthFrom: from, DepthTo: to,
		GradeValue: &g, GradeRaw: &g, LithCode: lith,
	}
}

func timeoutAfter(t *testing.T) <-chan time.Time {
	t.Helper()
	return time.After(3 * time.Second)
}
