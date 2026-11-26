// http.go 出图模块的路由（API-147~151 + 预览）。
//
// 权限码用的是 0009 里真实存在的 output:drawing:*（F 包）：
//   - read   内置（F 包只读角色都有）
//   - update 由四档展开覆盖（F 包 C 档 = R-GEO / R-SUR）
//   - export 落在四档之外（read/create/update/delete/run），必须显式授权，
//     见 0026 迁移与 seed_permission_integration_test.go 的 extraGrants。
//     漏了那一步，挂上路由就是对所有人永久 403——M5-6 的教训。
package output

import (
	"errors"
	"strconv"

	"github.com/gin-gonic/gin"

	"github.com/daoyuntech/webmine/internal/kernel/errs"
	"github.com/daoyuntech/webmine/internal/kernel/response"
	"github.com/daoyuntech/webmine/internal/platform/httpx"
)

// Mount 挂载出图路由。
func Mount(svc *Service) httpx.MountFunc {
	h := &handler{svc: svc}
	return func(r *gin.Engine, mw *httpx.Middleware) {
		g := mw.MinedGroup(r)

		// 图框模板（API-147 / API-148）
		g.GET("/output/frames", mw.RequirePerm("output:drawing:read"), h.listFrames)
		g.POST("/output/frames", mw.RequirePerm("output:drawing:update"), h.createFrame)

		// 出图准备（API-149）与图纸记录（API-151）
		g.POST("/output/drawings", mw.RequirePerm("output:drawing:update"), h.prepare)
		// 列表设计里没有，但 PG-66 打开时要有"接着看上次那张"：只给记录接口，
		// 用户每次都得先回 PG-65 报一遍 drawingId。与 M5-6 补 /survey/tunnels 同理。
		g.GET("/output/drawings", mw.RequirePerm("output:drawing:read"), h.listDrawings)
		g.GET("/output/drawings/:id", mw.RequirePerm("output:drawing:read"), h.getDrawing)
		// 预览设计里也没有：PG-66 是画布工作台，没有几何就没得画。
		// 与导出走同一个装配器，所以"预览与统计一致"是结构保证而非巧合。
		g.GET("/output/drawings/:id/preview", mw.RequirePerm("output:drawing:read"), h.preview)

		// 导出（API-150，202 异步）
		g.POST("/output/drawings/:id/actions/export", mw.RequirePerm("output:drawing:export"), h.export)

		// 报表（API-152~156）：与出图同包不同域，路由挂在同一组下。
		h.mountReports(g, mw)
	}
}

type handler struct {
	svc *Service
}

func (h *handler) ok(c *gin.Context, data any) {
	status, body := response.OK(c.GetString("requestID"), data)
	c.JSON(status, body)
}

func (h *handler) created(c *gin.Context, data any) {
	status, body := response.Created(c.GetString("requestID"), data)
	c.JSON(status, body)
}

func (h *handler) accepted(c *gin.Context, taskID int64, extra map[string]any) {
	code, body := response.Accepted(c.GetString("requestID"), taskID, 1000)
	if m, ok := body.(map[string]any); ok {
		if d, ok := m["data"].(map[string]any); ok {
			for k, v := range extra {
				d[k] = v
			}
		}
	}
	c.JSON(code, body)
}

func (h *handler) fail(c *gin.Context, err error) {
	var e *errs.Error
	switch {
	case errors.As(err, &e):
	default:
		e = errs.New(errs.CodeInternal, "服务器内部错误")
		e.Details = err.Error()
	}
	status, body := response.Fail(c.GetString("requestID"), e)
	c.JSON(status, body)
}

func (h *handler) bindID(c *gin.Context) (int64, bool) {
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil || id <= 0 {
		h.fail(c, errs.New(errs.CodeBadParam, "路径参数 id 必须是正整数"))
		return 0, false
	}
	return id, true
}

// listFrames GET /output/frames（API-147）
func (h *handler) listFrames(c *gin.Context) {
	items, err := h.svc.ListFrames(c.Request.Context(), httpx.MineIDOf(c))
	if err != nil {
		h.fail(c, err)
		return
	}
	h.ok(c, map[string]any{"items": items, "total": len(items)})
}

// createFrame POST /output/frames（API-148）
func (h *handler) createFrame(c *gin.Context) {
	var in FrameInput
	if err := c.ShouldBindJSON(&in); err != nil {
		h.fail(c, errs.New(errs.CodeBadParam, "请求体不是合法 JSON").Wrap(err))
		return
	}
	f, err := h.svc.CreateFrame(c.Request.Context(), httpx.MineIDOf(c), httpx.UserIDOf(c), in)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.created(c, f)
}

// prepare POST /output/drawings（API-149）
func (h *handler) prepare(c *gin.Context) {
	var in PrepareRequest
	if err := c.ShouldBindJSON(&in); err != nil {
		h.fail(c, errs.New(errs.CodeBadParam, "请求体不是合法 JSON").Wrap(err))
		return
	}
	res, err := h.svc.Prepare(c.Request.Context(), httpx.MineIDOf(c), httpx.UserIDOf(c), in)
	if err != nil {
		h.fail(c, err)
		return
	}
	// 回 200 而不是 201：prepare 是可重复执行的准备动作，每次都会覆盖上一张 draft，
	// 回 201 会让前端以为"又新建了一张图"。
	h.ok(c, res)
}

// getDrawing GET /output/drawings/:id（API-151）
func (h *handler) getDrawing(c *gin.Context) {
	id, ok := h.bindID(c)
	if !ok {
		return
	}
	v, err := h.svc.GetDrawing(c.Request.Context(), httpx.MineIDOf(c), id)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.ok(c, v)
}

// listDrawings GET /output/drawings?limit=
func (h *handler) listDrawings(c *gin.Context) {
	limit := 20
	if v := c.Query("limit"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 && n <= 200 {
			limit = n
		}
	}
	items, err := h.svc.ListDrawings(c.Request.Context(), httpx.MineIDOf(c), limit)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.ok(c, map[string]any{"items": items, "total": len(items)})
}

// preview GET /output/drawings/:id/preview
func (h *handler) preview(c *gin.Context) {
	id, ok := h.bindID(c)
	if !ok {
		return
	}
	v, err := h.svc.Preview(c.Request.Context(), httpx.MineIDOf(c), id)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.ok(c, v)
}

// export POST /output/drawings/:id/actions/export（API-150）
//
// 202 而不是同步：一张中段平面图上万实体，同步导出会让浏览器等十几秒，
// 网关先超时（本机实测 8 s 上下，但现场图更大）。任务中心负责进度与重试。
func (h *handler) export(c *gin.Context) {
	id, ok := h.bindID(c)
	if !ok {
		return
	}
	var in struct {
		Overwrite bool `json:"overwrite"`
	}
	// 允许空 body：设计给的是 {"overwrite": true}，但用户点"导出"时前端可能不带参数，
	// 这时按 overwrite=false 处理（已 ready 的图要用户明确同意才覆盖）。
	_ = c.ShouldBindJSON(&in)
	taskID, err := h.svc.Export(c.Request.Context(), httpx.MineIDOf(c), httpx.UserIDOf(c), id, in.Overwrite)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.accepted(c, taskID, map[string]any{"drawingId": id})
}
