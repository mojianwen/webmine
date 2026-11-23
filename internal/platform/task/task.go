// Package task 任务中心：提交、抢占、进度、取消、重试、死信、崩溃恢复。
//
// 依据《webMine 系统概要设计说明书》3.4.3：
//   - 提交与业务数据同事务（SubmitTx），返回 202 + task_id，前端立即释放界面；
//   - 幂等键 = sha1(type + 规范化 params + 输入版本)，24h 内命中且状态 ∈ {queued,running,succeeded} 直接复用；
//   - 状态机 queued → running → succeeded/failed/canceled，failed → queued（重试）或 dead；
//   - 抢占用 FOR UPDATE SKIP LOCKED，同矿同类任务并发上限可配；
//   - 取消是协作式的，worker 在阶段边界检查 ctx.Done()；
//   - 进程被 kill 后重启，running 任务回落 queued 继续跑（单实例语义，多实例需改租约心跳）。
package task

import (
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"errors"
	"sort"
	"time"
)

// 任务状态。
const (
	StatusQueued    = "queued"
	StatusRunning   = "running"
	StatusSucceeded = "succeeded"
	StatusFailed    = "failed"
	StatusCanceled  = "canceled"
	StatusDead      = "dead"
)

// 事件级别。
const (
	LevelInfo  = "info"
	LevelWarn  = "warn"
	LevelError = "error"
)

// ErrNotFound 任务不存在（含跨矿越权，统一按不存在处理避免探测）。
var ErrNotFound = errors.New("task: 任务不存在")

// Task 对应 sys_task 一行。
type Task struct {
	ID              int64           `gorm:"column:id;primaryKey" json:"id"`
	MineID          int64           `gorm:"column:mine_id" json:"mineId"`
	ProjectID       *int64          `gorm:"column:project_id" json:"projectId"`
	UserID          int64           `gorm:"column:user_id" json:"userId"`
	Type            string          `gorm:"column:task_type" json:"type"`
	Title           string          `gorm:"column:title" json:"title"`
	Params          json.RawMessage `gorm:"column:params;type:jsonb" json:"params"`
	IdemKey         string          `gorm:"column:idempotency_key" json:"-"`
	Status          string          `gorm:"column:status" json:"status"`
	Progress        int16           `gorm:"column:progress" json:"progress"`
	Stage           *string         `gorm:"column:stage" json:"stage"`
	Attempt         int16           `gorm:"column:attempt" json:"attempt"`
	MaxAttempts     int16           `gorm:"column:max_attempts" json:"maxAttempts"`
	CancelRequested bool            `gorm:"column:cancel_requested" json:"cancelRequested"`
	CancelSafe      bool            `gorm:"column:cancel_safe" json:"cancelSafe"`
	ResultRef       json.RawMessage `gorm:"column:result_ref;type:jsonb" json:"resultRef"`
	ErrorCode       *int            `gorm:"column:error_code" json:"errorCode"`
	ErrorDetail     *string         `gorm:"column:error_detail" json:"errorDetail"`
	StartedAt       *time.Time      `gorm:"column:started_at" json:"startedAt"`
	FinishedAt      *time.Time      `gorm:"column:finished_at" json:"finishedAt"`
	CreatedAt       time.Time       `gorm:"column:created_at" json:"createdAt"`
	UpdatedAt       time.Time       `gorm:"column:updated_at" json:"updatedAt"`
}

// TableName 表名。
func (Task) TableName() string { return "sys_task" }

// Event 对应 sys_task_event 一行（分步进度与错误）。
type Event struct {
	ID        int64           `gorm:"column:id;primaryKey" json:"id"`
	TaskID    int64           `gorm:"column:task_id" json:"taskId"`
	Seq       int             `gorm:"column:seq" json:"seq"`
	Level     string          `gorm:"column:level" json:"level"`
	Stage     *string         `gorm:"column:stage" json:"stage"`
	Percent   *int16          `gorm:"column:percent" json:"percent"`
	Detail    json.RawMessage `gorm:"column:detail;type:jsonb" json:"detail"`
	CreatedAt time.Time       `gorm:"column:created_at" json:"createdAt"`
}

// TableName 表名。
func (Event) TableName() string { return "sys_task_event" }

// Submit 提交参数。
type Submit struct {
	Type        string
	Title       string
	Params      any
	ProjectID   *int64
	MaxAttempts int16
	// IdemExtra 幂等键的"输入版本"部分：数据集版本号、方案 ID 等。为空表示不参与。
	IdemExtra string
}

// Result 处理结果，写入 result_ref。
type Result struct {
	Kind  string  `json:"kind"`            // file / entity / batch / version / calc ...
	ID    *int64  `json:"id,omitempty"`    // 单实体
	IDs   []int64 `json:"ids,omitempty"`   // 多实体
	Table string  `json:"table,omitempty"` // kind=entity 时的表名
	URL   string  `json:"url,omitempty"`   // 前端可直接跳转的路径
}

// idemKey 计算幂等键：sha1(type + "|" + 规范化 JSON + "|" + extra)。
//
// 规范化 = map 键排序 + 紧凑编码，保证同一语义的参数得到同一哈希（3.4.3）。
func idemKey(typ string, params any, extra string) string {
	raw, _ := json.Marshal(params)
	canon := canonicalize(raw)
	h := sha1.New()
	h.Write([]byte(typ))
	h.Write([]byte("|"))
	h.Write([]byte(canon))
	h.Write([]byte("|"))
	h.Write([]byte(extra))
	return hex.EncodeToString(h.Sum(nil))
}

// canonicalize 把 JSON 里的对象键递归排序，消除 map 遍历顺序带来的差异。
func canonicalize(raw []byte) string {
	var v any
	if err := json.Unmarshal(raw, &v); err != nil {
		return string(raw)
	}
	out, err := json.Marshal(sortValue(v))
	if err != nil {
		return string(raw)
	}
	return string(out)
}

func sortValue(v any) any {
	switch t := v.(type) {
	case map[string]any:
		keys := make([]string, 0, len(t))
		for k := range t {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		ordered := make([]any, 0, len(keys)*2)
		for _, k := range keys {
			ordered = append(ordered, k, sortValue(t[k]))
		}
		return ordered
	case []any:
		for i := range t {
			t[i] = sortValue(t[i])
		}
		return t
	default:
		return v
	}
}
