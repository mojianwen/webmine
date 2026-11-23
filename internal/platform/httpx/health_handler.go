// Package httpx 健康检查接入层。
package httpx

import (
	"context"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

// HealthHandler 探活与库版本自检。
//
// 依据《webMine 系统概要设计说明书》2.7.3 / M0 验收判据②：
//   - GET /healthz 必须打印 schema_version，供部署脚本与探针判断「这套库配不配得上这个二进制」；
//   - 库不可达时返回 503 而不是 200——探针对着挂掉的库回 ok，等于探针没有。
//
// 不需要鉴权、不绑矿山：探针不带 token，也不该知道矿山。
type HealthHandler struct {
	db       *gorm.DB
	env      string
	required uint
	started  time.Time
}

// NewHealthHandler 构造。
func NewHealthHandler(db *gorm.DB, env string, required uint) *HealthHandler {
	return &HealthHandler{db: db, env: env, required: required, started: time.Now()}
}

// healthBody 统一响应体。
//
// 字段说明：
//   - schemaVersion / requiredSchemaVersion：库里跑的版本 vs 二进制要求的版本，二者必须相等或前者更高；
//   - dirty：golang-migrate 的失败标记，true 表示上一次迁移中途失败，需人工介入；
//   - db：up / down，down 时整体 status=degraded 且 HTTP 503。
type healthBody struct {
	Status                string `json:"status"`
	Env                   string `json:"env"`
	SchemaVersion         uint   `json:"schemaVersion"`
	RequiredSchemaVersion uint   `json:"requiredSchemaVersion"`
	Dirty                 bool   `json:"dirty"`
	DB                    string `json:"db"`
	UptimeSeconds         int64  `json:"uptimeSeconds"`
}

// Check GET /healthz 与 /health。
func (h *HealthHandler) Check(c *gin.Context) {
	body := healthBody{
		Status:                "ok",
		Env:                   h.env,
		RequiredSchemaVersion: h.required,
		DB:                    "up",
		UptimeSeconds:         int64(time.Since(h.started).Seconds()),
	}

	ctx, cancel := context.WithTimeout(c.Request.Context(), 2*time.Second)
	defer cancel()

	var row struct {
		Version uint
		Dirty   bool
	}
	// schema_migrations 由 golang-migrate 维护，只有一行。
	err := h.db.WithContext(ctx).
		Raw("SELECT version, dirty FROM schema_migrations LIMIT 1").
		Scan(&row).Error
	if err == nil && row.Version == 0 {
		// 表存在但没数据 = 一次迁移都没跑过，同样是不可用。
		err = gorm.ErrRecordNotFound
	}
	if err != nil {
		body.Status = "degraded"
		body.DB = "down"
		c.JSON(http.StatusServiceUnavailable, body)
		return
	}
	body.SchemaVersion = row.Version
	body.Dirty = row.Dirty

	switch {
	case row.Dirty:
		body.Status = "degraded"
		c.JSON(http.StatusServiceUnavailable, body)
	case row.Version < h.required:
		// 启动自检已经拦过，这里只是防止「运行期被人 down 掉几个版本」。
		body.Status = "degraded"
		c.JSON(http.StatusServiceUnavailable, body)
	default:
		c.JSON(http.StatusOK, body)
	}
}
