// Package main webMine API 服务入口。
//
// 依据《webMine 系统概要设计说明书》2.3 / 2.7.3：
//   - 单进程 Go 二进制，:8080 直供静态资源 + /api/v1。
//   - 启动顺序：加载配置 → 校验配置 → 连库 → 校验 schema_version → 装配路由 → 起服务 → 等信号。
//   - **不在启动时迁移、不在启动时写种子**：迁移与种子走 webmine-cli，重启不该产生隐式写。
//   - SIGTERM 优雅退出：停止接单 → 等在途请求（≤30s）→ 关连接池。
package main

import (
	"context"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/daoyuntech/webmine/internal/config"
	"github.com/daoyuntech/webmine/internal/geo"
	"github.com/daoyuntech/webmine/internal/kernel/errs"
	"github.com/daoyuntech/webmine/internal/kernel/response"
	"github.com/daoyuntech/webmine/internal/output"
	"github.com/daoyuntech/webmine/internal/platform"
	"github.com/daoyuntech/webmine/internal/platform/file"
	"github.com/daoyuntech/webmine/internal/platform/httpx"
	"github.com/daoyuntech/webmine/internal/platform/task"
	"github.com/daoyuntech/webmine/internal/project"
	"github.com/daoyuntech/webmine/internal/reserve"
	"github.com/daoyuntech/webmine/internal/surface"
	"github.com/daoyuntech/webmine/internal/survey"
)

// geoManifestGuard 把 M2 的输入凭据查询适配成 M3 需要的端口。
//
// 架构校验规定业务模块之间不得直接 import（internal/arch），跨模块协作在 cmd 层做胶水。
// 这个适配器只做一件事：把 reserve.ManifestGuard 的 (mineID, versionID) 转成
// geo.ManifestHashByVersion 的同样入参，不引入任何额外语义。
type geoManifestGuard struct{ svc *geo.Service }

func (g geoManifestGuard) HashByVersion(ctx context.Context, mineID, versionID int64) (string, error) {
	return g.svc.ManifestHashByVersion(ctx, mineID, versionID)
}

func main() {
	if err := run(); err != nil {
		log.Fatalf("[webmine] 启动失败：%v", err)
	}
}

