package survey

import (
	"math"
	"strings"
	"testing"

	"github.com/daoyuntech/webmine/internal/kernel/errs"
	"github.com/daoyuntech/webmine/pkg/calc"
)

// straightTraverse 一条沿 +E 方向的水平导线：从 (0,0,1000) 到 (100,0,1000)。
//
// 全部期望值都按这条导线手算——不是从实现输出里抄回来。沿 +E 前进时右向是 (0,-1,0)，
// 所以断面的 U（右正）映射到世界 -N，V（上正）映射到世界 +Z。
func straightTraverse() []calc.Point3 {
	return []calc.Point3{{E: 0, N: 0, Z: 1000}, {E: 100, N: 0, Z: 1000}}
}

// near 浮点比较。
func near(a, b, tol float64) bool { return math.Abs(a-b) <= tol }

// TestBuildRectSection 矩形包络：面积/周长/世界坐标全部按解析值核对。
func TestBuildRectSection(t *testing.T) {
	in := OffsetRequest{
		StationSeq: 1, StepDist: 10,
		LeftDist: 1.2, RightDist: 1.2, UpHeight: 1.4, DownHeight: 1.0,
		SectionType: "rect", AdvanceMode: "centerline",
	}
	b, err := buildSectionForOffset(straightTraverse(), in)
	if err != nil {
		t.Fatalf("矩形断面生成失败：%v", err)
	}

	// 面积 = 宽 × 高 = 2.4 × 2.4 = 5.76；周长 = 2×(2.4+2.4) = 9.6。
	if !near(b.Section.Area, 5.76, 1e-9) {
		t.Errorf("面积 = %v，期望 5.76", b.Section.Area)
	}
	if !near(b.Section.Perimeter, 9.6, 1e-9) {
		t.Errorf("周长 = %v，期望 9.6", b.Section.Perimeter)
	}
	if !near(b.Width, 2.4, 1e-9) || !near(b.Height, 2.4, 1e-9) {
		t.Errorf("包络尺寸 = %v×%v，期望 2.4×2.4", b.Width, b.Height)
	}

	// 世界坐标：桩号 10 → E=10；U=±1.2 → N=∓1.2；V ∈ [-1.0, 1.4] → Z ∈ [999, 1001.4]。
	var minN, maxN, minZ, maxZ float64
	minN, minZ = math.Inf(1), math.Inf(1)
	maxN, maxZ = math.Inf(-1), math.Inf(-1)
	for _, p := range b.WorldPoints {
		if !near(p.E, 10, 1e-9) {
			t.Errorf("断面未落在桩号处：E = %v，期望 10", p.E)
		}
		minN, maxN = math.Min(minN, p.N), math.Max(maxN, p.N)
		minZ, maxZ = math.Min(minZ, p.Z), math.Max(maxZ, p.Z)
	}
	if !near(minN, -1.2, 1e-9) || !near(maxN, 1.2, 1e-9) {
		t.Errorf("N 范围 = [%v,%v]，期望 [-1.2,1.2]", minN, maxN)
	}
	if !near(minZ, 999, 1e-9) || !near(maxZ, 1001.4, 1e-9) {
		t.Errorf("Z 范围 = [%v,%v]，期望 [999,1001.4]", minZ, maxZ)
	}

	if !strings.HasPrefix(b.GeomWKT, "POLYGON Z((") {
		t.Errorf("几何 WKT 前缀不对：%q", b.GeomWKT[:min(len(b.GeomWKT), 20)])
	}
	if b.TiltDeg != 0 {
		t.Errorf("水平导线倾角 = %v，期望 0", b.TiltDeg)
	}
}

