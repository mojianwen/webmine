// Package response 定义统一响应包络。
//
// 依据《webMine 系统概要设计说明书》7.1.9 / 3.4.8：
//   - 成功（2xx）：{"data": ..., "meta": {...}}，不返回 code:0。
//   - 列表：{"data": {"items": [...], "nextCursor": "...", "hasMore": bool}}。
//   - 异步（202）：{"data": {"taskId": ...}, "meta": {...}}。
//   - 失败（4xx/5xx）：{"error": {"code", "message", "detail", "traceId"}}。
package response

import (
	"github.com/daoyuntech/webmine/internal/kernel/errs"
)

// Meta 全链路追踪与通用元信息。
type Meta struct {
	RequestID   string `json:"requestId"`             // 全链路追踪号
	ServerTime  string `json:"serverTime"`            // 服务器时间（RFC3339 UTC）
	PollAfterMs int    `json:"pollAfterMs,omitempty"` // 异步响应轮询间隔
	ReusedTask  bool   `json:"reusedTask,omitempty"`  // 幂等命中，复用已有任务
}

// ErrorBody 失败响应 error 段。
type ErrorBody struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
	Detail  any    `json:"detail,omitempty"`
	TraceID string `json:"traceId,omitempty"`
}

// OK 成功响应（200）。
func OK(requestID string, data any) (int, any) {
	return 200, map[string]any{"data": data, "meta": Meta{RequestID: requestID, ServerTime: nowUTC()}}
}

// Created 创建成功（201）。
func Created(requestID string, data any) (int, any) {
	return 201, map[string]any{"data": data, "meta": Meta{RequestID: requestID, ServerTime: nowUTC()}}
}

// Accepted 异步受理（202）。
func Accepted(requestID string, taskID int64, pollAfterMs int) (int, any) {
	return 202, map[string]any{
		"data": map[string]any{"taskId": taskID},
		"meta": Meta{RequestID: requestID, ServerTime: nowUTC(), PollAfterMs: pollAfterMs},
	}
}

// Fail 失败响应。
func Fail(requestID string, e *errs.Error) (int, any) {
	if e.TraceID == "" {
		e.TraceID = requestID
	}
	return errs.HTTPStatus(e.Code), map[string]any{
		"error": ErrorBody{Code: e.Code, Message: e.Msg, Detail: e.Details, TraceID: e.TraceID},
	}
}
