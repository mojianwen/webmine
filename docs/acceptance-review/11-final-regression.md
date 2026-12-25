# 第七批整改后全量回归与最终复验

**结论：两项原 P0 在指定基准下复验通过；暂不签署生产验收。** 本轮是整改后的补充记录，保留 `10-final-review.md` 作为整改前基线。版本 fe6b991 加当前工作区，开始时 `git status --short` 220 行，非干净发布包。Windows amd64、Go 1.26.0、Node 22.22.0、PostgreSQL 16、Chromium。仅用隔离测试库；本轮未改业务代码。

## 工程回归

|命令|结果|
|---|---|
|`go test ./internal/arch -count=1`、`go build ./...`、`go vet ./...`|通过。另构建本次 API、CLI|
|`go test ./internal/platform/ -run TestMigrateUpDown -p 1 -count=1 -v`、`go test ./internal/project/ -run TestIntegration -p 1 -count=1 -v`|迁移及回退 1 项、项目 5 项通过，最终 schema 29，dirty=false|
|`go test ./... -p 1 -count=1 -v`|全新独立库，15 个包 ok，727 个顶层测试通过，无跳过。前述定向测试不重复计数。万点导入 323 ms、受理 12 ms、构网 224 ms、等高线 9 ms|
|`npm --prefix web run verify`|使用现有依赖及本机 Chromium，ESLint、70 文件 767 项 Vitest、构建、4 项 Playwright 登录冒烟通过。另跑真实角色和业务下载，见下文|
|`go test ./... -race -count=1`|默认 CGO 关闭；启用后重试仍缺 GCC。未取得竞态结论。本机无 golangci-lint，未跑 CI 固定版本；未重新 npm ci、安装浏览器或单独 TS 类型检查|
|`node --check scripts/qa/a11_accept.mjs`、`git diff --check`|通过。前者仅检查语法，不能代替 TC-M1-09/10 验收|

## 复验结果

1. **M3-01**：`TestIntegrationBlockNormalProjection` 以东倾 20°、孔方位和矿体倾向 90° 的直线孔对照，55°、79.9°、80°、90° 分别得到 244.154918、368.269965、368.641994、400.000000 m³，均与独立基准一致。仅覆盖已知产状算例，不可据此自动校正历史储量或推断弯曲孔结果。
2. **M6-01**：用 `-overlay` 复用 `evidence/m6/audit.go.txt` 和 `evidence/m4/probe.go.txt`，执行 `go test -overlay=<映射> ./internal/surface ./internal/output -run TestM[46]Review -count=1 -p 1 -v`。openpyxl 比对两个标准模板的全部 100 行标识与数值合计，A99 为 C-093、2010-06，分别合计 136350 t、3160.75 m³。A1 1:1 正确返回 80004。
3. **地形及腰线**：同一 385000 m² 交集 TIN 正反净量 +1925000/-1925000 m³，格网 +1925000 m³；剖面 211 点。T500-1 顶板腰线 400 m、5‰、5 m 加密，生成及重读均 81 点，21 站、20 段，浏览器末站 953.800 m。无快照旧数据不能恢复未保存的测站原始明细。
4. **任务、版本与导入**：`TestIntegrationBlockTaskCompleted`、`TestIntegrationVolumeReplayKeepsReference`、`TestIntegrationVersionRollback`、`TestIntegrationSampleGradeUnits` 通过。新样本五条储量任务全部 succeeded，唯一 dead 为预期缺层负例 60009。两类角色任务列表均 200。重放引用由集成测试覆盖，本轮未再次模拟真实进程中断。版本、坐标和单位本轮以自动化回归为主，未重新逐页导入全部外业格式。
5. **交互与权限**：两套隔离样本均验证测量技术员可预览报表、禁用生成 XLSX、允许出图；地质技术员相反。`orebody-scene.test.ts` 23 项通过，未重新执行长时 GPU、复杂模型压力测试。

## 三条业务链

使用临时副本运行 `scripts/qa/e2e/import-e2e.mjs`、`scripts/qa/seed.mjs`、`import-scene23.mjs`、`verify-scene2-clip.mjs`、`verify-scene3-arch-clip.mjs`。储量、测量、地形项目分别为 1、2、3；测量数据统一指定中段 ID 1。原仓库样本未改。

- 地质：100 孔圈矿得到 105 段、4460 m、2.506 g/t。另一个 12 孔样本完成审批发布，块段 2274480 t、断面 1134000 t。不同几何不可按两法一致验收，100 孔同源双法、驳回重提、改样重算重导仍待验证。
- 地形：39/39 脚本断言通过；井下：25/25 脚本断言通过。断言数不等于全场景覆盖。修改 20 组支距再计量及真实地形改点重算未执行。
- 同源井下成果：Chromium 下载 `flow.xlsx` 与 `flow.dxf`。两条已计量巷道的中段、导线、名称、实体编号、实体 ID、计量 ID 均可查，T500-1/S-1 和 T500-4/S-4 为 4049.24、499.45 m³，合计 4548.69 m³，缺失长度未伪报 0。四条导线共 164 断面、1 条腰线、44 个测量点（88 条十字符号线）；与数据库 213 项统计相符。ezdxf 读出毫米，0 错误、0 修复。13 条断面标为闭合，不能将所有平面投影都视为实体闭合环。另四份 DXF 复读均 0 错误、0 修复，平面图毫米，地形米，块段 4 顶点且闭合。未替代目标 CAD 打印和插入测试。

## 遗留与放行建议

- **TC-M1-09 / M1-01 未通过**：管理员新建并设为当前后共三条基准，当前唯一 F7B。原项目绑定仍为 1，新项目绑定为 3。但现有列表没有切换按钮，接口只有列表和新建，不能切回任一既有基准。
- **TC-M1-10 部分通过**：通过正式 API 修改图层名称并重新读取、新增映射和中段并回读、修改并回读编号模板 `F7{year}{seq}`，新项目实际取号 `F720260004`。浏览器确认列表可见；既有中段和映射缺少直接更新路径，未验证编辑旧项。A11 仍标人工，不计全通过。
- 发布前先补齐两项配置能力并复验，在锁定的干净候选版本跑 CI 竞态和 lint，按业务口径完成同源链路及历史成果影响排查。部署需先备份并迁移至 0029，回退前另存腰线快照。62 条需求尚无逐项业务签认，不给全覆盖率。

证据：`evidence/final7/` 共 22 份（7 PNG、5 DXF、4 XLSX、6 JSON）。`trace.xlsx` 是旧模板副本的结果，`flow.xlsx` 是本轮同中段新数据。临时服务已停止，未提交 Git。
