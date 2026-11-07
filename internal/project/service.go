// Package project 项目与坐标系模块（M1）：项目、坐标系、单位、图层、中段、编号。
package project

import "context"

// ProjectService 项目与坐标系服务接口（跨模块可见）。
// 一期为骨架：接口签名占位，实现待 M1 阶段填充。
type ProjectService interface {
	// ListMines 返回当前用户有权限的矿山列表。
	ListMines(ctx context.Context, userID int64) ([]Mine, error)
	// CreateProject 建项目。
	CreateProject(ctx context.Context, p Project) (int64, error)
}

// Mine 矿山。
type Mine struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
	Code string `json:"code"`
}

// Project 项目。
type Project struct {
	ID      int64  `json:"id"`
	MineID  int64  `json:"mineId"`
	Name    string `json:"name"`
	Code    string `json:"code"`
	EPSG    int    `json:"epsg"` // 坐标系 EPSG 码
}
