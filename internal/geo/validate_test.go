package geo

import (
	"testing"

	"github.com/daoyuntech/webmine/internal/kernel/errs"
)

func TestValidateCollar(t *testing.T) {
	cases := []struct {
		name     string
		holeType string
		depth    float64
		azimuth  float64
		dip      float64
		holeNo   string
		wantCode int // 0 = 通过
	}{
		{"合法斜孔", "inclined", 300, 45, -60, "ZK-001", 0},
		{"合法直孔", "vertical", 300, 0, -90, "ZK-002", 0},
		{"直孔倾角非-90", "vertical", 300, 0, -80, "ZK-003", 10001},
		{"孔深为0", "inclined", 0, 45, -60, "ZK-004", 10001},
		{"方位角越界", "inclined", 300, 360, -60, "ZK-005", 10001},
		{"倾角越界", "inclined", 300, 45, -95, "ZK-006", 10001},
		{"孔号含中文", "inclined", 300, 45, -60, "钻孔1", 10001},
		{"非法孔别", "bent", 300, 45, -60, "ZK-007", 10001},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			e := ValidateCollar(c.holeType, c.depth, c.azimuth, c.dip, c.holeNo)
			if c.wantCode == 0 {
				if e != nil {
					t.Fatalf("期望通过，实得 %v", e)
				}
				return
			}
			if e == nil {
				t.Fatalf("期望错误码 %d，实得通过", c.wantCode)
			}
			if e.Code != c.wantCode {
				t.Fatalf("期望码 %d，实得 %d（%s）", c.wantCode, e.Code, e.Msg)
			}
		})
	}
}

func TestValidateSurveys(t *testing.T) {
	valid := []SurveyPointIn{
		{Depth: 0, Azimuth: 45, Dip: -60},
		{Depth: 50, Azimuth: 46, Dip: -62},
		{Depth: 100, Azimuth: 47, Dip: -65},
	}
	if e := ValidateSurveys(valid, 300); e != nil {
		t.Fatalf("合法测斜应通过，实得 %v", e)
	}

	// 超孔深 → 40010
	overHole := []SurveyPointIn{{Depth: 0, Azimuth: 0, Dip: -90}, {Depth: 350, Azimuth: 0, Dip: -90}}
	if e := ValidateSurveys(overHole, 300); e == nil || e.Code != errs.CodeTrajOverHole {
		t.Fatalf("超孔深应报 40010，实得 %v", e)
	}

	// 深度倒挂 → 40015
	reverse := []SurveyPointIn{{Depth: 100, Azimuth: 0, Dip: -90}, {Depth: 50, Azimuth: 0, Dip: -90}}
	if e := ValidateSurveys(reverse, 300); e == nil || e.Code != errs.CodeDepthReverse {
		t.Fatalf("深度倒挂应报 40015，实得 %v", e)
	}

	// 深度相等（不严格递增）→ 40015
	equal := []SurveyPointIn{{Depth: 50, Azimuth: 0, Dip: -90}, {Depth: 50, Azimuth: 0, Dip: -90}}
	if e := ValidateSurveys(equal, 300); e == nil || e.Code != errs.CodeDepthReverse {
		t.Fatalf("深度相等应报 40015，实得 %v", e)
	}
}

func TestValidateSample(t *testing.T) {
	// 合法
	if e := ValidateSample(SampleIn{SampleNo: "S1", DepthFrom: 10, DepthTo: 12}, 300); e != nil {
		t.Fatalf("合法样品应通过，实得 %v", e)
	}
	// 倒挂 → 40015
	if e := ValidateSample(SampleIn{SampleNo: "S2", DepthFrom: 20, DepthTo: 15}, 300); e == nil || e.Code != errs.CodeDepthReverse {
		t.Fatalf("倒挂应报 40015，实得 %v", e)
	}
	// 超孔深 → 40003
	if e := ValidateSample(SampleIn{SampleNo: "S3", DepthFrom: 290, DepthTo: 310}, 300); e == nil || e.Code != errs.CodeSampleOverHole {
		t.Fatalf("超孔深应报 40003，实得 %v", e)
	}
	// 起点为负
	if e := ValidateSample(SampleIn{SampleNo: "S4", DepthFrom: -1, DepthTo: 10}, 300); e == nil || e.Code != errs.CodeBadParam {
		t.Fatalf("负起点应报 10001，实得 %v", e)
	}
}

