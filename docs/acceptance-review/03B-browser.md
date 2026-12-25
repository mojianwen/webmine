# WebMine phase 2B — 基础平台真实浏览器补验

2026-12-22；第一阶段 765 文件指纹一致。**暂不签收**。本次为本机正式构建产物 + 真实 Go API + PostgreSQL 16 + 无头 Chromium，未使用模拟接口。Go 临时编译覆盖仅将监听限制为 127.0.0.1。独立临时库和服务已清理，未修改业务代码或现用库。

## 复验步骤与结果

1. 初始化空库，运行 `webmine-cli migrate up` 至 28，再 `webmine-cli seed`。此时 `prj_crs/prj_vdatum/prj_unit_scheme` 分别 0/0/0。**M1-02 P1 初始化风险**：0010 按已有矿山填充，而示范矿山在 seed 时才创建。该顺序不能直接提供向导基础数据。仅为继续测试，在隔离库重放 `migrations/0010_m1_seed.up.sql`，得到 6/3/1。不能把后续成功计入默认初始化验收；TC-M1-05 预期 9 条坐标系，需核对数据集差异。
2. 登录进入工作台及高程基准页。3 行基准，表体内 0 个按钮；结合 2A 源码证据，M1-01 未关闭。图层页显示 25 行，不代表编辑通过。
3. 用项目向导创建 Review-A，使用默认方案。新建方案时选择 % 与 oz，创建按钮禁用；改为 % 与 t 后创建 REVIEW-PCT，再建 Review-B。未强制提交非法组合，未验证后端错误码。
4. 关闭页面，停止并重启 API、重启数据库，新浏览器上下文重新登录。重启前后分别联查 `prj_project`、`prj_unit_scheme`、`prj_unit_factor`（按矿山和三种单位匹配），两行完全一致：

|编号|项目|状态|坐标系/基准 ID|方案|品位|系数|
|---|---|---|---|---|---|---|
|P2026001|Review-A|historical|1/2|STD-GT-T|g/t|0.000001|
|P2026002|Review-B|active|1/2|REVIEW-PCT|%|0.01|

5. 按 A→B→A 打开编辑框，三次名称均正确。这证明列表回查与方案持久化，不代表下游计算切换或跨项目数据隔离通过。打开通知抽屉，审计页默认范围显示 0 条，未证明通知投递或审计落库。
6. **M0-02 P1 任务中心失败**：重新登录后进入 `/#/tasks`，多个独立实例复现 `GET /api/v1/tasks` 403 和“矿山标识无效”，同时显示“没有符合条件的任务”。不能判为空列表。`web/src/api/system.ts:59` 允许矿山对象或数字；`web/src/pages/TaskCenterPage.vue:110` 直接取第一项，`web/src/api/task.ts:62` 转字符串，页面可见矿山对象文本。与对象未归一化一致；`web/src/pages/TaskCenterPage.test.ts` 模拟数字数组，未覆盖此形态。任务列表失败，未验真实任务、重试、终态通知与回查；正式模式不以开发演示任务代替。复验需在真实矿山响应下显示正确任务，并区分加载失败与空态。

## 截图索引

`evidence/2b/`：工作台 portal、基准 datum、向导 Review-A/Review-B、非法组合 invalid、方案 units、重启 before/after、编辑 open-Review-A/open-Review-B、notifications、tasks、audit、layers、crs（均为 PNG）。
