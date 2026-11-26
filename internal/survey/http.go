// http.go 地下测量模块的接入层。
//
// 设计 7.2.x 给了 M5 的 12 条接口（API-135~146），本文件实现其中的输入侧：
//   - API-135 POST /survey/traverses              新建导线（含测站）
//   - API-136 POST /survey/traverses/{id}/offsets 单组支距 → 即成断面（同步）
//   - API-137 POST /survey/offset-imports         批量支距导入（202）
//   - API-138 GET  /survey/sections               断面列表（PG-61 的数据源）
//
// 另外补了三条设计没列但页面必需的读接口：导线列表/详情、测站清单、支距清单、
// 按导线取断面。理由和 M4 补点集接口一样——设计把"选一条导线"当成下拉框，
// 却没有接口能列出导线，PG-60 打开就是空白。
//
// 路径冲突提醒：gin 同一 method 的路由树里，同一层级不能既有静态段又有 :param。
// 这里 /survey/traverses 与 /survey/offset-imports 是同层静态段，互不相干；
// :id 之下只有 stations/offsets/sections 三个静态子段，也没有参数段混排。
//
// 权限沿用 0009 已展开的 E 包基码（survey:traverse / section / tunnel / junction /
// grade / quantity），不新增基码——新增要同步改 seed 的 packBaseCount 与断言。
package survey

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

		// 导线与测站（PG-60）
		g.GET("/survey/traverses", mw.RequirePerm("survey:traverse:read"), h.listTraverses)
		g.POST("/survey/traverses", mw.RequirePerm("survey:traverse:update"), h.createTraverse)
		g.GET("/survey/traverses/:id", mw.RequirePerm("survey:traverse:read"), h.getTraverse)
		g.DELETE("/survey/traverses/:id", mw.RequirePerm("survey:traverse:update"), h.deleteTraverse)
		g.GET("/survey/traverses/:id/stations", mw.RequirePerm("survey:traverse:read"), h.listStations)

		// 支距：单组录入即成断面（API-136）与批量导入（API-137）
		g.GET("/survey/traverses/:id/offsets", mw.RequirePerm("survey:traverse:read"), h.listOffsets)
		g.POST("/survey/traverses/:id/offsets", mw.RequirePerm("survey:traverse:update"), h.addOffset)
		g.POST("/survey/offset-imports", mw.RequirePerm("survey:traverse:update"), h.importOffsets)

		// 断面（API-138）。M5-2 先按导线取；PG-61 的全局筛选（按巷道/类型/内插标记）
		// 等 M5-3 做断面页时再加 query 参数，避免现在先定死一套没人用的过滤口径。
		g.GET("/survey/traverses/:id/sections", mw.RequirePerm("survey:section:read"), h.listSections)

		// M5-3 断面页（PG-61）：跨导线检索 + 改断面 + 拱部实测点内插。
		//
		// 路由树按 method 分开，所以 GET 里 `/survey/sections` 与 `:id` 是父子关系、
		// PUT/POST 各自只有一条，不会撞 gin 的"同层静态段与参数段混排"panic。
		g.GET("/survey/sections", mw.RequirePerm("survey:section:read"), h.searchSections)
		g.GET("/survey/sections/:id", mw.RequirePerm("survey:section:read"), h.getSection)
		g.PUT("/survey/sections/:id", mw.RequirePerm("survey:section:update"), h.updateSection)
		g.POST("/survey/sections/actions/interpolate-arch",
			mw.RequirePerm("survey:section:update"), h.interpolateArch)

		// M5-4 巷道实体（PG-62）：蒙皮构体 + 交叉巷道布尔并集。
		//
		// 权限码取 survey:tunnel:*（E 包）：PG-62 在设计里是 C 档（read/create/
		// update/delete/run 全给），R-SUR 与 R-IMP 有 run，R-GEO/R-CHIEF/R-MGR 只有 read。
		// POST 落 run 而不是 update：这是"跑一次计算"，不是"改一条记录"，
		// 用 update 会让只有读权限的人以为能改写实体。
		g.GET("/survey/solids", mw.RequirePerm("survey:tunnel:read"), h.listSolids)
		g.GET("/survey/solids/:id", mw.RequirePerm("survey:tunnel:read"), h.getSolid)
		g.POST("/survey/solids", mw.RequirePerm("survey:tunnel:run"), h.buildSolid)
		// API-143/144 出口检查：权限沿用 survey:tunnel:*（PG-62 同一个页面）。
		// 设计文档写的是 survey:solid:read / survey:solid:run，但库里没有
		// survey:solid 这个基码（0009 只种了 traverse/section/tunnel/junction/
		// grade/quantity 六个）。照文档挂就等于对所有人永久 403——这是
		// MEMORY 里记过的那条坑，宁可偏离文档也不挂一个没人有的权限。
		g.GET("/survey/solids/:id/exits", mw.RequirePerm("survey:tunnel:read"), h.listExits)
		g.POST("/survey/solids/:id/actions/check-exits", mw.RequirePerm("survey:tunnel:run"), h.checkExits)
		g.POST("/survey/solids/:id/actions/confirm-exits", mw.RequirePerm("survey:tunnel:run"), h.confirmExits)
		// 岔口裁剪与计量（PG-63）。survey:junction:* 与 survey:quantity:read
		// 都是 0009 里真实存在的基码（E 包），R-SUR 有 run，R-GEO/R-CHIEF/
		// R-MGR 只有 read，R-ADM 一个都没有。
		g.POST("/survey/junctions/clip", mw.RequirePerm("survey:junction:run"), h.clipJunction)
		g.GET("/survey/junctions/clips", mw.RequirePerm("survey:junction:read"), h.listClips)
		g.GET("/survey/quantities", mw.RequirePerm("survey:quantity:read"), h.listQuantities)
	}
}

