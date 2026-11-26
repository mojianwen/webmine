// report_task.go 报表导出任务处理器（output.report）。
//
// 与出图任务（task.go）同构，三处不同：
//  1. **并发限 2**。xlsx 回填是纯内存操作，比 DXF 拼装轻得多；A4 表几百行，
//     限 1 会让"两个人同时导月报"变成排队。限 2 既压住内存又不会让用户等别人。
//  2. **CancelSafe=true**。产物只有一次 WriteTo，没有"写了一半"的中间态；
//     取消掉最多是白跑一次取数，不会留下半个文件（DXF 相反，见 task.go）。
//  3. **结果 URL 指向 rpt_export**。用户点开任务最想看"表在哪、什么口径"。
package output

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/daoyuntech/webmine/internal/kernel/scope"
	"github.com/daoyuntech/webmine/internal/platform/task"
)

// TypeOutputReport 报表导出任务类型（设计 7.5 任务类型表：output.report）。
const TypeOutputReport = "output.report"

// RegisterReportTask 注册报表导出任务处理器（main 装配完 Service 后调一次）。
func RegisterReportTask(s *Service) {
	task.Register(TypeOutputReport, func(ctx context.Context, t *task.Task, rep task.Reporter) (task.Result, error) {
		// worker 的 ctx 没有 HTTP 中间件注入的矿山/用户，必须显式还原（缺 mine_id 时
		// 每条 SQL 都带 0，查出一片空集还不报错）。
		ctx = scope.WithMine(ctx, t.MineID)
		ctx = scope.WithUser(ctx, t.UserID)

		var p reportTaskParams
		if err := json.Unmarshal(t.Params, &p); err != nil {
			return task.Result{}, fmt.Errorf("任务参数非法：%v", err)
		}
		if p.ExportID <= 0 {
			return task.Result{}, fmt.Errorf("任务参数非法：缺少 exportId（%s）", string(t.Params))
		}
		err := s.ExecuteExportReport(ctx, t.MineID, t.UserID, p,
			func(percent int, stage string) { rep.Report(percent, stage, nil) })
		if err != nil {
			return task.Result{}, err
		}
		e, gerr := s.repo.GetExport(ctx, t.MineID, p.ExportID)
		url := fmt.Sprintf("/output/reports?exportId=%d", p.ExportID)
		var fileID *int64
		if gerr == nil {
			fileID = e.FileID
			url = fmt.Sprintf("/output/reports?exportId=%d&watermark=%t", p.ExportID, e.WithWatermark)
		}
		return task.Result{
			Kind: "file", ID: fileID, Table: "rpt_export", URL: url,
		}, nil
	}, task.TaskMeta{SameMineTypeLimit: 2, CancelSafe: true})
}
