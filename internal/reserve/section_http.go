// section_http.go 断面法（M3 主线3）的接入层：API-110~118。
//
// 覆盖页面：PG-46（断面系列）、PG-47（断面编辑）、PG-48（断面法计算）、PG-49（两法对比）。
// 权限：写用 res:section:update，计算用 res:section:run，对比用 res:compare:read
// （与设计 7.3 表逐条一致；res:compare 的写动作设计就给的 read，因为
// 对比是"读取两侧结果做聚合"，不改任何计算结果）。
//
// 与设计的四处路径/形状偏离（必须记录，否则下一个人会当成 bug）：
//
//  1. 补 GET /reserve/section-series（系列列表）。设计只给了 POST（API-110），
//     但 PG-46 必须有列表入口；与块段那边补 GET /reserve/calc-chains 同理。
//
//  2. 补 GET /reserve/sections/:id（断面详情：轮廓 + 尖灭 + 外推）。
//     API-111 只给"系列下的断面列表"，不含轮廓；PG-47 打开单条断面编辑
//     必须一次拿到轮廓与尖灭记录，否则要发三个请求拼装。
//
//  3. 补 GET /reserve/section-calcs（按系列列历史结果）与
//     GET /reserve/compares/:id（回显对比结论），都是页面必需的读入口。
//
//  4. API-117 改成"超差必须同一次提交带说明"，理由见 CreateCompare 的注释
//     （res_compare 的 ck_compare_explained 不允许未解释的超差落库）。
package reserve

import (
	"strconv"

	"github.com/gin-gonic/gin"

	"github.com/daoyuntech/webmine/internal/kernel/errs"
	"github.com/daoyuntech/webmine/internal/platform/httpx"
)

// mountSections 把断面法路由挂到已鉴权 + 已绑矿的分组上（由 Mount 调用）。
func (h *handler) mountSections(g *gin.RouterGroup, mw *httpx.Middleware) {
	// 断面系列（PG-46）
	g.POST("/reserve/section-series", mw.RequirePerm("res:section:update"), h.createSectionSeries)    // API-110
	g.GET("/reserve/section-series", mw.RequirePerm("res:section:read"), h.listSectionSeries)         // 补 1
	g.GET("/reserve/section-series/:id/sections", mw.RequirePerm("res:section:read"), h.listSections) // API-111

	// 三维切片墙（S2）：一次取回整系列的断面 + 轮廓，只读
	h.mountSectionWall(g, mw)

	// 断面编辑（PG-47）
	g.GET("/reserve/sections/:id", mw.RequirePerm("res:section:read"), h.getSection)                              // 补 2
	g.PUT("/reserve/sections/:id/polygons", mw.RequirePerm("res:section:update"), h.saveSectionPolygons)          // API-112
	g.POST("/reserve/sections/:id/actions/taper", mw.RequirePerm("res:section:update"), h.addSectionTaper)        // API-113
	g.POST("/reserve/sections/:id/actions/extrapolate", mw.RequirePerm("res:section:update"), h.addSectionExtrap) // API-114

	// 断面法计算（PG-48）
	g.POST("/reserve/section-calcs", mw.RequirePerm("res:section:run"), h.calcSection)                   // API-115
	g.GET("/reserve/section-calcs/:id", mw.RequirePerm("res:section:read"), h.getSectionCalc)            // API-116（汇总+明细）
	g.GET("/reserve/section-calcs/:id/items", mw.RequirePerm("res:section:read"), h.getSectionCalcItems) // API-116（仅明细）
	g.GET("/reserve/section-calcs", mw.RequirePerm("res:section:read"), h.listSectionCalcs)              // 补 3

	// 两法对比（PG-49）
	g.POST("/reserve/compares", mw.RequirePerm("res:compare:read"), h.createCompare)        // API-117
	g.GET("/reserve/compares/:id", mw.RequirePerm("res:compare:read"), h.getCompare)        // 补 3
	g.PATCH("/reserve/compares/:id", mw.RequirePerm("res:compare:read"), h.saveCompareNote) // API-118
}

// ===== 断面系列 =====

// createSectionSeries POST /reserve/section-series（API-110，PG-46）。
//
// 设计要求 202 + taskId（异步切制）。切制本身是"算几十条直线 + 一条批量 INSERT"，
// 50~500 条在毫秒级完成，异步只会让前端多一次轮询；这里同步返回完整结果，
// 同时登记任务记录（任务中心能看到），与主线1/2 同一处理。
func (h *handler) createSectionSeries(c *gin.Context) {
	var in SectionSeriesCreateInput
	if !h.bindJSON(c, &in) {
		return
	}
	res, err := h.svc.CreateSectionSeries(c.Request.Context(), httpx.MineIDOf(c), httpx.UserIDOf(c), in)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.created(c, res)
}

// listSectionSeries GET /reserve/section-series（补 1，PG-46）。
func (h *handler) listSectionSeries(c *gin.Context) {
	projectID, _ := strconv.ParseInt(c.DefaultQuery("projectId", "0"), 10, 64)
	items, err := h.svc.ListSectionSeries(c.Request.Context(), httpx.MineIDOf(c), projectID)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.ok(c, gin.H{"items": items})
}

