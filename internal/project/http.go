// http.go 项目与坐标系模块的接入层（API-036~060，共 25 个接口）。
//
// 为什么 handler 放在模块内而不是 platform/httpx：
// internal/arch 禁止 platform 依赖业务模块，而路由又必须挂到同一个 gin.Engine 上。
// 解法是 cmd 层把 Mount(svc) 作为钩子交给 httpx（见 httpx.Deps.Modules），
// 模块自己拿着「已鉴权 + 已绑矿」的路由组注册，层级不破、路由也不散。
package project

import (
	"errors"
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

		// 项目（PG-10 / PG-11）
		g.GET("/projects", mw.RequirePerm("project:project:read"), h.listProjects)
		g.POST("/projects", mw.RequirePerm("project:project:create"), h.createProject)
		g.GET("/projects/:id", mw.RequirePerm("project:project:read"), h.getProject)
		g.PATCH("/projects/:id", mw.RequirePerm("project:project:update"), h.updateProject)
		g.POST("/projects/:id/actions/archive", mw.RequirePerm("project:project:archive"), h.archiveProject)

		// 坐标系（PG-12）
		g.GET("/crs", mw.RequirePerm("project:crs:read"), h.listCRS)
		g.POST("/crs", mw.RequirePerm("project:crs:create"), h.createCRS)
		g.POST("/crs/:id/actions/new-version", mw.RequirePerm("project:crs:update"), h.newCRSVersion)
		g.POST("/crs/actions/validate-known-points", mw.RequirePerm("project:crs:update"), h.validateKnownPoints)
		g.POST("/crs/actions/compare", mw.RequirePerm("project:crs:read"), h.compareCRS)

		// 高程基准（PG-13）
		g.GET("/vdatums", mw.RequirePerm("project:datum:read"), h.listVdatums)
		g.POST("/vdatums", mw.RequirePerm("project:datum:create"), h.createVdatum)
		g.POST("/vdatums/:id/actions/set-current", mw.RequirePerm("project:datum:update"), h.setCurrentVdatum)

		// 单位方案与系数矩阵（PG-15）
		g.GET("/unit-schemes", mw.RequirePerm("project:unit:read"), h.listUnitSchemes)
		g.POST("/unit-schemes", mw.RequirePerm("project:unit:create"), h.createUnitScheme)
		g.POST("/unit-schemes/:id/actions/new-version", mw.RequirePerm("project:unit:update"), h.newUnitSchemeVersion)
		g.GET("/unit-schemes/:id/factors", mw.RequirePerm("project:unit:read"), h.unitFactors)

		// 图层、映射、中段、编号（PG-14，中段为全局）
		g.GET("/layers", mw.RequirePerm("project:layer:read"), h.listLayers)
		g.POST("/layers", mw.RequirePerm("project:layer:create"), h.createLayer)
		g.PUT("/layers/:id", mw.RequirePerm("project:layer:update"), h.updateLayer)
		g.GET("/layer-maps", mw.RequirePerm("project:layer:read"), h.listLayerMaps)
		g.POST("/layer-maps", mw.RequirePerm("project:layer:update"), h.saveLayerMap)
		g.PUT("/layer-maps/:id", mw.RequirePerm("project:layer:update"), h.updateLayerMap)
		g.GET("/levels", mw.RequirePerm("project:layer:read"), h.listLevels)
		g.POST("/levels", mw.RequirePerm("project:layer:update"), h.createLevel)
		g.PUT("/levels/:id", mw.RequirePerm("project:layer:update"), h.updateLevel)
		g.GET("/code-rules", mw.RequirePerm("project:layer:read"), h.listCodeRules)
		g.PUT("/code-rules/:id", mw.RequirePerm("project:layer:update"), h.updateCodeRule)
	}
}

type handler struct {
	svc *Service
}

// ===== 响应小工具 =====

func (h *handler) ok(c *gin.Context, data any) {
	status, body := response.OK(c.GetString("requestID"), data)
	c.JSON(status, body)
}

