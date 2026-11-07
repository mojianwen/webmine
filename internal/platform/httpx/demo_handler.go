// Package httpx 示例业务 Handler（用于打通端到端链路的演示接口）。
package httpx

import (
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/daoyuntech/webmine/internal/kernel/response"
	"github.com/daoyuntech/webmine/internal/kernel/scope"
)

// DemoHandler 示例业务接入层（验证框架链路用，一期后替换为真实模块）。
type DemoHandler struct{}

func NewDemoHandler() *DemoHandler { return &DemoHandler{} }

// MonitorSummary GET /api/monitor/summary —— 数据监测汇总（示例）。
func (h *DemoHandler) MonitorSummary(c *gin.Context) {
	mineID := scope.MineID(c.Request.Context())
	status, body := response.OK(c.GetString("requestID"), map[string]any{
		"mineId":    mineID,
		"online":    12,
		"warning":   2,
		"alarm":     2,
		"updatedAt": "2026-11-07T21:00:00+08:00",
	})
	c.JSON(status, body)
}

// Health GET /health —— 健康检查（无鉴权）。
func (h *DemoHandler) Health(c *gin.Context) {
	c.JSON(http.StatusOK, map[string]any{"status": "ok"})
}
