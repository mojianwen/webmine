# 第七阶段 M6 图纸及报表输出专项审查

**暂不通过。** F-F02 标准模板静默覆盖明细标识，影响成果追溯。F-F01 标准样本可独立读取，兼容性仍待目标 CAD 复验。审查人：Codex，业务签认待定。基线：fe6b991 加工作区已有改动，未整改、未提交。证据目录：`evidence/m6/`。

## P0：报表导出成功但第 95 条数据失去标识

使用新建测试矿的内置模板，数据从第 5 行开始。分别导出 100 个块段和 100 期工程量，使用 openpyxl 逐一比对 A5:A104 与源数据标识集合。结果：

|成品|A98|A99 应为|A99 实际|A100|保留下来的数值|
|---|---|---|---|---|---|
|hundred.xlsx|C-092|C-093|品位单位及换算系数|C-094|L99 仍为 1350 t|
|months.xlsx|2010-07|2010-06|品位单位及换算系数|2010-05|G99 仍为 10 m³|

每份表仅缺上述一个标识；吨位合计 136350 t、工程量合计 3160.75 m³ 均正确。因此只检查下载成功、数值类型和总计无法识别此缺陷。`draft.xlsx` 仅两条明细，A11 和 A99 仍重复出现同一口径。

路径：PG-70/71 → `web/src/api/output.ts` → `internal/output/report_service.go:571` → `internal/output/report_render.go:290` 写动态页脚 → `internal/output/report_render.go:503` 在正文完成后写固定字段。`internal/output/report_repo.go:66` 将 footer 固定映射到 A99。每次导出后者覆盖同一单元格。建议签发前逐行比对既有成果；复验覆盖 94、95、96、100 条，核对所有明细标识、小计、总计和签字栏位置，不能只看金额或吨位。

## F-F02 / S1-28、30：其余报表结果

- `draft.xlsx`：1350 t × 2 g/t + 2700 t × 5 g/t = 16200 g = 0.0162 t，L10=4050、N10=0.0162；品位未直接求和。将第二条结果改为 6 g/t 后，`revised.xlsx` 的 N10=0.0189，符合预期。`published.xlsx` 保持该结果。草稿与修订版均有“草稿 · 未经审批”页眉和 drawing 部件，发布版均无。
- `quantity.xlsx`：100+80=180 m，1200.50+980.25=2180.75 m³。上述块段表及百行样本明细 G/I/J/K/L/M/N、工程量表 E/F/G 均为非空数字单元格。客户样式测试 `TestRenderFromCustomerTemplate.xlsx` 保留公司名与 A99 签字栏，三条体积为 12000.5、8000、5000。仅验证渲染器测试模板，不代表真实客户上传流程。
- 探针直接构造计算结果和发布状态，只核对导出值及水印，不证明储量算法、审批流或冻结机制。B-02 样本面积字段沿用 100，未按 200 m² 边界调整，不用于核验面积乘厚度。加权品位、分类计算、两法审批和真实重算仍须在 S1-24 至 27 复验。

## F-F01 / S1-29、S2-25/26：图纸结果

- PG-65/66 → `internal/output/service.go:831` → `internal/output/assemble.go:452`。A1、1:2000，预览与导出统计均为导线、断面、腰线、钻孔、块段各 1。`plan.dxf`、`repeat.dxf` 经 ezdxf 1.4.5 独立打开，audit 均 0 错误、0 修复，GBK 中文图签九项可读。
- 图纸坐标按毫米解释：50 m 导线从 (425,325) 到 (450,325)，重导前改为 80 m，终点变为 (465,325)；腰线较导线北移 2 m，对应纸面 1 mm；孔十字中心 (430,330)，块段边长 5 mm，符合预期。1:1 对 50×10 m 范围返回 80004，建议 1:200。M4 既有 `contours.dxf`、`section.dxf` 复读均 0 错误、0 修复；等高线为 21 普通、4 计曲线、3 数字标注，不能据此确认中文或剖面业务合格。
- **兼容性风险**：两张 M6 图的单位读数为 0（未指定），图纸比例正确不代表跨软件自动识别毫米。RES-BLOCK 首尾重合但 `is_closed=false` 且末尾重复顶点，SUR-SECTION 投影亦有重复点。`internal/output/assemble.go:454` 追加首点。未在目标 CAD 验证面积、捕捉、线型及打印，不判定 CAD 一定出错。

## 复验方法及边界

1. 独立 PostgreSQL 16 + PostGIS 测试库。`go test ./internal/arch -count=1` 通过；按顺序 `go test ./internal/platform/ -run TestMigrateUpDown`、`go test ./internal/project/ -run TestIntegration`、`go test ./internal/output/` 均带 `-v -count=1 -p 1`，通过 1、5、46 项。首次库名缺少 test 被保护拒绝，不计通过。
2. `audit.go.txt` 通过 Go `-overlay` 的 Replace 将绝对虚拟路径 `internal/output/m6audit_test.go` 映射到该文件，设置 `M6_DIR` 为独立输出目录，仅在可丢弃测试库设置 `WEBMINE_TEST_DSN`。运行 `go test -overlay=<映射文件> ./internal/output -run TestM6Review -v -count=1 -p 1`。初次样本缺边界、审批字段，补齐后通过；探针成功仅表示采样成功。另用 overlay 给 `report_render_test.go` 的四处打开 raw 前添加 `saveM6(t,t.Name()+".xlsx",raw)`，运行 `-run ^TestRender`。应用源文件未改动。
3. `npm --prefix web run verify`（CI 模式、本机 Chromium 缓存）通过：69 文件、763 项 Vitest，含四个 M6 页面 21 项；构建、ESLint、登录冒烟 4 项通过。未覆盖浏览器从项目起步、异步下载及客户模板上传，留到第八阶段。仅审查，不做全仓 build/vet/race。临时数据库已停止。