func (h *handler) okWithMeta(c *gin.Context, data any, meta map[string]any) {
	status, body := response.OK(c.GetString("requestID"), data)
	c.JSON(status, response.WithMeta(body, meta))
}

func (h *handler) created(c *gin.Context, data any, meta map[string]any) {
	status, body := response.Created(c.GetString("requestID"), data)
	c.JSON(status, response.WithMeta(body, meta))
}

// fail 把错误收敛成统一包络；非业务错误一律 10999（与 platform/httpx 同策略）。
func (h *handler) fail(c *gin.Context, err error) {
	var e *errs.Error
	switch {
	case errors.As(err, &e):
		// 业务错误：码与文案都由 service/validate 决定，这里不改写
	case errors.Is(err, ErrNotFound):
		// 不区分「不存在」与「不属于本矿」，避免拿 ID 探测别的矿山
		e = errs.New(errs.CodeBadParam, "记录不存在或不属于该矿山")
	default:
		e = errs.New(errs.CodeInternal, "服务器内部错误")
		e.Details = err.Error()
	}
	status, body := response.Fail(c.GetString("requestID"), e)
	c.JSON(status, body)
}

// paramID 取路径 :id。
func paramID(c *gin.Context) (int64, bool) {
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil || id <= 0 {
		return 0, false
	}
	return id, true
}

// bindID 取路径 :id 并直接写失败响应。
func (h *handler) bindID(c *gin.Context) (int64, bool) {
	id, ok := paramID(c)
	if !ok {
		h.fail(c, errBadParam("路径参数 id 必须是正整数"))
		return 0, false
	}
	return id, true
}

// ===== 项目 =====

// listProjects GET /projects（API-036）。
func (h *handler) listProjects(c *gin.Context) {
	year, _ := strconv.Atoi(c.DefaultQuery("calcYear", "0"))
	page, _ := strconv.Atoi(c.DefaultQuery("page", "1"))
	size, _ := strconv.Atoi(c.DefaultQuery("size", "20"))
	q := ProjectQuery{
		Status:      c.Query("status"),
		ProjectType: c.Query("projectType"),
		CalcYear:    year,
		Keyword:     c.Query("keyword"),
		Page:        page,
		Size:        size,
	}
	pg, err := h.svc.ListProjects(c.Request.Context(), httpx.MineIDOf(c), q)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.ok(c, pg)
}

// createProject POST /projects（API-037）。
func (h *handler) createProject(c *gin.Context) {
	var in ProjectCreateInput
	if err := c.ShouldBindJSON(&in); err != nil {
		h.fail(c, errBadParam("请求体不是合法 JSON：%v", err))
		return
	}
	res, err := h.svc.CreateProject(c.Request.Context(), httpx.MineIDOf(c), httpx.UserIDOf(c), in)
	if err != nil {
		h.fail(c, err)
		return
	}
	meta := map[string]any{}
	if res.DemotedProjectID != nil {
		meta["demotedProjectId"] = *res.DemotedProjectID
	}
	h.created(c, res.Project, meta)
}

// getProject GET /projects/:id（API-038）。
func (h *handler) getProject(c *gin.Context) {
	id, ok := h.bindID(c)
	if !ok {
		return
	}
	d, err := h.svc.GetProject(c.Request.Context(), httpx.MineIDOf(c), id)
	if err != nil {
		h.fail(c, err)
		return
	}
	// 设计 7.3 的详情契约把项目字段平铺在 data 上，同时附三个摘要。
	h.ok(c, gin.H{
		"project":    d.Project,
		"crs":        d.CRS,
		"vdatum":     d.Vdatum,
		"unitScheme": d.UnitScheme,
	})
}

// updateProject PATCH /projects/:id（API-039）。
func (h *handler) updateProject(c *gin.Context) {
	id, ok := h.bindID(c)
	if !ok {
		return
	}
	var in ProjectUpdateInput
	if err := c.ShouldBindJSON(&in); err != nil {
		h.fail(c, errBadParam("请求体不是合法 JSON：%v", err))
		return
	}
	p, err := h.svc.UpdateProject(c.Request.Context(), httpx.MineIDOf(c), httpx.UserIDOf(c), id, in)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.ok(c, p)
}

