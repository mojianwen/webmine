package units

import (
	"errors"
	"math"
	"strings"
	"testing"
)

// stdSix 设计 ALG-04 表 79 给出的 6 组标准组合（种子应含这套）。
func stdSix() []Factor {
	return []Factor{
		{GradeUnit: "g/t", OreUnit: "t", MetalUnit: "t", Factor: 1e-6,
			FormulaText: "金属量 = 吨位 × 品位 ÷ 10⁶", TableVersion: 1},
		{GradeUnit: "g/t", OreUnit: "t", MetalUnit: "kg", Factor: 1e-3,
			FormulaText: "金属量 = 吨位 × 品位 ÷ 10³", TableVersion: 1},
		{GradeUnit: "g/t", OreUnit: "t", MetalUnit: "g", Factor: 1,
			FormulaText: "金属量 = 吨位 × 品位", TableVersion: 1},
		{GradeUnit: "%", OreUnit: "t", MetalUnit: "t", Factor: 1e-2,
			FormulaText: "金属量 = 吨位 × 品位 ÷ 100", TableVersion: 1},
		{GradeUnit: "g/m3", OreUnit: "m3", MetalUnit: "g", Factor: 1,
			FormulaText: "金属量 = 体积 × 品位", TableVersion: 1},
		{GradeUnit: "kg/t", OreUnit: "t", MetalUnit: "kg", Factor: 1,
			FormulaText: "金属量 = 吨位 × 品位", TableVersion: 1},
	}
}

func TestNewMatrix(t *testing.T) {
	m := NewMatrix(stdSix())
	if m.Len() != 6 {
		t.Fatalf("矩阵应有 6 行，实际 %d", m.Len())
	}
	if m.Version() != 1 {
		t.Errorf("版本应为 1，实际 %d", m.Version())
	}
	if EmptyMatrix().Len() != 0 || EmptyMatrix().Version() != 1 {
		t.Error("空矩阵应为 0 行、版本 1")
	}
	var nilMatrix *Matrix
	if nilMatrix.Version() != 1 || nilMatrix.Len() != 0 {
		t.Error("nil 矩阵不应 panic，且版本回落 1")
	}
}

func TestLookup(t *testing.T) {
	m := NewMatrix(stdSix())

	f, err := m.Lookup("g/t", "t", "t")
	if err != nil {
		t.Fatalf("应命中：%v", err)
	}
	if f.Factor != 1e-6 || f.FormulaText == "" {
		t.Errorf("系数或推导式不对：%+v", f)
	}

	// g/t × t → oz 不在标准 6 组里 → 30004
	_, err = m.Lookup("g/t", "t", "oz")
	if !errors.Is(err, ErrNoFactor) {
		t.Fatalf("缺行应返回 ErrNoFactor，实际 %v", err)
	}
	if !strings.Contains(err.Error(), "品位 g/t") {
		t.Errorf("错误信息应指出缺哪个组合：%v", err)
	}
}

func TestConvert(t *testing.T) {
	m := NewMatrix(stdSix())

	cases := []struct {
		grade, ore, metal string
		quantity, g       float64
		want              float64
	}{
		{"g/t", "t", "t", 10000, 2.5, 0.025}, // 1 万吨 × 2.5 g/t = 25 kg = 0.025 t
		{"g/t", "t", "kg", 10000, 2.5, 25},   // 25 kg
		{"g/t", "t", "g", 10000, 2.5, 25000}, // 25000 g
		{"%", "t", "t", 1000, 1.2, 12},       // 1000 t × 1.2% = 12 t
		{"kg/t", "t", "kg", 500, 0.8, 400},   // 500 t × 0.8 kg/t = 400 kg
	}
	for _, c := range cases {
		got, err := m.Convert(c.grade, c.ore, c.metal, c.quantity, c.g)
		if err != nil {
			t.Fatalf("%v 换算失败：%v", c, err)
		}
		if math.Abs(got-c.want) > 1e-9*math.Max(1, math.Abs(c.want)) {
			t.Errorf("%s/%s→%s 数量 %v 品位 %v 得到 %v，期望 %v", c.grade, c.ore, c.metal, c.quantity, c.g, got, c.want)
		}
	}

	if _, err := m.Convert("g/t", "t", "oz", 1, 1); !errors.Is(err, ErrNoFactor) {
		t.Error("缺系数行必须报错，不能猜一个系数")
	}
}

func TestFormatFactor(t *testing.T) {
	cases := map[float64]string{
		1e-6: "10⁻⁶",
		1e-3: "10⁻³",
		1e-2: "10⁻²",
		1:    "1",
		0:    "0",
		10:   "10¹",
	}
	for v, want := range cases {
		if got := FormatFactor(v); got != want {
			t.Errorf("FormatFactor(%v) = %q，期望 %q", v, got, want)
		}
	}
	// 非 10 的整数次幂保留数值，不硬套上标
	if got := FormatFactor(2.5e-6); got == "10⁻⁶" {
		t.Error("2.5e-6 不应被写成 10⁻⁶")
	}
}

func TestFooterText(t *testing.T) {
	m := NewMatrix(stdSix())
	f, _ := m.Lookup("g/t", "t", "t")

	got := FooterText("g/t", "t", "t", f, m.Version())
	want := "品位单位 g/t，矿石量单位 t，金属量单位 t，换算系数 10⁻⁶（系数表 v1）"
	if got != want {
		t.Errorf("页脚文本：\n得到 %q\n期望 %q", got, want)
	}

	// 人工覆盖必须在页脚体现（BR-23）
	f.IsOverride = true
	f.OverrideNote = "按 2026 年实测体重修正"
	if !strings.Contains(FooterText("g/t", "t", "t", f, 2), f.OverrideNote) {
		t.Error("覆盖理由必须打印在页脚")
	}
	if !strings.Contains(FooterText("g/t", "t", "t", f, 2), "系数表 v2") {
		t.Error("页脚必须带系数表版本号")
	}
}

func TestRound(t *testing.T) {
	if got := Round(1.23456, 2); got != 1.23 {
		t.Errorf("Round(1.23456,2)=%v，期望 1.23", got)
	}
	if got := Round(-1.235, 2); got != -1.24 && got != -1.23 {
		t.Errorf("负值四舍五入结果异常：%v", got)
	}
	if !math.IsNaN(Round(math.NaN(), 2)) {
		t.Error("NaN 应原样返回")
	}
}