// TestBuildAsymmetricRectSection 左右距不等时**不能**被抹成对称。
//
// 这是矩形走 Polyline 入口而不是参数化入口的理由：偏帮在井下很常见，
// 参数化会把它画成对称断面——面积差一点，位置整体偏，肉眼极难发现。
func TestBuildAsymmetricRectSection(t *testing.T) {
	in := OffsetRequest{
		StationSeq: 1, StepDist: 10,
		LeftDist: 1.5, RightDist: 0.9, UpHeight: 1.4, DownHeight: 1.0,
		SectionType: "rect",
	}
	b, err := buildSectionForOffset(straightTraverse(), in)
	if err != nil {
		t.Fatalf("不对称矩形生成失败：%v", err)
	}
	// 宽仍是 2.4，面积仍是 5.76；但 U 范围是 [-1.5, 0.9]，世界 N 是 [-0.9, 1.5]。
	if !near(b.Section.Area, 5.76, 1e-9) {
		t.Errorf("面积 = %v，期望 5.76", b.Section.Area)
	}
	var minN, maxN float64
	minN, maxN = math.Inf(1), math.Inf(-1)
	for _, p := range b.WorldPoints {
		minN, maxN = math.Min(minN, p.N), math.Max(maxN, p.N)
	}
	if !near(minN, -0.9, 1e-9) || !near(maxN, 1.5, 1e-9) {
		t.Errorf("不对称断面的 N 范围 = [%v,%v]，期望 [-0.9,1.5]（左距大的一侧 N 更大）", minN, maxN)
	}
}

// TestBuildArcArchSection 半圆拱：直墙高由全高反推，面积按解析式核对。
func TestBuildArcArchSection(t *testing.T) {
	// B=2.4（左右各 1.2）、全高 2.5 → h₁ = 2.5 − 2.4/2 = 1.3。
	// A = B·h₁ + πB²/8 = 2.4×1.3 + π×5.76/8 = 3.12 + 2.261947 = 5.381947
	in := OffsetRequest{
		StationSeq: 1, StepDist: 10,
		LeftDist: 1.2, RightDist: 1.2, UpHeight: 1.5, DownHeight: 1.0,
		SectionType: "arc_arch",
	}
	b, err := buildSectionForOffset(straightTraverse(), in)
	if err != nil {
		t.Fatalf("半圆拱生成失败：%v", err)
	}
	wantArea := 2.4*1.3 + math.Pi*2.4*2.4/8
	if !near(b.Section.Area, wantArea, 1e-3) {
		t.Errorf("面积 = %v，期望 %v（解析式）", b.Section.Area, wantArea)
	}
	// 顶板 Z = 1000 + 1.5（up）、底板 Z = 1000 − 1.0（down）。
	var minZ, maxZ float64
	minZ, maxZ = math.Inf(1), math.Inf(-1)
	for _, p := range b.WorldPoints {
		minZ, maxZ = math.Min(minZ, p.Z), math.Max(maxZ, p.Z)
	}
	if !near(minZ, 999, 1e-6) || !near(maxZ, 1001.5, 1e-6) {
		t.Errorf("Z 范围 = [%v,%v]，期望 [999,1001.5]", minZ, maxZ)
	}
}

// TestBuildSectionRejects 拒绝路径：类型不支持、左右不对称的拱、全高不足、陡坡。
func TestBuildSectionRejects(t *testing.T) {
	base := OffsetRequest{
		StationSeq: 1, StepDist: 10,
		LeftDist: 1.2, RightDist: 1.2, UpHeight: 1.4, DownHeight: 1.0,
		SectionType: "rect",
	}

	// 三心拱：设计没给通用构造规则，必须拒绝。
	in := base
	in.SectionType = "three_center_arch"
	if _, err := buildSectionForOffset(straightTraverse(), in); err == nil {
		t.Error("三心拱应拒绝参数化生成")
	}

	// 拱形但左右距差 0.5 m：拱顶会偏离中线。
	in = base
	in.SectionType = "arc_arch"
	in.LeftDist, in.RightDist = 1.7, 1.2
	if c := codeOf(t, mustErr2(buildSectionForOffset(straightTraverse(), in))); c != errs.CodeSectionParam {
		t.Errorf("不对称拱应报 70009，实得 %d", c)
	}

	// 半圆拱全高不足：全高 2.0 < 净宽一半 1.2？不，2.0 > 1.2。用 1.0 < 1.2。
	in = base
	in.SectionType = "arc_arch"
	in.UpHeight, in.DownHeight = 0.6, 0.4 // 全高 1.0 < 1.2
	if c := codeOf(t, mustErr2(buildSectionForOffset(straightTraverse(), in))); c != errs.CodeSectionParam {
		t.Errorf("全高不足的半圆拱应报 70009，实得 %d", c)
	}

	// 陡坡导线（竖井）：断面应水平放置，支距法不支持。
	steep := []calc.Point3{{E: 0, N: 0, Z: 0}, {E: 1, N: 0, Z: -10}}
	if c := codeOf(t, mustErr2(buildSectionForOffset(steep, base))); c != errs.CodeSectionParam {
		t.Errorf("竖井导线应报 70009，实得 %d", c)
	}
}

