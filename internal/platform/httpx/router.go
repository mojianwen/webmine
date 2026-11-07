// Package httpx 路由装配（依赖注入 + 路由注册）。
//
// 依据《webMine 系统概要设计说明书》2.8：
//   - 不引 Wire/Fx 等代码生成或反射容器。
//   - 按「基础设施 → kernel → 各模块 repo → 各模块 service → 路由注册」顺序手写装配。
package httpx

import (
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"github.com/daoyuntech/webmine/internal/platform"
)

// Router 装配全部依赖并返回 gin.Engine。
func Router(jwtSecret string, db *gorm.DB) *gin.Engine {
	// 基础设施 → 服务
	repo := platform.NewAuthRepo(db)
	authService := platform.NewAuthService(platform.Deps{JWTSecret: jwtSecret, Repo: repo})

	// 中间件
	mw := NewMiddleware(authService)

	// handler
	authHandler := NewAuthHandler(authService)
	demoHandler := NewDemoHandler()

	r := gin.New()
	r.Use(mw.Recovery(), mw.RequestID())

	// 健康检查（无鉴权）
	r.GET("/health", demoHandler.Health)

	api := r.Group("/api")
	{
		// 认证（公开）
		api.POST("/auth/login", authHandler.Login)

		// 需鉴权
		authed := api.Group("")
		authed.Use(mw.RequireAuth())
		{
			authed.GET("/auth/me", authHandler.Me)
			// 示例业务接口：需鉴权 + 多矿山隔离
			authed.GET("/monitor/summary", mw.RequireMine(), demoHandler.MonitorSummary)
		}
	}

	return r
}
