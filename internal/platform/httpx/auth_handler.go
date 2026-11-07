// Package httpx 认证相关 Handler。
package httpx

import (
	"net/http"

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

// Login POST /api/auth/login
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
	status, body := response.OK(c.GetString("requestID"), result)
	c.JSON(status, body)
}

// Me GET /api/auth/me
func (h *AuthHandler) Me(c *gin.Context) {
	user, _ := c.Get("authUser")
	u := user.(*platform.AuthUser)
	status, body := response.OK(c.GetString("requestID"), map[string]any{
		"id":       u.UserID,
		"username": u.Username,
	})
	c.JSON(http.StatusOK, body)
	_ = status
}