// TestBuildSectionStepBeyondTraverse 桩号超出导线长度：夹紧定位并给告警，不报错。
func TestBuildSectionStepBeyondTraverse(t *testing.T) {
	in := OffsetRequest{
		StationSeq: 1, StepDist: 150, // 导线只有 100 m
		LeftDist: 1.2, RightDist: 1.2, UpHeight: 1.4, DownHeight: 1.0,
		SectionType: "rect",
	}
	b, err := buildSectionForOffset(straightTraverse(), in)
	if err != nil {
		t.Fatalf("超长桩号不该报错（现场量距常比导线长）：%v", err)
	}
	if len(b.Warnings) == 0 || !strings.Contains(strings.Join(b.Warnings, ""), "超出导线总长") {
		t.Errorf("应给出桩号超长告警，实得 %v", b.Warnings)
	}
	// 定位应夹到末端 E=100。
	if !near(b.WorldPoints[0].E, 100, 1e-9) {
		t.Errorf("夹紧后 E = %v，期望 100", b.WorldPoints[0].E)
	}
}

// TestBuildSectionWarnArea 面积异常只告警不拦截（通风天井确实很小，硐室确实很大）。
//
// 触发条件是面积 < 1 m²。净宽有下限 1.0 m（ALG-20 的 [1.0,12.0]），
// 所以只能靠"很矮"来构造：1.0 宽 × 0.6 全高 = 0.6 m²。
func TestBuildSectionWarnArea(t *testing.T) {
	in := OffsetRequest{
		StationSeq: 1, StepDist: 10,
		LeftDist: 0.5, RightDist: 0.5, UpHeight: 0.3, DownHeight: 0.3,
		SectionType: "rect",
	}
	b, err := buildSectionForOffset(straightTraverse(), in)
	if err != nil {
		t.Fatalf("小断面不该报错（只告警）：%v", err)
	}
	if !near(b.Section.Area, 0.6, 1e-9) {
		t.Errorf("面积 = %v，期望 0.6", b.Section.Area)
	}
	joined := strings.Join(b.Warnings, "|")
	if !strings.Contains(joined, "小于") {
		t.Errorf("0.6 m² 应给出面积过小告警，实得 %v", b.Warnings)
	}

	// 正常断面不该有面积告警（其它告警如桩号超长不算）。
	normal := in
	normal.LeftDist, normal.RightDist, normal.UpHeight, normal.DownHeight = 1.2, 1.2, 1.4, 1.0
	b2, err := buildSectionForOffset(straightTraverse(), normal)
	if err != nil {
		t.Fatalf("正常断面生成失败：%v", err)
	}
	if strings.Contains(strings.Join(b2.Warnings, "|"), "面积") {
		t.Errorf("5.76 m² 不该有面积告警，实得 %v", b2.Warnings)
	}
}

// TestParseLineStringZ ST_AsText 文本解析。
func TestParseLineStringZ(t *testing.T) {
	for _, wkt := range []string{
		"LINESTRING Z(0 0 1000,100 0 1000)",
		"LINESTRING(0 0 1000,100 0 1000)",
		"LINESTRING Z (0 0 1000, 100 0 1000)",
	} {
		pts, err := parseLineStringZ(wkt)
		if err != nil {
			t.Errorf("%q 解析失败：%v", wkt, err)
			continue
		}
		if len(pts) != 2 || !near(pts[1].E, 100, 1e-9) || !near(pts[0].Z, 1000, 1e-9) {
			t.Errorf("%q 解析结果不对：%+v", wkt, pts)
		}
	}
	// 二维线（数据迁移/手工插入）必须报错——Z 缺省为 0 会让断面落到海拔 0，
	// 矿山在 1000 m 高程，图上看起来"消失了"，实际是掉到地心。
	if _, err := parseLineStringZ("LINESTRING(0 0,100 0)"); err == nil {
		t.Error("二维导线应报错")
	}
	if _, err := parseLineStringZ("garbage"); err == nil {
		t.Error("非法 WKT 应报错")
	}
}

// mustErr2 断言 (T, error) 里的 error 非空并返回它。
func mustErr2[T any](_ T, err error) error { return mustErr(err) }
