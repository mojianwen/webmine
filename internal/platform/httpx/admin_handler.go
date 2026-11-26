// M7-1 平台管理接入层（PG-16 用户与角色）。
//
// 这些路由挂在 authed 组（只要求登录 + 权限码），**不挂 RequireMine**：
//   - sys_user / sys_role 是租户级资源，没有 mine_id；
//   - R-ADM 是系统管理员，如果要求他先把自己加成某个矿的成员才管得动授权，
//     第一件事就卡住了——而他要做的正是"给谁授权"。
//
// 矿山相关的三个接口路径自带 mineId，租户归属在服务层校验（MineOfTenant）。
package httpx

import (
	"strconv"

	"github.com/gin-gonic/gin"

	"github.com/daoyuntech/webmine/internal/kernel/errs"
	"github.com/daoyuntech/webmine/internal/kernel/response"
	"github.com/daoyuntech/webmine/internal/platform"
)

// AdminHandler 平台管理接入层。
type AdminHandler struct {
	svc platform.AdminService
}

func NewAdminHandler(svc platform.AdminService) *AdminHandler {
	return &AdminHandler{svc: svc}
}

// mountAdmin 注册 M7-1 的 11 条路由（API-007~016 + 一条全量矿山）。
func mountAdmin(authed *gin.RouterGroup, mw *Middleware, h *AdminHandler) {
	if h == nil {
		return
	}
	userRead := mw.RequirePerm("platform:user:read")
	userCreate := mw.RequirePerm("platform:user:create")
	userUpdate := mw.RequirePerm("platform:user:update")
	roleRead := mw.RequirePerm("platform:role:read")
	roleUpdate := mw.RequirePerm("platform:role:update")
	mineRead := mw.RequirePerm("platform:mine:read")
	mineUpdate := mw.RequirePerm("platform:mine:update")

	authed.GET("/users", userRead, h.ListUsers)
	authed.GET("/users/:id", userRead, h.GetUser)
	authed.POST("/users", userCreate, h.CreateUser)
	authed.PATCH("/users/:id", userUpdate, h.UpdateUser)
	authed.PUT("/users/:id/roles", userUpdate, h.SetUserRoles)

	authed.GET("/roles", roleRead, h.ListRoles)
	authed.PUT("/roles/:id/permissions", roleUpdate, h.SetRolePermissions)

	// GET /mines 返回**全量**矿山（授权页要选"授到哪个矿"，必须是全部）。
	// 普通用户自己的矿走 /auth/mines，两者用途不同，不复用。
	authed.GET("/mines", mineRead, h.ListMines)
	authed.PATCH("/mines/:id", mineUpdate, h.UpdateMine)
	authed.GET("/mines/:id/members", mineRead, h.ListMembers)
	authed.POST("/mines/:id/members", mineUpdate, h.AddMember)
	authed.DELETE("/mines/:id/members/:userId", mineUpdate, h.RemoveMember)
}

// MyMines GET /api/v1/auth/mines —— 矿山切换器数据源。
//
// 同时回 items（矿山对象）与 ids（裸 ID 数组）：
//   - items 给切换器渲染"南坪金矿 · CGCS2000 3度带"；
//   - ids 是 M7 之前的形状，留着让"新前端 + 旧后端"或"旧前端 + 新后端"
//     都不至于把整套矿山上下文弄丢（前端取不到对象时会退回读数组）。
func (h *AdminHandler) MyMines(c *gin.Context) {
	u, found := AuthUserOf(c)
	if !found {
		fail(c, errUnauthenticated())
		return
	}
	items, err := h.svc.MyMines(c.Request.Context(), u.UserID)
	if err != nil {
		fail(c, asErr(err))
		return
	}
	ids := make([]int64, 0, len(items))
	for _, m := range items {
		ids = append(ids, m.ID)
	}
	ok(c, map[string]any{"items": items, "ids": ids})
}

// ListUsers GET /api/v1/users
func (h *AdminHandler) ListUsers(c *gin.Context) {
	q := platform.UserQuery{
		Keyword:    c.Query("keyword"),
		RoleCode:   c.Query("roleCode"),
		ActiveOnly: c.Query("activeOnly") == "true",
	}
	q.Page = atoiDefault(c.Query("page"), 1)
	q.Size = atoiDefault(c.Query("size"), 20)
	if v := c.Query("mineId"); v != "" {
		id, err := strconv.ParseInt(v, 10, 64)
		if err != nil || id < 0 {
			fail(c, errBadParam())
			return
		}
		q.MineID = id
	}
	res, err := h.svc.ListUsers(c.Request.Context(), q)
	if err != nil {
		fail(c, asErr(err))
		return
	}
	ok(c, res)
}

// GetUser GET /api/v1/users/:id
func (h *AdminHandler) GetUser(c *gin.Context) {
	id, bad := pathID(c, "id")
	if bad {
		return
	}
	v, err := h.svc.GetUser(c.Request.Context(), id)
	if err != nil {
		fail(c, asErr(err))
		return
	}
	ok(c, v)
}

// CreateUser POST /api/v1/users
func (h *AdminHandler) CreateUser(c *gin.Context) {
	var in platform.UserCreateInput
	if err := c.ShouldBindJSON(&in); err != nil {
		fail(c, errBadParam())
		return
	}
	v, err := h.svc.CreateUser(c.Request.Context(), operatorOf(c), in)
	if err != nil {
		fail(c, asErr(err))
		return
	}
	status, body := response.Created(c.GetString("requestID"), v)
	c.JSON(status, body)
}

