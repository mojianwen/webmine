// Package output 报表出图模块（M6）：报表、出图（DXF/Excel/Word/PDF）。
package output

import "context"

// OutputService 报表出图服务接口（跨模块可见）。
// 一期为骨架：接口签名占位，实现待 M6 阶段填充。
type OutputService interface {
	// ExportDrawing 出图（异步任务，返回 taskId）。
	ExportDrawing(ctx context.Context, mineID int64, drawingID int64) (int64, error)
}
