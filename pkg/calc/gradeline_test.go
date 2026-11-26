// gradeline_test.go ALG-25 的单测。
//
// 用例直接抄设计 8.6 ALG-25 的算例与三条反例——那四组数是**唯一权威**，
// 自己另编一组数只能证明实现自洽，证明不了口径对。
package calc

import (
	"errors"
	"math"
	"testing"
)

func gp(pairs ...[2]float64) []GradePoint {
	out := make([]GradePoint, 0, len(pairs))
	for _, p := range pairs {
		out = append(out, GradePoint{L: p[0], Z: p[1]})
	}
	return out
}

// TestBuildGradeLineDesignCase 设计算例：三点等坡 5‰。
func TestBuildGradeLineDesignCase(t *testing.T) {
	res, err := BuildGradeLine(gp([2]float64{0, 100}, [2]float64{25, 100.125}, [2]float64{50, 100.25}),
		GradeOptions{MaxSlope: 0.15, TolResidual: 0.05})
	if err != nil {
		t.Fatalf("算例不应报错：%v", err)
	}
	if got := res.Segments[0].Slope; math.Abs(got-0.005) > 1e-9 {
		t.Errorf("i₁ 应为 0.0050，实得 %.6f", got)
	}
	if got := res.Segments[1].Slope; math.Abs(got-0.005) > 1e-9 {
		t.Errorf("i₂ 应为 0.0050，实得 %.6f", got)
	}
	if math.Abs(res.AvgSlope-0.005) > 1e-9 {
		t.Errorf("i_avg 应为 0.0050，实得 %.6f", res.AvgSlope)
	}
	if math.Abs(res.MaxSlope-0.005) > 1e-9 {
		t.Errorf("max_slope 应为 0.0050，实得 %.6f", res.MaxSlope)
	}
	if !res.IsMonotonic {
		t.Error("等坡腰线应判定单调")
	}
	if res.Direction != "up" {
		t.Errorf("坡向应为 up，实得 %q", res.Direction)
	}
	if res.MaxResidual > 1e-9 {
		t.Errorf("等坡腰线残差应为 0，实得 %.6f", res.MaxResidual)
	}
	if len(res.Issues) != 0 {
		t.Errorf("算例不应有任何判定，实得 %+v", res.Issues)
	}
	if res.TotalLength != 50 || math.Abs(res.TotalRise-0.25) > 1e-9 {
		t.Errorf("总长/总高差应为 50 / 0.25，实得 %v / %v", res.TotalLength, res.TotalRise)
	}
}

// TestBuildGradeLineFlat 设计单测要点①：水平腰线 → flat。
func TestBuildGradeLineFlat(t *testing.T) {
	res, err := BuildGradeLine(gp([2]float64{0, 1000}, [2]float64{30, 1000}, [2]float64{60, 1000}), GradeOptions{})
	if err != nil {
		t.Fatalf("不应报错：%v", err)
	}
	if res.Direction != "flat" {
		t.Errorf("水平腰线坡向应为 flat，实得 %q", res.Direction)
	}
	if res.AvgSlope != 0 || res.MaxSlope != 0 {
		t.Errorf("水平腰线坡度应为 0，实得 avg=%v max=%v", res.AvgSlope, res.MaxSlope)
	}
	if !res.IsMonotonic {
		t.Error("水平腰线应判定单调（全零段不构成反向）")
	}
}

// TestBuildGradeLineSingleSegment 设计单测要点②：两点（单段）。
func TestBuildGradeLineSingleSegment(t *testing.T) {
	res, err := BuildGradeLine(gp([2]float64{0, 100}, [2]float64{40, 100.2}), GradeOptions{})
	if err != nil {
		t.Fatalf("两点腰线不应报错：%v", err)
	}
	if len(res.Segments) != 1 {
		t.Fatalf("应只有 1 段，实得 %d", len(res.Segments))
	}
	if math.Abs(res.AvgSlope-0.005) > 1e-9 {
		t.Errorf("单段 i_avg 应为 0.005，实得 %.6f", res.AvgSlope)
	}
	// 单段没有中间点也没有折角：残差与折角必须都是 0，否则两点腰线会天天误报。
	if res.MaxResidual != 0 || res.MaxKink != 0 {
		t.Errorf("单段残差/折角应为 0，实得 %v / %v", res.MaxResidual, res.MaxKink)
	}
	if len(res.Issues) != 0 {
		t.Errorf("单段不应有判定，实得 %+v", res.Issues)
	}
}

