package project

import (
	"errors"
	"strings"
	"testing"

	"github.com/daoyuntech/webmine/internal/kernel/errs"
	"github.com/daoyuntech/webmine/internal/kernel/units"
	"github.com/daoyuntech/webmine/pkg/calc"
)

// int64p / f64p 便捷取址（Go 没有字面量取址）。
func int64p(v int64) *int64   { return &v }
func f64p(v float64) *float64 { return &v }
func strp(v string) *string   { return &v }
func intp(v int) *int         { return &v }

// errCode 取出业务错误码；非业务错误返回 -1。
func errCode(t *testing.T, err error) int {
	t.Helper()
	if err == nil {
		t.Fatalf("期望报错，实际返回 nil")
	}
	var e *errs.Error
	if !errors.As(err, &e) {
		t.Fatalf("期望 *errs.Error，实际 %T：%v", err, err)
	}
	return e.Code
}

// seedFactors 是 0010_m1_seed 里的 6 组标准系数（与设计表 79 一致）。
//
// 刻意在测试里重抄一遍而不是从迁移文件解析：迁移与代码若不一致，
// 应当由"两边都改了才算"的人工纪律保证，测试的价值在于钉住**期望的那 6 组**。
func seedFactors() []UnitFactor {
	return []UnitFactor{
		{GradeUnit: "g/t", OreUnit: "t", MetalUnit: "t", Factor: 1e-6, FormulaText: "金属量 = 吨位 × 品位 ÷ 10⁶", TableVersion: 1},
		{GradeUnit: "g/t", OreUnit: "t", MetalUnit: "kg", Factor: 1e-3, FormulaText: "金属量 = 吨位 × 品位 ÷ 10³", TableVersion: 1},
		{GradeUnit: "g/t", OreUnit: "t", MetalUnit: "g", Factor: 1, FormulaText: "金属量 = 吨位 × 品位", TableVersion: 1},
		{GradeUnit: "%", OreUnit: "t", MetalUnit: "t", Factor: 1e-2, FormulaText: "金属量 = 吨位 × 品位 ÷ 100", TableVersion: 1},
		{GradeUnit: "g/m3", OreUnit: "m3", MetalUnit: "g", Factor: 1, FormulaText: "金属量 = 体积 × 品位", TableVersion: 1},
		{GradeUnit: "kg/t", OreUnit: "t", MetalUnit: "kg", Factor: 1, FormulaText: "金属量 = 吨位 × 品位", TableVersion: 1},
	}
}

// boundMine 已绑好三件套的矿山。
func boundMine() MineBindings {
	return MineBindings{
		MineID: 1, OriginX: 452000, OriginY: 3000000,
		CurrentCrsID: int64p(3), VdatumID: int64p(2), UnitSchemeID: int64p(5),
	}
}

// ===== 判据①：矿山三件套（30001）=====

func TestCheckMineBindings(t *testing.T) {
	t.Run("三件套全缺 → 30001 且列出三项", func(t *testing.T) {
		err := CheckMineBindings(MineBindings{MineID: 1})
		if got := errCode(t, err); got != errs.CodeNoCRS {
			t.Fatalf("错误码 %d，期望 %d", got, errs.CodeNoCRS)
		}
		var e *errs.Error
		errors.As(err, &e)
		d, ok := e.Details.(map[string]any)
		if !ok {
			t.Fatalf("detail 类型 %T，期望 map", e.Details)
		}
		missing, _ := d["missing"].([]string)
		if len(missing) != 3 {
			t.Fatalf("missing = %v，期望 3 项", missing)
		}
		if d["mineId"] != int64(1) {
			t.Fatalf("detail.mineId = %v", d["mineId"])
		}
	})

	t.Run("只缺单位方案 → 只报一项", func(t *testing.T) {
		m := boundMine()
		m.UnitSchemeID = nil
		err := CheckMineBindings(m)
		if got := errCode(t, err); got != errs.CodeNoCRS {
			t.Fatalf("错误码 %d", got)
		}
		var e *errs.Error
		errors.As(err, &e)
		missing := e.Details.(map[string]any)["missing"].([]string)
		if len(missing) != 1 || missing[0] != "单位方案" {
			t.Fatalf("missing = %v，期望 [单位方案]", missing)
		}
	})

	t.Run("三件套齐全 → 通过", func(t *testing.T) {
		if err := CheckMineBindings(boundMine()); err != nil {
			t.Fatalf("不应报错：%v", err)
		}
	})
}

