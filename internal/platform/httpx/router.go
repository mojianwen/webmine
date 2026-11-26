// Package httpx 路由装配（依赖注入 + 路由注册）。
//
// 依据《webMine 系统概要设计说明书》2.8 / 7.1：
//   - 不引 Wire/Fx 等代码生成或反射容器，装配按「基础设施 → kernel → 各模块 service → 路由注册」手写。
//   - 路由前缀 /api/v1，中间件链 trace → recover → auth → mine → perm。
package httpx

import (
	"github.com/gin-gonic/gin"

	"github.com/daoyuntech/webmine/internal/platform"
	"github.com/daoyuntech/webmine/internal/platform/task"
)

// MountFunc 业务模块自注册路由的钩子。
//
// 为什么用函数注入，而不是让 httpx 直接 import 业务包：
// internal/arch 明确规定「platform 不得依赖业务模块」（反向引用会把底座与业务焊死）。
// cmd 层把 project.Mount(svc) 传进来，httpx 只负责在同一套中间件下把它挂上。
type MountFunc func(r *gin.Engine, mw *Middleware)

// Deps 路由装配依赖。
type Deps struct {
	Auth platform.AuthService
	Task *task.Service
	// Admin M7-1 用户/角色/矿山授权（PG-16）。为 nil 时不注册这组路由。
	Admin *AdminHandler
	// Ops M7-2 审计/通知/字典/参数（PG-17、PG-05、PG-80）。为 nil 时不注册这组路由。
	Ops *OpsHandler
	// Health 探活与库版本自检（/healthz）。
	Health *HealthHandler
	// Files 文件上传下载（7.5）。
	Files *FileHandler
	// Modules 各业务模块的路由注册钩子（M1 起：project）。
	Modules []MountFunc
	// DevMode 为 true 时注册演示用任务提交接口（生产不注册）。
	DevMode bool
}

// Router 装配中间件与路由，返回 gin.Engine。
func Router(d Deps) *gin.Engine {
	mw := NewMiddleware(d.Auth)

	authHandler := NewAuthHandler(d.Auth)
	demoHandler := NewDemoHandler()

	r := gin.New()
	// 顺序不可颠倒：先有 trace，才谈得上「出错时能定位」
	r.Use(mw.RequestID(), mw.Recovery())

	// 健康检查（无鉴权，供探活与优雅退出判断）
	// /healthz 是设计 2.7.3 的判据入口，会打印 schema_version；/health 保留兼容旧脚本。
	if d.Health != nil {
		r.GET("/healthz", d.Health.Check)
		r.GET("/health", d.Health.Check)
	}

	api := r.Group("/api/v1")
	{
		// 认证（公开）
		api.POST("/auth/login", authHandler.Login)
		api.POST("/auth/refresh", authHandler.Refresh)

		// 需鉴权（不绑定矿山）
		authed := api.Group("")
		authed.Use(mw.RequireAuth())
		{
			authed.GET("/auth/me", authHandler.Me)
			authed.POST("/auth/logout", authHandler.Logout)
			authed.POST("/auth/change-password", authHandler.ChangePassword)
			// 矿山列表由平台管理服务提供（返回矿山对象而非裸 ID），
			// 前端切换器要显示"南坪金矿 / CGCS2000 3度带"，只给 ID 它还得再查一轮。
			if d.Admin != nil {
				authed.GET("/auth/mines", d.Admin.MyMines)
			} else {
				authed.GET("/auth/mines", authHandler.MyMines)
			}
			mountAdmin(authed, mw, d.Admin)
			mountOps(authed, mw, d.Ops)
		}

		// 需鉴权 + 矿山隔离 + 权限码：业务接口按此三层叠加
		mined := api.Group("")
		mined.Use(mw.RequireAuth(), mw.RequireMine())
		{
			mined.GET("/monitor/summary", mw.RequirePerm("platform:dashboard:read"), demoHandler.MonitorSummary)

			if d.Task != nil {
				th := NewTaskHandler(d.Task)
				taskRead := mw.RequirePerm("platform:task:read")
				taskUpdate := mw.RequirePerm("platform:task:update")

				mined.GET("/tasks", taskRead, th.ListOrBatch)
				mined.GET("/tasks/:id", taskRead, th.Get)
				mined.GET("/tasks/:id/events", taskRead, th.Events)
				mined.POST("/tasks/:id/cancel", taskUpdate, th.Cancel)
				mined.POST("/tasks/:id/retry", taskUpdate, th.Retry)

				if d.DevMode {
					// 演示任务：仅 dev 注册，用于验证 worker 抢占/进度/取消/崩溃恢复
					mined.POST("/demo/tasks", taskUpdate, th.SubmitDemo)
				}
			}

			if d.Files != nil {
				// 文件接口：7.5 规定「权限码取所属业务模块的」，M0 阶段尚无业务模块，
				// 因此暂时只做「登录 + 矿山授权」两层；业务模块落地后再按 purpose 叠加 :read/:create。
				mined.POST("/files", d.Files.Direct)
				mined.POST("/files/init", d.Files.Init)
				mined.PUT("/files/:id/parts/:partNo", d.Files.PutPart)
				mined.POST("/files/:id/actions/complete", d.Files.Complete)
				mined.GET("/files/:id/actions/sign-url", d.Files.SignURL)
			}
		}

		if d.Files != nil {
			// 下载单独挂在无鉴权组：它要同时兼容「签名链接 token」与「Bearer + X-Mine-Id」，
			// 鉴权逻辑在 handler 内分流（签名链接本身就是一次性凭证，不再查权限）。
			api.GET("/files/:id/download", d.Files.Download)
		}
	}

	// 业务模块路由：与上面的 mined 组同一套中间件链，只是包在模块自己的包里。
	for _, mount := range d.Modules {
		if mount != nil {
			mount(r, mw)
		}
	}

	return r
}