// UpdateUser PATCH /api/v1/users/:id
//
// id 以路径为准：body 里再带一个 id 只会出现"路径改 5 号、body 改 6 号"这种
// 谁都不知道改了谁的请求。路径参数覆盖 body。
func (h *AdminHandler) UpdateUser(c *gin.Context) {
	id, bad := pathID(c, "id")
	if bad {
		return
	}
	var in platform.UserUpdateInput
	if err := c.ShouldBindJSON(&in); err != nil {
		fail(c, errBadParam())
		return
	}
	in.ID = id
	v, err := h.svc.UpdateUser(c.Request.Context(), operatorOf(c), in)
	if err != nil {
		fail(c, asErr(err))
		return
	}
	ok(c, v)
}

// SetUserRoles PUT /api/v1/users/:id/roles
func (h *AdminHandler) SetUserRoles(c *gin.Context) {
	id, bad := pathID(c, "id")
	if bad {
		return
	}
	var in platform.RoleIDsInput
	if err := c.ShouldBindJSON(&in); err != nil {
		fail(c, errBadParam())
		return
	}
	v, err := h.svc.SetUserRoles(c.Request.Context(), operatorOf(c), id, in.RoleIDs)
	if err != nil {
		fail(c, asErr(err))
		return
	}
	ok(c, v)
}

// ListRoles GET /api/v1/roles
func (h *AdminHandler) ListRoles(c *gin.Context) {
	res, err := h.svc.ListRoles(c.Request.Context())
	if err != nil {
		fail(c, asErr(err))
		return
	}
	ok(c, res)
}

// SetRolePermissions PUT /api/v1/roles/:id/permissions
func (h *AdminHandler) SetRolePermissions(c *gin.Context) {
	id, bad := pathID(c, "id")
	if bad {
		return
	}
	var in platform.PermCodesInput
	if err := c.ShouldBindJSON(&in); err != nil {
		fail(c, errBadParam())
		return
	}
	v, err := h.svc.SetRolePermissions(c.Request.Context(), operatorOf(c), id, in.Permissions)
	if err != nil {
		fail(c, asErr(err))
		return
	}
	ok(c, v)
}

// ListMines GET /api/v1/mines
func (h *AdminHandler) ListMines(c *gin.Context) {
	items, err := h.svc.AllMines(c.Request.Context())
	if err != nil {
		fail(c, asErr(err))
		return
	}
	ok(c, map[string]any{"items": items})
}

// UpdateMine PATCH /api/v1/mines/:id
func (h *AdminHandler) UpdateMine(c *gin.Context) {
	id, bad := pathID(c, "id")
	if bad {
		return
	}
	var in platform.MineUpdateInput
	if err := c.ShouldBindJSON(&in); err != nil {
		fail(c, errBadParam())
		return
	}
	in.ID = id
	v, err := h.svc.UpdateMine(c.Request.Context(), operatorOf(c), in)
	if err != nil {
		fail(c, asErr(err))
		return
	}
	ok(c, v)
}

// ListMembers GET /api/v1/mines/:id/members
func (h *AdminHandler) ListMembers(c *gin.Context) {
	id, bad := pathID(c, "id")
	if bad {
		return
	}
	items, err := h.svc.ListMembers(c.Request.Context(), id)
	if err != nil {
		fail(c, asErr(err))
		return
	}
	ok(c, map[string]any{"items": items})
}

// AddMember POST /api/v1/mines/:id/members
func (h *AdminHandler) AddMember(c *gin.Context) {
	id, bad := pathID(c, "id")
	if bad {
		return
	}
	var in platform.MemberAddInput
	if err := c.ShouldBindJSON(&in); err != nil {
		fail(c, errBadParam())
		return
	}
	v, err := h.svc.AddMember(c.Request.Context(), operatorOf(c), id, in)
	if err != nil {
		fail(c, asErr(err))
		return
	}
	status, body := response.Created(c.GetString("requestID"), v)
	c.JSON(status, body)
}

// RemoveMember DELETE /api/v1/mines/:id/members/:userId
func (h *AdminHandler) RemoveMember(c *gin.Context) {
	mineID, bad := pathID(c, "id")
	if bad {
		return
	}
	userID, bad := pathID(c, "userId")
	if bad {
		return
	}
	if err := h.svc.RemoveMember(c.Request.Context(), operatorOf(c), mineID, userID); err != nil {
		fail(c, asErr(err))
		return
	}
	ok(c, map[string]any{"ok": true})
}

// ---------------------------------------------------------------- 小工具

func ok(c *gin.Context, data any) {
	status, body := response.OK(c.GetString("requestID"), data)
	c.JSON(status, body)
}

func fail(c *gin.Context, e *errs.Error) {
	status, body := response.Fail(c.GetString("requestID"), e)
	c.JSON(status, body)
}

// pathID 解析路径参数；失败时已写好 400 响应，调用方直接 return。
func pathID(c *gin.Context, name string) (int64, bool) {
	raw := c.Param(name)
	id, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || id <= 0 {
		fail(c, errBadParam())
		return 0, true
	}
	return id, false
}

func operatorOf(c *gin.Context) int64 {
	if u, ok := AuthUserOf(c); ok {
		return u.UserID
	}
	return 0
}

func atoiDefault(s string, def int) int {
	if s == "" {
		return def
	}
	v, err := strconv.Atoi(s)
	if err != nil {
		return def
	}
	return v
}