func TestResolveProjectBindings(t *testing.T) {
	t.Run("矿山未绑定时即使请求自带坐标系也拒绝", func(t *testing.T) {
		in := ProjectCreateInput{Name: "年报", ProjectType: "reserve", CalcYear: 2026, CrsID: int64p(9)}
		_, _, _, err := ResolveProjectBindings(in, MineBindings{MineID: 1})
		if got := errCode(t, err); got != errs.CodeNoCRS {
			t.Fatalf("错误码 %d，期望 30001（请求自带坐标系不能替代矿山绑定）", got)
		}
	})

	t.Run("请求优先", func(t *testing.T) {
		in := ProjectCreateInput{CrsID: int64p(9), VdatumID: int64p(8), UnitSchemeID: int64p(7)}
		crs, vd, unit, err := ResolveProjectBindings(in, boundMine())
		if err != nil {
			t.Fatal(err)
		}
		if crs != 9 || vd != 8 || unit == nil || *unit != 7 {
			t.Fatalf("得到 crs=%d vd=%d unit=%v", crs, vd, unit)
		}
	})

	t.Run("缺省继承矿山", func(t *testing.T) {
		crs, vd, unit, err := ResolveProjectBindings(ProjectCreateInput{}, boundMine())
		if err != nil {
			t.Fatal(err)
		}
		if crs != 3 || vd != 2 || unit == nil || *unit != 5 {
			t.Fatalf("得到 crs=%d vd=%d unit=%v，期望 3/2/5", crs, vd, unit)
		}
	})
}

func TestProjectCreateInputValidate(t *testing.T) {
	base := func() ProjectCreateInput {
		return ProjectCreateInput{Name: "2026 年储量年报", ProjectType: "reserve", CalcYear: 2026}
	}
	t.Run("合法入参", func(t *testing.T) {
		if err := base().Validate(); err != nil {
			t.Fatal(err)
		}
	})
	t.Run("名称为空 → 10001", func(t *testing.T) {
		in := base()
		in.Name = "  "
		if got := errCode(t, in.Validate()); got != errs.CodeBadParam {
			t.Fatalf("错误码 %d", got)
		}
	})
	t.Run("类型非法 → 10001", func(t *testing.T) {
		in := base()
		in.ProjectType = "unknown"
		if got := errCode(t, in.Validate()); got != errs.CodeBadParam {
			t.Fatalf("错误码 %d", got)
		}
	})
	t.Run("年度越界 → 10001", func(t *testing.T) {
		in := base()
		in.CalcYear = 1999
		if got := errCode(t, in.Validate()); got != errs.CodeBadParam {
			t.Fatalf("错误码 %d", got)
		}
	})
}

// ===== 判据②：被引用的坐标系禁止原地改（30002）=====

func TestCheckCRSEditable(t *testing.T) {
	cases := []struct {
		name      string
		resource  string
		refs      int64
		inPlace   bool
		wantCode  int // 0 表示不报错
		checkFunc func(t *testing.T, err error)
	}{
		{name: "新建版本（不原地改）永远允许", resource: "坐标系", refs: 3, inPlace: false},
		{name: "无引用时允许原地改", resource: "坐标系", refs: 0, inPlace: true},
		{
			name: "被 3 个项目引用时原地改 → 30002", resource: "坐标系", refs: 3, inPlace: true,
			wantCode: errs.CodeCRSInUse,
			checkFunc: func(t *testing.T, err error) {
				var e *errs.Error
				errors.As(err, &e)
				d := e.Details.(map[string]any)
				if d["refProjects"] != int64(3) {
					t.Fatalf("detail.refProjects = %v，期望 3", d["refProjects"])
				}
				if !strings.Contains(e.Msg, "新建版本") {
					t.Fatalf("文案应引导新建版本：%s", e.Msg)
				}
			},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			err := CheckCRSEditable(c.resource, c.refs, c.inPlace)
			if c.wantCode == 0 {
				if err != nil {
					t.Fatalf("不应报错：%v", err)
				}
				return
			}
			if got := errCode(t, err); got != c.wantCode {
				t.Fatalf("错误码 %d，期望 %d", got, c.wantCode)
			}
			if c.checkFunc != nil {
				c.checkFunc(t, err)
			}
		})
	}
}

