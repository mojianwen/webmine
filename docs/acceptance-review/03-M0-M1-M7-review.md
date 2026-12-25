# WebMine M0 / M1 / M7 — 第二阶段基础平台审查

**暂不签收。** 既有高程基准切换不满足 TC-M1-09 的页面要求。登录后的真实业务操作、跨项目重开和任务闭环尚未验。未修改业务代码。

## 本轮执行记录

- `fe6b991` 加工作区，复算第一阶段范围 765 个文件，指纹与 `00-总体审查计划.md` 一致。
- 本机 PostgreSQL 16 独立临时集群，回环地址、空库 `wm_test`、临时随机口令；仅给测试进程设置 `WEBMINE_TEST_DSN`。运行 `go test -json -count=1 -p 1 ./internal/platform/... ./internal/project ./internal/arch`，退出 0。按不含 `/` 的顶层测试统计：project 30、platform 25、file 8、task 1、arch 4，共 68 通过。实例已停并清理。未运行历史 A11 灌库脚本。
- `web/` 下 `npm test -- PortalPage ProjectListPage CrsPage LayerMapPage TaskCenterPage UserRolePage AuditLogPage SettingsPage NotificationCenter src/router`：12 文件、89 项通过。`npm run build` 成功；`npm run test:e2e` 无头 Chromium 桌面及窄屏共 4 项通过，仅登录前跳转、必填和密码显隐。

## 发现及复验要求

|编号|证据|影响与关闭条件|
|---|---|---|
|M1-01 P1 功能缺口|`docs/04-业务测试计划_M0-M3.md:237` 要求 3 条基准可切换、当前唯一。`web/src/pages/VdatumPage.vue:144` 展示当前标记，`:191` 只在创建时设为当前；`web/src/api/project.ts:336` 和 `internal/project/http.go:41` 对应列表与创建。|未找到直接启用既有基准的操作。复验：三条记录 A→B→A，刷新后当前项唯一、记录数不变，已有项目锁定值不变。如仅允许创建时指定，需业务批准调整验收口径。|
|QA-02 P2 验收漏检|`scripts/qa/a11_accept.mjs:354` 的 TC-M1-09 仅断言 GET 状态 200。|空列表、多个当前项也可能通过。补验数量、切换、唯一性和持久化。|
|QA-03 P2 验收漏检|`scripts/qa/a11_accept.mjs:359` 的 TC-M1-10 仅断言列表 200。|不能证明图层映射、中段、工程编号规则可编辑；各改一项，重新读取并核对生成号。|
|M0-01 TBD|概要设计 PG-04；在主布局、工作台未定位全局搜索入口。|不能因没有独立路由断定缺失。需确认入口或批准延期；局部搜索不替代全局检索。|

## 模块证据与未闭环项

|范围|已有证据|仍需验证|
|---|---|---|
|M7 F-A06、07 与 PG-80|`internal/platform/admin_integration_test.go`、`ops_integration_test.go` 覆盖用户、成员、审计范围和设置锁；相关页面定向测试通过。|实际配置变更后重新进入、审计记录核对、参数生效时间。|
|M0 PG-02、05；M7 F-A08|工作台指标、接口异常、通知组件、任务列表筛选与轮询有组件测试。`internal/platform/task/notify_test.go` 的单项测试是字符截断。|异步任务从提交至终态、重试不重复、通知及结果回查；切换矿山后核对工作台与任务归属。|
|M1 F-A01，TC-M1-01～04|`internal/project/integration_test.go:140` 验证创建、旧项目转 historical、归档；另有并发取号及按矿过滤测试。|实测指定编号、重名/超长、编辑提示、归档只读，重启后再查。|
|M1 F-A02，TC-M1-05～08|`internal/project/integration_test.go:223` 覆盖引用后拒绝原地修改及新版本。`web/src/pages/CrsPage.vue:145` 以 passed 判定校验结果。|核对九条种子、假东输入、五个已知点正例与单点粗差。A11 第 349 行明确为人工项；不能只判 HTTP 状态。|
|M1 F-A03、04，TC-M1-09～10|见 M1-01、QA-02、QA-03；图层组件有定向测试。|完成上列操作再签收。|
|M1 F-A05，TC-M1-11|`internal/project/integration_test.go:278` 单位方案测试；`internal/project/validate.go:162` 拦截百分比配 oz，页面 `UnitSchemePage.vue:389` 也会禁用提交。|分别核实页面提示与服务 30606，标准系数 1e-6，以及两个不同单位的项目重新打开后仍显示各自方案。|

下一检查点：在独立服务和可丢弃库上执行登录后的双项目场景，保留项目号、输入值、任务号、前后截图和重开结果。以上未执行项不计通过。
