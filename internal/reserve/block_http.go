// block_http.go 块段（M3 主线2）的接入层：API-105~API-109 + 合并/分解。
//
// 覆盖页面：PG-43（块段划分）、PG-44（块段计算）、PG-45（块段报告）。
// 权限：写操作用 res:block:run，读操作用 res:block:read（与设计 7.3 表一致）。
//
// 与设计的两处路径偏离（必须记录，否则下一个人会当成 bug）：
//
//  1. 合并/分解（F-C11）在设计 7.3 表里没有独立 API 行，只有页面要求。
//     补两条：POST /reserve/blocks/merge、POST /reserve/blocks/split。
//     刻意不写成 /reserve/blocks/{id}/actions/merge —— 同一位置已经有静态段
//     divide / calc，再挂通配段 :id 会让路由树注册失败（矿段那边踩过，
//     见 http.go 文件头）。块段 id 放在 body 里，语义不变。
//
//  2. 计算链列表（PG-45 选历史结果）设计也没给 API，补 GET /reserve/calc-chains。
//     返回的是 res_calc_chain 摘要，不是快照全文，避免一次拉几十条大 JSON。
package reserve

import (
	"strconv"

	"github.com/gin-gonic/gin"

	"github.com/daoyuntech/webmine/internal/kernel/errs"
	"github.com/daoyuntech/webmine/internal/platform/httpx"
)

// mountBlocks 把块段相关路由挂到已鉴权 + 已绑矿的分组上（由 Mount 调用）。
func (h *handler) mountBlocks(g *gin.RouterGroup, mw *httpx.Middleware) {
	// 划分（PG-43，API-105）
	g.POST("/reserve/blocks/divide", mw.RequirePerm("res:block:run"), h.divideBlocks)
	// 计算（PG-44，API-106）
	g.POST("/reserve/blocks/calc", mw.RequirePerm("res:block:run"), h.calcBlocks)
	// 列表（PG-43/PG-44，API-107）
	g.GET("/reserve/blocks", mw.RequirePerm("res:block:read"), h.listBlocks)
	// 计算结果整批（PG-44/PG-45，API-108）
	g.GET("/reserve/blocks/calc/:calcId", mw.RequirePerm("res:block:read"), h.getBlockCalc)
	// 计算链快照（PG-45，API-109）
	g.GET("/reserve/calc-chains/:id", mw.RequirePerm("res:block:read"), h.getCalcChain)
	// 计算链列表（PG-44/PG-45 选历史结果，设计未给 API，见文件头偏离 2）
	g.GET("/reserve/calc-chains", mw.RequirePerm("res:block:read"), h.listCalcChains)
	// 合并 / 分解（F-C11，设计未给 API，见文件头偏离 1）
	g.POST("/reserve/blocks/merge", mw.RequirePerm("res:block:run"), h.mergeBlocks)
	g.POST("/reserve/blocks/split", mw.RequirePerm("res:block:run"), h.splitBlocks)
	// 底板高程回填（B-06，设计未给 API）：三维棱柱的竖向定位来源
	g.POST("/reserve/blocks/fill-floor", mw.RequirePerm("res:block:run"), h.fillBlockFloor)
	// 块段体三维取数（S3 补：一次取整项目的块段 + 中段标高 + 计算厚度 + 重叠对）
	h.mountBlockPrisms(g, mw)
}

// ===== 划分 =====

// divideBlocks POST /reserve/blocks/divide（API-105，PG-43）。
//
// 设计与矿段那边一致：要求 202 + taskId。本实现同步算完直接返回结果
// （划分是纯几何运算，2000 块也在毫秒级），前端拿到 201 就能渲染；
// 只有计算（API-106）才需要"提交后轮询"的心理预期，这里返回 created。
func (h *handler) divideBlocks(c *gin.Context) {
	var in BlockDivideInput
	if !h.bindJSON(c, &in) {
		return
	}
	res, err := h.svc.Divide(c.Request.Context(), httpx.MineIDOf(c), httpx.UserIDOf(c), in)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.created(c, res)
}

// ===== 计算 =====

// calcBlocks POST /reserve/blocks/calc（API-106，PG-44）。
func (h *handler) calcBlocks(c *gin.Context) {
	var in BlockCalcInput
	if !h.bindJSON(c, &in) {
		return
	}
	res, err := h.svc.CalcBlocks(c.Request.Context(), httpx.MineIDOf(c), httpx.UserIDOf(c), in)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.created(c, res)
}

// ===== 查询 =====

