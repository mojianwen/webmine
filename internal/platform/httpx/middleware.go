// Package httpx 提供接入层：路由、中间件、响应封装。
package httpx

import (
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

// RequestID 注入全链路追踪号。
func (m *Middleware) RequestID() gin.HandlerFunc {
	return func(c *gin.Context) {
		id := c.GetHeader("X-Request-Id")
		if id == "" {
			id = c.GetHeader("X-Mine-Id")
			if id == "" {
				id = "req-" + c.ClientIP()
			}
		}
		c.Set("requestID", id)
		c.Next()
	}
}

// RequireAuth 校验 Access token，注入用户上下文。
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
			abort(c, errs.New(errs.CodeTokenExpired, "登录已过期，请重新登录"))
			return
		}
		ctx := scope.WithUser(c.Request.Context(), user.UserID)
		ctx = scope.WithTrace(ctx, c.GetString("requestID"))
		c.Request = c.Request.WithContext(ctx)
		c.Set("authUser", user)
		c.Next()
	}
}

// RequireMine 校验 X-Mine-Id，注入矿山上下文（缺失即 20011，绝不默认落到某矿）。
func (m *Middleware) RequireMine() gin.HandlerFunc {
	return func(c *gin.Context) {
		mineID := c.GetHeader("X-Mine-Id")
		if mineID == "" {
			abort(c, errs.New(errs.CodeMineDenied, "未指定矿山（X-Mine-Id 缺失）"))
			return
		}
		var id int64
		if _, err := fmtSscan(mineID, &id); err != nil || id <= 0 {
			abort(c, errs.New(errs.CodeMineDenied, "矿山标识无效"))
			return
		}
		ctx := scope.WithMine(c.Request.Context(), id)
		c.Request = c.Request.WithContext(ctx)
		c.Next()
	}
}

// Recovery panic 恢复中间件（10999 兜底）。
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

func abort(c *gin.Context, e *errs.Error) {
	status, body := response.Fail(c.GetString("requestID"), e)
	c.AbortWithStatusJSON(status, body)
}
