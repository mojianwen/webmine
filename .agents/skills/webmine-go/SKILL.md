---
name: webmine-go
description: Use when implementing or debugging WebMine Go handlers, Gin routes, services, GORM repositories, CLI commands or calculation packages.
---

# Go 后端

沿目标模块现有分层工作。例如查看 `internal/survey/http.go`、`clip_service.go`、`clip_repo.go`，不要为了统一命名重写其他模块。

- HTTP 层绑定与校验输入，复用 `internal/platform/httpx` 和既有错误映射；从请求传递 context，不把 Gin 对象带入计算层。CLI 与 HTTP 共用业务逻辑。
- 服务层执行权限和业务约束。仓储沿用调用方事务、请求上下文及项目条件。明确零值更新、未找到与数据库错误的差别。涉及 SQL 时读取 `webmine-postgresql`。
- 纯算法就近写表驱动测试，覆盖边界、单位和误差；写操作覆盖失败不产生部分结果。新增 goroutine 明确取消、退出和等待者。
- 只对改动文件运行 `gofmt -w`。例如 `go test ./internal/survey/... -count=1`，替换成实际包；再跑架构测试与 `go vet`。并发改动补 `-race`，说明平台限制。