type handler struct {
	svc *Service
}

// ===== 响应小工具（与 geo/surface 的 http 层同构）=====

func (h *handler) ok(c *gin.Context, data any) {
	status, body := response.OK(c.GetString("requestID"), data)
	c.JSON(status, body)
}

func (h *handler) created(c *gin.Context, data any) {
	status, body := response.Created(c.GetString("requestID"), data)
	c.JSON(status, body)
}

// accepted 202：异步受理。extra 里的键并进 data，前端不必先查任务再找业务 id。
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

// bindQueryID 读一个必填的 query 正整数参数。
//
// 与 bindID 分开是因为错误提示要指名道姓：前端漏传参数时看到"路径参数 id
// 必须..."会去查路由，而实际漏的是 query，两个方向查半天。
func (h *handler) bindQueryID(c *gin.Context, name string) (int64, bool) {
	raw := c.Query(name)
	id, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || id <= 0 {
		h.fail(c, errs.New(errs.CodeBadParam, fmt.Sprintf(
			"查询参数 %s 必须是正整数（当前 %q）", name, raw)))
		return 0, false
	}
	return id, true
}

// ===== 导线 =====

// listTraverses GET /survey/traverses?keyword=
func (h *handler) listTraverses(c *gin.Context) {
	rows, err := h.svc.ListTraverses(c.Request.Context(), httpx.MineIDOf(c), c.Query("keyword"))
	if err != nil {
		h.fail(c, err)
		return
	}
	h.ok(c, map[string]any{"items": rows})
}

// createTraverse POST /survey/traverses
func (h *handler) createTraverse(c *gin.Context) {
	var in CreateTraverseRequest
	if err := c.ShouldBindJSON(&in); err != nil {
		h.fail(c, errs.New(errs.CodeBadParam, "请求体不是合法 JSON").Wrap(err))
		return
	}
	res, err := h.svc.CreateTraverse(c.Request.Context(), httpx.MineIDOf(c), httpx.UserIDOf(c), in)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.created(c, res)
}

// getTraverse GET /survey/traverses/:id
func (h *handler) getTraverse(c *gin.Context) {
	id, ok := h.bindID(c)
	if !ok {
		return
	}
	res, err := h.svc.GetTraverse(c.Request.Context(), httpx.MineIDOf(c), id)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.ok(c, res)
}