// archiveProject POST /projects/:id/actions/archive（API-040）。
func (h *handler) archiveProject(c *gin.Context) {
	id, ok := h.bindID(c)
	if !ok {
		return
	}
	p, err := h.svc.ArchiveProject(c.Request.Context(), httpx.MineIDOf(c), httpx.UserIDOf(c), id)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.ok(c, p)
}

// ===== 坐标系 =====

// listCRS GET /crs（API-041）。
func (h *handler) listCRS(c *gin.Context) {
	items, err := h.svc.ListCRS(c.Request.Context(), httpx.MineIDOf(c))
	if err != nil {
		h.fail(c, err)
		return
	}
	h.ok(c, gin.H{"items": items})
}

// createCRS POST /crs（API-042）。
func (h *handler) createCRS(c *gin.Context) {
	var in CRSInputWithPoints
	if err := c.ShouldBindJSON(&in); err != nil {
		h.fail(c, errBadParam("请求体不是合法 JSON：%v", err))
		return
	}
	cr, err := h.svc.CreateCRS(c.Request.Context(), httpx.MineIDOf(c), httpx.UserIDOf(c), in)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.created(c, cr, nil)
}

// newCRSVersion POST /crs/:id/actions/new-version（API-043）。
func (h *handler) newCRSVersion(c *gin.Context) {
	id, ok := h.bindID(c)
	if !ok {
		return
	}
	var in CRSInputWithPoints
	if err := c.ShouldBindJSON(&in); err != nil && err.Error() != "EOF" {
		h.fail(c, errBadParam("请求体不是合法 JSON：%v", err))
		return
	}
	cr, err := h.svc.NewCRSVersion(c.Request.Context(), httpx.MineIDOf(c), httpx.UserIDOf(c), id, in)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.created(c, cr, nil)
}

// validateKnownPoints POST /crs/actions/validate-known-points（API-044）。
func (h *handler) validateKnownPoints(c *gin.Context) {
	var in ValidateKnownPointsInput
	if err := c.ShouldBindJSON(&in); err != nil {
		h.fail(c, errBadParam("请求体不是合法 JSON：%v", err))
		return
	}
	rep, err := h.svc.ValidateKnownPoints(c.Request.Context(), httpx.MineIDOf(c), in)
	if err != nil {
		h.fail(c, err)
		return
	}
	// 设计 7.3.6：不通过也返回 200，passed=false；只有点数不足走 30003。
	h.ok(c, rep)
}

// compareCRS POST /crs/actions/compare（API-045）。
func (h *handler) compareCRS(c *gin.Context) {
	var in CompareCRSInput
	if err := c.ShouldBindJSON(&in); err != nil {
		h.fail(c, errBadParam("请求体不是合法 JSON：%v", err))
		return
	}
	res, err := h.svc.CompareCRS(c.Request.Context(), httpx.MineIDOf(c), in)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.ok(c, res)
}

// ===== 高程基准 =====

// listVdatums GET /vdatums（API-046）。
func (h *handler) listVdatums(c *gin.Context) {
	items, err := h.svc.ListVdatums(c.Request.Context(), httpx.MineIDOf(c))
	if err != nil {
		h.fail(c, err)
		return
	}
	h.ok(c, gin.H{"items": items})
}

func (handler *handler) setCurrentVdatum(ctx *gin.Context) {
	id, ok := handler.bindID(ctx)
	if !ok {
		return
	}
	item, err := handler.svc.SetCurrentVdatum(ctx.Request.Context(), httpx.MineIDOf(ctx), httpx.UserIDOf(ctx), id)
	if err != nil {
		handler.fail(ctx, err)
		return
	}
	handler.ok(ctx, item)
}