// listSections GET /reserve/section-series/:id/sections（API-111，PG-46）。
func (h *handler) listSections(c *gin.Context) {
	id, ok := h.bindID(c)
	if !ok {
		return
	}
	items, err := h.svc.ListSections(c.Request.Context(), httpx.MineIDOf(c), id)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.ok(c, gin.H{"items": items})
}

// getSection GET /reserve/sections/:id（补 2，PG-47）。
func (h *handler) getSection(c *gin.Context) {
	id, ok := h.bindID(c)
	if !ok {
		return
	}
	res, err := h.svc.GetSection(c.Request.Context(), httpx.MineIDOf(c), id)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.ok(c, res)
}

// saveSectionPolygons PUT /reserve/sections/:id/polygons（API-112，PG-47）。
func (h *handler) saveSectionPolygons(c *gin.Context) {
	id, ok := h.bindID(c)
	if !ok {
		return
	}
	var in SectionPolygonsInput
	if !h.bindJSON(c, &in) {
		return
	}
	res, err := h.svc.SaveSectionPolygons(c.Request.Context(), httpx.MineIDOf(c), httpx.UserIDOf(c), id, in)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.ok(c, res)
}

// addSectionTaper POST /reserve/sections/:id/actions/taper（API-113，PG-47）。
func (h *handler) addSectionTaper(c *gin.Context) {
	id, ok := h.bindID(c)
	if !ok {
		return
	}
	var in SectionTaperInput
	if !h.bindJSON(c, &in) {
		return
	}
	res, err := h.svc.AddSectionTaper(c.Request.Context(), httpx.MineIDOf(c), httpx.UserIDOf(c), id, in)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.created(c, res)
}

// addSectionExtrap POST /reserve/sections/:id/actions/extrapolate（API-114，PG-47）。
func (h *handler) addSectionExtrap(c *gin.Context) {
	id, ok := h.bindID(c)
	if !ok {
		return
	}
	var in SectionExtrapInput
	if !h.bindJSON(c, &in) {
		return
	}
	res, err := h.svc.AddSectionExtrap(c.Request.Context(), httpx.MineIDOf(c), httpx.UserIDOf(c), id, in)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.created(c, res)
}

// ===== 断面法计算 =====

// calcSection POST /reserve/section-calcs（API-115，PG-48）。
func (h *handler) calcSection(c *gin.Context) {
	var in SectionCalcInput
	if !h.bindJSON(c, &in) {
		return
	}
	res, err := h.svc.CalcSection(c.Request.Context(), httpx.MineIDOf(c), httpx.UserIDOf(c), in)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.created(c, res)
}

// getSectionCalc GET /reserve/section-calcs/:id（API-116，PG-48）。
func (h *handler) getSectionCalc(c *gin.Context) {
	calcID, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil || calcID <= 0 {
		h.fail(c, errs.New(errs.CodeBadParam, "路径参数 id 必须是正整数"))
		return
	}
	res, e := h.svc.GetSectionCalc(c.Request.Context(), httpx.MineIDOf(c), calcID)
	if e != nil {
		h.fail(c, e)
		return
	}
	h.ok(c, res)
}

// getSectionCalcItems GET /reserve/section-calcs/:id/items（API-116 仅明细）。
func (h *handler) getSectionCalcItems(c *gin.Context) {
	calcID, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil || calcID <= 0 {
		h.fail(c, errs.New(errs.CodeBadParam, "路径参数 id 必须是正整数"))
		return
	}
	res, e := h.svc.GetSectionCalc(c.Request.Context(), httpx.MineIDOf(c), calcID)
	if e != nil {
		h.fail(c, e)
		return
	}
	h.ok(c, gin.H{"items": res.Items, "summary": res.Summary})
}

// listSectionCalcs GET /reserve/section-calcs?seriesId=（补 3，PG-48 选历史）。
func (h *handler) listSectionCalcs(c *gin.Context) {
	seriesID, _ := strconv.ParseInt(c.DefaultQuery("seriesId", "0"), 10, 64)
	limit, _ := strconv.Atoi(c.DefaultQuery("limit", "20"))
	if limit <= 0 || limit > 200 {
		limit = 20
	}
	items, err := h.svc.ListSectionCalcs(c.Request.Context(), httpx.MineIDOf(c), seriesID, limit)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.ok(c, gin.H{"items": items})
}

// ===== 两法对比 =====

// createCompare POST /reserve/compares（API-117，PG-49）。
func (h *handler) createCompare(c *gin.Context) {
	var in CompareCreateInput
	if !h.bindJSON(c, &in) {
		return
	}
	res, err := h.svc.CreateCompare(c.Request.Context(), httpx.MineIDOf(c), httpx.UserIDOf(c), in)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.ok(c, res)
}

// getCompare GET /reserve/compares/:id（补 3，PG-49 回显）。
func (h *handler) getCompare(c *gin.Context) {
	id, ok := h.bindID(c)
	if !ok {
		return
	}
	res, err := h.svc.GetCompare(c.Request.Context(), httpx.MineIDOf(c), id)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.ok(c, res)
}

// saveCompareNote PATCH /reserve/compares/:id（API-118，PG-49）。
func (h *handler) saveCompareNote(c *gin.Context) {
	id, ok := h.bindID(c)
	if !ok {
		return
	}
	var in CompareNoteInput
	if !h.bindJSON(c, &in) {
		return
	}
	res, err := h.svc.SaveCompareNote(c.Request.Context(), httpx.MineIDOf(c), id, in)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.ok(c, res)
}