// deleteTraverse DELETE /survey/traverses/:id
func (h *handler) deleteTraverse(c *gin.Context) {
	id, ok := h.bindID(c)
	if !ok {
		return
	}
	if err := h.svc.DeleteTraverse(c.Request.Context(), httpx.MineIDOf(c), id); err != nil {
		h.fail(c, err)
		return
	}
	h.ok(c, map[string]any{"deleted": true})
}

// listStations GET /survey/traverses/:id/stations
func (h *handler) listStations(c *gin.Context) {
	id, ok := h.bindID(c)
	if !ok {
		return
	}
	rows, err := h.svc.ListStations(c.Request.Context(), httpx.MineIDOf(c), id)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.ok(c, map[string]any{"items": rows})
}

// ===== 支距 =====

// listOffsets GET /survey/traverses/:id/offsets
func (h *handler) listOffsets(c *gin.Context) {
	id, ok := h.bindID(c)
	if !ok {
		return
	}
	rows, err := h.svc.ListOffsets(c.Request.Context(), httpx.MineIDOf(c), id)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.ok(c, map[string]any{"items": rows})
}

// addOffset POST /survey/traverses/:id/offsets（API-136，同步成断面）
func (h *handler) addOffset(c *gin.Context) {
	id, ok := h.bindID(c)
	if !ok {
		return
	}
	var in OffsetRequest
	if err := c.ShouldBindJSON(&in); err != nil {
		h.fail(c, errs.New(errs.CodeBadParam, "请求体不是合法 JSON").Wrap(err))
		return
	}
	res, err := h.svc.AddOffset(c.Request.Context(), httpx.MineIDOf(c), httpx.UserIDOf(c), id, in)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.created(c, res)
}

// importOffsets POST /survey/offset-imports（API-137，202）
func (h *handler) importOffsets(c *gin.Context) {
	var in ImportRequest
	if err := c.ShouldBindJSON(&in); err != nil {
		h.fail(c, errs.New(errs.CodeBadParam, "请求体不是合法 JSON").Wrap(err))
		return
	}
	res, err := h.svc.StartImport(c.Request.Context(), httpx.MineIDOf(c), httpx.UserIDOf(c), in)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.accepted(c, res.TaskID, map[string]any{"traverseId": res.TraverseID})
}

// ===== 断面 =====

// listSections GET /survey/traverses/:id/sections
func (h *handler) listSections(c *gin.Context) {
	id, ok := h.bindID(c)
	if !ok {
		return
	}
	rows, err := h.svc.ListSections(c.Request.Context(), httpx.MineIDOf(c), id)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.ok(c, map[string]any{"items": rows})
}

// ===== 断面（PG-61，API-138~140）=====

// searchSections GET /survey/sections?keyword=&traverseId=&sectionType=&isClosed=&isInterpolated=&limit=&offset=
func (h *handler) searchSections(c *gin.Context) {
	f := SectionFilter{
		Keyword:     c.Query("keyword"),
		SectionType: c.Query("sectionType"),
	}
	if v := c.Query("traverseId"); v != "" {
		id, err := strconv.ParseInt(v, 10, 64)
		if err != nil || id < 0 {
			h.fail(c, errs.New(errs.CodeBadParam, "traverseId 必须是正整数"))
			return
		}
		f.TraverseID = id
	}
	if v, ok, err := boolQuery(c, "isClosed"); err != nil {
		h.fail(c, err)
		return
	} else if ok {
		f.IsClosed = &v
	}
	if v, ok, err := boolQuery(c, "isInterpolated"); err != nil {
		h.fail(c, err)
		return
	} else if ok {
		f.IsInterpolated = &v
	}
	if v := c.Query("limit"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil {
			h.fail(c, errs.New(errs.CodeBadParam, "limit 必须是整数"))
			return
		}
		f.Limit = n
	}
	if v := c.Query("offset"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil {
			h.fail(c, errs.New(errs.CodeBadParam, "offset 必须是整数"))
			return
		}
		f.Offset = n
	}
	items, total, err := h.svc.SearchSections(c.Request.Context(), httpx.MineIDOf(c), f)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.ok(c, map[string]any{"items": items, "total": total})
}