func (handler *handler) updateLayerMap(ctx *gin.Context) {
	id, ok := handler.bindID(ctx)
	if !ok {
		return
	}
	var input struct {
		LayerMapInput
		Version *int `json:"version" binding:"required"`
	}
	if err := ctx.ShouldBindJSON(&input); err != nil {
		handler.fail(ctx, errBadParam("请检查映射参数：%v", err))
		return
	}
	item, err := handler.svc.UpdateLayerMap(ctx.Request.Context(), httpx.MineIDOf(ctx), id, *input.Version, input.LayerMapInput)
	if err != nil {
		handler.fail(ctx, err)
		return
	}
	handler.ok(ctx, item)
}

func (handler *handler) updateLevel(ctx *gin.Context) {
	id, ok := handler.bindID(ctx)
	if !ok {
		return
	}
	var input struct {
		LevelInput
		Version *int `json:"version" binding:"required"`
	}
	if err := ctx.ShouldBindJSON(&input); err != nil {
		handler.fail(ctx, errBadParam("请检查中段参数：%v", err))
		return
	}
	item, err := handler.svc.UpdateLevel(ctx.Request.Context(), httpx.MineIDOf(ctx), id, *input.Version, input.LevelInput)
	if err != nil {
		handler.fail(ctx, err)
		return
	}
	handler.ok(ctx, item)
}

// createVdatum POST /vdatums（API-047）。
func (h *handler) createVdatum(c *gin.Context) {
	var in VdatumInput
	if err := c.ShouldBindJSON(&in); err != nil {
		h.fail(c, errBadParam("请求体不是合法 JSON：%v", err))
		return
	}
	v, err := h.svc.CreateVdatum(c.Request.Context(), httpx.MineIDOf(c), httpx.UserIDOf(c), in)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.created(c, v, nil)
}

// ===== 单位方案 =====

// listUnitSchemes GET /unit-schemes（API-048）。
func (h *handler) listUnitSchemes(c *gin.Context) {
	items, err := h.svc.ListUnitSchemes(c.Request.Context(), httpx.MineIDOf(c))
	if err != nil {
		h.fail(c, err)
		return
	}
	h.ok(c, gin.H{"items": items})
}

// createUnitScheme POST /unit-schemes（API-049）。
func (h *handler) createUnitScheme(c *gin.Context) {
	var in UnitSchemeInput
	if err := c.ShouldBindJSON(&in); err != nil {
		h.fail(c, errBadParam("请求体不是合法 JSON：%v", err))
		return
	}
	u, err := h.svc.CreateUnitScheme(c.Request.Context(), httpx.MineIDOf(c), httpx.UserIDOf(c), in)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.created(c, u, nil)
}

// newUnitSchemeVersion POST /unit-schemes/:id/actions/new-version（API-050）。
func (h *handler) newUnitSchemeVersion(c *gin.Context) {
	id, ok := h.bindID(c)
	if !ok {
		return
	}
	var in UnitSchemeInput
	if err := c.ShouldBindJSON(&in); err != nil && err.Error() != "EOF" {
		h.fail(c, errBadParam("请求体不是合法 JSON：%v", err))
		return
	}
	u, err := h.svc.NewUnitSchemeVersion(c.Request.Context(), httpx.MineIDOf(c), httpx.UserIDOf(c), id, in)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.created(c, u, nil)
}

// unitFactors GET /unit-schemes/:id/factors（API-051）。
func (h *handler) unitFactors(c *gin.Context) {
	id, ok := h.bindID(c)
	if !ok {
		return
	}
	res, err := h.svc.UnitFactors(c.Request.Context(), httpx.MineIDOf(c), id)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.ok(c, res)
}

// ===== 图层 / 映射 / 中段 / 编号 =====

// listLayers GET /layers（API-052）。
func (h *handler) listLayers(c *gin.Context) {
	items, err := h.svc.ListLayers(c.Request.Context(), httpx.MineIDOf(c), c.Query("discipline"))
	if err != nil {
		h.fail(c, err)
		return
	}
	// 按专业分组，前端图层树直接用（避免前端再分组一次、口径不一致）。
	groups := make(map[string][]Layer, 8)
	order := make([]string, 0, 8)
	for _, l := range items {
		if _, seen := groups[l.Discipline]; !seen {
			order = append(order, l.Discipline)
		}
		groups[l.Discipline] = append(groups[l.Discipline], l)
	}
	h.ok(c, gin.H{"items": items, "groups": groups, "disciplines": order})
}

