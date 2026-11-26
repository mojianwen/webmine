// report_http.go 报表路由（API-152~156 + 两个补的接口）。
//
// 权限码与出图同源（F 包 output:report:*）：
//   - read   内置（F 包只读角色都有）
//   - update 由四档展开覆盖（F 包 C 档 = R-GEO / R-SUR）
//   - export 落在四档之外，必须显式授权（0027 迁移 + extraGrants 登记），
//     否则挂上路由就是对所有人永久 403。
package output

import (
	"strconv"

	"github.com/gin-gonic/gin"

	"github.com/daoyuntech/webmine/internal/kernel/errs"
	"github.com/daoyuntech/webmine/internal/platform/httpx"
)

// mountReports 挂载报表路由（由 Mount 调用）。
func (h *handler) mountReports(g *gin.RouterGroup, mw *httpx.Middleware) {
	// 模板（API-152 / API-153）
	g.GET("/output/templates", mw.RequirePerm("output:report:read"), h.listTemplates)
	g.POST("/output/templates", mw.RequirePerm("output:report:update"), h.saveTemplate)
	// 删除设计里没有：PG-70 的列表要有"停用"，否则配错的模板永远留在下拉框里，
	// 而"停用"是软删除（deleted_at），不影响已导出的记录（rpt_export 有外键）。
	g.DELETE("/output/templates/:id", mw.RequirePerm("output:report:update"), h.deleteTemplate)

	// 预览（API-154，同步只读）
	g.POST("/output/reports/preview", mw.RequirePerm("output:report:read"), h.previewReport)
	// 导出（API-155，202 异步）
	g.POST("/output/reports", mw.RequirePerm("output:report:export"), h.exportReport)
	// 列表与详情（API-156 是详情；列表是 PG-71 "最近导出"要用的）
	g.GET("/output/reports", mw.RequirePerm("output:report:read"), h.listExports)
	g.GET("/output/reports/:id", mw.RequirePerm("output:report:read"), h.getExport)
}

// listTemplates GET /output/templates（API-152）
func (h *handler) listTemplates(c *gin.Context) {
	items, err := h.svc.ListTemplates(c.Request.Context(), httpx.MineIDOf(c))
	if err != nil {
		h.fail(c, err)
		return
	}
	// 顺带把"可选的字段字典"给前端：PG-70 的下拉直接用它渲染，
	// 免得前端再维护一份字段表（两份必然漂移，然后保存时 10001）。
	h.ok(c, map[string]any{
		"items":       items,
		"total":       len(items),
		"dataSources": dataSources,
		"dimensions": []map[string]string{
			{"by": "level", "label": "中段"},
			{"by": "category", "label": "储量类别"},
			{"by": "checkType", "label": "检查类型"},
			{"by": "period", "label": "期间"},
		},
	})
}

// saveTemplate POST /output/templates（API-153）
func (h *handler) saveTemplate(c *gin.Context) {
	var in TemplateInput
	if err := c.ShouldBindJSON(&in); err != nil {
		h.fail(c, errs.New(errs.CodeBadParam, "请求体不是合法 JSON").Wrap(err))
		return
	}
	v, err := h.svc.SaveTemplate(c.Request.Context(), httpx.MineIDOf(c), httpx.UserIDOf(c), in)
	if err != nil {
		h.fail(c, err)
		return
	}
	// 200/201 的判据与 service 层保持一致：看 id（改已有）而不是 version。
	// 两个地方各用一套判据的话，会出现"更新成功但返回 201"，前端据此认定新建，
	// 又把返回的 id 插进列表，列表里就多出一条不存在的模板。
	if in.ID > 0 {
		h.ok(c, v)
		return
	}
	h.created(c, v)
}

// deleteTemplate DELETE /output/templates/:id
func (h *handler) deleteTemplate(c *gin.Context) {
	id, ok := h.bindID(c)
	if !ok {
		return
	}
	if err := h.svc.DeleteTemplate(c.Request.Context(), httpx.MineIDOf(c), id); err != nil {
		h.fail(c, err)
		return
	}
	h.ok(c, map[string]any{"deleted": id})
}

// previewReport POST /output/reports/preview（API-154）
func (h *handler) previewReport(c *gin.Context) {
	var in PreviewRequest
	if err := c.ShouldBindJSON(&in); err != nil {
		h.fail(c, errs.New(errs.CodeBadParam, "请求体不是合法 JSON").Wrap(err))
		return
	}
	res, err := h.svc.PreviewReport(c.Request.Context(), httpx.MineIDOf(c), in)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.ok(c, res)
}

// exportReport POST /output/reports（API-155）
func (h *handler) exportReport(c *gin.Context) {
	var in ExportRequest
	if err := c.ShouldBindJSON(&in); err != nil {
		h.fail(c, errs.New(errs.CodeBadParam, "请求体不是合法 JSON").Wrap(err))
		return
	}
	res, err := h.svc.ExportReport(c.Request.Context(), httpx.MineIDOf(c), httpx.UserIDOf(c), in)
	if err != nil {
		h.fail(c, err)
		return
	}
	// 202 + 两个 id：taskId 用来订阅进度，exportId 用来取记录与下载链接。
	h.accepted(c, res.TaskID, map[string]any{"exportId": res.ExportID})
}

// getExport GET /output/reports/:id（API-156）
func (h *handler) getExport(c *gin.Context) {
	id, ok := h.bindID(c)
	if !ok {
		return
	}
	v, err := h.svc.GetExport(c.Request.Context(), httpx.MineIDOf(c), id)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.ok(c, v)
}

// listExports GET /output/reports?limit=
func (h *handler) listExports(c *gin.Context) {
	limit := 20
	if v := c.Query("limit"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 && n <= 100 {
			limit = n
		}
	}
	items, err := h.svc.ListExports(c.Request.Context(), httpx.MineIDOf(c), limit)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.ok(c, map[string]any{"items": items, "total": len(items)})
}
