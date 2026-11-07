// Package units 单位制与换算服务（骨架）。
//
// 依据《webMine 系统概要设计说明书》3.4.6：
//   - 系数矩阵是数据不是代码（BR-09/21/22），落 prj_unit_factor 表。
//   - 所有换算只经本包 Convert 单一入口；业务代码禁止出现 1e-6、/100、*1000 字面量。
//   - 一期为占位：Convert 目前只做直通，实际矩阵查询待 M1 数据层接入。
package units

// Factor 单位换算系数矩阵的一行。
type Factor struct {
	GradeUnit   string  `json:"gradeUnit"`   // 品位单位
	OreUnit     string  `json:"oreUnit"`     // 矿石量单位
	MetalUnit   string  `json:"metalUnit"`   // 金属量单位
	FormulaText string  `json:"formulaText"` // 推导式文本
	Factor      float64 `json:"factor"`      // 换算系数
	Version     int     `json:"version"`
}

// Convert 单一换算入口（骨架：直通，待矩阵接入后按 schemeID 查表换算）。
func Convert(value float64, _ string) (float64, error) {
	return value, nil
}
