---
name: webmine-architecture
description: Use when changing WebMine module boundaries, adding modules, or modifying cross-layer API contracts and dependencies.
---

# WebMine 架构

1. 先读 `internal/arch/arch.go` 及 `arch_test.go`，列出入口、业务所有者、依赖方向和对外契约。检查 `cmd/webmine-api` 和 `cmd/webmine-cli` 是否均消费该行为。
2. `pkg` 不引用 `internal`；`internal/kernel` 不反向依赖平台；`internal/platform` 不依赖业务或入口。业务模块如 `geo`、`reserve` 不直接互相导入。需要其他模块能力时，在消费侧定义窄接口，查找现有入口装配方式，不把业务逻辑下沉到公共层规避检查。
3. 新模块检查架构分类及测试；接口改动从路由追到服务、持久化和 `web/src/api`，核对权限、项目范围、空值及旧客户端行为。新增页面同步检查 `web/src/router`。
4. 运行 `go test ./internal/arch -count=1` 和改动两端的契约测试。架构扫描失败时定位新增 import 边，不通过放宽规则解决。