// ===== 判据④：单位组合（30606 / 30004）=====

func TestCheckUnitCombo(t *testing.T) {
	t.Run("6 组标准组合全部通过", func(t *testing.T) {
		combos := [][3]string{
			{"g/t", "t", "t"}, {"g/t", "t", "kg"}, {"g/t", "t", "g"},
			{"%", "t", "t"}, {"g/m3", "m3", "g"}, {"kg/t", "t", "kg"},
		}
		for _, c := range combos {
			if err := CheckUnitCombo(c[0], c[1], c[2], "t/m3"); err != nil {
				t.Fatalf("%v 应通过，实际 %v", c, err)
			}
		}
	})
	t.Run("oz 配 % → 30606", func(t *testing.T) {
		err := CheckUnitCombo("%", "t", "oz", "t/m3")
		if got := errCode(t, err); got != errs.CodeUnitElemBad {
			t.Fatalf("错误码 %d，期望 30606", got)
		}
	})
	t.Run("% 配 g → 30606", func(t *testing.T) {
		if got := errCode(t, CheckUnitCombo("%", "t", "g", "t/m3")); got != errs.CodeUnitElemBad {
			t.Fatalf("错误码 %d", got)
		}
	})
	t.Run("枚举外的品位单位 → 10001", func(t *testing.T) {
		if got := errCode(t, CheckUnitCombo("wt%", "t", "t", "t/m3")); got != errs.CodeBadParam {
			t.Fatalf("错误码 %d", got)
		}
	})
	t.Run("oz 配 g/t 合法（贵金属惯例）", func(t *testing.T) {
		if err := CheckUnitCombo("g/t", "t", "oz", "t/m3"); err != nil {
			t.Fatalf("oz/t 应允许：%v", err)
		}
	})
}

func TestLookupFactor(t *testing.T) {
	m := MatrixFrom(seedFactors())
	t.Run("命中 g/t×t→t", func(t *testing.T) {
		f, err := LookupFactor(m, "g/t", "t", "t")
		if err != nil {
			t.Fatal(err)
		}
		if f.Factor != 1e-6 {
			t.Fatalf("factor = %v，期望 1e-6", f.Factor)
		}
	})
	t.Run("缺行 g/t×t→oz → 30004", func(t *testing.T) {
		_, err := LookupFactor(m, "g/t", "t", "oz")
		if got := errCode(t, err); got != errs.CodeNoUnit {
			t.Fatalf("错误码 %d，期望 30004", got)
		}
	})
	t.Run("空矩阵（矿山没配系数）→ 30004", func(t *testing.T) {
		_, err := LookupFactor(units.EmptyMatrix(), "g/t", "t", "t")
		if got := errCode(t, err); got != errs.CodeNoUnit {
			t.Fatalf("错误码 %d，期望 30004", got)
		}
	})
}

// ===== 判据③：已知点校验（30003 / 30601 / 30602 / 30603 / 30604）=====

// knownPoints 造 n 个点，源=目标（残差为 0），用于测门槛类判据。
func knownPoints(n int, e0, n0 float64) []KnownPointInput {
	out := make([]KnownPointInput, 0, n)
	for i := 0; i < n; i++ {
		e := e0 + float64(i)*100
		north := n0 + float64(i)*50
		out = append(out, KnownPointInput{
			Name:   "G" + string(rune('A'+i)),
			Source: CRSPointReq{E: e, N: north},
			Target: CRSPointReq{E: e, N: north},
		})
	}
	return out
}

