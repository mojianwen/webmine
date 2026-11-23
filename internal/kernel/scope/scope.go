// Package scope 提供多矿山隔离的上下文注入与查询作用域。
//
// 依据《webMine 系统概要设计说明书》3.4.2 / 10.4.3：
//   - mine_id 来源唯一：HTTP 头 X-Mine-Id（或 query mine_id，仅 GET 分享链接），禁止从请求体读取。
//   - 中间件 RequireMine 校验授权后写入 Context；DAO 层所有查询自动带 mine_id。
//   - ctx 中没有 mine_id 时 Scope 直接 panic（fail-fast）——宁可 500，不可全表。
//     该 panic 由 httpx.Recovery 转为 10999 并告警。
//   - 跨矿只读必须显式 WithCrossMine，且调用点必须持 platform:mine:read_all 并写审计。
package scope

import (
	"context"
	"fmt"

	"gorm.io/gorm"
)

type ctxKey int

const (
	keyMineID ctxKey = iota
	keyUserID
	keyTraceID
	keyCrossMine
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

// WithCrossMine 显式开启跨矿只读（仅 platform:mine:read_all 可用，调用点必须写审计）。
func WithCrossMine(ctx context.Context) context.Context {
	return context.WithValue(ctx, keyCrossMine, true)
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

// CrossMine 是否处于显式跨矿只读上下文。
func CrossMine(ctx context.Context) bool {
	v, _ := ctx.Value(keyCrossMine).(bool)
	return v
}

// MustMineID 取矿山 ID，缺失即 panic（写入路径强制覆盖 body 传入值用）。
func MustMineID(ctx context.Context) int64 {
	id := MineID(ctx)
	if id <= 0 {
		panic("scope: mine_id missing in context（业务查询/写入必须经 RequireMine 中间件）")
	}
	return id
}

// MustUserID 取用户 ID，缺失即 panic。
func MustUserID(ctx context.Context) int64 {
	id := UserID(ctx)
	if id <= 0 {
		panic("scope: user_id missing in context")
	}
	return id
}

// Scope 返回强制带 mine_id 过滤的 *gorm.DB。
//
// 这是多矿隔离的第一道闸（第二道是数据库 RLS，见 10.4.4）。所有 repo 查询必须经它构造：
//
//	db = scope.Scope(ctx, r.db).Model(&Hole{}).Scopes(scope.SoftDelete())
//
// ctx 中没有 mine_id 时 panic，防止「忘了传」退化成全表查询。
func Scope(ctx context.Context, db *gorm.DB) *gorm.DB {
	if CrossMine(ctx) {
		return db.WithContext(ctx)
	}
	id := MineID(ctx)
	if id <= 0 {
		panic("scope: mine_id missing in context（业务查询必须经 scope.Scope，禁止裸 db 查业务表）")
	}
	return db.WithContext(ctx).Where("mine_id = ?", id)
}

// SoftDelete 软删除过滤（deleted_at IS NULL）。
func SoftDelete() func(*gorm.DB) *gorm.DB {
	return func(db *gorm.DB) *gorm.DB {
		return db.Where("deleted_at IS NULL")
	}
}

// WithTx 在同一事务内执行 fn，事务对象经 ctx 透传给被调用模块（同库同事务，2.8）。
func WithTx(ctx context.Context, db *gorm.DB, fn func(tx *gorm.DB) error) error {
	return db.WithContext(ctx).Transaction(fn)
}

// RequireMine 供非 HTTP 场景（任务 worker / CLI）复用的前置断言。
func RequireMine(ctx context.Context) error {
	if MineID(ctx) <= 0 {
		return fmt.Errorf("mine_id 缺失：%w", gorm.ErrInvalidValue)
	}
	return nil
}
