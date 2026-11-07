// Package geo 地质数据模块（M2）：数据集版本、钻孔五表、导入、体检、治理、导出。
package geo

import "context"

// DatasetService 地质数据服务接口（跨模块可见）。
// 一期为骨架：接口签名占位，实现待 M2 阶段填充。
type DatasetService interface {
	// ListHoles 键集分页查询钻孔。
	ListHoles(ctx context.Context, q HoleQuery) (*HolePage, error)
}

// HoleQuery 钻孔查询参数。
type HoleQuery struct {
	MineID int64
	Limit  int
	Cursor string
}

// HolePage 钻孔分页结果（键集分页，无 total）。
type HolePage struct {
	Items      []Hole `json:"items"`
	NextCursor string `json:"nextCursor"`
	HasMore    bool   `json:"hasMore"`
}

// Hole 钻孔。
type Hole struct {
	ID     int64  `json:"id"`
	HoleNo string `json:"holeNo"`
}
