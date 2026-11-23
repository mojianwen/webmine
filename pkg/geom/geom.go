// Package geom 几何数据编解码与调用封装。
//
// 依据《webMine 系统概要设计说明书》2.4：
//   - Go 侧只做参数装配、结果编解码与业务编排，一行几何算法都不写。
//   - 几何算法一律下沉数据库（PostGIS/SFCGAL）。
//   - 本包规划：tin.go（DTM 二进制编解码 WMTIN1）、csg.go（SFCGAL 调用封装）、
//     wkb.go（几何序列化）、measure.go（长度/面积/体积结果封装）。
//   - 一期为骨架：类型与接口占位，实现待 M4 接入 PostGIS。
package geom

// MeshChunk DTM 三角网分块（每块 ≤5 万面，按 500m×500m 切分）。
type MeshChunk struct {
	ID          string `json:"id"`
	VertexCount int    `json:"vertexCount"`
	FaceCount   int    `json:"faceCount"`
}

// VolumeResult 体积算量结果封装。
type VolumeResult struct {
	Volume float64 `json:"volume"` // 实体体积（ST_Volume，m³）
	Area   float64 `json:"area"`   // 三维表面积（ST_3DArea，m²）
}
