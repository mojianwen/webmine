package calc

import (
	"errors"
	"math"
	"testing"
)

// tolerance 1 mm（ALG-01 算例允许误差，等于 numeric(14,3) 的末位）。
const tolMM = 0.001

func almost(a, b, tol float64) bool { return math.Abs(a-b) <= tol }

// TestTransformIdentityExact 恒等参数必须是**精确相等**，不是近似。
// 用近似会让"没有转换"和"转换后有微小偏差"混在一起，现场排障时无法区分。
func TestTransformIdentityExact(t *testing.T) {
	origin := Point2D{E: 452000.000, N: 3000000.000}
	p := IdentityFourParams(origin)

	for _, pt := range []Point2D{
		{E: 452345.678, N: 3000123.456},
		{E: origin.E, N: origin.N},
		{E: -1234.567, N: 0},
	} {
		got := p.TransformPoint(pt)
		if got != pt {
			t.Fatalf("恒等参数转换 %v 得到 %v，要求精确相等", pt, got)
		}
	}
}

// TestTransformDesignExample 设计说明书 ALG-01 算例（可直接对照文档数字）。
func TestTransformDesignExample(t *testing.T) {
	p := FourParams{
		Origin:         Point2D{E: 452000.000, N: 3000000.000},
		Dx:             452000.021,
		Dy:             2999999.988,
		RotationArcSec: 30,
		ScalePPM:       2.0,
	}

	got := p.TransformPoint(Point2D{E: 452345.678, N: 3000123.456})

	if !almost(got.E, 452345.681732, tolMM) {
		t.Errorf("E' = %.6f，期望 452345.681732（±0.001）", got.E)
	}
	if !almost(got.N, 3000123.494523, tolMM) {
		t.Errorf("N' = %.6f，期望 3000123.494523（±0.001）", got.N)
	}
}

// TestTransformRoundTrip 正逆转换往返 ≤ 1 mm（ALG-01 约束 C2）。
func TestTransformRoundTrip(t *testing.T) {
	cases := []FourParams{
		{
			Origin: Point2D{E: 452000, N: 3000000}, Dx: 452000.021, Dy: 2999999.988,
			RotationArcSec: 30, ScalePPM: 2,
		},
		{
			Origin: Point2D{E: 500000, N: 3000000}, Dx: 500012.5, Dy: 2999980.25,
			RotationArcSec: -180, ScalePPM: -50, // 负值与大幅值
		},
		{
			Origin: Point2D{E: 0, N: 0}, Dx: 100, Dy: -200,
			RotationArcSec: 3600, ScalePPM: 12.5,
		},
	}

	pts := []Point2D{
		{E: 452345.678, N: 3000123.456},
		{E: 500100.111, N: 3000500.222},
		{E: 480000, N: 2900000},
	}

	for ci, p := range cases {
		inv := p.Inverse()
		for _, pt := range pts {
			fwd := p.TransformPoint(pt)
			back := inv.TransformPoint(fwd)
			if !almost(back.E, pt.E, tolMM) || !almost(back.N, pt.N, tolMM) {
				t.Errorf("case %d 点 %v 往返后 %v，误差超过 1 mm", ci, pt, back)
			}
		}
	}
}

// TestStripZone 带号剥离：Y = 38 500 000、带号 38 → 500 000。
func TestStripZone(t *testing.T) {
	if got := StripZone(38500000.000, 38, true); !almost(got, 500000.000, 1e-9) {
		t.Errorf("剥离后 Y = %.3f，期望 500000.000", got)
	}
	if got := StripZone(500000.000, 38, false); got != 500000.000 {
		t.Errorf("yContainsZone=false 时不应改动，得到 %.3f", got)
	}
	if got := AddZone(500000, 38, true); !almost(got, 38500000, 1e-9) {
		t.Errorf("加回带号后 Y = %.3f，期望 38500000", got)
	}
}