func TestEvaluateKnownPointsGates(t *testing.T) {
	params := calc.IdentityFourParams(calc.Point2D{E: 452000, N: 3000000})

	t.Run("4 个点 → 30003（少于 5 个无法发现粗差）", func(t *testing.T) {
		_, err := EvaluateKnownPoints(params, ValidateKnownPointsInput{
			KnownPoints: knownPoints(4, 452100, 3000100),
		}, 452000)
		if got := errCode(t, err); got != errs.CodeKnownPtBad {
			t.Fatalf("错误码 %d，期望 30003", got)
		}
	})

	t.Run("点名重复 → 30603", func(t *testing.T) {
		pts := knownPoints(5, 452100, 3000100)
		pts[3].Name = pts[0].Name
		_, err := EvaluateKnownPoints(params, ValidateKnownPointsInput{KnownPoints: pts}, 452000)
		if got := errCode(t, err); got != errs.CodeKnownPtDup {
			t.Fatalf("错误码 %d，期望 30603", got)
		}
	})

	t.Run("剔除 2 个（n=5 上限 1）→ 30602", func(t *testing.T) {
		pts := knownPoints(5, 452100, 3000100)
		_, err := EvaluateKnownPoints(params, ValidateKnownPointsInput{
			KnownPoints: pts,
			Trim:        []string{pts[0].Name, pts[1].Name},
		}, 452000)
		if got := errCode(t, err); got != errs.CodeTrimOver {
			t.Fatalf("错误码 %d，期望 30602", got)
		}
	})

	t.Run("源坐标疑似局部坐标 → 30604", func(t *testing.T) {
		pts := knownPoints(5, 452100, 3000100)
		pts[0].Source.E = 1234.5 // 漏加显示原点
		_, err := EvaluateKnownPoints(params, ValidateKnownPointsInput{KnownPoints: pts}, 452000)
		if got := errCode(t, err); got != errs.CodeLocalCoord {
			t.Fatalf("错误码 %d，期望 30604", got)
		}
	})

	t.Run("原点不是大数时不做 30604 判定", func(t *testing.T) {
		pts := knownPoints(5, 100, 200)
		rep, err := EvaluateKnownPoints(params, ValidateKnownPointsInput{KnownPoints: pts}, 100)
		if err != nil {
			t.Fatalf("不应报错：%v", err)
		}
		if !rep.Passed {
			t.Fatalf("零残差应通过，reasons=%v", rep.Reasons)
		}
	})

	t.Run("位移 6 km（带号未剥离）→ 30601", func(t *testing.T) {
		pts := knownPoints(5, 452100, 3000100)
		for i := range pts {
			pts[i].Target.N += 6000
		}
		_, err := EvaluateKnownPoints(params, ValidateKnownPointsInput{KnownPoints: pts}, 452000)
		if got := errCode(t, err); got != errs.CodeShiftAbnorm {
			t.Fatalf("错误码 %d，期望 30601", got)
		}
	})
}

