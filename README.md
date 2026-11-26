# webMine 矿业工程软件

基于《webMine 系统概要设计说明书》搭建的新系统代码仓库。已完成 M0 全部四批：数据骨架（80+ 表 / 迁移 / 种子）→ 任务中心 → 文件存储 → 前端 49 路由与 CI，另含登录鉴权链路、门户导航与端到端验证。

## 技术栈

| 层 | 技术 | 说明 |
|---|---|---|
| 后端 | Go 1.22 + Gin v1.10 + JWT | 模块化单体，单向依赖 |
| 数据 | PostgreSQL 16 + PostGIS 3.6 + GORM v2 | 2D 算量（M0~M4）走 `ST_*`；三维实体体积/布尔（M5-4 起）走 `CG_*`（需 `postgis_sfcgal`） |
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
│   ├── reserve/              # M3 圈矿与储量（主线1：指标方案/圈矿/矿段）
│   ├── surface/              # M4 表面模型与算量（接口占位）
│   ├── survey/               # M5 地下测量（接口占位）
│   └── output/               # M6 报表出图（接口占位）
├── pkg/
│   ├── geom/                 # 几何编解码（算法下沉 DB，不做算法）
│   └── calc/                 # 几何口径纯计算（不连库）
└── web/                      # 前端（Vite + Vue 3 + 组件库）
    └── src/
        ├── ui/               # 26 组 UI 组件（迁移自 @mo/components）
        ├── layouts/          # 布局层（BasicLayout / PageSection / MainLayout）
        ├── pages/            # 登录 / 门户 / 任务中心 / 骨架页（A~E 五型）/ 错误页
        ├── router/           # 路由单一数据源（49 条）+ 守卫三步 + 对账单测
        ├── stores/           # 会话（双 Token / 权限）与主题
        ├── config/           # 侧边栏菜单（从路由派生）、门户内容配置
        ├── lib/              # cn 工具 + 门户展示纯函数
        └── api/              # 请求层 + 业务 API
