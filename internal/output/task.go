// task.go 出图任务处理器（output.drawing）。
//
// 与 M4/M5 同构：任务层只做三件事——还原上下文（mine/user）、把进度转给任务中心、
// 调 ExecuteExport 走和集成测试完全相同的代码路径。这样"测试能过、异步里挂"这类
// 只在任务链路出现的问题不会存在。
package output

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/daoyuntech/webmine/internal/kernel/scope"
	"github.com/daoyuntech/webmine/internal/platform/task"
)

// TypeOutputDrawing 出图任务类型（设计 7.5 任务类型表：output.drawing）。
const TypeOutputDrawing = "output.drawing"

// RegisterTask 注册出图任务处理器（main 装配完 Service 后调一次）。
//
// 并发限 1：一张 A1 中段平面图动辄几万实体，DXF 拼装全在内存里做 StringBuilder，
// 两个并发只会互相抬 GC 压力。设计给的指标是"单张 ≤ 30 s"，串行更容易守住。
//
// CancelSafe=false：写文件阶段取消会留下半个 DXF。设计 7.3.33 的 90002 就是
// "已进入落盘阶段不可取消"，因此这里直接声明不可取消，而不是让它跑到一半被掐。
func RegisterTask(s *Service) {
	task.Register(TypeOutputDrawing, func(ctx context.Context, t *task.Task, rep task.Reporter) (task.Result, error) {
		// worker 的 ctx 没有 HTTP 中间件注入的矿山/用户，必须显式还原：
		// 缺 mine_id 时每条 SQL 都带 0，查出一片空集且不报错。
		ctx = scope.WithMine(ctx, t.MineID)
		ctx = scope.WithUser(ctx, t.UserID)

		var p struct {
			DrawingID int64 `json:"drawingId"`
			Overwrite bool  `json:"overwrite"`
		}
		if err := json.Unmarshal(t.Params, &p); err != nil {
			return task.Result{}, fmt.Errorf("任务参数非法：%v", err)
		}
		if p.DrawingID <= 0 {
			return task.Result{}, fmt.Errorf("任务参数非法：缺少 drawingId（%s）", string(t.Params))
		}

		err := s.ExecuteExport(ctx, t.MineID, t.UserID, p.DrawingID, p.Overwrite,
			func(percent int, stage string) { rep.Report(percent, stage, nil) })
		if err != nil {
			return task.Result{}, err
		}

		// 结果引用给 file：用户点开任务最想看的是"图在哪"。
		// task.Result 只有 Kind/ID/IDs/Table/URL 五个字段，没有自定义详情位，
		// 所以附加信息只能塞 URL 的 query（M5 同样的处理）。
		d, e := s.repo.GetDrawing(ctx, t.MineID, p.DrawingID)
		url := fmt.Sprintf("/drawing/preview?drawingId=%d", p.DrawingID)
		var fileID *int64
		if e == nil {
			fileID = d.FileID
			url = fmt.Sprintf("/drawing/preview?drawingId=%d&code=%s&status=%s",
				p.DrawingID, d.Code, d.Status)
		}
		return task.Result{
			Kind: "file", ID: fileID, Table: "drw_drawing", URL: url,
		}, nil
	}, task.TaskMeta{SameMineTypeLimit: 1, CancelSafe: false})
}
