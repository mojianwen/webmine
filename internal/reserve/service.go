// Package reserve 圈矿与储量模块（M3）：指标、矿段、块段、断面、两法、成果。
package reserve

import "context"

// CutoffService 圈矿与储量服务接口（跨模块可见）。
// 一期为骨架：接口签名占位，实现待 M3 阶段填充。
type CutoffService interface {
	// CalcBlocks 触发块段储量计算（异步任务，返回 taskId）。
	CalcBlocks(ctx context.Context, mineID int64, schemeID int64) (int64, error)
}
