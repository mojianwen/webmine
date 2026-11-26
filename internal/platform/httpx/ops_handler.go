// M7-2 平台运维接入层：审计日志（PG-17）、通知中心（PG-05）、受控词表、系统参数（PG-80）。
//
// 与 M7-1 一样挂 authed（不强求 X-Mine-Id）：
//   - 通知是"我的事"，跨矿都该看到；
//   - 审计要能查平台级记录（mine_id IS NULL，如"改了谁的账号"），挂 mined 就永远查不到；
//   - 字典与参数是全局 + 矿山覆盖的混合表，mineId 由查询参数给，缺省看全局。
//
// 矿山隔离因此挪到了服务层（auditScopeFor）：前端传的 mineId 只是"想筛哪个"，
// 能不能看由权限码与成员关系决定，不由参数决定。
package httpx

import (
	"encoding/json"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/daoyuntech/webmine/internal/platform"
)

// OpsHandler 平台运维接入层。
type OpsHandler struct {
	svc platform.OpsService
}

func NewOpsHandler(svc platform.OpsService) *OpsHandler { return &OpsHandler{svc: svc} }

// mountOps 注册 M7-2 的 8 条路由（API-017~022 + 两条补充）。
func mountOps(authed *gin.RouterGroup, mw *Middleware, h *OpsHandler) {
	if h == nil {
		return
	}
	auditRead := mw.RequirePerm("platform:audit:read")
	noticeRead := mw.RequirePerm("platform:notice:read")
	dictRead := mw.RequirePerm("platform:dict:read")
	settingRead := mw.RequirePerm("platform:setting:read")
	settingUpdate := mw.RequirePerm("platform:setting:update")

	authed.GET("/audit-logs", auditRead, h.ListAudit)

	authed.GET("/notifications", noticeRead, h.ListNotifications)
	// 设计里的路径是 /notifications/actions/read-all。单条已读设计没给接口，
	// 但抽屉里点开一条就标已读是基本操作，所以补一条。
	//
	// 为什么是 /actions/read 而不是 /:id/read：同一层同时挂静态段 actions 与
	// 通配段 :id，gin 注册那一刻就 panic（"conflicts with existing wildcard"），
	// 而且 panic 发生在启动阶段，现场看到的是"服务起不来"。
	// 两条都走 /actions/ 前缀，全静态，谁也不挡谁。
	authed.POST("/notifications/actions/read", noticeRead, h.MarkNotificationRead)
	authed.POST("/notifications/actions/read-all", noticeRead, h.MarkAllNotificationsRead)

	// 类型清单设计里没有，但前端要画下拉。让它从数据里长出来，
	// 比在三个页面各抄一份 dict_type 常量强。
	authed.GET("/dicts", dictRead, h.DictTypes)
	authed.GET("/dicts/:type", dictRead, h.DictItems)

	authed.GET("/settings", settingRead, h.Settings)
	authed.PUT("/settings/:key", settingUpdate, h.UpdateSetting)
}

// ListAudit GET /api/v1/audit-logs
func (h *OpsHandler) ListAudit(c *gin.Context) {
	u, found := AuthUserOf(c)
	if !found {
		fail(c, errUnauthenticated())
		return
	}
	q := platform.AuditQuery{
		ObjectType: c.Query("objectType"),
		ObjectID:   c.Query("objectId"),
		Action:     c.Query("action"),
		Operator:   c.Query("operator"),
	}
	if v := c.Query("mineId"); v != "" {
		id, err := strconv.ParseInt(v, 10, 64)
		if err != nil || id < 0 {
			fail(c, errBadParam())
			return
		}
		q.MineID = id
	}
	from, bad := parseTimeParam(c, "from", false)
	if bad {
		return
	}
	to, bad := parseTimeParam(c, "to", true)
	if bad {
		return
	}
	q.From, q.To = from, to
	q.Page = atoiDefault(c.Query("page"), 1)
	q.Size = atoiDefault(c.Query("size"), 20)

	res, err := h.svc.ListAudit(c.Request.Context(), u, q)
	if err != nil {
		fail(c, asErr(err))
		return
	}
	ok(c, res)
}

// ListNotifications GET /api/v1/notifications
func (h *OpsHandler) ListNotifications(c *gin.Context) {
	u, found := AuthUserOf(c)
	if !found {
		fail(c, errUnauthenticated())
		return
	}
	q := platform.NotifyQuery{
		UnreadOnly: c.Query("unreadOnly") == "true",
		Category:   c.Query("category"),
		Page:       atoiDefault(c.Query("page"), 1),
		Size:       atoiDefault(c.Query("size"), 20),
	}
	res, err := h.svc.ListNotifications(c.Request.Context(), u, q)
	if err != nil {
		fail(c, asErr(err))
		return
	}
	ok(c, res)
}