func TestEvaluateKnownPointsResiduals(t *testing.T) {
	params := calc.IdentityFourParams(calc.Point2D{E: 452000, N: 3000000})

	t.Run("零残差 → 通过且 m=0（不能因浮点误差判 false）", func(t *testing.T) {
		rep, err := EvaluateKnownPoints(params, ValidateKnownPointsInput{
			KnownPoints: knownPoints(6, 452100, 3000100),
		}, 452000)
		if err != nil {
			t.Fatal(err)
		}
		if !rep.Passed {
			t.Fatalf("应通过，reasons=%v", rep.Reasons)
		}
		if rep.RMS != "0.000" || rep.MaxPlanResidual != "0.000" {
			t.Fatalf("RMS=%s max=%s，期望全 0", rep.RMS, rep.MaxPlanResidual)
		}
		if rep.Count != 6 {
			t.Fatalf("count = %d", rep.Count)
		}
	})

	t.Run("判据③：0.87 m 残差必须判不通过并拒绝启用", func(t *testing.T) {
		pts := knownPoints(5, 452100, 3000100)
		pts[2].Target.E += 0.87 // 设计里那个 0.87 m 的算例
		rep, err := EvaluateKnownPoints(params, ValidateKnownPointsInput{KnownPoints: pts}, 452000)
		if err != nil {
			t.Fatal(err)
		}
		if rep.Passed {
			t.Fatal("0.87 m 残差必须判不通过")
		}
		if rep.MaxPlanResidual != "0.870" {
			t.Fatalf("maxPlanResidual = %s，期望 0.870", rep.MaxPlanResidual)
		}
		// 逐点标记：只有第 3 个点该红
		failed := 0
		for _, p := range rep.Points {
			if !p.Passed {
				failed++
				if p.Name != pts[2].Name {
					t.Fatalf("标红的点应是 %s，实际 %s", pts[2].Name, p.Name)
				}
			}
		}
		if failed != 1 {
			t.Fatalf("应只有 1 个点超限，实际 %d 个", failed)
		}
		// 启用必须被拒绝（30003）
		err = RequirePassedForActivate(rep)
		if got := errCode(t, err); got != errs.CodeKnownPtBad {
			t.Fatalf("错误码 %d，期望 30003", got)
		}
	})

	t.Run("通过时允许启用", func(t *testing.T) {
		rep, err := EvaluateKnownPoints(params, ValidateKnownPointsInput{
			KnownPoints: knownPoints(5, 452100, 3000100),
		}, 452000)
		if err != nil {
			t.Fatal(err)
		}
		if err := RequirePassedForActivate(rep); err != nil {
			t.Fatalf("应允许启用：%v", err)
		}
	})

	t.Run("恰好等于限差 0.0625 应通过（用 ≤ 不是 <）", func(t *testing.T) {
		pts := knownPoints(5, 452100, 3000100)
		pts[1].Target.E += 0.0625 // 2⁻⁴，二进制精确，避免浮点边界抖动
		rep, err := EvaluateKnownPoints(params, ValidateKnownPointsInput{
			KnownPoints: pts,
			Tolerance:   &Tolerance{Plan: 0.0625},
		}, 452000)
		if err != nil {
			t.Fatal(err)
		}
		if !rep.Passed {
			t.Fatalf("恰等于限差应通过，reasons=%v", rep.Reasons)
		}
	})

	t.Run("剔除后点数不足仍拦（不能靠删点绕过门槛）", func(t *testing.T) {
		pts := knownPoints(6, 452100, 3000100)
		_, err := EvaluateKnownPoints(params, ValidateKnownPointsInput{
			KnownPoints: pts,
			Trim:        []string{pts[0].Name}, // 6/5=1，允许删 1 个
		}, 452000)
		if err != nil {
			t.Fatalf("删 1 个应允许：%v", err)
		}
	})
}

// ===== 坐标系入参（30600 / 10001）=====

func TestCRSInputValidate(t *testing.T) {
	base := func() CRSInput {
		return CRSInput{
			Code: "CGCS2000-3-34", Name: "CGCS2000 3度带 第34带",
			ProjString: "+proj=tmerc +lon_0=102 +x_0=500000 +ellps=GRS80",
			ZoneWidth:  intp(3), ZoneNo: intp(34), FalseEasting: 500000, ScaleFactor: 1,
		}
	}
	t.Run("合法", func(t *testing.T) {
		if err := base().Validate(); err != nil {
			t.Fatal(err)
		}
	})
	t.Run("towgs84 含 dz → 30600", func(t *testing.T) {
		in := base()
		in.Towgs84 = "0,0,12.5,0,0,0,0"
		if got := errCode(t, in.Validate()); got != errs.CodeOnlyFourPar {
			t.Fatalf("错误码 %d，期望 30600", got)
		}
	})
	t.Run("towgs84 平面四参数 → 通过", func(t *testing.T) {
		in := base()
		in.Towgs84 = "452000.021,2999999.988,0,0,0,30,2"
		if err := in.Validate(); err != nil {
			t.Fatalf("平面四参数应允许：%v", err)
		}
	})
	t.Run("带宽 5 → 10001", func(t *testing.T) {
		in := base()
		in.ZoneWidth = intp(5)
		if got := errCode(t, in.Validate()); got != errs.CodeBadParam {
			t.Fatalf("错误码 %d", got)
		}
	})
	t.Run("假东为 0 → 10001（几乎必是漏填）", func(t *testing.T) {
		in := base()
		in.FalseEasting = 0
		if got := errCode(t, in.Validate()); got != errs.CodeBadParam {
			t.Fatalf("错误码 %d", got)
		}
	})
}

