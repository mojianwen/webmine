// Package httpx 提供接入层：路由、中间件、响应封装。
//
// 中间件链顺序（依据 2.7.3 启动流程 / 3.4.1 判定顺序）：
// trace → recover → auth → mine → perm。
package httpx

import (
	"crypto/rand"
	"encoding/hex"
	"strconv"

	"github.com/gin-gonic/gin"

	"github.com/daoyuntech/webmine/internal/kernel/errs"
	"github.com/daoyuntech/webmine/internal/kernel/response"
	"github.com/daoyuntech/webmine/internal/kernel/scope"
	"github.com/daoyuntech/webmine/internal/platform"
)

// Middleware 接入层公共中间件集合。
type Middleware struct {
	auth platform.AuthService
}

func NewMiddleware(auth platform.AuthService) *Middleware {
	return &Middleware{auth: auth}
}

// RequestID 注入全链路追踪号（前端 X-Request-Id 优先，缺失则生成随机 32 位 hex）。
//
// 注意：绝不能拿 X-Mine-Id 兜底——那会让 trace 既不唯一，又把矿山 ID 写进日志。
func (m *Middleware) RequestID() gin.HandlerFunc {
	return func(c *gin.Context) {
		id := c.GetHeader("X-Request-Id")
		if id == "" {
			id = newTraceID()
		}
		c.Set("requestID", id)
		c.Header("X-Request-Id", id)
		c.Next()
	}
}

// RequireAuth 校验 Access token，注入用户与追踪上下文。
func (m *Middleware) RequireAuth() gin.HandlerFunc {
	return func(c *gin.Context) {
		token := c.GetHeader("Authorization")
		if len(token) > 7 && token[:7] == "Bearer " {
			token = token[7:]
		} else {
			abort(c, errs.New(errs.CodeUnauthenticated, "未登录或凭证缺失"))
			return
		}
		user, err := m.auth.Verify(c.Request.Context(), token)
		if err != nil {
			// 保留服务层给出的具体码（20002 过期 / 20003 已失效 / 20001 停用），前端行为不同
			abort(c, asErr(err))
			return
		}
		ctx := scope.WithUser(c.Request.Context(), user.UserID)
		ctx = scope.WithTrace(ctx, c.GetString("requestID"))
		c.Request = c.Request.WithContext(ctx)
		c.Set("authUser", user)
		c.Next()
	}
}

// RequireMine 校验 X-Mine-Id：存在 → 数值合法 → 用户已获该矿授权（10.4.3 两步校验）。
//
// 必须挂在 RequireAuth 之后；缺失/无授权一律 20011 + 403，绝不默认落到某个矿山。
func (m *Middleware) RequireMine() gin.HandlerFunc {
	return func(c *gin.Context) {
		user, ok := AuthUserOf(c)
		if !ok {
			abort(c, errs.New(errs.CodeUnauthenticated, "未登录或凭证缺失"))
			return
		}
		raw := c.GetHeader("X-Mine-Id")
		if raw == "" {
			abort(c, errs.New(errs.CodeMineDenied, "未指定矿山（X-Mine-Id 缺失）"))
			return
		}
		mineID, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || mineID <= 0 {
			abort(c, errs.New(errs.CodeMineDenied, "矿山标识无效"))
			return
		}
		allowed, err := m.auth.CanAccessMine(c.Request.Context(), user.UserID, mineID)
		if err != nil {
			abort(c, asErr(err))
			return
		}
		if !allowed {
			// 不区分「不存在」与「无权」，避免探测其他矿山是否存在
			abort(c, errs.New(errs.CodeMineDenied, "未授权访问该矿山"))
			return
		}
		ctx := scope.WithMine(c.Request.Context(), mineID)
		c.Request = c.Request.WithContext(ctx)
		c.Set("mineID", mineID)
		c.Next()
	}
}

// RequirePerm 权限码校验：module:resource:action（服务端以 DB 展开结果为准）。
// 用法：g.GET("/geo/holes", RequirePerm("geo:hole:read"), h.List)
func (m *Middleware) RequirePerm(code string) gin.HandlerFunc {
	return func(c *gin.Context) {
		user, ok := AuthUserOf(c)
		if !ok {
			abort(c, errs.New(errs.CodeUnauthenticated, "未登录或凭证缺失"))
			return
		}
		if !user.HasPerm(code) {
			abort(c, errs.New(errs.CodeForbidden, "无操作权限："+code))
			return
		}
		c.Next()
	}
}

// Recovery panic 恢复中间件（10999 兜底）。
// scope.Scope 在 ctx 缺 mine_id 时 panic，会在这里被兜住并转 500。
func (m *Middleware) Recovery() gin.HandlerFunc {
	return func(c *gin.Context) {
		defer func() {
			if r := recover(); r != nil {
				abort(c, errs.New(errs.CodeInternal, "服务器内部错误"))
			}
		}()
		c.Next()
	}
}

// AuthUserOf 从 gin.Context 取已认证用户。
func AuthUserOf(c *gin.Context) (*platform.AuthUser, bool) {
	v, exists := c.Get("authUser")
	if !exists {
		return nil, false
	}
	u, ok := v.(*platform.AuthUser)
	return u, ok
}

// MineIDOf 从请求上下文取当前矿山 ID（已经 RequireMine 校验并授权）。
func MineIDOf(c *gin.Context) int64 { return scope.MineID(c.Request.Context()) }

// UserIDOf 从请求上下文取当前用户 ID（已经 RequireAuth 校验）。
func UserIDOf(c *gin.Context) int64 { return scope.UserID(c.Request.Context()) }

// MinedGroup 返回「已鉴权 + 已绑定矿山」的路由组，供业务模块自注册时复用同一套中间件。
//
// 两个中间件必须按 auth → mine 的顺序叠加：RequireMine 依赖 RequireAuth 注入的 authUser。
func (m *Middleware) MinedGroup(r *gin.Engine) *gin.RouterGroup {
	g := r.Group("/api/v1")
	g.Use(m.RequireAuth(), m.RequireMine())
	return g
}

func abort(c *gin.Context, e *errs.Error) {
	status, body := response.Fail(c.GetString("requestID"), e)
	c.AbortWithStatusJSON(status, body)
}

// newTraceID 生成 32 位十六进制追踪号（无外部依赖）。
func newTraceID() string {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "trace-fallback"
	}
	return hex.EncodeToString(b)
}