// TestBuildGradeLineUnevenSegments 设计单测要点③：段长不等时 i_avg ≠ 段坡度平均。
//
// 10 m @ 1% + 40 m @ 3%：
//
//	i_avg = (1.3 − 0) / 50 = 0.026
//	段算术平均 = (0.01 + 0.03) / 2 = 0.02
//
// 这 0.006 的差（30%）就是设计 C1 要单列一条的理由。
func TestBuildGradeLineUnevenSegments(t *testing.T) {
	res, err := BuildGradeLine(gp([2]float64{0, 0}, [2]float64{10, 0.1}, [2]float64{50, 1.3}), GradeOptions{})
	if err != nil {
		t.Fatalf("不应报错：%v", err)
	}
	if math.Abs(res.AvgSlope-0.026) > 1e-9 {
		t.Errorf("i_avg 应为 0.026，实得 %.6f", res.AvgSlope)
	}
	if math.Abs(res.MaxSlope-0.03) > 1e-9 {
		t.Errorf("max_slope 应为 0.03，实得 %.6f", res.MaxSlope)
	}
	segAvg := (res.Segments[0].Slope + res.Segments[1].Slope) / 2
	if math.Abs(segAvg-0.02) > 1e-9 {
		t.Fatalf("段坡度平均应为 0.02（用于反证），实得 %.6f", segAvg)
	}
	if math.Abs(res.AvgSlope-segAvg) < 1e-6 {
		t.Error("i_avg 与段坡度平均必须不同：段长不等时两者差 30%")
	}
}

// TestBuildGradeLineHump 设计反例 1：第三点 100.100 → 驼峰（70006）。
func TestBuildGradeLineHump(t *testing.T) {
	res, err := BuildGradeLine(gp([2]float64{0, 100}, [2]float64{25, 100.125}, [2]float64{50, 100.1}),
		GradeOptions{MaxSlope: 0.15, TolResidual: 0.05})
	if err != nil {
		t.Fatalf("驼峰是业务判定，不应返回 error：%v", err)
	}
	if res.IsMonotonic {
		t.Error("+0.50% 后接 −0.10%，应判定非单调")
	}
	hit := false
	for _, it := range res.Issues {
		if it.Kind == GradeNonMonotonic {
			hit = true
			if !it.Blocking {
				t.Error("驼峰必须阻断保存")
			}
			if it.Index != 3 {
				t.Errorf("反向段应定位到第 3 点，实得第 %d 点", it.Index)
			}
		}
	}
	if !hit {
		t.Errorf("应报 non_monotonic，实得 %+v", res.Issues)
	}
}

