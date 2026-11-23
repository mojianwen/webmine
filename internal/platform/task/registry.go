package task

import (
	"context"
	"sync"
)

// Reporter 任务内汇报进度。percent 0~100，stage 是给人看的中文步骤名。
type Reporter interface {
	Report(percent int, stage string, detail map[string]any)
}

// Handler 任务处理器。ctx 会在收到取消请求时被取消，实现方应在阶段边界检查。
type Handler func(ctx context.Context, t *Task, rep Reporter) (Result, error)

var (
	regMu   sync.RWMutex
	regTbl  = make(map[string]Handler)
	regMeta = make(map[string]TaskMeta)
)

// TaskMeta 任务类型元信息（并发上限等），与设计 3.4.3 的任务类型注册表对应。
type TaskMeta struct {
	// SameMineTypeLimit 同矿同类并发上限；0 表示用全局默认（2）。
	SameMineTypeLimit int
	// CancelSafe 是否允许协作式取消；落盘最后阶段建议置 false。
	CancelSafe bool
}

// Register 注册任务类型。重复注册直接覆盖，便于测试注入。
func Register(taskType string, h Handler, meta TaskMeta) {
	regMu.Lock()
	defer regMu.Unlock()
	regTbl[taskType] = h
	if meta.SameMineTypeLimit <= 0 {
		meta.SameMineTypeLimit = 2
	}
	regMeta[taskType] = meta
}

// Lookup 查处理器。
func Lookup(taskType string) (Handler, TaskMeta, bool) {
	regMu.RLock()
	defer regMu.RUnlock()
	h, ok := regTbl[taskType]
	m := regMeta[taskType]
	return h, m, ok
}

// Types 已注册的任务类型清单（自检与文档核对用）。
func Types() []string {
	regMu.RLock()
	defer regMu.RUnlock()
	out := make([]string, 0, len(regTbl))
	for k := range regTbl {
		out = append(out, k)
	}
	return out
}

// reporter 把进度写回库；写失败不打断任务（进度是辅助信息）。
type reporter struct {
	ctx    context.Context
	repo   *Repo
	taskID int64
}

func (r reporter) Report(percent int, stage string, detail map[string]any) {
	_ = r.repo.Report(r.ctx, r.taskID, clampPercent(percent), stage, detail)
}

func clampPercent(p int) int16 {
	if p < 0 {
		return 0
	}
	if p > 100 {
		return 100
	}
	return int16(p)
}
