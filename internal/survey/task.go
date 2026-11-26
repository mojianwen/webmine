// task.go 测量模块的任务处理器。
//
// 与 M4 的 task.go 同一套路：任务层只做三件事——还原上下文（mine/user）、
// 把进度转给任务中心、调 Execute* 走和单测完全相同的代码路径。
// 这样"集成测试能跑通、任务里跑不通"这类只在异步链路出现的问题不会存在。
package survey

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/daoyuntech/webmine/internal/kernel/scope"
	"github.com/daoyuntech/webmine/internal/platform/task"
)

// RegisterTask 注册测量模块的任务处理器（main 装配完 Service 后调一次）。
//
// 并发限 1：一次导入要在内存里同时持有整张表（最多 5 万行）与导线折线，且逐行写库。
// 开两个并发只会互相等行锁，没有任何收益。
func RegisterTask(s *Service) {
	task.Register(TypeOffsetBatch, func(ctx context.Context, t *task.Task, rep task.Reporter) (task.Result, error) {
		// worker 的 ctx 没有 HTTP 中间件注入的矿山/用户，必须显式还原：
		// 缺 mine_id 时 repo 的每条 SQL 都会带上 0，查出一片空集且不报错。
		ctx = scope.WithMine(ctx, t.MineID)
		ctx = scope.WithUser(ctx, t.UserID)

		var p offsetTaskParams
		if err := json.Unmarshal(t.Params, &p); err != nil {
			return task.Result{}, fmt.Errorf("任务参数非法：%v", err)
		}
		if p.TraverseID <= 0 || p.FileID <= 0 {
			return task.Result{}, fmt.Errorf("任务参数非法：缺少 traverseId/fileId（%s）", string(t.Params))
		}

		res, err := s.ExecuteImport(ctx, t.MineID, t.UserID, p, func(percent int, stage string) {
			rep.Report(percent, stage, nil)
		})
		if err != nil {
			return task.Result{}, err
		}
		// 汇总报告为什么塞进 URL：task.Result 只有 Kind/ID/IDs/Table/URL 五个字段，
		// 没有自定义详情位。而"成功 398 / 失败 2"正是用户点开任务唯一想看的东西，
		// 不带上就只能让他再回页面数一遍。前端从 URL 的 query 里取，取不到就回退到重新拉列表。
		url := fmt.Sprintf("/survey/import?traverseId=%d&success=%d&failed=%d",
			p.TraverseID, res.Success, res.Failed)
		id := p.TraverseID
		return task.Result{
			Kind: "batch", ID: &id, Table: "sur_tunnel_section",
			URL: url,
		}, nil
	}, task.TaskMeta{SameMineTypeLimit: 1, CancelSafe: true})

	registerSolidBuild(s)
	registerJunctionClip(s)
}

// registerSolidBuild 实体生成任务（survey.solid.build）。
//
// 并发限 1 的理由和批量导入不同：这里不是抢行锁，是抢 CPU 与 SFCGAL 的进程内存。
// 三维布尔在万面级已经是秒级到十秒级，两条巷道同时跑不会更快，只会把
// PostgreSQL 的 work_mem 顶爆然后一起变慢。
func registerSolidBuild(s *Service) {
	task.Register(TypeSolidBuild, func(ctx context.Context, t *task.Task, rep task.Reporter) (task.Result, error) {
		// worker 的 ctx 没有中间件注入的矿山/用户，必须显式还原：
		// 缺 mine_id 时每条 SQL 都带 0，查出一片空集且不报错。
		ctx = scope.WithMine(ctx, t.MineID)
		ctx = scope.WithUser(ctx, t.UserID)

		var p solidTaskParams
		if err := json.Unmarshal(t.Params, &p); err != nil {
			return task.Result{}, fmt.Errorf("任务参数非法：%v", err)
		}
		if len(p.Items) == 0 {
			return task.Result{}, fmt.Errorf("任务参数非法：items 为空")
		}

		res, err := s.ExecuteSolidBuild(ctx, t.MineID, t.UserID, p, func(percent int, stage string) {
			rep.Report(percent, stage, nil)
		})
		if err != nil {
			return task.Result{}, err
		}

		// 结果引用指向"当前实体列表"：合并会把两条实体换成一条新的，
		// 所以这里用 URL 承载 solidIds 而不是指望调用方记得旧 id。
		url := "/survey/tunnel"
		if len(res.SolidIDs) > 0 {
			url = fmt.Sprintf("/survey/tunnel?solidId=%d&count=%d&merged=%v",
				res.SolidIDs[0], len(res.SolidIDs), res.Merged)
		}
		var first *int64
		if len(res.SolidIDs) > 0 {
			v := res.SolidIDs[0]
			first = &v
		}
		return task.Result{
			Kind: "solid", ID: first, IDs: res.SolidIDs, Table: "sur_solid", URL: url,
		}, nil
	}, task.TaskMeta{SameMineTypeLimit: 1, CancelSafe: false})
}

// registerJunctionClip 岔口裁剪任务（survey.junction.clip）。
//
// 并发限 1：一次裁剪要在库里跑多次 CG_3DDifference，每次都会把几何重新三角化。
// 两条实体同时裁同一个目标（比如用户在两个标签页各点一次）会互相把对方的
// "裁剪前体积"当成起点，最终体积少掉的不止一份重叠——而两次任务都报成功。
func registerJunctionClip(s *Service) {
	task.Register(TypeJunctionClip, func(ctx context.Context, t *task.Task, rep task.Reporter) (task.Result, error) {
		ctx = scope.WithMine(ctx, t.MineID)
		ctx = scope.WithUser(ctx, t.UserID)

		var p clipTaskParams
		if err := json.Unmarshal(t.Params, &p); err != nil {
			return task.Result{}, fmt.Errorf("任务参数非法：%v", err)
		}
		if p.TargetSolidID <= 0 {
			return task.Result{}, fmt.Errorf("任务参数非法：缺少 targetSolidId（%s）", string(t.Params))
		}

		res, err := s.ExecuteClip(ctx, t.MineID, t.UserID, p, func(percent int, stage string) {
			rep.Report(percent, stage, nil)
		})
		if err != nil {
			return task.Result{}, err
		}

		// 汇总塞 URL：task.Result 没有自定义详情位，而三列体积正是用户点开
		// 任务时唯一想看的东西。前端从 query 里取，取不到就回退到重新拉明细。
		url := fmt.Sprintf("/survey/junction?solidId=%d&before=%.3f&clip=%.3f&after=%.3f&clipped=%v",
			p.TargetSolidID, res.VolumeBefore, res.ClipVolume, res.VolumeAfter, res.IsClipped)
		id := p.TargetSolidID
		return task.Result{
			Kind: "junction", ID: &id, IDs: res.ClipIDs, Table: "sur_junction_clip", URL: url,
		}, nil
	}, task.TaskMeta{SameMineTypeLimit: 1, CancelSafe: false})
}