// TestBuildGradeLineCopyTypo 设计反例 2：第三点 100.310 → 抄错点（70012）。
//
// 这条是本文件头那段矛盾的落地验证：按「首末坡线残差」算，末点残差恒为 0，
// 检不出来；靠「折角偏差」才得到设计给的 +0.060 m。
func TestBuildGradeLineCopyTypo(t *testing.T) {
	res, err := BuildGradeLine(gp([2]float64{0, 100}, [2]float64{25, 100.125}, [2]float64{50, 100.31}),
		GradeOptions{MaxSlope: 0.15, TolResidual: 0.05})
	if err != nil {
		t.Fatalf("抄错点是业务判定，不应返回 error：%v", err)
	}
	// 首末坡线残差：**末点**恒为 0（它就在连线上），中间点是 −0.030 m（未超容差）。
	// 这条断言把"为什么必须加折角判据"钉住：只靠首末残差，末点抄错时 max|r| 只有
	// 中间那 30 mm，低于 50 mm 容差，检查会安静地放行。
	if res.Residuals[2] > 1e-9 || res.Residuals[2] < -1e-9 {
		t.Errorf("末点相对首末坡线的残差应恒为 0，实得 %.6f（说明实现改了基准，需重新核对设计）",
			res.Residuals[2])
	}
	if math.Abs(res.MaxResidual-0.03) > 1e-6 {
		t.Errorf("中间点残差应为 −0.030 m（绝对值 0.03），实得 %.6f", res.MaxResidual)
	}
	if math.Abs(res.MaxKink-0.06) > 1e-6 {
		t.Errorf("折角偏差应为 +0.060 m，实得 %.6f", res.MaxKink)
	}
	hit := false
	for _, it := range res.Issues {
		if it.Kind == GradeResidualExceeded && it.Index == 3 {
			hit = true
			if !it.Blocking {
				t.Error("残差超限必须阻断保存")
			}
		}
	}
	if !hit {
		t.Errorf("应报第 3 点 residual_exceeded，实得 %+v", res.Issues)
	}
}

// TestBuildGradeLineSlopeExceeded 设计反例 3：16% → 70007 仅警告。
func TestBuildGradeLineSlopeExceeded(t *testing.T) {
	res, err := BuildGradeLine(gp([2]float64{0, 100}, [2]float64{25, 104}, [2]float64{50, 108}),
		GradeOptions{MaxSlope: 0.15, TolResidual: 0.05})
	if err != nil {
		t.Fatalf("坡度超限不应返回 error：%v", err)
	}
	blocking := res.Blocking()
	if len(blocking) != 0 {
		t.Errorf("坡度超限仅警告，不应阻断，实得 %+v", blocking)
	}
	hit := false
	for _, it := range res.Issues {
		if it.Kind == GradeSlopeExceeded {
			hit = true
			if it.Blocking {
				t.Error("70007 必须是告警而非阻断")
			}
		}
	}
	if !hit {
		t.Errorf("应报 slope_exceeded，实得 %+v", res.Issues)
	}
	if len(res.Warnings) == 0 {
		t.Error("告警文案要进 Warnings，界面才显示得出来")
	}
	if math.Abs(res.MaxSlope-0.16) > 1e-9 {
		t.Errorf("max_slope 应为 0.16，实得 %.6f", res.MaxSlope)
	}
}

// TestBuildGradeLineNotIncreasing 设计单测要点⑤：里程非递增 → 70002。
func TestBuildGradeLineNotIncreasing(t *testing.T) {
	for _, tc := range []struct {
		name string
		pts  []GradePoint
	}{
		{"回退", gp([2]float64{0, 100}, [2]float64{30, 100.1}, [2]float64{20, 100.2})},
		{"重复", gp([2]float64{0, 100}, [2]float64{30, 100.1}, [2]float64{30, 100.2})},
	} {
		t.Run(tc.name, func(t *testing.T) {
			res, err := BuildGradeLine(tc.pts, GradeOptions{})
			if err == nil {
				t.Fatal("里程非递增必须报错")
			}
			if !errors.Is(err, ErrGradeParam) {
				t.Errorf("应是 ErrGradeParam，实得 %v", err)
			}
			if res == nil || len(res.Issues) == 0 {
				t.Fatal("即使报错也要返回定位信息，界面才能指出第几个点")
			}
			if res.Issues[0].Kind != GradeNotIncreasing || res.Issues[0].Index != 3 {
				t.Errorf("应定位到第 3 点 not_increasing，实得 %+v", res.Issues[0])
			}
		})
	}
}

// TestBuildGradeLineTooFewPoints 点数不足是参数错，不是业务判定。
func TestBuildGradeLineTooFewPoints(t *testing.T) {
	if _, err := BuildGradeLine(gp([2]float64{0, 100}), GradeOptions{}); err == nil {
		t.Fatal("一个点必须报错")
	}
}