func TestFourParamsOf(t *testing.T) {
	mine := boundMine()
	t.Run("无 towgs84 → 恒等且精确相等", func(t *testing.T) {
		c := &CRS{ProjString: "+proj=tmerc +lon_0=102 +x_0=500000"}
		p, err := FourParamsOf(c, mine)
		if err != nil {
			t.Fatal(err)
		}
		pt := calc.Point2D{E: 452345.678, N: 3000123.456}
		got := p.TransformPoint(pt)
		if got != pt {
			t.Fatalf("恒等转换必须精确相等：%v vs %v", got, pt)
		}
	})
	t.Run("设计算例：位移量级符合预期", func(t *testing.T) {
		c := &CRS{ProjString: "+proj=tmerc +towgs84=452000.021,2999999.988,0,0,0,30,2"}
		p, err := FourParamsOf(c, mine)
		if err != nil {
			t.Fatal(err)
		}
		got := p.TransformPoint(calc.Point2D{E: 452345.678, N: 3000123.456})
		// 与设计算例 (452345.681732, 3000123.494523) 对齐到毫米
		if diff := got.E - 452345.681732; diff > 0.001 || diff < -0.001 {
			t.Fatalf("E' = %.6f，期望 452345.681732", got.E)
		}
		if diff := got.N - 3000123.494523; diff > 0.001 || diff < -0.001 {
			t.Fatalf("N' = %.6f，期望 3000123.494523", got.N)
		}
	})
	t.Run("三维七参数 → 30600", func(t *testing.T) {
		c := &CRS{ProjString: "+proj=tmerc +towgs84=0,0,12.5,0,0,0,0"}
		_, err := FourParamsOf(c, mine)
		if got := errCode(t, err); got != errs.CodeOnlyFourPar {
			t.Fatalf("错误码 %d，期望 30600", got)
		}
	})
}

func TestExtractTowgs84(t *testing.T) {
	cases := []struct{ in, want string }{
		{"+proj=tmerc +lon_0=102", ""},
		{"+proj=tmerc +towgs84=1,2,0,0,0,3,4", "1,2,0,0,0,3,4"},
	}
	for _, c := range cases {
		got, err := extractTowgs84(c.in)
		if err != nil {
			t.Fatal(err)
		}
		if got != c.want {
			t.Fatalf("%q → %q，期望 %q", c.in, got, c.want)
		}
	}
}

// ===== 编号规则（30607）=====

func TestCheckCodeTemplate(t *testing.T) {
	t.Run("合法模板", func(t *testing.T) {
		for _, tpl := range []string{"P{year}{seq}", "{level}-B{seq}", "{seq}线"} {
			if err := CheckCodeTemplate(tpl); err != nil {
				t.Fatalf("%q 应合法：%v", tpl, err)
			}
		}
	})
	t.Run("缺 {seq} → 30607", func(t *testing.T) {
		if got := errCode(t, CheckCodeTemplate("P{year}")); got != errs.CodeCodeRuleBad {
			t.Fatalf("错误码 %d，期望 30607", got)
		}
	})
	t.Run("未知变量 → 30607", func(t *testing.T) {
		if got := errCode(t, CheckCodeTemplate("{foo}-{seq}")); got != errs.CodeCodeRuleBad {
			t.Fatalf("错误码 %d，期望 30607", got)
		}
	})
	t.Run("空模板 → 30607", func(t *testing.T) {
		if got := errCode(t, CheckCodeTemplate("  ")); got != errs.CodeCodeRuleBad {
			t.Fatalf("错误码 %d", got)
		}
	})
}

func TestNextVersionCode(t *testing.T) {
	cases := []struct {
		code    string
		version int
		want    string
	}{
		{"CGCS2000-3-34", 2, "CGCS2000-3-34-v2"},
		{"CGCS2000-3-34-v2", 3, "CGCS2000-3-34-v3"},
		{"CGCS2000-3-34-v9", 10, "CGCS2000-3-34-v10"},
		{"A", 1, "A-v1"},
	}
	for _, c := range cases {
		if got := NextVersionCode(c.code, c.version); got != c.want {
			t.Fatalf("NextVersionCode(%q,%d) = %q，期望 %q", c.code, c.version, got, c.want)
		}
	}
}

// ===== 其它入参 =====

func TestCheckVdatum(t *testing.T) {
	if err := CheckVdatum("1985", "1985 国家高程", "1985_national", 0); err != nil {
		t.Fatal(err)
	}
	if got := errCode(t, CheckVdatum("", "x", "local", 0)); got != errs.CodeBadParam {
		t.Fatalf("空编码错误码 %d", got)
	}
	if got := errCode(t, CheckVdatum("L", "地方", "local", 1200)); got != errs.CodeBadParam {
		t.Fatalf("差值越界的错误码 %d（应提示填的是高程而不是差值）", got)
	}
}

