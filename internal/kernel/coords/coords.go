// Package coords 坐标系与高程基准的公共工具。
//
// 依据《webMine 系统概要设计说明书》3.4.7：
//   - 前端 lib/coords.ts 只做 ToRender（减矿点原点偏移）；提交前调 ToReal 加回。
//   - 本包为后端侧的坐标口径定义（一期为占位，具体算法见 pkg/calc）。
package coords

// Origin 矿山本地坐标原点（来自矿山主数据，登录时就绪）。
type Origin struct {
	X float64 `json:"x"`
	Y float64 `json:"y"`
	Z float64 `json:"z"`
}