// TestBuildGradeLineStoredAsDecimal 设计单测要点⑥：坡度存小数不存百分数。
func TestBuildGradeLineStoredAsDecimal(t *testing.T) {
	res, err := BuildGradeLine(gp([2]float64{0, 100}, [2]float64{50, 100.25}), GradeOptions{})
	if err != nil {
		t.Fatalf("不应报错：%v", err)
	}
	// 5‰ 存 0.005。若哪天有人"顺手"改成 0.5（百分数），这条会立刻红。
	if res.AvgSlope >= 1 || res.MaxSlope >= 1 {
		t.Errorf("坡度必须是小数（0.005），不是百分数（0.5）：avg=%v max=%v", res.AvgSlope, res.MaxSlope)
	}
}

// TestBuildGradeLineDownhill 下坡：avg 为负、direction=down。
func TestBuildGradeLineDownhill(t *testing.T) {
	res, err := BuildGradeLine(gp([2]float64{0, 100.5}, [2]float64{50, 100}), GradeOptions{})
	if err != nil {
		t.Fatalf("不应报错：%v", err)
	}
	if res.AvgSlope >= 0 {
		t.Errorf("下坡 avg_slope 应为负，实得 %v", res.AvgSlope)
	}
	if res.Direction != "down" {
		t.Errorf("坡向应为 down，实得 %q", res.Direction)
	}
	if math.Abs(res.MaxSlope-0.01) > 1e-9 {
		t.Errorf("max_slope 取绝对值应为 0.01，实得 %v", res.MaxSlope)
	}
}

// TestProjectOnPolyline3 投影到折线：里程与垂距。
func TestProjectOnPolyline3(t *testing.T) {
	line := []Point3{{E: 0, N: 0, Z: 1000}, {E: 100, N: 0, Z: 1000}, {E: 100, N: 100, Z: 1000}}
	// 第一段中间偏 3 m。
	d, off, err := ProjectOnPolyline3(line, Point3{E: 40, N: 3, Z: 1000})
	if err != nil {
		t.Fatalf("不应报错：%v", err)
	}
	if math.Abs(d-40) > 1e-9 {
		t.Errorf("里程应为 40，实得 %.6f", d)
	}
	if math.Abs(off-3) > 1e-9 {
		t.Errorf("垂距应为 3，实得 %.6f", off)
	}
	// 第二段（转弯后）中间：折线在这里拐了 90°，点 (100,50) 落在第二段正中。
	d, _, err = ProjectOnPolyline3(line, Point3{E: 100, N: 50, Z: 1000})
	if err != nil {
		t.Fatalf("不应报错：%v", err)
	}
	if math.Abs(d-150) > 1e-9 {
		t.Errorf("里程应为 100+50=150，实得 %.6f", d)
	}
	if _, _, err := ProjectOnPolyline3([]Point3{{E: 0, N: 0, Z: 0}}, Point3{}); err == nil {
		t.Error("单点折线必须报错")
	}
}

// TestLineStringZWKTRejectsSinglePoint 单点成不了线。
func TestLineStringZWKTRejectsSinglePoint(t *testing.T) {
	if _, err := LineStringZWKT([]Point3{{E: 4530123.456, N: 512345.678, Z: 1000.5}}); err == nil {
		t.Fatal("单点折线必须报错")
	}
}

func TestLineStringZWKTFormat(t *testing.T) {
	wkt, err := LineStringZWKT([]Point3{{E: 4530123.456, N: 512345.678, Z: 1000.5}, {E: 4530143.456, N: 512345.678, Z: 1000.6}})
	if err != nil {
		t.Fatalf("不应报错：%v", err)
	}
	want := "LINESTRING Z(4530123.456 512345.678 1000.5,4530143.456 512345.678 1000.6)"
	if wkt != want {
		t.Errorf("WKT 格式不符\n实得 %s\n应为 %s", wkt, want)
	}
}
