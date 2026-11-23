// Package units 单位制与换算服务（ALG-04 / BR-09 / BR-21 / BR-22）。
//
// 依据《webMine 系统概要设计说明书》3.4.6：
//   - 系数矩阵是**数据不是代码**：6 组标准组合落 prj_unit_factor，本包只做"拿着矩阵算"；
//   - 所有换算只经本包单一入口，业务代码禁止出现 1e-6、/100、*1000 这类字面量；
//   - 推导式文本随行存并原样展示给用户核对（F-A05 要求"显示推导过程"）；
//   - 口径文本统一由本包 FooterText 生成，禁止各报表自己拼（BR-23）。
//
// 分层约束：kernel 不能连库，矩阵由 platform/project 在启动或按矿加载后注入。
package units

import (
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
)

// ErrNoFactor 三单位组合在系数矩阵中不存在（对应错误码 30004）。
var ErrNoFactor = errors.New("units: 该「品位/矿石量/金属量」组合缺少换算系数")

// Factor 系数矩阵的一行（prj_unit_factor 的映射）。
type Factor struct {
	ID           int64   `json:"id"`
	GradeUnit    string  `json:"gradeUnit"`    // g/t | % | g/m3 | kg/t | ppm
	OreUnit      string  `json:"oreUnit"`      // t | m3
	MetalUnit    string  `json:"metalUnit"`    // t | kg | g | oz
	Factor       float64 `json:"factor"`       // 金属量 = 矿量 × 品位 × factor
	FormulaText  string  `json:"formulaText"`  // 推导式，界面直接展示
	IsOverride   bool    `json:"isOverride"`   // 人工覆盖（必须填理由且报告要打印）
	OverrideNote string  `json:"overrideNote"` // 覆盖理由
	TableVersion int     `json:"tableVersion"` // 系数表版本（报告页脚打印）
}

func key(grade, ore, metal string) string {
	return grade + "|" + ore + "|" + metal
}

// Matrix 某矿的换算系数矩阵（构造后不可变，换矿时整体替换）。
type Matrix struct {
	rows    map[string]Factor
	version int
}

// NewMatrix 用一批系数行构造矩阵；version 取所有行里的最大值（0 视为 1）。
func NewMatrix(rows []Factor) *Matrix {
	m := &Matrix{rows: make(map[string]Factor, len(rows))}
	for _, r := range rows {
		m.rows[key(r.GradeUnit, r.OreUnit, r.MetalUnit)] = r
		if r.TableVersion > m.version {
			m.version = r.TableVersion
		}
	}
	if m.version == 0 {
		m.version = 1
	}
	return m
}

// EmptyMatrix 空矩阵：任何组合都会报 30004，用于"矿山还没配系数"的场景。
func EmptyMatrix() *Matrix { return NewMatrix(nil) }

// Version 系数表版本号（报告页脚必须打印）。
func (m *Matrix) Version() int {
	if m == nil {
		return 1
	}
	return m.version
}

// Len 矩阵行数（自检/界面展示用）。
func (m *Matrix) Len() int {
	if m == nil {
		return 0
	}
	return len(m.rows)
}

// Lookup 查一行系数；缺行返回 ErrNoFactor。
func (m *Matrix) Lookup(gradeUnit, oreUnit, metalUnit string) (Factor, error) {
	if m == nil {
		return Factor{}, fmt.Errorf("%w：%s/%s/%s", ErrNoFactor, gradeUnit, oreUnit, metalUnit)
	}
	f, ok := m.rows[key(gradeUnit, oreUnit, metalUnit)]
	if !ok {
		return Factor{}, fmt.Errorf(
			"%w：品位 %s × 矿石量 %s → 金属量 %s（请补系数行，或改用种子自带 6 组）",
			ErrNoFactor, gradeUnit, oreUnit, metalUnit)
	}
	return f, nil
}

// Convert 单一换算入口：金属量 = 矿量 × 品位 × factor。
//
// quantity 是矿石量（t）或体积（m³），grade 是品位数值。
// 缺系数行时返回 ErrNoFactor，绝不"猜一个系数"往下算——储量报告里错一位小数就是事故。
func (m *Matrix) Convert(gradeUnit, oreUnit, metalUnit string, quantity, grade float64) (float64, error) {
	f, err := m.Lookup(gradeUnit, oreUnit, metalUnit)
	if err != nil {
		return 0, err
	}
	return quantity * grade * f.Factor, nil
}

// Round 按小数位四舍五入（报表口径统一走本包，避免各处 math.Round 写法不一）。
func Round(v float64, decimals int) float64 {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return v
	}
	p := math.Pow(10, float64(decimals))
	return math.Round(v*p) / p
}

// superscript 指数字符 → 上标，用于"10⁻⁶"这类口径文本。
var superscript = map[rune]string{
	'-': "⁻", '0': "⁰", '1': "¹", '2': "²", '3': "³", '4': "⁴",
	'5': "⁵", '6': "⁶", '7': "⁷", '8': "⁸", '9': "⁹",
}

// FormatFactor 把系数写成人类可读形式：1e-06 → 10⁻⁶，0.01 → 10⁻²，1 → 1。
// 只对 10 的整数次幂用上标写法，其余保留数值（避免把 2.5e-6 写成看不懂的符号）。
func FormatFactor(f float64) string {
	if f == 1 {
		return "1"
	}
	if f == 0 {
		return "0"
	}
	exp := int(math.Round(math.Log10(math.Abs(f))))
	if math.Abs(math.Abs(f)-math.Pow(10, float64(exp))) <= 1e-15*math.Abs(f) {
		var b strings.Builder
		b.WriteString("10")
		for _, r := range strconv.Itoa(exp) {
			b.WriteString(superscript[r])
		}
		return b.String()
	}
	return strconv.FormatFloat(f, 'g', -1, 64)
}

// FooterText 生成报表页脚口径文本（BR-23，统一出口，禁止各报表自己拼）。
//
// 示例：品位单位 g/t，矿石量单位 t，金属量单位 t，换算系数 10⁻⁶（系数表 v1）
func FooterText(gradeUnit, oreUnit, metalUnit string, f Factor, tableVersion int) string {
	if tableVersion <= 0 {
		tableVersion = f.TableVersion
	}
	if tableVersion <= 0 {
		tableVersion = 1
	}
	text := fmt.Sprintf("品位单位 %s，矿石量单位 %s，金属量单位 %s，换算系数 %s（系数表 v%d）",
		gradeUnit, oreUnit, metalUnit, FormatFactor(f.Factor), tableVersion)
	if f.IsOverride && f.OverrideNote != "" {
		text += "；系数经人工调整：" + f.OverrideNote
	}
	return text
}