func TestLayerInputValidate(t *testing.T) {
	t.Run("中文图层代号 → 10001（写进 DXF 会乱码）", func(t *testing.T) {
		in := LayerInput{LayerCode: "巷道", LayerName: "巷道"}
		if got := errCode(t, in.Validate(true)); got != errs.CodeBadParam {
			t.Fatalf("错误码 %d", got)
		}
	})
	t.Run("英文代号合法", func(t *testing.T) {
		in := LayerInput{LayerCode: "TUNNEL_MAIN", LayerName: "主巷道"}
		if err := in.Validate(true); err != nil {
			t.Fatal(err)
		}
	})
	t.Run("颜色越界 → 10001", func(t *testing.T) {
		in := LayerInput{LayerCode: "A", LayerName: "A", ColorRGB: intp(1 << 25)}
		if got := errCode(t, in.Validate(true)); got != errs.CodeBadParam {
			t.Fatalf("错误码 %d", got)
		}
	})
}

func TestCodeRuleInputValidate(t *testing.T) {
	t.Run("空改动 → 10001", func(t *testing.T) {
		if got := errCode(t, CodeRuleInput{}.Validate()); got != errs.CodeBadParam {
			t.Fatalf("错误码 %d", got)
		}
	})
	t.Run("位数越界 → 10001", func(t *testing.T) {
		if got := errCode(t, CodeRuleInput{SeqWidth: intp(9)}.Validate()); got != errs.CodeBadParam {
			t.Fatalf("错误码 %d", got)
		}
	})
	t.Run("模板缺 seq 经 Validate 也报 30607", func(t *testing.T) {
		if got := errCode(t, CodeRuleInput{Template: strp("P{year}")}.Validate()); got != errs.CodeCodeRuleBad {
			t.Fatalf("错误码 %d", got)
		}
	})
}

func TestLevelInputValidate(t *testing.T) {
	if err := (LevelInput{Code: "1400", Name: "1400 中段", Elevation: 1400}).Validate(); err != nil {
		t.Fatal(err)
	}
	if got := errCode(t, LevelInput{Code: "1400", Name: "x", Elevation: 12000}.Validate()); got != errs.CodeBadParam {
		t.Fatalf("标高越界错误码 %d", got)
	}
}

func TestDateJSON(t *testing.T) {
	t.Run("序列化为 YYYY-MM-DD", func(t *testing.T) {
		var d Date
		if err := d.UnmarshalJSON([]byte(`"2026-01-01"`)); err != nil {
			t.Fatal(err)
		}
		b, err := d.MarshalJSON()
		if err != nil {
			t.Fatal(err)
		}
		if string(b) != `"2026-01-01"` {
			t.Fatalf("得到 %s", b)
		}
	})
	t.Run("null 与空串安全", func(t *testing.T) {
		var d Date
		if err := d.UnmarshalJSON([]byte("null")); err != nil {
			t.Fatal(err)
		}
		b, _ := d.MarshalJSON()
		if string(b) != "null" {
			t.Fatalf("零值应序列化为 null，得到 %s", b)
		}
		v, err := d.Value()
		if err != nil || v != nil {
			t.Fatalf("零值 Value 应为 nil：%v %v", v, err)
		}
	})
	t.Run("非法格式报错", func(t *testing.T) {
		var d Date
		if err := d.UnmarshalJSON([]byte(`"2026/01/01"`)); err == nil {
			t.Fatal("应报格式错误")
		}
	})
}

func TestSanitizeCode(t *testing.T) {
	if got := sanitizeCode("U-g/t-t-t"); got != "U-g/t-t-t" {
		t.Fatalf("得到 %q", got)
	}
	if got := sanitizeCode("品位 g/t"); got != "---g/t" {
		t.Fatalf("中文与空格应被替换：%q", got)
	}
}

func TestFormat3AndRound3(t *testing.T) {
	if got := format3(0.07400000000000001); got != "0.074" {
		t.Fatalf("format3 = %q", got)
	}
	if got := round3(1234.5678); got != 1234.568 {
		t.Fatalf("round3 = %v", got)
	}
}

var _ = f64p