// TestMaxShift 位移超 5 km 是"带号没剥离"的典型信号（30601）。
func TestMaxShift(t *testing.T) {
	src := []Point2D{{E: 500000, N: 3000000}, {E: 500100, N: 3000100}}
	dst := []Point2D{{E: 500000, N: 3000000}, {E: 500100, N: 3000100 + 6000}}

	if got := MaxShift(src, dst); !almost(got, 6000, 1e-9) {
		t.Fatalf("MaxShift = %.3f，期望 6000", got)
	}
	if MaxShift(src, dst) <= MaxShiftThreshold {
		t.Error("6000 m 应超过 5000 m 告警阈值")
	}
}

func TestParseTowgs84(t *testing.T) {
	t.Run("空串视为未配置", func(t *testing.T) {
		v, err := ParseTowgs84("  ")
		if err != nil || v.HasValue {
			t.Fatalf("空串应返回零值，得到 %+v err=%v", v, err)
		}
		if !v.IsPlaneOnly() {
			t.Error("未配置应视为平面可用")
		}
	})

	t.Run("七参数但 dz/rx/ry 全为 0 → 平面可用", func(t *testing.T) {
		v, err := ParseTowgs84("1.5,-2.5,0,0,0,30,2")
		if err != nil {
			t.Fatalf("不应报错：%v", err)
		}
		if !v.IsPlaneOnly() {
			t.Error("dz/rx/ry 为 0 时应判为平面四参数")
		}
		if v.Rz != 30 || v.S != 2 {
			t.Errorf("Rz/s 解析错误：%+v", v)
		}
	})

	t.Run("含 dz → 30600 不支持", func(t *testing.T) {
		_, err := ParseTowgs84("1.5,-2.5,10,0,0,30,2")
		if !errors.Is(err, ErrThirdDimUnsupported) {
			t.Fatalf("含 dz 应返回 ErrThirdDimUnsupported，实际 %v", err)
		}
	})

	t.Run("参数个数不对要报错", func(t *testing.T) {
		if _, err := ParseTowgs84("1,2"); err == nil {
			t.Fatal("2 个参数应报错")
		}
		if _, err := ParseTowgs84("1,a,3"); err == nil {
			t.Fatal("非数字应报错")
		}
	})
}

// buildPoints 构造已知点：dst = src − 指定残差（用恒等参数，残差即等于给定值）。
func buildPoints(residuals [][2]float64) []KnownPoint {
	pts := make([]KnownPoint, 0, len(residuals))
	for i, r := range residuals {
		src := Point2D{E: 452000 + float64(i)*100, N: 3000000 + float64(i)*50}
		pts = append(pts, KnownPoint{
			Name: "P" + string(rune('1'+i)),
			SE:   src.E, SN: src.N,
			DE: src.E - r[0], DN: src.N - r[1],
		})
	}
	return pts
}

// TestCheckKnownPointsDesignExample 设计 ALG-02 算例：
// m = 0.016631 m、d_max = 0.025000 m（P2）、n = 5 → passed = true。
func TestCheckKnownPointsDesignExample(t *testing.T) {
	r := 0.013766 // 使 Σd² 与算例一致（6.25e-4 + 4×1.895e-4 = 1.383e-3）
	pts := buildPoints([][2]float64{
		{r, 0},
		{0, -0.025}, // P2 最差点
		{0, -r},
		{-r, 0},
		{0, r},
	})

	rep, err := CheckKnownPoints(IdentityFourParams(Point2D{E: 452000, N: 3000000}),
		pts, DefaultKnownPointLimits())
	if err != nil {
		t.Fatalf("校验失败：%v", err)
	}

	if !almost(rep.RMSE, 0.016631, 1e-4) {
		t.Errorf("中误差 %.6f，期望 0.016631（±0.0001）", rep.RMSE)
	}
	if !almost(rep.MaxResidual, 0.025000, 1e-4) {
		t.Errorf("最大残差 %.6f，期望 0.025000（±0.0001）", rep.MaxResidual)
	}
	if rep.WorstPoint != "P2" {
		t.Errorf("最差点 = %s，期望 P2", rep.WorstPoint)
	}
	if !rep.Passed {
		t.Errorf("应判定通过，reasons=%v", rep.Reasons)
	}
	if len(rep.Residuals) != 5 {
		t.Errorf("残差必须逐点保留，实际 %d 条", len(rep.Residuals))
	}
}

