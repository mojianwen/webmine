# webMine 矿业工程软件

基于《webMine 系统概要设计说明书》搭建的新系统代码仓库。已完成：前后端骨架 + 组件库迁移 + 底层数据库构建 + 登录鉴权链路 + 端到端验证。

## 技术栈

| 层 | 技术 | 说明 |
|---|---|---|
| 后端 | Go 1.22 + Gin v1.10 + JWT | 模块化单体，单向依赖 |
| 数据 | PostgreSQL 16 + GORM v2 | 基础表结构 + 认证数据持久化（PostGIS 待接入） |
| 密码 | argon2id | `golang.org/x/crypto/argon2` |
| 前端 | Vue 3 + Vite + TS + Tailwind v4 + reka-ui | 组件库迁移自原 @mo 组件库 |

## 目录结构

```
webMine-platform/
├── cmd/webmine-api/          # 后端入口（:8080 直供静态资源 + /api）
├── migrations/               # 建表 SQL（0001_platform.up.sql，启动时按序执行）
├── internal/
│   ├── kernel/               # 共享内核：errs / response / scope / coords / units / audit
│   ├── platform/             # M7 平台：auth 认证 + repo 数据层 + httpx 接入层
│   │   ├── models.go         #   GORM 模型（sys_tenant/sys_mine/sys_user/...）
│   │   ├── db.go             #   连接 + 迁移 + 种子数据
│   │   ├── repo.go           #   认证仓储（用户/角色/权限查询）
│   │   ├── password.go       #   argon2id 哈希与校验
│   │   ├── auth.go           #   认证服务（登录/校验/权限判定）
│   │   └── httpx/            #   路由/中间件/handler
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

## 数据库配置

后端启动时自动连接 PostgreSQL 并执行迁移 + 写入种子数据（幂等，可重复启动）。

| 项 | 默认值 | 覆盖方式 |
|---|---|---|
| 连接串 | `postgres://postgres:123456@localhost:5432/webmine?sslmode=disable` | 环境变量 `DATABASE_URL` |
| JWT 密钥 | `webmine-dev-secret` | 环境变量 `JWT_SECRET` |
| 迁移目录 | `./migrations` | 环境变量 `MIGRATIONS_DIR` |

首次启动需确保 `webmine` 数据库已创建（`CREATE DATABASE webmine;`），表结构与种子数据由程序自动完成。

## 快速开始

```bash
# 后端（默认 :8080，自动连库 + 迁移 + 种子）
go build -o webmine-api.exe ./cmd/webmine-api
./webmine-api.exe

# 前端（开发模式 :5219，代理 /api → 8080）
cd web && npm install && npm run dev

# 前端（生产构建，产出 web/dist 由 Go 直供）
cd web && npm run build

# 前端测试（vitest，22 例）
cd web && npm test
```

演示账号：`demo` / `123456`（内置 R-ADMIN 角色，21 条权限码）

## 已实现的契约（对齐设计说明书）

- 统一响应包络：成功 `{data, meta}`（无 code:0），失败 `{error:{code,message,detail,traceId}}`
- 5 位错误码分 9 段（10xxx~90xxx），HTTP 状态码由码段决定
- 双 token（Access 30min + Refresh 7day），JWT 载荷含 token_version（tv）
- 三段式权限码 `module:resource:action`，登录时经 user_role → role_permission 展开
- 密码 argon2id 哈希，连续失败 5 次锁定 10 分钟
- 多矿山隔离：X-Mine-Id 缺失返回 20011 + 403
- 模块化单体：handler → service → repo 单向依赖，接口定义在模块根包
- 基础表结构：sys_tenant / sys_mine / sys_user / sys_role / sys_user_role / sys_role_permission / sys_mine_member

## 待办（按设计说明书阶段推进）

- M0：接入 PostGIS/SFCGAL 扩展，补全 0002~0009 迁移（剩余 73 张表）
- M1：项目与坐标系数据层
- M2：地质数据 + 任务中心 + 数据版本审计
- M3~M6：储量、表面、测量、出图