// getSection GET /survey/sections/:id
func (h *handler) getSection(c *gin.Context) {
	id, ok := h.bindID(c)
	if !ok {
		return
	}
	sec, err := h.svc.GetSection(c.Request.Context(), httpx.MineIDOf(c), id)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.ok(c, sec)
}

// updateSection PUT /survey/sections/:id（API-139）
func (h *handler) updateSection(c *gin.Context) {
	id, ok := h.bindID(c)
	if !ok {
		return
	}
	var in UpdateSectionRequest
	if err := c.ShouldBindJSON(&in); err != nil {
		h.fail(c, errs.New(errs.CodeBadParam, "请求体不是合法 JSON").Wrap(err))
		return
	}
	sec, err := h.svc.UpdateSection(c.Request.Context(), httpx.MineIDOf(c), httpx.UserIDOf(c), id, in)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.ok(c, sec)
}

// interpolateArch POST /survey/sections/actions/interpolate-arch（API-140）
func (h *handler) interpolateArch(c *gin.Context) {
	var in InterpolateArchRequest
	if err := c.ShouldBindJSON(&in); err != nil {
		h.fail(c, errs.New(errs.CodeBadParam, "请求体不是合法 JSON").Wrap(err))
		return
	}
	res, err := h.svc.InterpolateArch(c.Request.Context(), httpx.MineIDOf(c), httpx.UserIDOf(c), in)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.created(c, res)
}

// boolQuery 解析布尔查询参数。
//
// 只认 "true"/"false"，不认 "1"/"0"：两种写法并存时总有一处会写错而没人发现，
// 症状是"筛了等于没筛"。非法值直接报 400，比事后猜"为什么筛不出来"便宜。
func boolQuery(c *gin.Context, name string) (val bool, present bool, err error) {
	switch v := c.Query(name); v {
	case "":
		return false, false, nil
	case "true":
		return true, true, nil
	case "false":
		return false, true, nil
	default:
		return false, false, errs.New(errs.CodeBadParam, fmt.Sprintf(
			"%s 只能是 true 或 false（当前 %q）", name, v))
	}
}

// ===== 巷道实体（PG-62）=====

// buildSolid POST /survey/solids（API-142）
//
// 202 而不是 200/201：蒙皮 + SFCGAL 布尔在万面级是秒级到十秒级，
// 同步等会让前端超时、网关 504，而用户点完按钮什么都看不到。
func (h *handler) buildSolid(c *gin.Context) {
	var in BuildSolidRequest
	if err := c.ShouldBindJSON(&in); err != nil {
		h.fail(c, errs.New(errs.CodeBadParam, "请求体不是合法 JSON").Wrap(err))
		return
	}
	start, err := h.svc.BuildSolid(c.Request.Context(), httpx.MineIDOf(c), httpx.UserIDOf(c), in)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.accepted(c, start.TaskID, map[string]any{
		"solidIds": start.SolidIDs,
		// skipped / warnings 必须回传：跳过是有原因的（断面不足 3、桩号非单调），
		// 只回一句"已提交"会让用户以为全都建了。
		"skipped":  start.Skipped,
		"warnings": start.Warnings,
	})
}

// listSolids GET /survey/solids?status=&limit=&offset=
func (h *handler) listSolids(c *gin.Context) {
	limit, offset := 20, 0
	if v := c.Query("limit"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil {
			h.fail(c, errs.New(errs.CodeBadParam, "limit 必须是整数"))
			return
		}
		limit = n
	}
	if v := c.Query("offset"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil {
			h.fail(c, errs.New(errs.CodeBadParam, "offset 必须是整数"))
			return
		}
		offset = n
	}
	items, total, err := h.svc.ListSolids(c.Request.Context(), httpx.MineIDOf(c), c.Query("status"), limit, offset)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.ok(c, map[string]any{"items": items, "total": total})
}

// getSolid GET /survey/solids/:id
func (h *handler) getSolid(c *gin.Context) {
	id, ok := h.bindID(c)
	if !ok {
		return
	}
	v, err := h.svc.GetSolid(c.Request.Context(), httpx.MineIDOf(c), id)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.ok(c, v)
}

// ===== 出口检查（PG-62 / API-143、API-144）=====

