// Package httpx 认证相关 Handler。
package httpx

import (
	"github.com/gin-gonic/gin"

	"github.com/daoyuntech/webmine/internal/kernel/response"
	"github.com/daoyuntech/webmine/internal/platform"
)

// AuthHandler 认证接入层。
type AuthHandler struct {
	auth platform.AuthService
}

func NewAuthHandler(auth platform.AuthService) *AuthHandler {
	return &AuthHandler{auth: auth}
}

type loginReq struct {
	Username string `json:"username"`
	Password string `json:"password"`
}

// Login POST /api/v1/auth/login
func (h *AuthHandler) Login(c *gin.Context) {
	var req loginReq
	if err := c.ShouldBindJSON(&req); err != nil || req.Username == "" || req.Password == "" {
		status, body := response.Fail(c.GetString("requestID"), errBadParam())
		c.JSON(status, body)
		return
	}
	result, err := h.auth.Login(c.Request.Context(), req.Username, req.Password)
	if err != nil {
		status, body := response.Fail(c.GetString("requestID"), asErr(err))
		c.JSON(status, body)
		return
	}
	// token 不进浏览器缓存（10.4.7）
	c.Header("Cache-Control", "no-store")
	status, body := response.OK(c.GetString("requestID"), result)
	c.JSON(status, body)
}

// Me GET /api/v1/auth/me
func (h *AuthHandler) Me(c *gin.Context) {
	u, ok := AuthUserOf(c)
	if !ok {
		status, body := response.Fail(c.GetString("requestID"), errUnauthenticated())
		c.JSON(status, body)
		return
	}
	status, body := response.OK(c.GetString("requestID"), map[string]any{
		"id":          u.UserID,
		"username":    u.Username,
		"permissions": u.Permissions,
	})
	c.JSON(status, body)
}

// MyMines GET /api/v1/auth/mines —— 前端矿山切换器数据源。
func (h *AuthHandler) MyMines(c *gin.Context) {
	u, ok := AuthUserOf(c)
	if !ok {
		status, body := response.Fail(c.GetString("requestID"), errUnauthenticated())
		c.JSON(status, body)
		return
	}
	ids, err := h.auth.MyMines(c.Request.Context(), u.UserID)
	if err != nil {
		status, body := response.Fail(c.GetString("requestID"), asErr(err))
		c.JSON(status, body)
		return
	}
	status, body := response.OK(c.GetString("requestID"), map[string]any{"items": ids})
	c.JSON(status, body)
}

type refreshReq struct {
	RefreshToken string `json:"refreshToken"`
}

// Refresh POST /api/v1/auth/refresh —— 轮换刷新（旧 refresh 立即失效）。
func (h *AuthHandler) Refresh(c *gin.Context) {
	var req refreshReq
	if err := c.ShouldBindJSON(&req); err != nil || req.RefreshToken == "" {
		status, body := response.Fail(c.GetString("requestID"), errBadParam())
		c.JSON(status, body)
		return
	}
	pair, err := h.auth.Refresh(c.Request.Context(), req.RefreshToken)
	if err != nil {
		status, body := response.Fail(c.GetString("requestID"), asErr(err))
		c.JSON(status, body)
		return
	}
	c.Header("Cache-Control", "no-store")
	status, body := response.OK(c.GetString("requestID"), pair)
	c.JSON(status, body)
}

// Logout POST /api/v1/auth/logout —— 作废 refresh。
func (h *AuthHandler) Logout(c *gin.Context) {
	u, ok := AuthUserOf(c)
	if !ok {
		status, body := response.Fail(c.GetString("requestID"), errUnauthenticated())
		c.JSON(status, body)
		return
	}
	if err := h.auth.Logout(c.Request.Context(), u.UserID); err != nil {
		status, body := response.Fail(c.GetString("requestID"), asErr(err))
		c.JSON(status, body)
		return
	}
	status, body := response.OK(c.GetString("requestID"), map[string]any{"ok": true})
	c.JSON(status, body)
}

type changePasswordReq struct {
	OldPassword string `json:"oldPassword"`
	NewPassword string `json:"newPassword"`
}

// ChangePassword POST /api/v1/auth/change-password —— 改密后所有旧 token 立即失效。
func (h *AuthHandler) ChangePassword(c *gin.Context) {
	u, ok := AuthUserOf(c)
	if !ok {
		status, body := response.Fail(c.GetString("requestID"), errUnauthenticated())
		c.JSON(status, body)
		return
	}
	var req changePasswordReq
	if err := c.ShouldBindJSON(&req); err != nil || req.OldPassword == "" || req.NewPassword == "" {
		status, body := response.Fail(c.GetString("requestID"), errBadParam())
		c.JSON(status, body)
		return
	}
	if err := h.auth.ChangePassword(c.Request.Context(), u.UserID, req.OldPassword, req.NewPassword); err != nil {
		status, body := response.Fail(c.GetString("requestID"), asErr(err))
		c.JSON(status, body)
		return
	}
	// 改密后 access/refresh 均已失效，前端应清空本地凭证并跳登录
	status, body := response.OK(c.GetString("requestID"), map[string]any{"ok": true, "mustRelogin": true})
	c.JSON(status, body)
}
