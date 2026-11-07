// Package surface 表面模型与算量模块（M4）：DTM、体积算量。
package surface

import "context"

// DtmService 表面模型与算量服务接口（跨模块可见）。
// 一期为骨架：接口签名占位，实现待 M4 阶段填充。
type DtmService interface {
	// BuildDTM 构建 DTM 三角网（异步任务）。
	BuildDTM(ctx context.Context, mineID int64) (int64, error)
}
