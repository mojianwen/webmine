// http.go 圈矿与储量模块（M3）的接入层。
//
// 主线1 覆盖 PG-41（工业指标方案）、PG-40（圈矿工作台）、PG-42（矿段列表），
// 对应 API-097~API-104。路由挂在 MinedGroup（已鉴权 + 已绑矿）。
//
// 与设计 7.2.5 的一处路径偏离（必须记录）：
//
//	设计 API-102 是 POST /reserve/segments/actions/merge，
//	设计 API-103 是 POST /reserve/segments/{id}/actions/split。
//	Gin 的路由树在同一位置不允许「静态段 actions」与「通配段 :id」共存
//	（注册即 panic：conflicts with existing wildcard），两个路径无法同时存在。
//	所以 merge 统一挂到带 id 的同构路径上：POST /reserve/segments/{id}/actions/merge，
//	:id 是合并的主段（第一条），body 里仍给完整的 segmentIds 集合。
//	语义不变（"对某段发起合并"），只是路径形状对齐了 split。
package reserve

import (
	"errors"
	"fmt"
	"strconv"

	"github.com/gin-gonic/gin"

	"github.com/daoyuntech/webmine/internal/kernel/errs"
	"github.com/daoyuntech/webmine/internal/kernel/response"
	"github.com/daoyuntech/webmine/internal/platform/httpx"
)

// Mount 返回路由注册钩子。
func Mount(svc *Service) httpx.MountFunc {
	h := &handler{svc: svc}
	return func(r *gin.Engine, mw *httpx.Middleware) {
		g := mw.MinedGroup(r)

		// 工业指标方案（PG-41，F-C01）
		g.GET("/reserve/cutoff-schemes", mw.RequirePerm("res:cutoff:read"), h.listCutoffSchemes)
		g.POST("/reserve/cutoff-schemes", mw.RequirePerm("res:cutoff:create"), h.createCutoffScheme)
		// 未保存预演：设计 SF-12 是「录指标 → 预演 → 满意后保存」，
		// 若只能用 /{id}/preview 就得先存一堆废方案，故补这条入口（同一套算法）
		g.POST("/reserve/cutoff-schemes/preview", mw.RequirePerm("res:cutoff:read"), h.previewDraft)
		// 已保存方案预演（API-099），结果回写 preview 字段
		g.POST("/reserve/cutoff-schemes/:id/actions/preview", mw.RequirePerm("res:cutoff:read"), h.previewScheme)

		// 圈定（PG-40，F-C02~C05）
		g.POST("/reserve/delineations", mw.RequirePerm("res:segment:update"), h.createDelineation)

		// 矿段（PG-40/PG-42，F-C06）
		g.GET("/reserve/segments", mw.RequirePerm("res:segment:read"), h.listSegments)
		g.GET("/reserve/segments/:id", mw.RequirePerm("res:segment:read"), h.getSegment)
		g.POST("/reserve/segments/:id/actions/merge", mw.RequirePerm("res:segment:update"), h.mergeSegments)
		g.POST("/reserve/segments/:id/actions/split", mw.RequirePerm("res:segment:update"), h.splitSegment)
		g.PATCH("/reserve/segments/:id", mw.RequirePerm("res:segment:update"), h.patchSegment)

		// 块段（PG-43/44/45，F-C07~C12）：路由与处理器见 block_http.go
		h.mountBlocks(g, mw)

		// 断面法（PG-46/47/48/49，F-C13~C17）：路由与处理器见 section_http.go
		h.mountSections(g, mw)

		// 储量成果版本（PG-45，API-119~124）：路由与处理器见 version_http.go
		h.mountVersions(g, mw)
	}
}

type handler struct {
	svc *Service
}

// ===== 响应小工具（与 project/http.go、geo/http.go 同构）=====

func (h *handler) ok(c *gin.Context, data any) {
	status, body := response.OK(c.GetString("requestID"), data)
	c.JSON(status, body)
}

func (h *handler) created(c *gin.Context, data any) {
	status, body := response.Created(c.GetString("requestID"), data)
	c.JSON(status, body)
}

