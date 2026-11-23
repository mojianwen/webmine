package calc

import (
	"math"
	"testing"
)

// 依据设计 ALG-05 最小曲率法公式，但算例用「数据库约束口径」自建。
//
// dip 约定（迁移 0003 ck_hole_vertical_dip 权威）：水平=0、向下为负、-90=垂直向下。
// 极角 θ = 90° − |dip|（偏离垂直）。设计 ALG-05 原算例把 dip=0 当垂直（θ=|dip|），
// 与数据库约束相反，属文档内部矛盾——本测试不照抄那个算例，改用物理正确的期望值。
func TestTrajectoryVerticalHole(t *testing.T) {
	// 直孔 dip=-90（垂直向下）：无水平位移，ΔV=孔长
	in := TrajectoryInput{
		Collar:      Point3{E: 100, N: 200, Z: 500},
		HoleAzimuth: 30,
		HoleDip:     -90,
		Method:      "minimum_curvature",
		Surveys: []SurveyPoint{
			{Depth: 0, Azimuth: 30, Dip: -90},
			{Depth: 50, Azimuth: 30, Dip: -90},
		},
	}
	res := Trajectory(in)
	p := res.Points[1]
	if math.Abs(p.E-100) > 1e-9 || math.Abs(p.N-200) > 1e-9 {
		t.Errorf("直孔不应有水平位移，得 E=%f N=%f", p.E, p.N)
	}
	if math.Abs(p.Z-(500-50)) > 1e-9 {
		t.Errorf("直孔 ΔV 应为 50，得 Z=%f（期望 450）", p.Z)
	}
}

func TestTrajectoryHorizontalHole(t *testing.T) {
	// 水平孔 dip=0：ΔV=0，沿方位角水平前进
	in := TrajectoryInput{
		Collar: Point3{E: 0, N: 0, Z: 0},
		Method: "minimum_curvature",
		Surveys: []SurveyPoint{
			{Depth: 0, Azimuth: 0, Dip: 0},
			{Depth: 20, Azimuth: 0, Dip: 0},
		},
	}
	res := Trajectory(in)
	p := res.Points[1]
	if math.Abs(p.Z) > 1e-9 {
		t.Errorf("水平孔 ΔV 应为 0，得 %f", p.Z)
	}
	if math.Abs(p.N-20) > 1e-9 {
		t.Errorf("水平孔方位 0 → 沿 N 前进 20，得 N=%f", p.N)
	}
	if math.Abs(p.E) > 1e-9 {
		t.Errorf("水平孔方位 0 → ΔE=0，得 E=%f", p.E)
	}
}

func TestTrajectoryInclinedHole(t *testing.T) {
	// 斜孔：dip=-30（向下 30°），方位 90°（正东）
	// 单测段：孔口 (0,0,0) → 测点 depth=10
	// θ = 60°（偏离垂直），φ = 90°
	// ΔE = 10·sin60°·sin90° = 8.6603；ΔN = 10·sin60°·cos90° = 0
	// ΔV = 10·cos60° = 5.0000（垂直下潜 5m）
	in := TrajectoryInput{
		Collar: Point3{E: 0, N: 0, Z: 0},
		Method: "minimum_curvature",
		Surveys: []SurveyPoint{
			{Depth: 0, Azimuth: 90, Dip: -30},
			{Depth: 10, Azimuth: 90, Dip: -30},
		},
	}
	res := Trajectory(in)
	p := res.Points[1]
	if math.Abs(p.E-8.6603) > 1e-3 {
		t.Errorf("ΔE 得 %f，期望 8.6603", p.E)
	}
	if math.Abs(p.N) > 1e-9 {
		t.Errorf("方位 90° 时 ΔN=0，得 %f", p.N)
	}
	if math.Abs(p.Z+5.0) > 1e-3 {
		t.Errorf("ΔV 得 %f，期望 5.0（向下为负）", p.Z)
	}
}

func TestTrajectoryRFNoNaN(t *testing.T) {
	// β=0 必须精确触发 RF 极限分支，结果不含 NaN/Inf（最常见的漏写行）
	in := TrajectoryInput{
		Collar: Point3{E: 0, N: 0, Z: 0},
		Method: "minimum_curvature",
		Surveys: []SurveyPoint{
			{Depth: 0, Azimuth: 10, Dip: -85},
			{Depth: 10, Azimuth: 10, Dip: -85}, // 角度不变 → β=0
			{Depth: 20, Azimuth: 10, Dip: -85},
		},
	}
	res := Trajectory(in)
	for i, p := range res.Points {
		if math.IsNaN(p.E) || math.IsNaN(p.N) || math.IsNaN(p.Z) ||
			math.IsInf(p.E, 0) || math.IsInf(p.N, 0) || math.IsInf(p.Z, 0) {
			t.Errorf("第 %d 点含 NaN/Inf：%+v", i, p)
		}
	}
}

func TestTrajectoryDoglegWarning(t *testing.T) {
	// 狗腿角 > 60° 应告警
	in := TrajectoryInput{
		Collar: Point3{E: 0, N: 0, Z: 0},
		Method: "minimum_curvature",
		Surveys: []SurveyPoint{
			{Depth: 0, Azimuth: 0, Dip: -90}, // 垂直向下
			{Depth: 10, Azimuth: 0, Dip: 0},  // 水平 → 偏离垂直 90°，狗腿角 90°
		},
	}
	res := Trajectory(in)
	if len(res.DoglegWarnings) == 0 {
		t.Error("狗腿角 90° 应触发告警")
	} else if res.DoglegWarnings[0].Degrees < 60 {
		t.Errorf("告警角度应 > 60，得 %f", res.DoglegWarnings[0].Degrees)
	}
}

func TestLocateSample(t *testing.T) {
	points := []Point3{{E: 0, N: 0, Z: 0}, {E: 10, N: 0, Z: -10}}
	depths := []float64{0, 10}

	ok, tr := LocateSample(points, depths, 0, 10)
	if !ok {
		t.Fatal("样品 0~10 应能定位")
	}
	if tr.From.E != 0 || tr.To.E != 10 {
		t.Errorf("首末点应等于孔口与孔底，得 %+v %+v", tr.From, tr.To)
	}

	ok, tr = LocateSample(points, depths, 2, 4)
	if !ok {
		t.Fatal("样品 2~4 应能定位")
	}
	if math.Abs(tr.From.E-2) > 1e-9 || math.Abs(tr.To.E-4) > 1e-9 {
		t.Errorf("线性内插应得 E=2/4，实得 %+v", tr)
	}

	// 超出轨迹范围
	if ok, _ := LocateSample(points, depths, 5, 15); ok {
		t.Error("超出轨迹范围应定位失败")
	}
}
