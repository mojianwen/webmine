package survey

import (
	"errors"
	"math"
	"testing"

	"github.com/daoyuntech/webmine/internal/kernel/errs"
)

// codeOf 取业务错误码；非业务错误返回 -1。
func codeOf(t *testing.T, err error) int {
	t.Helper()
	if err == nil {
		return 0
	}
	var e *errs.Error
	if errors.As(err, &e) {
		return e.Code
	}
	return -1
}

// validOffset 一组"各处都在合理区间"的支距（矩形，净宽 2.4、全高 2.4）。
func validOffset() OffsetRequest {
	return OffsetRequest{
		StationSeq: 1, StepDist: 10,
		LeftDist: 1.2, RightDist: 1.2, UpHeight: 1.4, DownHeight: 1.0,
		SectionType: "rect",
	}
}

func TestCheckOffsetDims(t *testing.T) {
	ok := validOffset()
	if err := CheckOffsetDims(ok); err != nil {
		t.Fatalf("合法支距被拒：%v", err)
	}

	// 负值：现场最常见的是左右填反，不该当成"负向距离"放过去。
	bad := ok
	bad.LeftDist = -1.2
	if c := codeOf(t, CheckOffsetDims(bad)); c != errs.CodeSectionParam {
		t.Errorf("左距为负应报 70009，实得 %d", c)
	}

	// 净宽超上限（ALG-20 算例 D：B=13.0 → 70009）。
	wide := ok
	wide.LeftDist, wide.RightDist = 6.5, 6.5
	if c := codeOf(t, CheckOffsetDims(wide)); c != errs.CodeSectionParam {
		t.Errorf("净宽 13 m 应报 70009，实得 %d", c)
	}

	// 步距为负。
	neg := ok
	neg.StepDist = -1
	if c := codeOf(t, CheckOffsetDims(neg)); c != errs.CodeSectionParam {
		t.Errorf("步距为负应报 70009，实得 %d", c)
	}
}

// TestCheckStepOrder 步距与站序的同向单调（EX-52）。
func TestCheckStepOrder(t *testing.T) {
	existing := []OffsetRecord{
		{StationSeq: 1, StepDist: 10},
		{StationSeq: 2, StepDist: 20},
		{StationSeq: 3, StepDist: 30},
	}

	// 正常：末尾追加（只跟前一组比）。
	in := validOffset()
	in.StationSeq, in.StepDist = 4, 15
	// 注意这里刻意让 step 比前一组小：seq=4 是最末一组，只与 seq=3 的 30 比，
	// 15 < 30 应当**报错**——下面改用 40 才是合法的追加。
	in.StepDist = 40
	if err := CheckStepOrder(existing, in); err != nil {
		t.Errorf("末尾追加 seq=4/step=15 应通过（只比前一组），实得 %v", err)
	}

	// 站序重复。
	dup := validOffset()
	dup.StationSeq, dup.StepDist = 2, 25
	if c := codeOf(t, CheckStepOrder(existing, dup)); c != errs.CodeBadParam {
		t.Errorf("站序重复应报 10001，实得 %d", c)
	}

	// 步距不大于前一组（EX-52 原文场景：第 3 个 2.1 m 小于前一步距 3.4 m）。
	nonMono := []OffsetRecord{
		{StationSeq: 1, StepDist: 3.4},
		{StationSeq: 3, StepDist: 5.0},
	}
	in2 := validOffset()
	in2.StationSeq, in2.StepDist = 2, 2.1
	if c := codeOf(t, CheckStepOrder(nonMono, in2)); c != errs.CodeStepNonMono {
		t.Errorf("插入 2.1 m 于 3.4 与 5.0 之间应报 70002，实得 %d", c)
	}

	// 不小于后一组。
	in3 := validOffset()
	in3.StationSeq, in3.StepDist = 2, 6.0
	if c := codeOf(t, CheckStepOrder(nonMono, in3)); c != errs.CodeStepNonMono {
		t.Errorf("插入 6.0 m 于 3.4 与 5.0 之间应报 70002，实得 %d", c)
	}

	// 空库：第一条随便多少都行（只要非负）。
	if err := CheckStepOrder(nil, validOffset()); err != nil {
		t.Errorf("空库首条应通过，实得 %v", err)
	}
}

// TestCheckStations 测站序列校验。
func TestCheckStations(t *testing.T) {
	good := []StationInput{
		{StationNo: "K1", E: 0, N: 0, Z: 1000},
		{StationNo: "K2", E: 50, N: 0, Z: 1000},
	}
	if err := CheckStations(good); err != nil {
		t.Fatalf("合法测站被拒：%v", err)
	}

	if c := codeOf(t, CheckStations(good[:1])); c != errs.CodeBadParam {
		t.Errorf("单个测站应报 10001，实得 %d", c)
	}

	dup := []StationInput{good[0], good[0]}
	if c := codeOf(t, CheckStations(dup)); c != errs.CodeBadParam {
		t.Errorf("重复测点号应报 10001，实得 %d", c)
	}

	// 顶板不高于底板：ck_station_roof 的约束，提前给可读提示。
	roof := 999.0
	floor := 1000.0
	bad := []StationInput{
		{StationNo: "K1", E: 0, N: 0, Z: 1000, RoofElev: &roof, FloorElev: &floor},
		{StationNo: "K2", E: 50, N: 0, Z: 1000},
	}
	if c := codeOf(t, CheckStations(bad)); c != errs.CodeBadParam {
		t.Errorf("顶板低于底板应报 10001，实得 %d", c)
	}

	// 相邻测站 3 km：跨中段串联的典型征兆。
	far := []StationInput{
		{StationNo: "K1", E: 0, N: 0, Z: 1000},
		{StationNo: "K2", E: 3000, N: 0, Z: 1000},
	}
	if c := codeOf(t, CheckStations(far)); c != errs.CodeBadParam {
		t.Errorf("相邻测站 3 km 应报 10001，实得 %d", c)
	}

	// 空测点号。
	empty := []StationInput{{StationNo: " ", E: 0, N: 0, Z: 0}, good[1]}
	if c := codeOf(t, CheckStations(empty)); c != errs.CodeBadParam {
		t.Errorf("空测点号应报 10001，实得 %d", c)
	}
}

