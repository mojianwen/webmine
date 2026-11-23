// version_http.go 储量成果版本的接入层（API-119~124，页面 PG-45）。
//
// 权限分配（与设计 7.2.5 逐条一致）：
//
//	读列表/详情/可导出判定  res:reserve:read
//	新建（汇总）            res:reserve:create
//	提交审批                res:reserve:submit
//	审批                    res:reserve:approve（在处理器内判，为了给出 50010 的专用文案）
//	发布                    res:reserve:publish
//
// 为什么审批不在路由层挂 RequirePerm：RequirePerm 只会回 20010「无操作权限：res:reserve:approve」，
// 而设计 EX-41 要求回 50010 并明确告诉用户"这不是你权限能做的事、状态没有变化"。
// 两者都在 403，但文案与处置引导完全不同（一个是"去找管理员加权限"，一个是"转交总工"）。
//
// 与设计的两处补齐（都是页面必需、设计漏了接口行）：
//  1. 补 GET /reserve/versions（列表）。API-119 只给了 POST，但 PG-45 必须有列表入口。
//  2. 补 GET /reserve/versions/{id}/exportable 之外的判定内嵌：详情接口已带 export 字段，
//     单独保留这条是为了给 M6 的报表导出在"只想知道能不能导"时省一次大响应。
package reserve

import (
	"strconv"

	"github.com/gin-gonic/gin"

	"github.com/daoyuntech/webmine/internal/kernel/errs"
	"github.com/daoyuntech/webmine/internal/platform/httpx"
)

// ===== 本模块专用的小工具 =====

// bindOptionalJSON 允许空 body：提交说明与发布参数都是可选的，
// 用 bindJSON 会把"没传 body"当成 400，前端就得为这两种动作硬塞一个 {}。
func (h *handler) bindOptionalJSON(c *gin.Context, dst any) bool {
	if c.Request.ContentLength == 0 {
		return true
	}
	return h.bindJSON(c, dst)
}

// hasPerm 判当前登录用户是否持有某个权限码。
func (h *handler) hasPerm(c *gin.Context, code string) bool {
	u, ok := httpx.AuthUserOf(c)
	return ok && u.HasPerm(code)
}

// mountVersions 把成果版本路由挂到已鉴权 + 已绑矿的分组上（由 Mount 调用）。
func (h *handler) mountVersions(g *gin.RouterGroup, mw *httpx.Middleware) {
	g.GET("/reserve/versions", mw.RequirePerm("res:reserve:read"), h.listVersions)
	g.POST("/reserve/versions", mw.RequirePerm("res:reserve:create"), h.createVersion)                       // API-119
	g.GET("/reserve/versions/:id", mw.RequirePerm("res:reserve:read"), h.getVersion)                         // API-120
	g.POST("/reserve/versions/:id/actions/submit", mw.RequirePerm("res:reserve:submit"), h.submitVersion)    // API-121
	g.POST("/reserve/versions/:id/actions/approve", mw.RequirePerm("res:reserve:read"), h.approveVersion)    // API-122
	g.POST("/reserve/versions/:id/actions/publish", mw.RequirePerm("res:reserve:publish"), h.publishVersion) // API-123
	g.GET("/reserve/versions/:id/exportable", mw.RequirePerm("res:reserve:read"), h.exportableVersion)       // API-124
}

// listVersions GET /reserve/versions（补 1，PG-45）。
func (h *handler) listVersions(c *gin.Context) {
	projectID, _ := strconv.ParseInt(c.DefaultQuery("projectId", "0"), 10, 64)
	items, err := h.svc.ListVersions(c.Request.Context(), httpx.MineIDOf(c), projectID, c.Query("status"))
	if err != nil {
		h.fail(c, err)
		return
	}
	h.ok(c, gin.H{"items": items})
}

// createVersion POST /reserve/versions（API-119，PG-45）。
func (h *handler) createVersion(c *gin.Context) {
	var in VersionCreateInput
	if !h.bindJSON(c, &in) {
		return
	}
	res, err := h.svc.CreateVersion(c.Request.Context(), httpx.MineIDOf(c), httpx.UserIDOf(c), in)
	if err != nil {
		h.fail(c, err)
		return
	}
	// 覆盖草稿时语义是"改"，但对外仍是"汇总出一个成果版本"，
	// 前端拿到的 id 可能是旧的，故用 200 而不是 201，避免客户端误判新建。
	h.ok(c, res)
}

// getVersion GET /reserve/versions/:id（API-120，PG-45）。
func (h *handler) getVersion(c *gin.Context) {
	id, ok := h.bindID(c)
	if !ok {
		return
	}
	res, err := h.svc.GetVersion(c.Request.Context(), httpx.MineIDOf(c), id)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.ok(c, res)
}

// submitVersion POST /reserve/versions/:id/actions/submit（API-121）。
func (h *handler) submitVersion(c *gin.Context) {
	id, ok := h.bindID(c)
	if !ok {
		return
	}
	var in VersionSubmitInput
	if !h.bindOptionalJSON(c, &in) {
		return
	}
	res, err := h.svc.SubmitVersion(c.Request.Context(), httpx.MineIDOf(c), httpx.UserIDOf(c), id, in)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.ok(c, res)
}

// approveVersion POST /reserve/versions/:id/actions/approve（API-122）。
//
// 权限在这里判而不是在路由上，为的是回 50010 而不是 20010（见文件头）。
func (h *handler) approveVersion(c *gin.Context) {
	if !h.hasPerm(c, "res:reserve:approve") {
		h.fail(c, errs.New(errs.CodeNoApprovePerm,
			"你没有该项目的储量审批权限（需 R-CHIEF），本次操作未生效，该成果状态保持不变"))
		return
	}
	id, ok := h.bindID(c)
	if !ok {
		return
	}
	var in VersionApproveInput
	if !h.bindJSON(c, &in) {
		return
	}
	res, err := h.svc.ApproveVersion(c.Request.Context(), httpx.MineIDOf(c), httpx.UserIDOf(c), id, in)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.ok(c, res)
}

// publishVersion POST /reserve/versions/:id/actions/publish（API-123）。
func (h *handler) publishVersion(c *gin.Context) {
	id, ok := h.bindID(c)
	if !ok {
		return
	}
	var in VersionPublishInput
	if !h.bindOptionalJSON(c, &in) {
		return
	}
	res, err := h.svc.PublishVersion(c.Request.Context(), httpx.MineIDOf(c), httpx.UserIDOf(c), id, in)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.ok(c, res)
}

// exportableVersion GET /reserve/versions/:id/exportable（API-124）。
//
// 注意：未审批**不是错误**，这里永远返回 200 + 判定结果（BR-14 / EX-38）。
func (h *handler) exportableVersion(c *gin.Context) {
	id, ok := h.bindID(c)
	if !ok {
		return
	}
	v, err := h.svc.repo.VersionGet(c.Request.Context(), httpx.MineIDOf(c), id)
	if err != nil {
		h.fail(c, notFoundOr(err, "成果版本不存在或不属于该矿山"))
		return
	}
	h.ok(c, ExportDecisionOf(v))
}
