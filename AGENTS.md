# WebMine 开发约定

本仓库是自托管 Go + PostgreSQL + Vue 应用。先看 `git status --short` 和目标目录的局部指令。保留用户改动，不重置工作区，不提交本地配置、凭据或测试产物。除非明确要求，不引入 CloudBase 依赖。

## 按任务读取仓库技能

从 `.agents/skills/<名称>/SKILL.md` 读取对应规则；跨层变更先读架构，再读涉及的专项。即使客户端未自动发现技能，也按此路径加载。

| 场景 | 名称 |
| --- | --- |
| 模块边界、跨层契约、新模块 | webmine-architecture |
| Go、Gin、GORM、CLI | webmine-go |
| Vue、TypeScript、路由、组件 | webmine-vue |
| PostgreSQL、迁移、事务 | webmine-postgresql |
| Three.js、空间坐标、WebGL | webmine-threejs |

## 修改与验收

1. 沿一个同类功能追踪调用链，说明行为变化和验证方式。修复先补失败测试，保持变更最小，不批量格式化无关文件。
2. 保持项目隔离、权限、错误格式、单位和坐标语义。接口变更同步核对前端类型、调用方和测试。破坏性迁移必须先明确回退策略。
3. 后端在根目录运行 `go test ./internal/arch -count=1`、受影响包测试；完整检查为 `go build ./...`、`go vet ./...`、`go test ./... -race -count=1`。数据库测试仅用独立可丢弃库，见 PostgreSQL 技能。
4. 前端交付按 `docs/browser-verification.md` 运行 `npm --prefix web run verify`。交互变化补相关场景，登录冒烟不代替业务验收。
5. 检查 `git diff --check` 和新增文件，报告实际命令、结果、跳过项及原因。CI 以 `.github/workflows/ci.yml` 为准，不把本地部分通过写成全部通过。
