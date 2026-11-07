# webMine 矿业工程软件

基于《webMine 系统概要设计说明书》搭建的新系统代码仓库。技术框架验证阶段：已完成前后端骨架 + 组件库迁移 + 端到端链路打通。

## 技术栈

| 层 | 技术 | 说明 |
|---|---|---|
| 后端 | Go 1.22 + Gin v1.10 + JWT | 模块化单体，单向依赖 |
| 数据 | PostgreSQL + PostGIS/SFCGAL | 几何算法下沉数据库（待接入） |
| 前端 | Vue 3 + Vite + TS + Tailwind v4 + reka-ui | 组件库迁移自原 @mo 组件库 |

## 目录结构

```
webMine-platform/
├── cmd/webmine-api/          # 后端入口（:8080 直供静态资源 + /api）
├── internal/
│   ├── kernel/               # 共享内核：errs / response / scope / coords / units / audit
│   ├── platform/             # M7 平台：auth 认证 + httpx 接入层（路由/中间件/handler）
│   ├── project/              # M1 项目与坐标系（接口占位）
│   ├── geo/                  # M2 地质数据（接口占位）
│   ├── reserve/              # M3 圈矿与储量（接口占位）
│   ├── surface/              # M4 表面模型与算量（接口占位）
│   ├── survey/               # M5 地下测量（接口占位）
│   └── output/               # M6 报表出图（接口占位）
├── pkg/
│   ├── geom/                 # 几何编解码（算法下沉 DB，不做算法）
│   └── calc/                 # 几何口径纯计算（不连库）
└── web/                      # 前端（Vite + Vue 3 + 组件库）
    └── src/
        ├── ui/               # 26 组 UI 组件（迁移自 @mo/components）
        ├── layouts/          # 布局层（迁移自 @mo/layouts）
        ├── lib/              # cn 工具
        └── api/              # 请求层 + 业务 API
```

## 快速开始

```bash
# 后端（默认 :8080）
go build -o webmine-api.exe ./cmd/webmine-api
./webmine-api.exe

# 前端（开发模式 :5219，代理 /api → 8080）
cd web && npm install && npm run dev

# 前端（生产构建，产出 web/dist 由 Go 直供）
cd web && npm run build
```

演示账号：`demo` / `123456`

## 已实现的契约（对齐设计说明书）

- 统一响应包络：成功 `{data, meta}`（无 code:0），失败 `{error:{code,message,detail,traceId}}`
- 5 位错误码分 9 段（10xxx~90xxx），HTTP 状态码由码段决定
- 双 token（Access 30min + Refresh 7day），JWT 载荷含 token_version（tv）
- 三段式权限码 `module:resource:action`
- 多矿山隔离：X-Mine-Id 缺失返回 20011 + 403
- 模块化单体：handler → service → repo 单向依赖，接口定义在模块根包

## 待办（按设计说明书阶段推进）

- M0：接入 PostgreSQL + PostGIS/SFCGAL，跑通 0001~0009 迁移
- M1：项目与坐标系数据层
- M2：地质数据 + 任务中心 + 数据版本审计
- M3~M6：储量、表面、测量、出图