func (h *handler) fail(c *gin.Context, err error) {
	var e *errs.Error
	switch {
	case errors.As(err, &e):
	case errors.Is(err, ErrNotFound):
		e = errs.New(errs.CodeBadParam, "记录不存在或不属于该矿山")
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

func (h *handler) bindJSON(c *gin.Context, dst any) bool {
	if err := c.ShouldBindJSON(dst); err != nil {
		h.fail(c, errs.New(errs.CodeBadParam, fmt.Sprintf("请求体不是合法 JSON：%v", err)))
		return false
	}
	return true
}

// ===== 工业指标方案 =====

// listCutoffSchemes GET /reserve/cutoff-schemes（API-097，PG-41）。
func (h *handler) listCutoffSchemes(c *gin.Context) {
	projectID, _ := strconv.ParseInt(c.DefaultQuery("projectId", "0"), 10, 64)
	items, err := h.svc.ListCutoffSchemes(c.Request.Context(), httpx.MineIDOf(c), projectID)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.ok(c, gin.H{"items": items})
}

// createCutoffScheme POST /reserve/cutoff-schemes（API-098，PG-41）。
func (h *handler) createCutoffScheme(c *gin.Context) {
	var in CutoffSchemeCreate
	if !h.bindJSON(c, &in) {
		return
	}
	res, err := h.svc.CreateCutoffScheme(c.Request.Context(), httpx.MineIDOf(c), httpx.UserIDOf(c), in)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.created(c, res)
}

// previewScheme POST /reserve/cutoff-schemes/:id/actions/preview（API-099）。
func (h *handler) previewScheme(c *gin.Context) {
	id, ok := h.bindID(c)
	if !ok {
		return
	}
	var req PreviewRequest
	if !h.bindJSON(c, &req) {
		return
	}
	res, err := h.svc.PreviewCutoffByScheme(c.Request.Context(), httpx.MineIDOf(c), httpx.UserIDOf(c), id, req)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.ok(c, res)
}

// previewDraft POST /reserve/cutoff-schemes/preview（未保存指标预演）。
func (h *handler) previewDraft(c *gin.Context) {
	var body struct {
		CutoffSchemeCreate
		DatasetVersionID int64    `json:"datasetVersionId"`
		Mode             string   `json:"mode"`
		LithCodes        []string `json:"lithCodes"`
		HoleIDs          []int64  `json:"holeIds"`
	}
	if !h.bindJSON(c, &body) {
		return
	}
	req := PreviewRequest{
		ProjectID:        body.ProjectID,
		DatasetVersionID: body.DatasetVersionID,
		Mode:             body.Mode,
		ElementCode:      body.ElementCode,
		LithCodes:        body.LithCodes,
		HoleIDs:          body.HoleIDs,
	}
	res, err := h.svc.PreviewCutoffDraft(c.Request.Context(), httpx.MineIDOf(c), httpx.UserIDOf(c), body.CutoffSchemeCreate, req)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.ok(c, res)
}

// ===== 圈定 =====

// createDelineation POST /reserve/delineations（API-100，PG-40）。
//
// 设计要求 202 + taskId；本实现同步算完后返回完整结果 + taskId（任务记录已登记）。
// 前端拿到 200/201 都能直接用结果渲染，不必轮询。
func (h *handler) createDelineation(c *gin.Context) {
	var in DelineateRequest
	if !h.bindJSON(c, &in) {
		return
	}
	res, err := h.svc.CreateDelineation(c.Request.Context(), httpx.MineIDOf(c), httpx.UserIDOf(c), in)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.created(c, res)
}

// ===== 矿段 =====

// listSegments GET /reserve/segments（API-101，PG-40/PG-42）。
func (h *handler) listSegments(c *gin.Context) {
	projectID, _ := strconv.ParseInt(c.DefaultQuery("projectId", "0"), 10, 64)
	holeID, _ := strconv.ParseInt(c.DefaultQuery("holeId", "0"), 10, 64)
	schemeID, _ := strconv.ParseInt(c.DefaultQuery("cutoffSchemeId", "0"), 10, 64)
	page, _ := strconv.Atoi(c.DefaultQuery("page", "1"))
	size, _ := strconv.Atoi(c.DefaultQuery("size", "50"))

	pg, err := h.svc.ListSegments(c.Request.Context(), httpx.MineIDOf(c), SegmentQuery{
		ProjectID:       projectID,
		HoleID:          holeID,
		CutoffSchemeID:  schemeID,
		ReserveCategory: c.Query("reserveCategory"),
		Status:          c.Query("status"),
		Page:            page,
		Size:            size,
	})
	if err != nil {
		h.fail(c, err)
		return
	}
	h.ok(c, pg)
}

// getSegment GET /reserve/segments/:id（矿段详情 + 理由链）。
func (h *handler) getSegment(c *gin.Context) {
	id, ok := h.bindID(c)
	if !ok {
		return
	}
	res, err := h.svc.GetSegment(c.Request.Context(), httpx.MineIDOf(c), id)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.ok(c, res)
}

// mergeSegments POST /reserve/segments/:id/actions/merge（API-102）。
func (h *handler) mergeSegments(c *gin.Context) {
	id, ok := h.bindID(c)
	if !ok {
		return
	}
	var in MergeRequest
	if !h.bindJSON(c, &in) {
		return
	}
	// 路径里的 id 是"主段"：body 未给 segmentIds 时用它单独发起（会被"至少 2 条"拦下并给出提示）
	if len(in.SegmentIDs) == 0 {
		in.SegmentIDs = []int64{id}
	}
	res, err := h.svc.MergeSegments(c.Request.Context(), httpx.MineIDOf(c), httpx.UserIDOf(c), in)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.ok(c, res)
}

// splitSegment POST /reserve/segments/:id/actions/split（API-103）。
func (h *handler) splitSegment(c *gin.Context) {
	id, ok := h.bindID(c)
	if !ok {
		return
	}
	var in SplitRequest
	if !h.bindJSON(c, &in) {
		return
	}
	res, err := h.svc.SplitSegment(c.Request.Context(), httpx.MineIDOf(c), httpx.UserIDOf(c), id, in)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.ok(c, res)
}

// patchSegment PATCH /reserve/segments/:id（API-104 手工改边界）。
func (h *handler) patchSegment(c *gin.Context) {
	id, ok := h.bindID(c)
	if !ok {
		return
	}
	var in SegmentPatch
	if !h.bindJSON(c, &in) {
		return
	}
	res, err := h.svc.PatchSegment(c.Request.Context(), httpx.MineIDOf(c), httpx.UserIDOf(c), id, in)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.ok(c, res)
}
