package task

import (
	"context"
	"encoding/json"
	"fmt"
	"time"
)

// 内置任务类型 system.sleep：用于自检与 M0 验收判据（进程被 kill 后重启能否续跑）。
// 生产环境不会由任何业务入口触发，仅在 dev 下暴露一个演示提交接口。
const TypeSleep = "system.sleep"

func init() {
	Register(TypeSleep, sleepHandler, TaskMeta{SameMineTypeLimit: 2, CancelSafe: true})
}

func sleepHandler(ctx context.Context, t *Task, rep Reporter) (Result, error) {
	var p struct {
		Seconds int `json:"seconds"`
		// FailAt > 0 时在第 N 步返回错误，用于自检重试与死信链路（正常业务不会用到）
		FailAt int `json:"failAt"`
	}
	_ = json.Unmarshal(t.Params, &p)
	if p.Seconds <= 0 {
		p.Seconds = 30
	}
	const steps = 10
	step := time.Duration(p.Seconds) * time.Second / steps
	for i := 1; i <= steps; i++ {
		select {
		case <-ctx.Done():
			return Result{Kind: "sleep"}, ctx.Err()
		case <-time.After(step):
		}
		if p.FailAt > 0 && i == p.FailAt {
			return Result{Kind: "sleep"}, fmt.Errorf("演示任务在第 %d 步主动失败（自检用）", i)
		}
		rep.Report(i*100/steps, fmt.Sprintf("演示任务第 %d/%d 步", i, steps), map[string]any{
			"elapsedSeconds": i * p.Seconds / steps,
		})
	}
	return Result{Kind: "sleep", URL: fmt.Sprintf("/tasks/%d", t.ID)}, nil
}
