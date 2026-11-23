// task.go 构网任务处理器（surface.dtm.build）。
//
// 任务层只做三件事：还原上下文（mine/user）、把进度转给任务中心、把"最后一次失败"
// 落到 srf_dtm.status。真正的计算在 ExecuteBuild，和集成测试走的是同一条路径——
// 这样"测试里能跑通、任务里跑不通"这类只在异步链路出现的问题不会存在。
package surface

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/daoyuntech/webmine/internal/kernel/scope"
	"github.com/daoyuntech/webmine/internal/platform/task"
)

// RegisterTask 注册构网任务处理器（在 main 装配完 Service 后调用一次）。
func RegisterTask(s *Service) {
	task.Register(TypeDtmBuild, func(ctx context.Context, t *task.Task, rep task.Reporter) (task.Result, error) {
		// worker 的 ctx 没有 HTTP 中间件注入的矿山/用户，必须显式还原：
		// 缺 mine_id 会让任何依赖 scope 的仓储查询直接 panic 或查出空集。
		ctx = scope.WithMine(ctx, t.MineID)
		ctx = scope.WithUser(ctx, t.UserID)

		var p struct {
			DtmID int64 `json:"dtmId"`
		}
		if err := json.Unmarshal(t.Params, &p); err != nil || p.DtmID <= 0 {
			return task.Result{}, fmt.Errorf("任务参数非法：缺少 dtmId（%s）", string(t.Params))
		}

		err := s.ExecuteBuild(ctx, t.MineID, p.DtmID, func(percent int, stage string) {
			rep.Report(percent, stage, nil)
		})
		if err != nil {
			// 还有重试次数时保持 building，让前端看到"仍在算"；最后一次才置 failed。
			if t.Attempt >= t.MaxAttempts {
				_ = s.repo.DtmMarkFailed(context.WithoutCancel(ctx), t.MineID, p.DtmID, err.Error())
			}
			return task.Result{}, err
		}
		id := p.DtmID
		return task.Result{
			Kind: "dtm", ID: &id, Table: "srf_dtm",
			URL: fmt.Sprintf("/surface/dtm/%d", id),
		}, nil
	}, task.TaskMeta{SameMineTypeLimit: 2, CancelSafe: false})

	// 体积算量（B-04）：并发限 1——一次积分要把两期整张网解码进内存，
	// 同时跑两个大 DTM 会把 worker 的堆顶穿。
	task.Register(TypeVolumeCalc, func(ctx context.Context, t *task.Task, rep task.Reporter) (task.Result, error) {
		ctx = scope.WithMine(ctx, t.MineID)
		ctx = scope.WithUser(ctx, t.UserID)

		var p volumeTaskParams
		if err := json.Unmarshal(t.Params, &p); err != nil {
			return task.Result{}, fmt.Errorf("任务参数非法：%v", err)
		}
		if p.UpperDtmID <= 0 || p.LowerDtmID <= 0 || strings.TrimSpace(p.Code) == "" {
			return task.Result{}, fmt.Errorf("任务参数非法：缺少 upperDtmId/lowerDtmId/code（%s）", string(t.Params))
		}

		id, err := s.ExecuteVolume(ctx, t.MineID, p, func(percent int, stage string) {
			rep.Report(percent, stage, nil)
		})
		if err != nil {
			return task.Result{}, err
		}
		vid := id
		return task.Result{
			Kind: "volume", ID: &vid, Table: "srf_volume_result",
			URL: fmt.Sprintf("/surface/volume/%d", id),
		}, nil
	}, task.TaskMeta{SameMineTypeLimit: 1, CancelSafe: false})

	// 土方平衡（B-05）：并发限 1。一次求解要把整张网解码进内存，并在其上跑
	// 最多 30 轮全量扫描；同时开两个大 DTM 的平衡任务会把 worker 的堆顶穿。
	task.Register(TypeBalanceCalc, func(ctx context.Context, t *task.Task, rep task.Reporter) (task.Result, error) {
		ctx = scope.WithMine(ctx, t.MineID)
		ctx = scope.WithUser(ctx, t.UserID)

		var p balanceTaskParams
		if err := json.Unmarshal(t.Params, &p); err != nil {
			return task.Result{}, fmt.Errorf("任务参数非法：%v", err)
		}
		if p.DtmID <= 0 || strings.TrimSpace(p.Code) == "" {
			return task.Result{}, fmt.Errorf("任务参数非法：缺少 dtmId/code（%s）", string(t.Params))
		}
		if p.TargetMode == "" {
			p.TargetMode = BalanceTargetBalance
		}

		id, err := s.ExecuteBalance(ctx, t.MineID, p, func(percent int, stage string) {
			rep.Report(percent, stage, nil)
		})
		if err != nil {
			return task.Result{}, err
		}
		bid := id
		return task.Result{
			Kind: "balance", ID: &bid, Table: "srf_balance",
			URL: fmt.Sprintf("/surface/balance/%d", id),
		}, nil
	}, task.TaskMeta{SameMineTypeLimit: 1, CancelSafe: false})
}