// listBlocks GET /reserve/blocks（API-107，PG-43/PG-44）。
func (h *handler) listBlocks(c *gin.Context) {
	projectID, _ := strconv.ParseInt(c.DefaultQuery("projectId", "0"), 10, 64)
	segmentID, _ := strconv.ParseInt(c.DefaultQuery("segmentId", "0"), 10, 64)
	page, _ := strconv.Atoi(c.DefaultQuery("page", "1"))
	size, _ := strconv.Atoi(c.DefaultQuery("size", "50"))

	pg, err := h.svc.ListBlocks(c.Request.Context(), httpx.MineIDOf(c), BlockQuery{
		ProjectID:       projectID,
		SegmentID:       segmentID,
		ReserveCategory: c.Query("reserveCategory"),
		CalcStatus:      c.Query("calcStatus"),
		OnlyPending:     c.Query("onlyPending") == "true" || c.Query("onlyPending") == "1",
		Page:            page,
		Size:            size,
	})
	if err != nil {
		h.fail(c, err)
		return
	}
	h.ok(c, pg)
}

// getBlockCalc GET /reserve/blocks/calc/:calcId（API-108，PG-44/PG-45）。
func (h *handler) getBlockCalc(c *gin.Context) {
	calcID, err := strconv.ParseInt(c.Param("calcId"), 10, 64)
	if err != nil || calcID <= 0 {
		h.fail(c, errs.New(errs.CodeBadParam, "路径参数 calcId 必须是正整数"))
		return
	}
	res, e := h.svc.CalcBatchGet(c.Request.Context(), httpx.MineIDOf(c), calcID)
	if e != nil {
		h.fail(c, e)
		return
	}
	h.ok(c, res)
}

// getCalcChain GET /reserve/calc-chains/:id（API-109，PG-45）。
func (h *handler) getCalcChain(c *gin.Context) {
	id, ok := h.bindID(c)
	if !ok {
		return
	}
	res, err := h.svc.ChainGet(c.Request.Context(), httpx.MineIDOf(c), id)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.ok(c, res)
}

// listCalcChains GET /reserve/calc-chains（补，见文件头偏离 2）。
//
// 支持 ?calcType=block|section 过滤；不传返回两种链。
// 储量成果页要按 calcMethod 分别挑块段链与断面链，硬编码 block 会让后两者无链可选。
func (h *handler) listCalcChains(c *gin.Context) {
	projectID, _ := strconv.ParseInt(c.DefaultQuery("projectId", "0"), 10, 64)
	limit, _ := strconv.Atoi(c.DefaultQuery("limit", "20"))
	if limit <= 0 || limit > 200 {
		limit = 20
	}
	calcType := c.Query("calcType")
	if calcType != ChainTypeBlock && calcType != ChainTypeSection {
		// 非法值一律当「不限」，不报错：老前端不传这个参数，行为必须与之前一致
		calcType = ""
	}
	items, err := h.svc.ChainList(c.Request.Context(), httpx.MineIDOf(c), projectID, calcType, limit)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.ok(c, gin.H{"items": items})
}

// ===== 合并 / 分解（F-C11）=====

// mergeBlocks POST /reserve/blocks/merge。
func (h *handler) mergeBlocks(c *gin.Context) {
	var in MergeBlocksInput
	if !h.bindJSON(c, &in) {
		return
	}
	res, err := h.svc.MergeBlocks(c.Request.Context(), httpx.MineIDOf(c), httpx.UserIDOf(c), in)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.ok(c, res)
}

// splitBlocks POST /reserve/blocks/split。
//
// body 里带 blockId（不是路径参数，见文件头偏离 1）。
func (h *handler) splitBlocks(c *gin.Context) {
	var body struct {
		BlockID int64 `json:"blockId"`
		SplitBlockInput
	}
	if !h.bindJSON(c, &body) {
		return
	}
	if body.BlockID <= 0 {
		h.fail(c, errs.New(errs.CodeBadParam, "必须指定要分解的块段（blockId）"))
		return
	}
	res, err := h.svc.SplitBlock(c.Request.Context(), httpx.MineIDOf(c), httpx.UserIDOf(c), body.BlockID, body.SplitBlockInput)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.ok(c, gin.H{"items": res})
}

// ===== 底板高程回填（B-06）=====

// fillBlockFloor POST /reserve/blocks/fill-floor
//
// 设计 7.3 表没有这一行（三维是 S3 增强），补在这里并记入 docs：
// 三维棱柱要有"从哪开始长"，而这个起点在中段表为空时无从取得。
//
// 返回 200 而不是 201：这是对既有块段的批量更新，不产生新资源。
// 统计里逐块带原因（filled / fromLevel / fromSegment / keptManual / skipped），
// 前端可以直接把 skipped 的 reason 列出来告诉用户"先去做块段计算"。
func (h *handler) fillBlockFloor(c *gin.Context) {
	var in FillFloorRequest
	if !h.bindJSON(c, &in) {
		return
	}
	res, err := h.svc.FillBlockFloor(c.Request.Context(), httpx.MineIDOf(c), httpx.UserIDOf(c), in)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.ok(c, res)
}