func TestValidateSampleRange(t *testing.T) {
	lith := map[string]bool{"L1": true, "L2": true}

	// 不重叠 + 合法岩性
	ok := []SampleIn{
		{SampleNo: "A", DepthFrom: 0, DepthTo: 10, LithCode: "L1"},
		{SampleNo: "B", DepthFrom: 10, DepthTo: 20, LithCode: "L2"},
	}
	if e := ValidateSampleRange(ok, lith); e != nil {
		t.Fatalf("不重叠应通过，实得 %v", e)
	}

	// 重叠 → 40002
	overlap := []SampleIn{
		{SampleNo: "A", DepthFrom: 0, DepthTo: 10},
		{SampleNo: "B", DepthFrom: 8, DepthTo: 15},
	}
	if e := ValidateSampleRange(overlap, lith); e == nil || e.Code != errs.CodeSampleOverlap {
		t.Fatalf("重叠应报 40002，实得 %v", e)
	}

	// 非法岩性 → 40011
	badLith := []SampleIn{{SampleNo: "A", DepthFrom: 0, DepthTo: 10, LithCode: "XX"}}
	if e := ValidateSampleRange(badLith, lith); e == nil || e.Code != errs.CodeLithBad {
		t.Fatalf("非法岩性应报 40011，实得 %v", e)
	}
}

func TestValidateGrade(t *testing.T) {
	// 合法
	v := 1.23
	if e := ValidateGrade(&v, "g/t"); e != nil {
		t.Fatalf("合法品位应通过，实得 %v", e)
	}
	// 负值 → 40004
	neg := -0.5
	if e := ValidateGrade(&neg, "g/t"); e == nil || e.Code != errs.CodeGradeOutRange {
		t.Fatalf("负品位应报 40004，实得 %v", e)
	}
	// 百分比超 100 → 40004
	over := 150.0
	if e := ValidateGrade(&over, "%"); e == nil || e.Code != errs.CodeGradeOutRange {
		t.Fatalf("品位超 100%% 应报 40004，实得 %v", e)
	}
	// 空品位允许（统计时显式标注）
	if e := ValidateGrade(nil, "g/t"); e != nil {
		t.Fatalf("空品位应允许，实得 %v", e)
	}
	// 非法单位
	if e := ValidateGrade(&v, "oz"); e == nil || e.Code != errs.CodeBadParam {
		t.Fatalf("非法单位应报 10001，实得 %v", e)
	}
}

func TestValidateDensity(t *testing.T) {
	// 合法
	if e := ValidateDensity(2.65, nil); e != nil {
		t.Fatalf("合法体重应通过，实得 %v", e)
	}
	// 越界 → 40037
	if e := ValidateDensity(0.5, nil); e == nil || e.Code != errs.CodeDensityRange {
		t.Fatalf("体重 0.5 应报 40037，实得 %v", e)
	}
	if e := ValidateDensity(6.0, nil); e == nil || e.Code != errs.CodeDensityRange {
		t.Fatalf("体重 6.0 应报 40037，实得 %v", e)
	}
	// 湿度越界
	m := 120.0
	if e := ValidateDensity(2.65, &m); e == nil || e.Code != errs.CodeBadParam {
		t.Fatalf("湿度 120 应报 10001，实得 %v", e)
	}
}

func TestValidateDataset(t *testing.T) {
	if e := ValidateDataset("drillhole", "DB-01", "主矿钻孔库", []string{"Au", "Ag"}); e != nil {
		t.Fatalf("合法数据集应通过，实得 %v", e)
	}
	// 空元素清单
	if e := ValidateDataset("drillhole", "DB-01", "主矿", []string{}); e == nil || e.Code != errs.CodeBadParam {
		t.Fatalf("空元素清单应报 10001，实得 %v", e)
	}
	// 非法类型
	if e := ValidateDataset("block", "DB-01", "主矿", []string{"Au"}); e == nil || e.Code != errs.CodeBadParam {
		t.Fatalf("非法类型应报 10001，实得 %v", e)
	}
	// 非法元素代号
	if e := ValidateDataset("drillhole", "DB-01", "主矿", []string{"1Au"}); e == nil || e.Code != errs.CodeBadParam {
		t.Fatalf("非法元素代号应报 10001，实得 %v", e)
	}
}

func TestNormalizeTrajectoryMethod(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"", "min_curvature"},
		{"   ", "min_curvature"},
		{"min_curvature", "min_curvature"},
		{"linear", "linear"},
		{"tangent", "tangent"},
		{"Min_Curvature", "Min_Curvature"}, // 不做大小写规整，交给 ck 约束兜底
	}
	for _, c := range cases {
		if got := NormalizeTrajectoryMethod(c.in); got != c.want {
			t.Fatalf("NormalizeTrajectoryMethod(%q) = %q，期望 %q", c.in, got, c.want)
		}
	}
}