// TestCheckKnownPointsFailure 反例：P2 的 ΔN 改成 0.060 → 点位误差 0.06 > 0.05 → 不通过。
func TestCheckKnownPointsFailure(t *testing.T) {
	pts := buildPoints([][2]float64{
		{0.010, 0},
		{0, -0.060}, // P2 被判超限
		{0, -0.010},
		{-0.010, 0},
		{0, 0.010},
	})

	rep, err := CheckKnownPoints(IdentityFourParams(Point2D{0, 0}), pts, DefaultKnownPointLimits())
	if err != nil {
		t.Fatalf("校验失败：%v", err)
	}
	if rep.Passed {
		t.Fatal("0.060 m 超过单点限差 0.05 m，应判定不通过")
	}
	if rep.WorstPoint != "P2" {
		t.Errorf("最差点 = %s，期望 P2", rep.WorstPoint)
	}
	if len(rep.Reasons) == 0 {
		t.Error("不通过时必须给出人话原因")
	}
}

// TestCheckKnownPointsZeroResidual 全部残差为 0 → m = 0 且必须通过（不能因浮点误差判 false）。
func TestCheckKnownPointsZeroResidual(t *testing.T) {
	pts := buildPoints([][2]float64{{0, 0}, {0, 0}, {0, 0}, {0, 0}, {0, 0}})
	rep, err := CheckKnownPoints(IdentityFourParams(Point2D{0, 0}), pts, DefaultKnownPointLimits())
	if err != nil {
		t.Fatalf("校验失败：%v", err)
	}
	if rep.RMSE != 0 || rep.MaxResidual != 0 {
		t.Errorf("残差为 0 时应得到 0，实际 m=%.12f dmax=%.12f", rep.RMSE, rep.MaxResidual)
	}
	if !rep.Passed {
		t.Error("零残差必须通过")
	}
}

// TestCheckKnownPointsAtLimit 恰好等于限差必须通过（判定用 ≤ 而不是 <）。
// 用 0.0625（= 2⁻⁴，二进制精确）做边界值，避免用 0.05 时被浮点噪声干扰判据本身。
func TestCheckKnownPointsAtLimit(t *testing.T) {
	pts := buildPoints([][2]float64{
		{0.0625, 0}, // d 恰好 = 0.0625
		{0.010, 0},
		{0, 0.010},
		{-0.010, 0},
		{0, -0.010},
	})
	lim := KnownPointLimits{MinPoints: 5, TolPoint: 0.0625, TolRMS: 1}
	rep, err := CheckKnownPoints(IdentityFourParams(Point2D{0, 0}), pts, lim)
	if err != nil {
		t.Fatalf("校验失败：%v", err)
	}
	if rep.MaxResidual != 0.0625 {
		t.Fatalf("最大残差应恰为 0.0625，实际 %.12f", rep.MaxResidual)
	}
	if !rep.Passed {
		t.Errorf("恰好等于限差应通过（≤ 语义），reasons=%v", rep.Reasons)
	}
}

// TestCheckKnownPointsTooFew 少于 5 点必须拒绝（3 点无法发现粗差）。
func TestCheckKnownPointsTooFew(t *testing.T) {
	pts := buildPoints([][2]float64{{0, 0}, {0, 0}, {0, 0}, {0, 0}})
	_, err := CheckKnownPoints(IdentityFourParams(Point2D{0, 0}), pts, DefaultKnownPointLimits())
	if !errors.Is(err, ErrTooFewPoints) {
		t.Fatalf("4 个点应返回 ErrTooFewPoints，实际 %v", err)
	}
}

func TestMaxRemovable(t *testing.T) {
	cases := map[int]int{0: 0, 4: 0, 5: 1, 9: 1, 10: 2, 25: 5}
	for n, want := range cases {
		if got := MaxRemovable(n); got != want {
			t.Errorf("MaxRemovable(%d) = %d，期望 %d", n, got, want)
		}
	}
}
