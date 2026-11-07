// Package scope 提供多矿山隔离的上下文注入与读取。
//
// 依据《webMine 系统概要设计说明书》3.4.2：
//   - mine_id 来源唯一：HTTP 头 X-Mine-Id（或 query mine_id，仅 GET 分享链接），禁止从请求体读取。
//   - 中间件 RequireMine 校验授权后写入 Context；DAO 层所有查询自动带 mine_id。
//   - 越权返回 404 而非 403（避免探测存在性），审计留 cross_mine_denied。
package scope

import "context"

type ctxKey int

const (
	keyMineID ctxKey = iota
	keyUserID
	keyTraceID
)

// WithMine 注入矿山 ID。
func WithMine(ctx context.Context, mineID int64) context.Context {
	return context.WithValue(ctx, keyMineID, mineID)
}

// WithUser 注入用户 ID。
func WithUser(ctx context.Context, userID int64) context.Context {
	return context.WithValue(ctx, keyUserID, userID)
}

// WithTrace 注入追踪号。
func WithTrace(ctx context.Context, traceID string) context.Context {
	return context.WithValue(ctx, keyTraceID, traceID)
}

// MineID 读取当前请求的矿山 ID；未注入返回 0（调用方需先经 RequireMine）。
func MineID(ctx context.Context) int64 {
	if v, ok := ctx.Value(keyMineID).(int64); ok {
		return v
	}
	return 0
}

// UserID 读取当前请求的用户 ID。
func UserID(ctx context.Context) int64 {
	if v, ok := ctx.Value(keyUserID).(int64); ok {
		return v
	}
	return 0
}

// TraceID 读取当前追踪号。
func TraceID(ctx context.Context) string {
	if v, ok := ctx.Value(keyTraceID).(string); ok {
		return v
	}
	return ""
}