// createLayer POST /layers（API-053）。
func (h *handler) createLayer(c *gin.Context) {
	var in LayerInput
	if err := c.ShouldBindJSON(&in); err != nil {
		h.fail(c, errBadParam("请求体不是合法 JSON：%v", err))
		return
	}
	l, err := h.svc.CreateLayer(c.Request.Context(), httpx.MineIDOf(c), httpx.UserIDOf(c), in)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.created(c, l, nil)
}

// updateLayer PUT /layers/:id（API-054）。
func (h *handler) updateLayer(c *gin.Context) {
	id, ok := h.bindID(c)
	if !ok {
		return
	}
	var in LayerInput
	if err := c.ShouldBindJSON(&in); err != nil {
		h.fail(c, errBadParam("请求体不是合法 JSON：%v", err))
		return
	}
	l, err := h.svc.UpdateLayer(c.Request.Context(), httpx.MineIDOf(c), httpx.UserIDOf(c), id, in)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.ok(c, l)
}

// listLayerMaps GET /layer-maps（API-055）。
func (h *handler) listLayerMaps(c *gin.Context) {
	items, err := h.svc.ListLayerMaps(c.Request.Context(), httpx.MineIDOf(c), c.Query("code"))
	if err != nil {
		h.fail(c, err)
		return
	}
	h.ok(c, gin.H{"items": items})
}

// saveLayerMap POST /layer-maps（API-056）。
func (h *handler) saveLayerMap(c *gin.Context) {
	var in LayerMapInput
	if err := c.ShouldBindJSON(&in); err != nil {
		h.fail(c, errBadParam("请求体不是合法 JSON：%v", err))
		return
	}
	m, err := h.svc.SaveLayerMap(c.Request.Context(), httpx.MineIDOf(c), httpx.UserIDOf(c), in)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.created(c, m, nil)
}

// listLevels GET /levels（API-057）。
func (h *handler) listLevels(c *gin.Context) {
	items, err := h.svc.ListLevels(c.Request.Context(), httpx.MineIDOf(c))
	if err != nil {
		h.fail(c, err)
		return
	}
	h.ok(c, gin.H{"items": items})
}

// createLevel POST /levels（API-058）。
func (h *handler) createLevel(c *gin.Context) {
	var in LevelInput
	if err := c.ShouldBindJSON(&in); err != nil {
		h.fail(c, errBadParam("请求体不是合法 JSON：%v", err))
		return
	}
	l, err := h.svc.CreateLevel(c.Request.Context(), httpx.MineIDOf(c), httpx.UserIDOf(c), in)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.created(c, l, nil)
}

// listCodeRules GET /code-rules（API-059）。
func (h *handler) listCodeRules(c *gin.Context) {
	items, err := h.svc.ListCodeRules(c.Request.Context(), httpx.MineIDOf(c))
	if err != nil {
		h.fail(c, err)
		return
	}
	h.ok(c, gin.H{"items": items, "ruleTypes": []string{
		"project_no", "block_no", "section_no", "segment_no", "drawing_no", "tunnel_no",
	}})
}

// updateCodeRule PUT /code-rules/:id（API-060）。
func (h *handler) updateCodeRule(c *gin.Context) {
	id, ok := h.bindID(c)
	if !ok {
		return
	}
	var in CodeRuleInput
	if err := c.ShouldBindJSON(&in); err != nil {
		h.fail(c, errBadParam("请求体不是合法 JSON：%v", err))
		return
	}
	r, err := h.svc.UpdateCodeRule(c.Request.Context(), httpx.MineIDOf(c), httpx.UserIDOf(c), id, in)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.ok(c, r)
}