// TestSectionGeometry 由支距反推几何参数。
//
// 最关键的一条：center_offset = **负** down_height（BR-35 是"移动坐标原点"）。
func TestSectionGeometry(t *testing.T) {
	in := validOffset() // left/right 1.2、up 1.4、down 1.0
	w, h, off, _ := SectionGeometry(in)
	if math.Abs(w-2.4) > 1e-9 {
		t.Errorf("净宽 = %v，期望 2.4", w)
	}
	if math.Abs(h-2.4) > 1e-9 {
		t.Errorf("全高 = %v，期望 2.4", h)
	}
	if math.Abs(off+1.0) > 1e-9 {
		t.Errorf("center_offset = %v，期望 -1.0（中线在底板以上 1 m）", off)
	}
}

// TestCheckArchSymmetry 拱形断面的左右对称性。
func TestCheckArchSymmetry(t *testing.T) {
	sym := validOffset()
	sym.LeftDist, sym.RightDist = 1.2, 1.2
	if err := CheckArchSymmetry(sym); err != nil {
		t.Errorf("对称拱被拒：%v", err)
	}

	// 差 0.5 m（净宽 2.4 的 20.8%）远超 5%，应拒。
	asym := sym
	asym.LeftDist, asym.RightDist = 1.7, 1.2
	if c := codeOf(t, CheckArchSymmetry(asym)); c != errs.CodeSectionParam {
		t.Errorf("左右距差 0.5 m 应报 70009，实得 %d", c)
	}

	// 差 0.05 m（约 2%）：现场正常误差，应放过。
	ok := sym
	ok.LeftDist, ok.RightDist = 1.25, 1.20
	if err := CheckArchSymmetry(ok); err != nil {
		t.Errorf("左右距差 0.05 m 应通过，实得 %v", err)
	}
}

// TestCheckGenerateable 支距法能生成的类型只有矩形与半圆拱。
func TestCheckGenerateable(t *testing.T) {
	for _, tp := range []string{"rect", "arc_arch"} {
		if err := CheckGenerateable(tp); err != nil {
			t.Errorf("%s 应允许自动生成，实得 %v", tp, err)
		}
	}
	// 三心拱等：设计没给通用构造规则，必须拒绝并指路（ALG-20 的 23% 面积差教训）。
	for _, tp := range []string{"three_center_arch", "four_center_arch", "five_center_arch", "trapezoid", "circle"} {
		if c := codeOf(t, CheckGenerateable(tp)); c != errs.CodeSectionParam {
			t.Errorf("%s 应拒绝并报 70009，实得 %d", tp, c)
		}
	}
}

// TestNormalizeSectionType 设计别名与 DDL 取值的兼容。
func TestNormalizeSectionType(t *testing.T) {
	cases := map[string]string{
		"":                   "rect",
		"rect":               "rect",
		"rectangle":          "rect",
		"arc_arch":           "arc_arch",
		"arch_regular":       "arc_arch", // 设计表 T449 的写法
		"arch_three_center":  "three_center_arch",
		"THREE_CENTER_ARCH":  "three_center_arch",
		" arch_three_center": "three_center_arch",
	}
	for in, want := range cases {
		got, err := NormalizeSectionType(in)
		if err != nil {
			t.Errorf("%q 应可识别，实得 %v", in, err)
			continue
		}
		if got != want {
			t.Errorf("%q → %q，期望 %q", in, got, want)
		}
	}
	_, err := NormalizeSectionType("banana")
	if c := codeOf(t, mustErr(err)); c != errs.CodeSectionParam {
		t.Errorf("未知类型应报 70009，实得 %d", c)
	}
}

// TestSectionAreaWarning 面积异常的告警文案（非阻塞）。
func TestSectionAreaWarning(t *testing.T) {
	if w := SectionAreaWarning(5.76); w != "" {
		t.Errorf("5.76 m² 不该告警，实得 %q", w)
	}
	if w := SectionAreaWarning(0.5); w == "" {
		t.Error("0.5 m² 应告警（小于 1 m²）")
	}
	if w := SectionAreaWarning(60); w == "" {
		t.Error("60 m² 应告警（大于 40 m²）")
	}
}

// TestNormalizeAdvanceMode 推进方式白名单。
func TestNormalizeAdvanceMode(t *testing.T) {
	if v, err := NormalizeAdvanceMode(""); err != nil || v != "centerline" {
		t.Errorf("空值应取 centerline，实得 %q/%v", v, err)
	}
	if _, err := NormalizeAdvanceMode("along-x"); err == nil {
		t.Error("非法推进方式应报错")
	}
}

// mustErr 断言错误非空并返回它（让表驱动断言能一行写完）。
func mustErr(err error) error {
	if err == nil {
		return errors.New("期望报错但没有")
	}
	return err
}