func run() error {
	// ===== 1. 配置：默认值 → config.yaml → config.prod.yaml → WEBMINE_* 环境变量 =====
	cfgDir := envOr("WEBMINE_CONFIG_DIR", ".")
	cfg, err := config.Load(cfgDir)
	if err != nil {
		return err
	}
	if cfg.Server.Mode == "release" {
		gin.SetMode(gin.ReleaseMode)
	}

	// ===== 2. 数据库 =====
	db, err := platform.OpenDB(platform.DBConfig{
		DSN:             cfg.DB.DSN,
		MaxOpen:         cfg.DB.MaxOpen,
		MaxIdle:         cfg.DB.MaxIdle,
		SlowThresholdMS: cfg.DB.SlowThresholdMS,
	})
	if err != nil {
		return err
	}
	sqlDB, err := db.DB()
	if err != nil {
		return err
	}

	// ===== 3. schema 版本自检（只校验，不迁移）=====
	migDir := envOr("WEBMINE_MIGRATIONS_DIR", "./migrations")
	if err := platform.EnsureSchemaVersion(migDir, cfg.DB.DSN, platform.RequiredSchemaVersion); err != nil {
		return err
	}

	// ===== 4. 装配：repo → service → 路由 =====
	repo := platform.NewAuthRepo(db)
	authService := platform.NewAuthService(platform.Deps{
		Secret:         cfg.Auth.Secret,
		AccessTTL:      cfg.Auth.AccessTTL.D(),
		RefreshTTL:     cfg.Auth.RefreshTTL.D(),
		LoginFailLimit: cfg.Auth.LoginFailLimit,
		LockMinutes:    cfg.Auth.LockMinutes,
		Repo:           repo,
	})

	taskRepo := task.NewRepo(db)
	taskService := task.NewService(taskRepo)

	// M7-1 用户/角色/矿山授权（PG-16）。租户取默认值：一期单租户部署，
	// 与登录用的是同一个兜底（defaultTenant=1），两处不一致会出现"能登录但看不到用户"。
	adminService := platform.NewAdminService(platform.NewAdminRepo(db), 0)

	// M7-2 审计/通知/字典/参数（PG-17、PG-05、PG-80）。
	opsService := platform.NewOpsService(platform.NewOpsRepo(db))

	// 崩溃恢复：单实例语义下，库里残留的 running 都是上次进程遗留，全部回落 queued
	if n, err := taskService.Recover(context.Background()); err != nil {
		return fmt.Errorf("回收残留任务失败: %w", err)
	} else if n > 0 {
		log.Printf("[task] 回收残留 running 任务 %d 条，已回落 queued", n)
	}

	// ===== 4.1 文件存储：local / minio 二选一 =====
	store, err := newStore(cfg)
	if err != nil {
		return err
	}
	fileSvc, err := file.NewService(file.NewRepo(db), store, file.Config{
		PartSize:  int64(cfg.Storage.PartSizeMB) << 20,
		PartTTL:   time.Duration(cfg.Storage.PartTTLHours) * time.Hour,
		SignTTL:   time.Duration(cfg.Storage.SignTTLSec) * time.Second,
		MaxBody:   int64(cfg.Storage.MaxBodyMB) << 20,
		SignKey:   []byte(cfg.Auth.Secret),
		LocalRoot: cfg.Storage.LocalRoot,
	})
	if err != nil {
		return fmt.Errorf("初始化文件服务失败: %w", err)
	}

	// M1 项目与坐标系：repo → service → 路由钩子
	projectService := project.NewService(project.NewRepo(db))

	// M2 地质数据：repo → service → 路由钩子
	geoService := geo.NewService(geo.NewRepo(db))

	// M3 圈矿与储量：repo → service → 路由钩子
	// 圈矿要校验输入凭据（BR-01），凭据查询由 geo 提供，经适配器注入（不跨模块 import）
	reserveService := reserve.NewService(reserve.NewRepo(db)).
		WithTask(taskService).
		WithManifestGuard(geoManifestGuard{svc: geoService})

	// M4 表面模型：点集导入 + DTM 构网（体积/平衡后续补）
	// 文件服务用于读取导入文件，任务服务用于异步构网；参数取 config 的 geo.* 段。
	surfaceService := surface.NewService(surface.NewRepo(db)).
		WithFiles(fileSvc).
		WithTask(taskService).
		WithConfig(surface.Config{
			MaxDtmPoints:        cfg.Geo.MaxDtmPoints,
			DtmChunkSize:        cfg.Geo.DtmChunkSize,
			MaxImportRows:       cfg.Geo.MaxImportRows,
			VolumeDiffThreshold: cfg.Geo.VolumeDiffThreshold,
		})
	surface.RegisterTask(surfaceService)

	// M5 地下测量：导线/测站/支距 → 断面。文件服务读支距表，任务服务跑批量导入。
	surveyService := survey.NewService(survey.NewRepo(db)).
		WithFiles(fileSvc).
		WithTask(taskService).
		WithConfig(survey.Config{MaxImportRows: cfg.Geo.MaxImportRows})
	survey.RegisterTask(surveyService)

	// M6 报表与出图：图框 + 出图准备 + 预览 + DXF 导出（异步 output.drawing），
	// 报表模板 + 预览 + xlsx 导出（异步 output.report）。两条产品线同一包，任务分开注册。
	outputService := output.NewService(output.NewRepo(db)).
		WithFiles(fileSvc).
		WithTask(taskService)
	output.RegisterTask(outputService)
	output.RegisterReportTask(outputService)

	r := httpx.Router(httpx.Deps{
		Auth:   authService,
		Task:   taskService,
		Admin:  httpx.NewAdminHandler(adminService),
		Ops:    httpx.NewOpsHandler(opsService),
		Health: httpx.NewHealthHandler(db, cfg.App.Env, platform.RequiredSchemaVersion),
		Files:  httpx.NewFileHandler(fileSvc, authService, cfg.Storage.MaxBodyMB, cfg.Storage.SignTTLSec),
		Modules: []httpx.MountFunc{
			project.Mount(projectService), geo.Mount(geoService), reserve.Mount(reserveService),
			surface.Mount(surfaceService), survey.Mount(surveyService),
			output.Mount(outputService),
		},
		DevMode: cfg.App.Env == "dev",
	})

	// worker 池：随进程启停，退出时把在跑任务交还队列
	workerCtx, workerCancel := context.WithCancel(context.Background())
	pool := task.NewPool(taskRepo, cfg.Task.Workers,
		task.WithPollInterval(time.Duration(cfg.Task.PollIntervalMS)*time.Millisecond),
	)
	pool.Start(workerCtx)

	// 文件清理：启动即跑一次，之后每小时一次（3.4.5「cron 每小时清理 >24h 的 .part」）
	go runFilePurge(workerCtx, fileSvc, time.Duration(cfg.Storage.PartTTLHours)*time.Hour)

	// ===== 5. 前端静态资源（Go 直供，默认不部署反代）=====
	if err := mountStatic(r, cfg.Server.WebDist); err != nil {
		log.Printf("[webmine][warn] 静态资源未挂载（仅提供 API）：%v", err)
	}

	// ===== 6. HTTP Server =====
	srv := &http.Server{
		Addr:         cfg.Server.Addr(),
		Handler:      r,
		ReadTimeout:  cfg.Server.ReadTimeout.D(),
		WriteTimeout: cfg.Server.WriteTimeout.D(),
	}

	go func() {
		scheme := "http"
		if cfg.Server.TLSEnabled() {
			scheme = "https"
		}
		log.Printf("[webmine] listening on %s://localhost:%d env=%s schema=%d",
			scheme, cfg.Server.Port, cfg.App.Env, platform.RequiredSchemaVersion)
		var serveErr error
		if cfg.Server.TLSEnabled() {
			serveErr = srv.ListenAndServeTLS(cfg.Server.TLSCert, cfg.Server.TLSKey)
		} else {
			serveErr = srv.ListenAndServe()
		}
		if serveErr != nil && serveErr != http.ErrServerClosed {
			log.Printf("[webmine] listen: %v", serveErr)
			os.Exit(1)
		}
	}()

	// ===== 7. 优雅退出：先停 worker（任务交还队列）→ 停接单 → 等在途请求 → 关池 =====
	quit := make(chan os.Signal, 1)
	signal.Notify(quit, syscall.SIGINT, syscall.SIGTERM)
	<-quit

	log.Println("[webmine] shutting down ...")
	workerCancel()
	stopDone := make(chan struct{})
	go func() {
		pool.Stop()
		close(stopDone)
	}()
	select {
	case <-stopDone:
	case <-time.After(15 * time.Second):
		log.Println("[webmine][warn] worker 停止超时，强制继续退出")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := srv.Shutdown(ctx); err != nil {
		log.Printf("[webmine] 等待在途请求超时：%v", err)
	}
	if err := sqlDB.Close(); err != nil {
		log.Printf("[webmine] 关闭连接池：%v", err)
	}
	log.Println("[webmine] exited")
	return nil
}

// mountStatic 挂载前端产物与 SPA 兜底（hash 路由理论上不需要，保留以防切换 history）。
func mountStatic(r *gin.Engine, dist string) error {
	fi, err := os.Stat(dist)
	if err != nil {
		return err
	}
	if !fi.IsDir() {
		return filepath.ErrBadPattern
	}
	r.Static("/assets", filepath.Join(dist, "assets"))
	r.StaticFile("/", filepath.Join(dist, "index.html"))
	r.NoRoute(func(c *gin.Context) {
		if c.Request.Method == http.MethodGet && len(c.Request.URL.Path) >= 4 && c.Request.URL.Path[:4] == "/api" {
			// 必须回标准错误包络：裸 {"error":"not found"} 会让前端解析出空 message，
			// 界面上只剩一句「业务处理失败」，把「后端二进制是旧的」伪装成业务故障。
			e := errs.New(errs.CodeAPINotFound, fmt.Sprintf(
				"接口不存在：%s %s（服务端可能不是最新版本，请重新编译并重启）",
				c.Request.Method, c.Request.URL.Path))
			status, body := response.Fail(c.GetString("requestID"), e)
			c.JSON(status, body)
			return
		}
		c.File(filepath.Join(dist, "index.html"))
	})
	return nil
}

func envOr(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

// newStore 按配置构造存储后端。默认 local（单机形态不引对象存储）。
func newStore(cfg *config.Config) (file.Store, error) {
	switch cfg.Storage.Driver {
	case "minio":
		return file.NewMinioStore(
			cfg.Storage.Minio.Endpoint, cfg.Storage.Minio.AccessKey, cfg.Storage.Minio.SecretKey,
			cfg.Storage.Minio.Bucket, cfg.Storage.Minio.Region, cfg.Storage.Minio.UseSSL,
		)
	default:
		return file.NewLocalStore(cfg.Storage.LocalRoot)
	}
}

// runFilePurge 定时清理：过期上传会话 + 到期且无引用的产物文件。
func runFilePurge(ctx context.Context, svc *file.Service, interval time.Duration) {
	purge := func() {
		pctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		defer cancel()
		sessions, files, err := svc.Purge(pctx)
		if err != nil {
			log.Printf("[file] 清理失败：%v", err)
			return
		}
		if sessions > 0 || files > 0 {
			log.Printf("[file] 清理完成：过期上传会话 %d 个，到期文件 %d 个", sessions, files)
		}
	}
	purge()
	tk := time.NewTicker(interval)
	defer tk.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tk.C:
			purge()
		}
	}
}