```

## 配置（2.7.3 配置中心化）

配置三层叠加，**代码内无任何默认密钥与连接串**：

```
内置默认值 → config.yaml → config.prod.yaml → WEBMINE_* 环境变量（优先级最高）
```

| 项 | 说明 |
|---|---|
| 样例 | `config.example.yaml`（45 键，逐键带注释） |
| 本地 | `cp config.example.yaml config.yaml`，填 `db.dsn` 与 `auth.secret`（≥32 字符） |
| 生产 | `config.prod.yaml`，密钥建议用 `WEBMINE_AUTH_SECRET` 注入 |
| 环境变量 | `db.rlsEnabled` → `WEBMINE_DB_RLS_ENABLED`；`server.maxBodyMB` → `WEBMINE_SERVER_MAX_BODY_MB` |
| 启动校验 | `auth.secret`（≥32）、`db.dsn`（postgres:// 前缀）、`storage.localRoot`、TTL、目录重叠等 20+ 项；任一不过直接拒绝启动并列出全部问题 |

`config.yaml` / `config.prod.yaml` 已在 `.gitignore` 中，只提交 `config.example.yaml`。

## 数据库与迁移（golang-migrate）

迁移文件：`migrations/NNNN_name.up.sql` + 同名 `.down.sql`；一个文件一个事务，**文件内不写 BEGIN/COMMIT**。
文件划分与《系统概要设计说明书》第 5 章一一对应，**表结构以迁移为唯一事实来源**：

| 版本 | 文件 | 内容 | 表数 |
|---|---|---|---|
| 0001 | `0001_platform` | 平台与全局（含 PostGIS/btree_gist 扩展、审计分区表与当季分区） | 15 |
| 0002 | `0002_project` | 项目与坐标系 + 回补 `sys_mine` 三个外键 | 9 |
| 0003 | `0003_geo` | 地质数据（样品区间用 `numrange` + EXCLUDE 防重叠） | 18 |
| 0004 | `0004_reserve` | 圈矿与储量（`ck_blockcalc_pairing` 锁死面积×厚度配对） | 16 |
| 0005 | `0005_surface` | 表面模型与算量 | 7 |
| 0006 | `0006_survey` | 地下测量 | 11 |
| 0007 | `0007_output` | 报表与出图 | 4 |
| 0008 | `0008_indexes` | 补充索引、分区/清理函数、4 视图 + 2 物化视图 | — |
| 0009 | `0009_seed` | 六角色 / 514 条权限码 / 字典 / 系统参数 | — |
| 0010 | `0010_m1_seed` | M1 种子（坐标系/高程基准/图层/单位方案） | — |
| 0011 | `0011_geo_topgrade_fixed` | 放开 `ck_top_method`，补 `fixed`（固定阈值法） | — |
| 0012 | `0012_res_segment_overlap_valid` | 矿段排他约束改为只约束 `status='valid'`（历史段不挡重新圈矿） | — |
| 0013–0022 | `migrations/` 目录 | M3 后段与 M4 增量：计算链公式/断面细分/两法对比版本/储量权限/跳段/岩性导入/测量来源/点集 CSV/块段底板/土方平衡元数据 | — |
| 0023 | `0023_survey_sfcgal` | 启用 `postgis_sfcgal`（M5-4 的 `CG_Volume`/`CG_3DUnion` 依赖；此前只有 0001 的 `postgis`，2D 算量用不上所以一直没暴露） | — |

合计 **80 张业务表**，与设计 4.2 表清单逐条对齐（脚本对账通过）。

```bash
webmine-cli migrate up          # 执行全部未应用迁移
webmine-cli migrate version     # 查看版本与 dirty
webmine-cli migrate down 9      # 回滚（数字为步数）
webmine-cli migrate force 1     # 人工修复 dirty 后强制置版本
webmine-cli seed                # 幂等写入环境数据（租户/示范矿山/管理员账号/授权）
webmine-cli doctor              # 启动前自检：配置→连通→版本→种子
```

**静态种子与运行种子的分工**（别混）：

| 类型 | 载体 | 内容 | 何时变 |
|---|---|---|---|
| 静态种子 | 迁移 `0009_seed` | 六个内置角色、514 条权限码、字典、系统参数、每矿模板字典 | 随版本发布 |
| 运行种子 | `webmine-cli seed` | 租户、示范矿山、管理员账号（`admin` / `Admin@123456`）、角色绑定、矿山授权 | 每个环境一次 |

管理员密码用 `WEBMINE_SEED_USER` / `WEBMINE_SEED_PASSWORD` 覆盖，**首次部署务必换掉默认值**。

**服务启动不迁移、不写种子**，只校验 `schema_version ≥ RequiredSchemaVersion`（`internal/platform/migrate.go`，当前 10）。
每新增一个 up 文件必须同步 +1，否则老库会被新代码带着跑。

## 认证与令牌（10.4.1）

| 接口 | 说明 |
|---|---|
| `POST /api/v1/auth/login` | 发放 access(30m) + refresh(7d)，refresh 的 jti 落 `sys_user.refresh_jti` |
| `POST /api/v1/auth/refresh` | 轮换刷新：换发新的一对，**旧 refresh 立即作废**（单次使用 + 单端登录） |
| `POST /api/v1/auth/logout` | 作废 refresh（access 按 exp 自然过期） |
| `POST /api/v1/auth/change-password` | 改密后 `token_version` 自增 + `password_changed_at` 落库，所有旧 token 立即失效 |
| `GET /api/v1/auth/me` | 当前用户与权限码 |
| `GET /api/v1/auth/mines` | 已授权矿山列表（矿山切换器） |

失效语义（前端按码分流）：

| 场景 | 返回 | 前端行为 |
|---|---|---|
| access 过期 | `20002` + 401 | 静默刷新一次并重放原请求 |
| tv 不一致 / refresh 已用 / 改密后 / 类型不匹配 | `20003` + 401 | 清凭证 → 回登录态 |
| 账号停用 | `20001` + 401 | 同上 |
| 未带凭证 | `20001` + 401 | 同上 |

- access token **只存内存**，不落 localStorage；refresh 存 localStorage（降低 XSS 影响面）。
- 刷新单飞：并发 401 共用同一次刷新，避免多标签页互相踢下线。
- 密码策略（改密时生效）：≥10 位、含字母与数字、不得与账号名相同。

## 前端路由与导航（M0-d）

**布局**：`BasicLayout` 提供展开 240px / 折叠 64px / 窄屏抽屉三态；`MainLayout` 注入 Logo、公司卡、主题切换、用户菜单与退出。折叠状态不落库，刷新回到展开态。

**路由单一数据源**：`web/src/router/routes.ts` 里的 `appRoutes` 就是设计 3.1.1 的 49 条路由，路径、页面编号（PG-xx）、所属里程碑、骨架类型、权限码全部在这一个数组里。侧边栏菜单、门户入口、路由记录都从它派生，改一处三处跟随——避免「菜单改了路由没改」的老毛病。

| 里程碑 | 页面数 | 路由前缀 |
|---|---|---|
| M0 工作台 | 2 | `/`、`/tasks` |
| M1 项目与坐标系 | 6 | `/projects/**`、`/settings/{crs,datum,layers,units}` |
| M2 地质数据 | 13 | `/geo/**` |
| M3 圈矿与储量 | 10 | `/reserve/**` |
| M4 表面模型 | 6 | `/surface/**` |
| M5 井下测量 | 5 | `/survey/**` |
| M6 成图出表 | 4 | `/drawing/**`、`/output/**` |
| M7 系统管理 | 3 | `/settings/{users,audit}`、`/login` |

- **骨架五型**：A 列表 / B 详情 / C 画布工作台 / D 向导表单 / E 报表。**已实现的真实页面：登录、工作台（PG-02）、任务中心（PG-03）**；其余 46 条落到 `SkeletonPage.vue`，按 `meta.skeleton` 渲染对应版式，页面顶部标出 PG 编号、骨架类型与所属里程碑；业务模块接入时只换 `toRouteRecords` 的 `implemented` 映射，path 与权限码不动。

### 任务中心（PG-03）

后端能力在 M0-b 已落地，界面在 M0-d 补齐：

- 列表分页 + 状态筛选（全部 / 执行中 / 排队中 / 已完成 / 失败 / 已死亡 / 已取消）；
- **有未终结任务时每 2 秒批量拉一次**（`GET /tasks?ids=1,2,3`，一次请求覆盖多条），全部终结立刻停表，不让后台页面常驻打接口；
- 取消（协作式：`queued` 直接取消，`running` 仅 `cancelSafe` 的任务给按钮）、重试（`failed` / `dead` 生成新任务，原任务留作历史）；
- 详情弹窗展示分步事件流（按 `seq` 增量拉取）、尝试次数、已用时与剩余估算；
- 演示入口：`演示任务`（30 s，跑完即成功）/ `必失败任务`（跑到 60% 抛错，用来演示失败 → 重试 → 死信）。走 `POST /demo/tasks`，**仅 dev 环境注册**，生产返回 404 时按钮给出人话提示。

⚠ **权限分层**：进页面只需 `platform:task:read`（六个内置角色都有），但取消/重试/演示接口挂的是 `platform:task:update`——0009 种子把 P 包 C 档只授给了系统管理员（R-ADM）。因此非管理员进来看到的是**只读**界面（右上角有「只读」徽章），按钮直接隐藏而不是点了报 403。
- **守卫三步**：① 恢复会话（只跑一次）→ ② 登录态（未登录跳登录并带回跳地址；已登录访问登录页回工作台）→ ③ 权限码（不匹配去 `/403`，**不踢回登录页**——避免用户以为自己掉线）。
- **权限码偏差**：设计表 #45/#47 写的 `output:drawing:export`、`output:report:export` 在 0009 种子里不存在（只有 `:run` 这一档），`permissionAliases` 把两处映射到实际码，等设计侧补码后改一处即可。
- **已下线的幽灵入口**：早先手写的 `monitor:view` / `project:read` / `geo:read` / `res:read` 四个权限码与 `/monitor`、`/system/users`、`/reserve` 三个 path 都不在后端权限集与 49 条清单里（点进去必然 404 或菜单永远不显示），M0-d 一并清掉。
- **会话**：刷新页面先按 localStorage 缓存渲染，再用 `/auth/me` 校准权限；网络异常保留登录态，只有 401 才回登录页。凭证彻底失效时请求层广播 `webmine:unauthorized`，由 `App.vue` 统一提示并跳登录。

## CI 与自检（M0-d）

四道闸，本地一条命令全跑：

```powershell
powershell -ExecutionPolicy Bypass -File scripts\ci-check.ps1
```

| 闸 | 位置 | 卡什么 | 本地可跑 |
|---|---|---|---|
| 分层依赖（判据⑤） | `internal/arch` + `go test` | `pkg ← kernel ← platform ← 模块 ← cmd` 单向依赖；模块之间不得直连 | ✅ |
| Go 静态检查 | `.golangci.yml`（golangci-lint v1.62.2）+ `go vet` | depguard 等 | 需装 golangci-lint（未装则跳过并提示） |
| 迁移 up/down（判据①） | `internal/platform/migrate_integration_test.go` | 真实 PG 上 up → 幂等 → down → 重跑 | 需 `WEBMINE_TEST_DSN`（库名必须含 `test`） |
| 前端 | `web/eslint.config.js` + vitest + vite build | 57 例单测（含 49 路由对账、守卫三步）、ESLint、生产构建 | ✅ |

三处设计取舍（都是有意的）：

1. **分层校验用 Go 测试而不是只靠 depguard**：golangci-lint 没装就完全静默，判据⑤等于没落地；`go test ./internal/arch` 是工具链自带能力，任何能编译的环境都拦得住。`.golangci.yml` 里留了一份等价 depguard 作为第二道闸，两边规则要同步改。反向用例见 `TestScanDetectsInjectedViolation`——专门证明「0 条越界」不是解析器没读到文件造成的假绿灯。
2. **迁移集成测试用环境变量门控，不引 testcontainers-go**：本机 Docker 不可用（`dockerDesktopLinuxEngine` 管道不存在），硬依赖容器会让 `go test ./...` 直接红；CI 里 postgres service 已经提供真实 PG，再套一层容器只是多一层代理。断言的实质（对真实 PG 跑 up/down）不变。
3. **ESLint 只开 `vue/flat-essential`**：recommended 里大量格式类规则与 Tailwind 长 class 字符串天然打架，会淹没真问题。格式交给编辑器，CI 只拦会出 bug 的。




## 快速开始

> **数据库前置：PostgreSQL 16 必须带 PostGIS 与 SFCGAL 两个扩展组件。**
>
> | 扩展 | 谁需要 | 缺了会怎样 |
> |---|---|---|
> | `postgis` | M0 起所有几何算量 | 迁移 0001 就失败 |
> | `postgis_sfcgal` | M5-4 起巷道实体体积/布尔并集 | 迁移 0023 失败 → 服务强校验不通过，**启动即退出，只在 `webmine.err.log` 留一行** |
>
> Windows 用 StackBuilder 装 PostgreSQL 时，"Spatial Extensions → PostGIS"里的 **SFCGAL** 是独立勾选项，
> 默认不一定选中；Linux 走 `postgresql-16-postgis-3-sfcgal` 包。
>
> 装完自检（两条都要有输出，第二条要返回 `postgis_sfcgal`）：
>
> ```bash
> psql -U postgres -d webmine -c "select extname, extversion from pg_extension where extname like 'postgis%';"
> psql -U postgres -d webmine -c "select count(*) from pg_proc where proname='cg_volume';"   -- 期望 1
> ```

```bash
# 0. 配置（首次）
cp config.example.yaml config.yaml    # 填 db.dsn / auth.secret

# 1. 建库（只需一次）
psql -U postgres -c "CREATE DATABASE webmine;"

# 2. 迁移 + 种子 + 自检
go build -o webmine-cli.exe ./cmd/webmine-cli
./webmine-cli.exe migrate up
./webmine-cli.exe seed
./webmine-cli.exe doctor

# 3. 后端（默认 :8080，直供静态资源 + /api/v1）
go build -o webmine-api.exe ./cmd/webmine-api
./webmine-api.exe

# 4. 前端（开发模式 :5219，代理 /api → 8080）
cd web && npm install && npm run dev

# 5. 前端（生产构建，产出 web/dist 由 Go 直供）
cd web && npm run build

# 前端 lint / 单测（217 例：49 路由对账 + 守卫三步 + 各页面 + 纯函数）
cd web && npm run lint && npm run test

# 全量自检（后端编译 / vet / 单测 / 分层校验 + 前端 lint / 单测 / 构建）
powershell -ExecutionPolicy Bypass -File scripts\ci-check.ps1
```

演示账号：`demo` / `123456`（内置 R-ADMIN 角色，演示矿山授权 mine_id=1）

## 已实现的契约（对齐设计说明书）

- 统一响应包络：成功 `{data, meta}`（无 code:0），失败 `{error:{code,message,detail,traceId}}`
- 5 位错误码分 9 段（10xxx~90xxx），HTTP 状态码由码段决定
- 双 token 有状态化：Access 30min（无状态）+ Refresh 7d（jti 落库，刷新即轮换、单端登录、登出/改密即失效）
- JWT 载荷含 sub（用户 ID）/ tid / tv / typ / jti；access 与 refresh 不可互换；显式锁 HS256
- 三条失效规则全部落地：exp 过期 20002、tv 不一致 20003、iat < password_changed_at 20003
- 改密接口 + 密码策略（≥10 位、字母+数字、非纯数字、不等于账号名）
- 前端 401 静默刷新（单飞）+ 重放一次；凭证失效广播 `webmine:unauthorized`
- 三段式权限码 `module:resource:action`，登录时经 user_role → role_permission 展开；进程内缓存 60s
- 多矿山隔离双闸：`RequireMine` 校验 `sys_mine_member` 授权 + `scope.Scope()` 强制注入 `mine_id`（ctx 缺失即 panic→500）
- 权限码中间件 `RequirePerm("geo:hole:read")`，服务端以 DB 展开结果为准
- 密码哈希 + 连续失败 5 次锁定 10 分钟（阈值/时长走配置，文案动态渲染）
- 配置中心化 + 启动强校验（20+ 项），代码内无默认密钥/连接串
- 迁移由 golang-migrate 管理（版本表 / dirty 检测 / up-down / 启动版本自检）
- 模块化单体：handler → service → repo 单向依赖，接口定义在模块根包
- 基础表结构：sys_tenant / sys_mine / sys_user / sys_role / sys_user_role / sys_role_permission / sys_mine_member
- 任务中心：提交与业务同事务、幂等键 sha1(canonical_json)、`FOR UPDATE SKIP LOCKED` 抢占、同矿同类并发上限 2（advisory lock 串行化，堵 TOCTOU）、1s/5s/30s 指数退避、超 3 次进 dead、协作式取消、崩溃后回落 queued 续跑
- 文件存储：`storage.Store` 抽象（local/minio）、三段式分片上传、同矿 sha256 去重 + 引用计数、扩展名 + 魔数双校验、HMAC 签名下载链接（TTL ≤ 600 s）、下载写 `sys_audit_log`、过期会话与产物每小时清理
- 前端 49 条路由（设计 3.1.1 逐条落地）+ 守卫三步 + 骨架五型，路由/菜单/门户入口同源派生
- 任务中心界面（PG-03）：分页/筛选、2 秒批量轮询（终结即停表）、协作式取消、失败重试、事件流详情、按权限降级只读
- 分层依赖由 `internal/arch` 强校验（判据⑤），`pkg ← kernel ← platform ← 模块 ← cmd` 单向，模块间不得直连
- 迁移 up/down 由集成测试覆盖（判据①），CI 四道闸：分层校验 / golangci-lint / 迁移集成 / 前端 lint+单测+构建

## 圈矿与储量（M3 主线1）

覆盖 F-C01~F-C06 / API-097~104 / PG-40~42：工业指标方案、品位/岩性/组合圈定、矿段合并·拆分·改边界、矿段理由链。

**分层与边界**：`reserve` 按 model → repo → service → http 四层落地。它需要读 `geo_hole / geo_sample / geo_sample_grade / geo_dataset_version`，但架构校验禁止业务模块互相 import，所以：

- 只读能力用**原生 SQL**直查 geo 表，绝不写入（写 geo 表的永远是 M2）；
- 需要 geo 侧能力（manifest 哈希）时走 `ManifestGuard` 端口，由 `cmd/webmine-api` 注入 `geoManifestGuard` 适配器。

**ALG-08 六步不可换序**（`pkg/calc/delineate.go`，纯函数、可单测）：单样分类 → 粗合并 → 夹石判定 → 品位校验 → 厚度校验（含米百分值救回、一次合并）→ 落库。核心难点是「尾端夹石暂并入后按品位回退」：ALG-08 算例里尾端夹石正好 1.0 m（等于允许值），若只判长度就并入，段品位会从 2.2955 掉到 1.9259（< 工业品位 2.0），整段报废或品位错报。

**与设计的两处刻意偏差**（代码注释里都有说明）：

| 设计 | 实际 | 原因 |
|---|---|---|
| `POST /reserve/segments/actions/merge`（API-102） | `POST /reserve/segments/{id}/actions/merge` | Gin 路由树同一位置不允许静态段与 `:id` 通配段共存（注册即 panic），merge 与 split 形状对齐，语义不变 |
| 只有 `POST /cutoff-schemes/{id}/preview`（API-099） | 另补 `POST /cutoff-schemes/preview` | SF-12 是「录指标 → 预演 → 满意再保存」；只能对已保存方案预演的话，每试一组指标就留一个废方案 |

**迁移 0012**（`0012_res_segment_overlap_valid` 口径修正，`RequiredSchemaVersion` 10→11→12）：0004 的 `ex_res_segment_overlap` 是无条件排他约束，把 `superseded` 历史段也算进去，导致「同方案同孔重新圈矿」必然 23P01、手工改边界被历史段挡住——功能实际不可用。改成**部分排他约束** `WHERE (status = 'valid' AND deleted_at IS NULL)`：PostgreSQL 的 EXCLUDE 支持 WHERE 谓词，语义正是「只对有效行互斥」。回退脚本会因存量重叠数据失败，这是有意的（不把历史数据判成脏数据）。

**落库顺序的两个坑**（集成测试抓出来的）：合并/拆分必须先「把原段置 superseded」再插新段，否则新区间与原段重叠直接 23P01；矿段编号 `uq_res_segment_no` 是 `(project_id, segment_no)` 且不看 status，重新圈定同位置会撞号，故第二次起加 `-2/-3` 后缀（历史段保留原号）。

**空集合一律回 `[]`，不许回 `null`**（`internal/reserve/nonnull.go`）：GORM 的 `Scan/Find` 命中零行时目标切片保持 `nil`，`encoding/json` 再把它序列化成 `null`；前端 `items.filter(...)` 随即抛 `Cannot read properties of null (reading 'filter')`，整页白屏——而「还没圈矿」恰恰是最常见的状态。契约钉在 repo 返回口（`nonNil`），`Page.items` / `CutoffSchemeView.items` / `SegmentDetail.evidence` / `PreviewResult.perHole|warnings` 全覆盖；前端 `api/reserve.ts` 的 `listOr` 与 `lib/reserve.ts` 的 `asList` 再兜一层，防旧版后端把页面炸掉。

**错误码**：50020 指标组合非法（409）/ 50021 圈不出矿段（结果 0 段，非错误）/ 50023 矿段区间冲突（409）/ 50024 几何参数非法（400）/ 50009 计算输入已变更（manifest 哈希不一致）。

| 覆盖面 | 用例 | 说明 |
|---|---|---|
| ALG-08 纯算法 | `pkg/calc/delineate_test.go`（14 例） | 设计算例逐项对账 + 夹石/厚度/岩性/exclude 边界 + 3 秒超时防死循环 |
| 输入校验 | `internal/reserve/validate_test.go` | 50020/50024/10001 逐条 + `ThicknessFactor` 极限 + 编号避让 |
| 路由与权限 | `internal/reserve/http_test.go` | 10 条路由与设计对账 + 权限码在 0009 种子里真的存在 |
| 全链路（DSN 门控） | `internal/reserve/integration_test.go` | 方案 → 预演 → 圈矿 → 覆盖策略 → 拆分/合并/改边界 → 重叠/乐观锁 → 零行必回 `[]` |
| 空集合契约 | `internal/reserve/nonnull_test.go` | `nonNil` + `Page.items` / `evidence` / `perHole` / `warnings` 的 JSON 形状 |
| 前端 | `web/src/lib/reserve.test.ts`、`web/src/pages/GeoSegmentsPage.test.ts` | 标签/错误码提示/加权汇总/指标自检/合并前置判定/`null` 列表不崩 |

## 块段（M3 主线2）

覆盖 F-C07~F-C12 / API-105~109 / PG-43~45：手工块段划分与覆盖校验、块段计算（ALG-10 三厚度与投影面积配对、ALG-15 储量汇总）、块段合并·分解、块段报告（含计算链快照）。

**分层与边界**：`reserve` 内继续 model → repo → service → http 四层，新增 `block_model.go / block_repo.go / block_validate.go / block_service.go / block_calc_service.go / block_http.go`；纯算法抽到 `pkg/calc/block.go`（ALG-10 + ALG-15）与 `pkg/calc/thickness.go`（BR-20 换算），全部纯函数、可单测。

**PostGIS 只用在一个地方**：几何只在 repo 层出现——写 `ST_GeomFromText(?, 0)`、读 `ST_AsText(boundary) AS boundary_wkt`、面积 `ST_Area` 现算、合法性 `ST_IsValid`、切分 `ST_Split + ST_Dump`、合并 `ST_Union`。重叠判定必须是 `ST_Intersects + ST_Area(ST_Intersection) > 1e-6`，**不能只用 `&&`**：相邻块段的包围盒天然相交，用 bbox 会把所有邻居都报成重叠。

**ALG-10 三对配对必须同体积**（`(A_h, Tv)`、`(A_v, Th)`、`(A_t, Tm)`，相对误差 ≤ 1e-9）：`Tv = Tm/cosα`、`Th = Tm/sinα`、`A_t = A_h/cosα`、`A_v = A_t·sinα`。设计算例（α=30°、A_h=14433.757、Tm=8）在 `pkg/calc/block_test.go` 里逐项对账：Tv 9.237604、Th 16.0、A_t 14433.757…、A_v 7216.878、V 115470.0538、吨位 311191.7951。

**ALG-10 约束 C5（吨位用未舍入体积）**：`volume` 落库是 `numeric(20,6)`，若先舍入再乘体重，每块差 0.01 t，2 万块汇总差 200 t，两法对比时会被误判成"算法差异"。所以 `CalcBlockGeom` 返回的 `Volume/Tonnage` 全精度，落库时才 `round6`。

**ALG-15 汇总三条硬规矩**：只统计 `is_valid`；外推块段单列不进主表；平均品位按 **Σ(Qᵢ·Cᵢ)/ΣQᵢ** 加权（不是 `Σgᵢ/n`），并被 `checkSummary` 用 `Σ分类别 = 总量`（1e-9）兜住。

**刻意划的边界**：`tin`（三角网块段，依赖 M4 曲面）与 `auto_line`（按勘探线自动划分，依赖勘探线剖分）**明确拒绝**并给出替代做法，不写"按钮点得下去但算不准"的假实现。

**与设计的四处偏差**（代码注释里都有说明）：

| 设计 | 实际 | 原因 |
|---|---|---|
| API-105/106 返回 202 + taskId | 200/201 同步返回完整结果（任务记录照样登记） | 划分与计算都是毫秒级纯运算，让前端轮询一个已经完成的任务只会多一跳 |
| F-C11 合并/分解没有 API 行 | 补 `POST /reserve/blocks/merge`、`POST /reserve/blocks/split` | 设计给了功能与页面却漏了接口；块段 id 放 body 不放路径，因为 `/reserve/blocks` 下已挂静态段 `divide`/`calc`，再挂 `:id` 通配段 gin 注册即 panic（矿段那边踩过） |
| PG-45 缺"选历史结果"接口 | 补 `GET /reserve/calc-chains`（摘要列表，非快照全文） | 报告页要能挑一条链，否则只能看最新一次 |
| `ck_chain_formula` 只放行棱柱五分支 | 迁移 0013 加进 `A_h*Tv`/`A_v*Th`/`A_t*Tm` | 0004 的白名单是 ALG-13 断面法的公式枚举，块段法的"面积×配套厚度"不在内，不放开就整条链插不进去（23514） |

**迁移 0013**（`0013_res_chain_formula_block`，`RequiredSchemaVersion` 12→13）：只放宽 CHECK、不移除任何既有取值，存量断面法数据不受影响，回退脚本会因已存在块段法链而失败——这是有意的。

**两个只有集成测试才抓得出来的真 bug**（已修）：

1. **重叠检查在事务里看不见自己**：`Divide` 在事务内插入块段后调 `BlockOverlapWithin/With`，而这两个 repo 方法用的是 `r.db`（另一条连接），看不到未提交的行 → 批内重叠**永远检不出来**，重叠块段顺利入库、储量被算两遍而报表毫无异常。修法是把 `tx` 传进 repo，两条检查都走事务。
2. **平均品位差一个换算系数**：`AvgGrade = 金属量/吨位` 算出来是「金属量单位/矿石量单位」（kg/t），不是品位单位（g/t）。系数 0.001 时 3.5 g/t 会显示成 0.0035——数字看着像"矿贫化了 1000 倍"，却不会报任何错。改用 Σ(Qᵢ·Cᵢ)/ΣQᵢ 后既免除对系数的依赖，也保证换品位单位时结果单位跟着换。

**错误码**：50022 面积与厚度不配套（400）/ 50031 计算链不可用即缺单位方案或系数（409，处置动作是"去补配置"而不是"改参数"）/ 50032 汇总自检未通过（500，明确告知不要引用结果）/ 50033 缺储量类别（400）。

| 覆盖面 | 用例 | 说明 |
|---|---|---|
| ALG-10 / ALG-15 纯算法 | `pkg/calc/block_test.go`（14 例） | 设计算例逐项对账 + 三对体积一致性（1000 组随机）+ 未舍入吨位 + 配对表 6 合法/5 非法 + 加权品位非算术平均 + 方和根误差 + 分类别求和自检 |
| BR-20 厚度换算 | `pkg/calc/thickness_test.go`（3 例） | 45° 特例 + 8 个边界（0°/90°/NaN/Inf/负值/分母≈0） |
| 输入校验 | `internal/reserve/block_validate_test.go` | 划分/计算逐类拦截（含 tin/auto_line 明确拒绝）+ WKT 六位小数 + 块段号避让 + 坐标文本解析 + 错误码状态映射 |
| 路由与权限 | `internal/reserve/block_http_test.go` + `http_test.go` | 18 条路由对账 + `res:block:run/read` 在 0009 种子可展开 + 通配段冲突护栏 |
| 全链路（DSN 门控） | `internal/reserve/block_integration_test.go`（6 例） | 划分→面积现算→覆盖校验→重叠拦截（批内 + 与已有）→计算（三厚度/体积/吨位/金属量逐项对账）→链快照→合并/分解→面积守恒→空集合回 `[]` |
| 前端 | `web/src/lib/reserve.test.ts`、`web/src/pages/ReserveBlocksDividePage.test.ts` | 块段标签/体积公式注解/口径配对自检/坐标解析定位到行/覆盖结论文案/错误码提示/页脚累加/提交按钮联动 |

## 断面法（M3 主线3）

覆盖 F-C13~F-C17 / API-110~118 / PG-46~49：断面系列创建与切制、断面轮廓编辑（含夹石扣减）、尖灭与外推登记、断面法计算（ALG-12 五分支）、两法对比（ALG-14 四同校验 + 差异率）。

**分层与边界**：继续 model → repo → service → http 四层，新增 `section_model.go / section_repo.go / section_validate.go / section_service.go（切制与编辑）/ section_calc_service.go（计算与对比）/ section_http.go`；纯算法抽到 `pkg/calc/section.go`（ALG-11 面积 + ALG-12 五分支 + `DerivePinchoutType`）、`pkg/calc/prism.go`（ALG-13 棱柱五分支 + 手性修正）、`pkg/calc/compare.go`（ALG-14）。全部纯函数、零数据库依赖，`reserve` 不 import `pkg/calc` 的兄弟模块，`pkg/calc` 也不反查任何业务包。

**PostGIS 依旧只出现在 repo 层**：切制用 `ST_GeomFromText(?, 0)` 写位置线（z 恒 0，因为断面是平面而不是三维折线）、读回 `ST_AsText` 交 service 转 WKT；面积 `ST_Area` 与 Shoelace 双向交叉校验；`ST_IsValid` 拦自交；闭合判定用 `ST_NPoints(geom) >= 4`——**不能用 `ST_IsClosed`**，那个函数只对 LineString 有效，对 Polygon 恒返回 false，会把所有正常轮廓都判成"未闭合"。系列范围取 `ST_Extent`（块段优先、无块段时回退钻孔），半长 `halfSpanAlong × 1.1` 且下限 10 m，避免单钻孔时切出一堆零长断面。

**ALG-11 面积必须两条路对账**：`ST_Area` 是 PostGIS 的投影面积，Shoelace 是 `pkg/calc` 里的鞋带公式，两者差 > 1e-4 就报 50007。这条约束的意义不是"防浮点误差"，而是防**坐标系单位错**：如果轮廓按经纬度存进来，`ST_Area` 会给出一个 1e-10 量级的数，鞋带公式也一样小，两者反而"一致"——所以同时要求面积 > 0 且夹石 < 矿体。净面积 = 矿体 − 夹石，负数直接 50007。

**ALG-12 的五分支与优先级**（`pkg/calc/section.go`，顺序不能换）：

| 条件 | 分支 | 公式 | 说明 |
|---|---|---|---|
| S₁ ≤ 0 且 S₂ ≤ 0 | 跳过 | — | 两端都无矿，不进明细也不进分母 |
| 仅一端 ≤ 0 | 尖灭 | 锥形 `S·L/3` / 楔形 `S·L/2` | **默认锥形**（= `frustum(S,0,L)`，低估侧）；改楔形要人工指定 + 理由 ≥10 字（50026） |
| γ > 5° | 分段梯形 | `Σ(S₁ᵢ+S₂ᵢ)/2·Lᵢ` | **不平行优先于面积比**：断面不平行时面积比没有几何意义 |
| ratio ≤ 1.4 | 梯形 | `L(S₁+S₂)/2` | 面积接近时梯形与截锥差 < 1% |
| 其余 | 截锥 | `(L/3)(S₁+S₂+√(S₁S₂))` | 面积比大时必须用截锥，否则系统性高估 |

**`derive_pinchout_type` 的口径**：尖灭端断面**存在且轮廓已实测**（`trace_is_measured`）→ 楔形（矿体尖灭于一条线）；断面本身是外推出来的 → 锥形（尖灭于一点）。这个判断不靠人填，靠数据状态推——外推断面本来就没有实测轮廓。

**ALG-12 算例**（`pkg/calc/section_test.go` 逐项钉死）：S₁=1000、S₂=1600、L=50 → 梯形 65000.00 / 截锥 64415.184401（差 0.908%，正好是 1.4 面积比阈值的由来）；S₁=1000/S₂=1200 → 梯形 55000；楔形 S=1200、L=40 → 24000.00；锥形同参数 → 16000.00；分段梯形 γ=18° → 21750.00（拿首末面积硬套梯形只有 16250，少 25%）。

**`CalcSection` 对 γ>5° 缺分段是报错不退化**：宁可整批失败，也不悄悄退回梯形——那等于把一个 25% 的误差埋进计算书里。

**ALG-14 两法对比的两条硬规矩**：① **四同**（`dataset_version_id` / `cutoff_scheme_id` / `unit_factor_id` / `density_*`）任一不一致就 50030，并在 `detail.mismatchedFields` 里逐项列出「数据集版本不同：块段法 3 / 断面法 5」这种可读句子，不让人去猜；② 差异率分母**固定断面法**、保留符号（`(块段 − 断面)/断面`），正数=块段法偏大。分母若随大小浮动，同一个矿体两次对比会得到符号相反的结论。

**与设计/DDL 的五处冲突**（都写在代码注释里，不写"照设计做"但实际跑不通）：

| 设计 / DDL | 实际 | 原因 |
|---|---|---|
| `ck_chain_formula` 白名单不含 `subdivided` | 迁移 0014 放行 | ALG-12 的分段梯形是合法公式，不放行则 γ>5° 的断面整条链插不进去（23514） |
| 轮廓 `kind` 取 `hole` | 归一成 `outline` | 0004 的 `ck_polygon_kind` 只有 `outline`/`waste`；"矿体"与"钻孔圈定"在库里是同一类 |
| `cut_thickness numeric` 注释写 `≥ 0 默认 0` | 落 `DefaultCutThickness = 3.0` 且校验 `> 0` | 0 厚度切图等于一张纸，切出来的"断面"没有体积意义；3 m 是行业常规切图厚度 |
| `ck_compare_explained` 要求 `\|差异率\| > 5%` 必须 `is_explained`，且 `uq_res_compare(reserve_version_id)` 一个版本只允许一条对比 | API-117 改成**超差必须同一次提交带说明**，落库走 `ON CONFLICT DO UPDATE` | 设计是"先存草稿再补说明"，但 CHECK 不允许未解释的超差落库、唯一键也不允许插第二条草稿——只能要么同次带说明，要么这个功能永远 500 |
| `res_compare` **没有 version 列**，repo 原来写 `1 AS version` 硬造恒为 1 的假值 | 迁移 0015 补 `version integer NOT NULL DEFAULT 1`，`RequiredSchemaVersion` 15 | 假版本号让 API-118"看起来有乐观锁"，实际两人同时补说明会互相覆盖且都返回成功 |

**迁移 0014 / 0015**（`RequiredSchemaVersion` 13→14→15）：0014 只放宽 CHECK、不移除任何既有取值；0015 只加列 + 加 `ck_compare_version`，并把 `tonnage_diff_rate` 的列注释从「(断面−块段)/块段」改成 ALG-14 的「(块块−断面)/断面」——**只改注释、不动数据**，回退脚本会恢复原注释（即使与算法相反），因为回退要回到迁移前的字面状态。

**两个只有集成测试才抓得出来的真 bug**（已修）：

1. **`metal_diff_rate` 被当成 jsonb 列用**：`CompareUpsert` 给所有差异率参数套了 `?::jsonb`，而这一列是 `numeric(8,4)` → 首次对比就 `SQLSTATE 42804 字段 "metal_diff_rate" 的类型为 numeric，但表达式的类型为 jsonb`。全表只有 `tonnage_diff_rate` 和它两列是数值，其余"附加信息"确实是 jsonb，模板套用害的。改成 `?` 并传 `decodeFirstFloat`。
2. **`unclosedSections` 把"无矿断面"当成了"坏断面"**：零轮廓断面的 `is_closed` 在 `LEFT JOIN LATERAL` 里因 `closed_count > 0` 恒为 false，原实现一律塞进未闭合名单 → **任何带尖灭的系列都永远算不出来**，ALG-12 的锥形/楔形成了永不可达的死代码。改成 `if x.PolygonCount == 0 { continue }`：零轮廓是"该桩号无矿"，面积 0，走尖灭分支，不是坏数据。

**两条"当前产品流程碰不到"的分支**（写进测试文件头，算法正确性由 `pkg/calc/section_test.go` 单独钉死）：① 分段梯形——同一系列内共享 `azimuth`，相邻断面 γ 恒为 0，除非将来支持"逐断面独立方位"；② 楔形——保存轮廓时面积为 0 会被 50007 拦下，所以"实测到线尖灭"无法通过界面构造。两处都不写假界面，也不删算法。

**品位口径的缺口（如实记录，不插值）**：`res_section` 没有品位列，也没有"断面 × 矿段"交集表，所以 `section_avg` / `hole_weighted` 目前都回落到「矿段长度加权平均」，计算链 manifest 记 `gradeFallback=true`、`warnings` 明说，PG-48 用橙色标注。与其编一个插值品位，不如把回落事实写进报告依据页。

**错误码**：50004 轮廓点数不足（400）/ 50007 轮廓几何非法（自交、面积 0、夹石 ≥ 矿体）/ 50011 断面不足 2 条（400）/ 50012 差异说明字数不足或缺失（400）/ 50025 逐段累计与总量不一致（500，明确告知不要引用结果）/ 50026 公式覆盖理由不足 10 字（400）/ 50027 尖灭类型不可用 / 50028 外推参数非法 / 50029 断面结果引用关系不成立 / 50030 两法口径不一致（409，`mismatchedFields` 逐项列出）/ 40005 版本已变更。

| 覆盖面 | 用例 | 说明 |
|---|---|---|
| ALG-11 面积 | `pkg/calc/section_test.go` | 66 − 6 = 60 净面积 + 鞋带与解析值对账 + 夹石扣减为负的边界 |
| ALG-12 五分支 | `pkg/calc/section_test.go` | 五个分支逐项算例（含 0.908% 的面积比阈值由来）+ 优先级顺序（不平行压过面积比）+ γ>5° 缺分段报错不退化 |
| ALG-13 棱柱 | `pkg/calc/prism_test.go` | 五分支 + 手性修正（顶点顺时针/逆时针结果同号）+ 退化棱柱 |
| ALG-14 对比 | `pkg/calc/compare_test.go` | 四同校验逐字段报错文案 + 差异率分母固定断面法 + 符号保持 + 体重容差 |
| 输入校验 | `internal/reserve/section_validate_test.go` | 轮廓去重后 <3 / 面积 0 / 夹石 ≥ 矿体 / 非 auto 理由 <10 字 / 系列 <2 与 >500 条 / WKT 六位小数 |
| 路由与权限 | `internal/reserve/section_http_test.go` | 14 条路由与设计对账 + 4 处补齐路径有注释 + 权限码在 0009 种子可展开 |
| 全链路（DSN 门控） | `internal/reserve/section_integration_test.go`（7 例） | 切制 0~1500/50 → 31 条且相邻 `ST_Distance=50` → 面积 66−6=60 → 梯形/截锥/锥形三子例（Σ明细 = 总量、Σ用量 = 非跳过段数）→ 未闭合整批拒绝且库里 0 行结果 → 公式覆盖生效与 50026/50024 → 两法对比四同撞 50030 / 超差无说明 50012 / 幂等 compareId / 补说明与旧版本 40005 → 空集合回 `[]` |
| 前端 | `web/src/lib/reserve.test.ts`（56 例）、四个页面的渲染测试 | 断面条数估算（1e-9 容差）、净面积、坐标解析定位到行、差异率符号与说明、错误码 50004~50030 提示、公式分布文案 |

**前端四页面**（PG-46/47/48/49）：`ReserveSectionSeriesPage.vue` 用 `sectionCountOf` 实时显示"将切出 N 条"，并在 >500 条时提示"确认间距单位是不是米"（把 km 当 m 填会切出几万条）；`ReserveSectionEditPage.vue` 用 `netAreaOf` 现算净面积、`parsePolygonText` 做行号级坐标报错、`taperIssue` 强制"到线必须选尖灭对象"；`ReserveSectionCalcPage.vue` 非 auto 策略必填理由（<10 字拦在提交前），结果区把 `formulaUsageText` 的公式分布与 `gradeFallback` 橙色提示单列；`ReserveComparePage.vue` 在 50030 时把 `mismatchedFields` 逐项渲染成列表，超差未解释时给黄条 + "保存说明"按钮。

## 储量成果（M3 主线4）

覆盖 SF-18 / API-119~124 / PG-45：把计算结果汇总成**有审批痕迹的成果版本**——草稿 → 提交 → 审批（R-CHIEF 单级）→ 发布只读，附可导出判定与「草稿」水印。

**先说页码**：这一段的页面是 **PG-45**，不是 PG-50。`routes.ts` 里 PG-50 是 M4 的 `/surface/dtm`（DTM 列表）；M3（C 包）的功能编号到 F-C17、页面到 PG-49 就结束了。查任务时以 `docs/` 里的功能—页面表为准，别按"下一条主线从下一个编号开始"推。

**菜单名改了**：设计稿里 PG-45 叫「块段报告」，M3 主线4 之后这个页面上半段是成果版本、下半段才是块段结算表，沿用旧名会让人找不到成果版本在哪（实测反馈来的）。所以 `routes.ts` 的 `title` 改成「储量成果报告」，`path` / `pg` / `permission` 一律没动，设计稿的编号追溯不受影响。

**分层与边界**：继续 model → repo → service → http 四层，新增 `version_model.go（表映射 + 状态机白名单）/ version_repo.go（全部 SQL 与迁移）/ version_validate.go（入参校验 + 前置条件文案）/ version_service.go（编排）/ version_http.go（7 条路由：设计的 6 条 + 列表补齐 1 条）`。状态迁移的合法性是纯函数 `versionCanTransition`，可穷举单测。

**状态机与三条纪律**（设计 6.8.2 / 6.8.3）：

| 从 | 到 | 触发 |
|---|---|---|
| draft | submitted | 提交审批（API-121） |
| submitted | approved | 审批通过（API-122，R-CHIEF） |
| submitted | draft | 驳回，退回草稿并记意见 |
| approved | published | 发布，**同时置 `is_readonly=true`**（同事务） |
| approved | obsolete | 被新版本取代 |
| published | obsolete | 项目归档 |

1. **状态只能通过 `VersionTransition` 改**，业务层不出现 `UPDATE ... status`。副作用（发布时间、只读位、审批人）与迁移同一条 UPDATE。
2. **乐观迁移**：`WHERE id=? AND status=?`，影响 0 行即冲突。先在事务里 `FOR UPDATE` 预检是为了给出**精确原因**（"当前是「已发布」，不能审批"），UPDATE 上的 status 条件才是并发下的真正守卫——两者缺一，要么文案含糊，要么并发能插进去。
3. **每次迁移写 `sys_audit_log`，与状态迁移同事务**。分开写会出现"状态变了但没留痕"或"留了痕但状态没变"，两种事后都查不清。

**两法汇总的主口径**：表里只有一套 `total_volume / total_tonnage / avg_grades / metal_mass`，而 `calc_method='both'` 时有两套数值。口径定为**块段法为主**（与差异率分子一致：差异率 = (块段−断面)/断面，块段法是提交口径、断面法是校核口径），断面法的完整数值不落这一层，由详情接口按 `section_chain_id` 实时取——同一份数据存两遍，迟早会对不上。

**汇总在 SQL 里算完再返回**：块段法的平均品位按吨位加权 `Σ(Qᵢ·Cᵢ)/ΣQᵢ` 用 `jsonb_each_text + sum(...)/NULLIF(...)` 直接算，金属量按元素求和，分类别按 `reserve_category` 分组。几万行明细不捞进 Go 循环——报告页刷新一次不该拖走整张表。

**草稿复用**：同项目已有 draft 就直接覆盖，不再插一条。实操是"算 → 调参 → 再算 → 再汇总"，每次新建的话一个上午能攒出二十条同名草稿，编号还得靠唯一键避让，越避让越乱。设计也说"提交审批前 status='draft'，可反复重算"。

**与设计/DDL 的两处冲突**：

| 设计 / DDL | 实际 | 原因 |
|---|---|---|
| API-121/123 用 `res:reserve:submit` / `publish`，但 0009 的种子只按档位展开 read/create/update/delete/run | 迁移 0016 显式授权（submit→R-GEO、publish→R-CHIEF） | 不补就是**对任何角色永久 403**，而报错长得像"角色配错了"，能查半天 |
| 设计 6.3 T06 写差异率 = (断面−块段)/块段，ALG-14 写 (块段−断面)/断面 | 实现按 ALG-14（0015 只改注释） | 同一份文档里两处相反，取算法章（ALG-14）为准；分母固定断面法，符号才稳定 |

**审批权限为什么不在路由层判**：`RequirePerm` 只会回 20010「无操作权限：res:reserve:approve」，而 EX-41 要求回 **50010** 并说明"这不是你权限能做的事、状态没有变化"。两者都是 403，但处置引导完全不同（一个是"找管理员加权限"，一个是"转交总工"）。所以路由挂 `res:reserve:read`，处理器内判 `hasPerm("res:reserve:approve")` 再回 50010。审批人 = 提交人**允许**（单级审批，设计明确不设"不能自审"）。

**未审批导出不是错误**（BR-14 / EX-38）：`exportable` 永远 200，返回 `{exportable, withWatermark, watermarkText, reason}`。唯一例外是 `obsolete`——作废成果可查阅但不可导出，否则两版数据会被混着发出去。

**错误码**：10005 状态冲突 / 非法迁移（409）/ 50010 无审批权限（403）/ 50031 计算链不可用即链下没有有效结果（409，处置是"先去算"）/ 40001 成果编号重复 / 10001 参数不合法（编号字符集、驳回理由不足 5 字、calcMethod 与 chain 不匹配）。

| 覆盖面 | 用例 | 说明 |
|---|---|---|
| 状态机白名单 | `internal/reserve/version_http_test.go` | 六条应允许的边 + 逐对穷举（重点锁住 published→draft、draft→published 必须禁止） |
| 可导出判定 | 同上 | 已发布无水印、未审批三态带水印、已作废不可导出 |
| 审批权限 | 同上（httptest 构造 AuthUser） | 无 approve 权限 → 403 + **50010**，且必须在触库前返回（`svc=nil` 也不 panic） |
| 路由契约 | `http_test.go` + `versionRoutes` | 7 条路由对账；权限码必须"档位展开 or 迁移里显式授权"，两者都没有就报错 |
| 全链路（DSN 门控） | `version_integration_test.go`（5 例） | 汇总（加权品位 1.1667、分类别 2 类）→ 提交 → 审批 → 发布只读 → 已发布拒改；驳回退回 draft 且不记审批人 → 可二次提交；重复审批/过期 version/跨矿/链类型传反四类守卫；草稿复用（id 不变、库中仍 1 条）；0016 权限码真的落到角色上 |
| 前端 | `web/src/lib/reserve.test.ts` | 状态与计算路径标签、徽章样式、下一步文案、两法差异 5% 边界、10005/50010 提示 |

**前端**：`ReserveVersionPanel.vue`（挂在 `ReserveReportPage.vue` 上半段）——列表 + 汇总表单 + 详情卡（4 张汇总卡、两法对照、分类别表、审批留痕、导出判定）。按钮只按后端返回的 `canSubmit / canApprove / canPublish` 显示，前端不自己推状态机；审批按钮再叠一层 `hasPermission('res:reserve:approve')`，非 R-CHIEF 看不到按钮（后端仍硬拦）。

## 文件存储（3.4.5 / 7.5）

| 接口 | 说明 |
|---|---|
| `POST /api/v1/files/init` | 分片初始化：扩展名 + 大小 + purpose 白名单校验；同 sha256 命中直接返回已完成 |
| `PUT /api/v1/files/{uploadId}/parts/{no}` | 上报分片，`X-Part-Sha256` 随片校验，同号重传覆盖 |
| `POST /api/v1/files/{uploadId}/actions/complete` | 合并 → 重算 sha256 → 魔数校验 → 去重或落盘 → 一次 INSERT `sys_file` |
| `POST /api/v1/files` | 小文件直传（≤ 8 MB，multipart，purpose 等字段需在 file 之前） |
| `GET /api/v1/files/{id}/actions/sign-url` | 临时外链（默认 300 s，上限 600 s） |
| `GET /api/v1/files/{id}/download` | 支持 `?token=` 签名链接与 Bearer+`X-Mine-Id` 两条通路；`http.ServeContent` 支持 Range/ETag |

物理布局：`{localRoot}/files/{mine}/{yyyy}/{mm}/{uuid8}/{sha16}.{ext}`，分片在 `{localRoot}/_upload/{uploadId}/`，中间态在 `{localRoot}/_tmp/`。

与设计的两处刻意偏差（已在代码注释中说明）：① 分片会话状态落文件系统 manifest 而非 Redis（10.2 单机形态明确「不引 Redis」）；② `init` 返回的是 `uploadId`，`fileId` 在 `complete` 时才产生——`sys_file` 没有 status 列，不允许「先占位后改状态」。

## 待办（按设计说明书阶段推进）

- M0 四批全部完成：M0-a 数据骨架 / M0-b 任务中心 / M0-c 文件存储 / M0-d 前端 49 路由 + CI
- M1：项目与坐标系数据层（完成，含 DSN 集成回归）
- M2：地质数据 + 治理统计 + 版本对比回滚（完成，DSN 集成回归挖出并修掉 6 个真缺陷）
- M3：圈矿与储量 —— **全部完成**
  - 主线1 圈矿与矿段（F-C01~F-C06 / API-097~104 / PG-40~42）
  - 主线2 块段（F-C07~F-C12 / API-105~109 / PG-43~45）
  - 主线3 断面法 + 两法对比（F-C13~F-C17 / API-110~118 / PG-46~49）
  - 主线4 储量成果（SF-18 / API-119~124 / **PG-45**）
  - 注：M3 页面到 PG-49 结束，PG-50 起是 M4
- M4~M6：表面模型、井下测量、成图出表
- **M3 后插入一轮业务验收**（进 M4 之前）：`docs/04-业务测试计划_M0-M3.md`（**136 条用例**：认证权限 12 / 平台 8 / M1 11 / M2 25 / 圈矿 18 / 块段 19 / 断面 17 / 成果 18 / 健壮性 8），配套 `scripts/qa/`（账号 SQL + `seed.mjs` 全链路造数，见该目录 README）。造数时已挖出并修掉 2 个真缺陷（断面「无矿段」写库撞 CHECK、计算链列表拿不到断面链），详见该文档 §7。
