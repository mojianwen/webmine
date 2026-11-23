package geo

import (
	"math"
	"testing"
)

// zk1Measured 南坪库 ZK1 的三个实测点（全库唯一有孔中测斜的孔）。
func zk1Measured() []surveyMeasuredPoint {
	return []surveyMeasuredPoint{
		{Depth: 0, Azimuth: 131.29, Dip: -86.40},
		{Depth: 91.30, Azimuth: 125.33, Dip: -80.70},
		{Depth: 141.20, Azimuth: 120.56, Dip: -73.20},
	}
}

func TestBuildSurveyShape(t *testing.T) {
	shape := buildSurveyShape(131.29, -86.40, 262.261, zk1Measured())
	if len(shape) != 3 {
		t.Fatalf("模板点应为 3 个，实得 %d", len(shape))
	}
	if math.Abs(shape[0].Ratio) > 1e-9 || math.Abs(shape[0].DipDelta) > 1e-9 {
		t.Fatalf("首点应为 0 比例 0 偏差，实得 %+v", shape[0])
	}
	if math.Abs(shape[1].DipDelta-5.70) > 1e-6 {
		t.Fatalf("第二点倾角差应为 +5.70，实得 %.4f", shape[1].DipDelta)
	}
	// 方位差 125.33-131.29 = -5.96，不能因为跨 0 被算成 354.04
	if math.Abs(shape[1].AzDelta+5.96) > 1e-6 {
		t.Fatalf("第二点方位差应为 -5.96，实得 %.4f", shape[1].AzDelta)
	}
}

func TestBuildSurveyShapeRejects(t *testing.T) {
	// 首点不在孔口：无法定义"相对孔口的变化"
	noCollar := []surveyMeasuredPoint{
		{Depth: 10, Azimuth: 130, Dip: -85},
		{Depth: 100, Azimuth: 125, Dip: -80},
	}
	if got := buildSurveyShape(130, -85, 300, noCollar); got != nil {
		t.Fatalf("首点深度不为 0 应拒绝建模，实得 %+v", got)
	}
	// 只有一个点
	if got := buildSurveyShape(130, -85, 300, noCollar[:1]); got != nil {
		t.Fatalf("单点应拒绝建模，实得 %+v", got)
	}
	// 孔深为 0
	if got := buildSurveyShape(130, -85, 0, zk1Measured()); got != nil {
		t.Fatalf("孔深 0 应拒绝建模，实得 %+v", got)
	}
}

func TestShapeAtKeepsLastValue(t *testing.T) {
	shape := buildSurveyShape(131.29, -86.40, 262.261, zk1Measured())
	dipDelta, azDelta := shapeAt(shape, 1.0)
	// 末点之后保持，不外推：不能出现比 13.2 更大的倾角差
	if math.Abs(dipDelta-13.20) > 1e-6 {
		t.Fatalf("孔底倾角差应保持末点 13.20，实得 %.4f", dipDelta)
	}
	if math.Abs(azDelta+10.73) > 1e-6 {
		t.Fatalf("孔底方位差应保持末点 -10.73，实得 %.4f", azDelta)
	}
}

func TestInferSurveyPoints(t *testing.T) {
	shape := buildSurveyShape(131.29, -86.40, 262.261, zk1Measured())
	pts := inferSurveyPoints(131.29, -86.40, 262.261, shape, 3, 20)
	if len(pts) != 3 {
		t.Fatalf("应生成 3 点，实得 %d", len(pts))
	}
	// 深度按 1/3、2/3、孔底
	wantDepth := []float64{87.420, 174.841, 262.261}
	for i, w := range wantDepth {
		if math.Abs(pts[i].Depth-w) > 1e-3 {
			t.Fatalf("第 %d 点深度应为 %.3f，实得 %.3f", i+1, w, pts[i].Depth)
		}
	}
	// 倾角必须单调变缓（不交叉），且都在合法范围
	for i := 1; i < len(pts); i++ {
		if pts[i].Dip < pts[i-1].Dip-1e-9 {
			t.Fatalf("倾角应随深度单调变缓，第 %d 点 %.2f < 第 %d 点 %.2f", i+1, pts[i].Dip, i, pts[i-1].Dip)
		}
	}
	for _, p := range pts {
		if p.Dip < -89.9 || p.Dip > 89.9 {
			t.Fatalf("倾角越界：%.2f", p.Dip)
		}
		if p.Azimuth < 0 || p.Azimuth >= 360 {
			t.Fatalf("方位越界：%.2f", p.Azimuth)
		}
	}
	// 第一点应落在 0 与第二实测点之间
	if pts[0].Dip <= -86.40 || pts[0].Dip >= -80.70 {
		t.Fatalf("首推算点倾角应在孔口与第二实测点之间，实得 %.2f", pts[0].Dip)
	}
}

func TestInferSurveyPointsClamp(t *testing.T) {
	// 模板本身弯得很大，maxDipDelta 必须把它封住
	shape := []surveyShape{
		{Ratio: 0, DipDelta: 0},
		{Ratio: 0.5, DipDelta: 30},
		{Ratio: 1, DipDelta: 40},
	}
	pts := inferSurveyPoints(90, -80, 300, shape, 3, 20)
	for _, p := range pts {
		if p.Dip > -80+20+1e-9 {
			t.Fatalf("倾角变化应被 maxDipDelta=20 封住，实得 %.2f", p.Dip)
		}
	}
}

func TestDropExistingDepth(t *testing.T) {
	existing := []HoleSurvey{
		{Depth: 0, Source: SurveySourceMeasured},
		{Depth: 87.42, Source: SurveySourceMeasured},
	}
	pts := []SurveyInferPoint{
		{Depth: 87.420, Azimuth: 130, Dip: -81},
		{Depth: 174.841, Azimuth: 128, Dip: -75},
	}
	got := dropExistingDepth(pts, existing)
	if len(got) != 1 || math.Abs(got[0].Depth-174.841) > 1e-6 {
		t.Fatalf("同深度点应被剔除，实得 %+v", got)
	}
}

func TestInferSurveyPointsNoShape(t *testing.T) {
	if got := inferSurveyPoints(90, -80, 300, nil, 3, 20); got != nil {
		t.Fatalf("无模板应返回空，实得 %+v", got)
	}
}

func TestScaleShape(t *testing.T) {
	shape := buildSurveyShape(131.29, -86.40, 262.261, zk1Measured())
	// 短孔 214 m：弯曲量按比例缩到约 0.816 倍
	got := scaleShape(shape, 214.0/262.261)
	if math.Abs(got[len(got)-1].DipDelta-13.20*214.0/262.261) > 1e-6 {
		t.Fatalf("缩放后末点倾角差不对：%.4f", got[len(got)-1].DipDelta)
	}
	if math.Abs(shape[len(shape)-1].DipDelta-13.20) > 1e-6 {
		t.Fatalf("缩放不应修改原模板，原值被改成 %.4f", shape[len(shape)-1].DipDelta)
	}
	// scale=1 直接返回原切片，不做无谓拷贝
	if got := scaleShape(shape, 1); &got[0] != &shape[0] {
		t.Fatal("scale=1 应原样返回")
	}
}
