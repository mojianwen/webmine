// Package main webMine API 服务入口。
//
// 依据《webMine 系统概要设计说明书》2.3 部署视图：
//   - 单进程 Go 二进制，:8080 直供静态资源 + /api。
//   - 内含 HTTP Server（gzip/ETag 由 gin 中间件承担，骨架阶段省略）。
//   - SIGTERM 优雅退出（骨架：先停接单，任务排空待任务中心接入）。
package main

import (
	"context"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/daoyuntech/webmine/internal/platform"
	"github.com/daoyuntech/webmine/internal/platform/httpx"
)

func main() {
	port := os.Getenv("PORT")
	if port == "" {
		port = "8080"
	}
	jwtSecret := os.Getenv("JWT_SECRET")
	if jwtSecret == "" {
		jwtSecret = "webmine-dev-secret" // TODO: 生产强制环境变量
	}
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		dsn = "postgres://postgres:123456@localhost:5432/webmine?sslmode=disable"
	}

	// 数据库连接 + 迁移 + 种子
	db, err := platform.OpenDB(platform.DBConfig{DSN: dsn})
	if err != nil {
		log.Fatalf("[webmine] 数据库连接失败: %v", err)
	}
	migDir := os.Getenv("MIGRATIONS_DIR")
	if migDir == "" {
		migDir = "./migrations"
	}
	if err := platform.Migrate(db, migDir); err != nil {
		log.Fatalf("[webmine] 迁移执行失败: %v", err)
	}
	if err := platform.Seed(db); err != nil {
		log.Fatalf("[webmine] 种子数据写入失败: %v", err)
	}
	log.Printf("[webmine] 数据库就绪，迁移与种子完成")

	r := httpx.Router(jwtSecret, db)

	// 前端静态资源托管（web/dist；开发期可先用 Vite dev server 代理）
	dist := os.Getenv("WEB_DIST")
	if dist == "" {
		dist = "./web/dist"
	}
	if fi, err := os.Stat(dist); err == nil && fi.IsDir() {
		r.Static("/assets", dist+"/assets")
		r.StaticFile("/", dist+"/index.html")
		// SPA 静态兜底：hash 模式本不需要，此处留 fallback
		r.NoRoute(func(c *gin.Context) {
			if c.Request.Method == http.MethodGet && c.Request.URL.Path != "/api" {
				c.File(dist + "/index.html")
				return
			}
			c.JSON(http.StatusNotFound, gin.H{"error": "not found"})
		})
	}

	srv := &http.Server{Addr: ":" + port, Handler: r}

	go func() {
		log.Printf("[webmine] listening on http://localhost:%s", port)
		if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Fatalf("[webmine] listen: %v", err)
		}
	}()

	// SIGTERM 优雅退出
	quit := make(chan os.Signal, 1)
	signal.Notify(quit, syscall.SIGINT, syscall.SIGTERM)
	<-quit
	log.Println("[webmine] shutting down ...")
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = srv.Shutdown(ctx)
	log.Println("[webmine] exited")
}
