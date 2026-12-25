# 第一阶段：范围、路由与第八批入口

2026-12-23（本机）。**可进入隔离环境实测，不具备功能签收证据。** [矩阵](01-matrix.md)中62项未执行业务实测，计通过0项；不能据此推断失败62项或缺陷为零。

## 基线与复核方法

- HEAD `fe6b991` 加现工作区。`git status --short` 开始时113条修改、114条未跟踪（折叠目录）。按历史00的路径范围和摘要算法重新计算：769文件，SHA-256 `122d598e6b056de4667336351c7b43df786aa691f83950ab865855010ee63aae`。与历史基线不同，不继承验收结果。
- 选读根约定、历史00、01、10、11及方案25。历史高程入口缺失、计算争议及三链修改后重算均列为复验线索，不沿用旧结论。方案中的历史实测数值不作为本轮独立真值。
- Python `zipfile` + `ElementTree` 读 `docs/webMine系统概要设计说明书.docx` 的 `word/document.xml`。正式版与 `.new.docx` 字节相同，SHA-256 `1066959afc8b892ae4926f5b73a3978aa085740e567953b3d90e2299b1c20634`。排除 bak。按 XML 文档序零起第645–650表去表头读六列，A/B/C/D/E/F 分别8/18/17/10/7/2项，表名与章节列均非空。去除 PG- 前缀后逐项对照历史01及本次矩阵：功能号、名称、页号一致，62个唯一号。未逐表核实持久化。
- 第39表49条按序号比对 `web/src/router/routes.ts` 的 path、PG 均匹配。按 name 查 `implemented.ts` 和 `index.ts:61` 登录入口，核对 `web/src/pages/` 文件存在。51条路由对应47个不同组件。共45个PG被功能行直接引用，无缺失。其余6个也要验，不单独增算需求。

## 入口台账（仅静态，全部待操作）

以下按 PG 顺序与组件对应，组件省略 `Page.vue`。按 `web/src/config/menus.ts` 分组、hidden 和动态路径规则，登录独立，H 为隐藏入口（7），其他为权限过滤前菜单候选（43），不能当作某个角色实见菜单。

|PG|组件|补充核验|
|---|---|---|
|01、02、03|Login、Portal、TaskCenter|02非附录直引，核工作台跳转和项目上下文|
|10、11H、12、13、14、15|ProjectList、ProjectList、Crs、Vdatum、LayerMap、UnitScheme|11向导与列表弹窗、旧链接|
|16、17、80|UserRole、AuditLog、Settings|80新增独立路由 `/settings/params`，核参数生效|
|20、21H、22H、23、24、25|GeoHoles、GeoMapping、GeoHoleDetail、GeoImport、GeoCheck、GeoTopgrade|20非直引；映射及带孔ID的详情|
|26、27、28、29、30H、31H、32|GeoStats、GeoStats、GeoComposite、GeoQuality、GeoImport、GeoImport、GeoVersion|统计模式及三种导入模式分别操作|
|40、41、42、43、44、45|GeoDelineate、GeoCutoff、GeoSegments、ReserveBlocksDivide、ReserveBlocksCalc、ReserveReport|圈矿、块段与成果版本|
|46、47、48、49、72|ReserveSectionSeries、ReserveSectionEdit、ReserveSectionCalc、ReserveCompare、ReserveOrebody|49非直引；72新增 `/reserve/orebody`，核模型与双法版本|
|50、51H、52H、53、54、55|SurfaceDtm、SurfaceDtmWizard、SurfaceDtmDetail、SurfaceVolume、SurfaceLayerConfig、SurfaceBalance|带网ID详情；54非直引，核分层合计|
|60、61、62、63、64|SurveyImport、SurveySections、SurveyTunnel、SurveyJunction、SurveyGradeLine|支距改动后几何与计量|
|65、66、70、71|DrawingConfig、DrawingPreview、ReportTemplate、ReportPreview|导出权限 export→run 映射及实际下载|

## 第八批静态链路

从 `web/src/pages` 操作调用点，经 `web/src/api/project.ts` 到 `internal/project` 的 Gin 登记与服务方法。只确认代码路径，未证实写入、并发、权限与下游生效。

|操作|页面|API行|http.go行及权限|service.go行|
|---|---|---|---|---|
|已有基准设当前|VdatumPage.vue:164、58|450|43 project:datum:update|733 SetCurrentVdatum|
|编辑中段|LayerMapPage.vue:383|458|60 project:layer:update|1072 UpdateLevel|
|编辑图层映射|LayerMapPage.vue:323|454|57 project:layer:update|1054 UpdateLayerMap|

## 差异与待确认

- FF-01-01（P1，范围证据缺口，非软件缺陷）：搜索仓库文件名 `需求` 或 `PRD`，对照设计引用的 D1，期望可核一期需求原件及批准变更，实际未定位到独立原件。定位：概要设计引用文档 D1、附录功能表。请提供签认版或书面确认62项及附加页面范围，否则不能证明合同无遗漏。不阻断现有范围实测。
- FF-01-02（P3，源码说明偏差）：阅读 `web/src/router/routes.ts:62`，按 appRoutes 枚举。期望注释与实表一致，实际注释仅列49+PG-72，另有第51条 PG-80（同文件:348）。已纳入台账，不判定页面失效。

## 工程旁证与边界

- `go test ./internal/arch -count=1` 通过。`npm.cmd --prefix web test -- src/router src/config/menus.test.ts src/pages/VdatumPage.test.ts src/pages/LayerMapPage.test.ts`：PowerShell 默认 npm 脚本受限，改用 cmd 后沙箱 spawn EPERM，获准重跑5文件46项通过。实际仅路由3文件、菜单与 LayerMapPage；未匹配 VdatumPage 专测。`LayerMapPage.test.ts:123` 为编辑入口检查，不能证明保存成功。
- `git diff --check` 通过。只增终验文档，不改代码。按阶段划分未启库、未运行真实浏览器或后端、未复读成果；未运行全包构建、vet、race、全量 verify，留至隔离环境和回归阶段。下阶段先核隔离再操作，按台账展开到控件级。
