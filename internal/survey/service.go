// Package survey 地下测量与成图模块（M5）：导线+支距、巷道实体、中段平面图 DXF。
package survey

import "context"

// SurveyService 地下测量服务接口（跨模块可见）。
// 一期为骨架：接口签名占位，实现待 M5 阶段填充。
type SurveyService interface {
	// BuildSection 由测量导线+支距生成巷道断面。
	BuildSection(ctx context.Context, mineID int64) (int64, error)
}