// MarkNotificationRead POST /api/v1/notifications/actions/read  {id}
func (h *OpsHandler) MarkNotificationRead(c *gin.Context) {
	u, found := AuthUserOf(c)
	if !found {
		fail(c, errUnauthenticated())
		return
	}
	var body struct {
		ID int64 `json:"id"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		fail(c, errBadParam())
		return
	}
	if err := h.svc.MarkNotificationRead(c.Request.Context(), u, body.ID); err != nil {
		fail(c, asErr(err))
		return
	}
	ok(c, map[string]any{"ok": true})
}

// MarkAllNotificationsRead POST /api/v1/notifications/actions/read-all
func (h *OpsHandler) MarkAllNotificationsRead(c *gin.Context) {
	u, found := AuthUserOf(c)
	if !found {
		fail(c, errUnauthenticated())
		return
	}
	n, err := h.svc.MarkAllNotificationsRead(c.Request.Context(), u)
	if err != nil {
		fail(c, asErr(err))
		return
	}
	ok(c, map[string]any{"updated": n})
}

// DictTypes GET /api/v1/dicts
func (h *OpsHandler) DictTypes(c *gin.Context) {
	types, err := h.svc.DictTypes(c.Request.Context(), queryMineID(c))
	if err != nil {
		fail(c, asErr(err))
		return
	}
	ok(c, map[string]any{"items": types})
}

// DictItems GET /api/v1/dicts/:type
func (h *OpsHandler) DictItems(c *gin.Context) {
	items, err := h.svc.DictItems(c.Request.Context(), queryMineID(c), c.Param("type"))
	if err != nil {
		fail(c, asErr(err))
		return
	}
	ok(c, map[string]any{"items": items})
}

// Settings GET /api/v1/settings
func (h *OpsHandler) Settings(c *gin.Context) {
	res, err := h.svc.Settings(c.Request.Context(), queryMineID(c))
	if err != nil {
		fail(c, asErr(err))
		return
	}
	ok(c, res)
}

// UpdateSetting PUT /api/v1/settings/:key  {value, version, mineId}
func (h *OpsHandler) UpdateSetting(c *gin.Context) {
	u, found := AuthUserOf(c)
	if !found {
		fail(c, errUnauthenticated())
		return
	}
	var body struct {
		Value   json.RawMessage `json:"value"`
		Version int             `json:"version"`
		MineID  int64           `json:"mineId"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		fail(c, errBadParam())
		return
	}
	v, err := h.svc.UpdateSetting(c.Request.Context(), u, platform.SettingUpdateInput{
		Key: c.Param("key"), Value: body.Value, Version: body.Version, MineID: body.MineID,
	})
	if err != nil {
		fail(c, asErr(err))
		return
	}
	ok(c, v)
}

// queryMineID 从查询参数取矿山；缺省 0（只看全局）。
//
// 不用 X-Mine-Id 头：字典与参数是"全局默认 + 矿山覆盖"的混合视图，
// 缺省就该是全局，而 X-Mine-Id 在 authed 组里不受 RequireMine 校验，
// 拿它当上下文等于信任一个没验过的值。
func queryMineID(c *gin.Context) int64 {
	v := c.Query("mineId")
	if v == "" {
		return 0
	}
	id, err := strconv.ParseInt(v, 10, 64)
	if err != nil || id <= 0 {
		return 0
	}
	return id
}

// parseTimeParam 解析时间参数，支持 RFC3339 与两种日期写法。
//
// isEnd 为 true 且传的是纯日期时，自动推到次日零点：
// 用户选"结束日期 2026-11-26"，心里的意思是"到今天为止"，
// 按 00:00 处理会把当天全部记录漏掉——这种表看起来像"今天没干活"。
func parseTimeParam(c *gin.Context, name string, isEnd bool) (time.Time, bool) {
	raw := c.Query(name)
	if raw == "" {
		return time.Time{}, false
	}
	if t, err := time.Parse(time.RFC3339, raw); err == nil {
		return t, false
	}
	if t, err := time.ParseInLocation("2006-01-02 15:04:05", raw, time.Local); err == nil {
		return t, false
	}
	if t, err := time.ParseInLocation("2006-01-02", raw, time.Local); err == nil {
		if isEnd {
			t = t.AddDate(0, 0, 1)
		}
		return t, false
	}
	fail(c, errBadParam())
	return time.Time{}, true
}