// listExits GET /survey/solids/:id/exits（API-143）
func (h *handler) listExits(c *gin.Context) {
	id, ok := h.bindID(c)
	if !ok {
		return
	}
	res, err := h.svc.ListExits(c.Request.Context(), httpx.MineIDOf(c), id)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.ok(c, res)
}

// checkExits POST /survey/solids/:id/actions/check-exits
//
// 单独一个"重跑检查"的动作，而不是并进 GET：出口检查会**写库**（生成/更新
// sur_exit_check），放进 GET 会让刷新页面变成一次写操作，浏览器预取、后退
// 都可能触发它。动作名沿用设计 7.2.7 那一节的 actions/* 约定。
func (h *handler) checkExits(c *gin.Context) {
	id, ok := h.bindID(c)
	if !ok {
		return
	}
	res, err := h.svc.CheckExits(c.Request.Context(),
		httpx.MineIDOf(c), httpx.UserIDOf(c), id)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.ok(c, res)
}

// confirmExits POST /survey/solids/:id/actions/confirm-exits（API-144）
func (h *handler) confirmExits(c *gin.Context) {
	id, ok := h.bindID(c)
	if !ok {
		return
	}
	var in ConfirmExitsRequest
	if err := c.ShouldBindJSON(&in); err != nil {
		h.fail(c, errs.New(errs.CodeBadParam, "请求体不是合法 JSON").Wrap(err))
		return
	}
	res, err := h.svc.ConfirmExits(c.Request.Context(),
		httpx.MineIDOf(c), httpx.UserIDOf(c), id, in)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.ok(c, res)
}

// ===== 岔口裁剪与计量（PG-63 / API-145、API-146）=====

// clipJunction POST /survey/junctions/clip（API-145）
//
// 202 而不是 200：一次裁剪要跑多次 CG_3DDifference，万面级实体是秒级到十秒级。
//
// 与设计文档的一处偏离：设计的 202 响应里带 clipIds，本实现只回 taskId 与
// targetSolidId。原因是不预建 sur_junction_clip 行——预建要在提交阶段就知道
// 哪几条真会交叠（交叠量得跑 SFCGAL 才知道），猜着建出来的行有一半要用
// 空体积删掉，而"空体积的裁剪留痕"出现在三列表格里比没有更让人困惑。
// 前端轮询任务后按 targetSolidId 拉明细，与 M5-4 的实体列表同一套模式。
func (h *handler) clipJunction(c *gin.Context) {
	var in ClipRequest
	if err := c.ShouldBindJSON(&in); err != nil {
		h.fail(c, errs.New(errs.CodeBadParam, "请求体不是合法 JSON").Wrap(err))
		return
	}
	start, err := h.svc.ClipJunction(c.Request.Context(),
		httpx.MineIDOf(c), httpx.UserIDOf(c), in)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.accepted(c, start.TaskID, map[string]any{
		"targetSolidId":   start.TargetSolidID,
		"overlapSolidIds": start.OverlapIDs,
		"warnings":        start.Warnings,
	})
}

// listClips GET /survey/junctions/clips?targetSolidId=
func (h *handler) listClips(c *gin.Context) {
	id, ok := h.bindQueryID(c, "targetSolidId")
	if !ok {
		return
	}
	rows, err := h.svc.ListClips(c.Request.Context(), httpx.MineIDOf(c), id)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.ok(c, map[string]any{"items": rows})
}

// listQuantities GET /survey/quantities?period=&limit=&offset=（API-146）
func (h *handler) listQuantities(c *gin.Context) {
	limit, offset := 20, 0
	if v := c.Query("limit"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil {
			h.fail(c, errs.New(errs.CodeBadParam, "limit 必须是整数"))
			return
		}
		limit = n
	}
	if v := c.Query("offset"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil {
			h.fail(c, errs.New(errs.CodeBadParam, "offset 必须是整数"))
			return
		}
		offset = n
	}
	items, total, err := h.svc.ListQuantities(c.Request.Context(),
		httpx.MineIDOf(c), c.Query("period"), limit, offset)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.ok(c, map[string]any{"items": items, "total": total})
}
