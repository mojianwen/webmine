# 第八阶段：三类端到端业务验收

**暂不通过。** 本次用真实服务、浏览器及独立成品读取器跑通部分主路径，不是全部用例通过。审查人 Codex，业务方待签认。仅审查，不整改。基线 fe6b991 加已有工作区变更。证据见 `evidence/stage8/`，19 张截图、3 份 XLSX、2 份 DXF、2 份 JSON。

## 范围与环境

Windows、PostgreSQL 16 独立临时库、Go API、Chromium 1600×980、openpyxl、ezdxf。复用前两阶段本地构建的 CLI、API 与 web/dist，未重新构建。新库执行 `webmine-cli migrate up`、`webmine-cli seed` 和 `scripts/qa/00_init_qa_mine.sql`、`01_accounts.sql`，补局部米制坐标、基准、Au 单位系数及编号配置。初始化缺工程号时向导返回 409，补配置后成功。管理员通过浏览器建储量、测量、建模项目 P2026001/2/3。业务数据经 HTTP 导入，非每一步都通过 GUI 操作。未直接写入业务计算结果。

以下 Node 命令均在临时副本中运行，指定本地服务、QA 矿及对应项目。`go test ./internal/arch -count=1` 通过。仅审查，未重跑全仓 build/vet/race、前端 verify 或 CI；浏览器直接验证业务操作。一次复验超时后核对并复用原临时实例，结束已停库停服。首次截图出现切页滞后，已按重载后结果重新取证。

## S1 地质与储量：分段通过，未完成同源闭环

- `node import-e2e.mjs --project 1` 读取标准原始样本，用 API 录入 100 孔并快照圈矿。105 段、4460 m、2.506 g/t 匹配 S1-17；理论求交 4477.25 m，比值 0.9961。未由该批孔直接生成下面的发布版。
- `node seed.mjs --project 1` 使用另一套 12 孔 QA 样本，完成块段、断面、两法对比、技术员提交、总工批准与发布。两个样本同项目不同数据集，不应将页面全方案 130 段当作第一批结果。版本 1 published，2 submitted，3 draft。块段法 842400 m³、2274480 t，断面法 420000 m³、1134000 t。差异率 100.57%，两套几何并非等价对照，不能把成功发布当作两法相符，也不能仅凭差值判错。
- 地质技术员 PG-71 选已发布版本，预览、生成并下载 `block.xlsx`、`section.xlsx`，独立读取 L5:L8、J5:J8 均为数字，合计分别为 2274480 t、420000 m³，与计算输出相符；无草稿页眉。见 `reserve-report.png`、`block.png`、`section.png`。
- 未完成 100 孔同源双法全链、四块标定、驳回再提交与修改原始样品后重算重导。第七阶段 A99 覆盖未整改，四行样本不代表百行表通过。

## S2 地形与算量：标准数据重算通过

- `node import-scene23.mjs --project 3` 临时副本仅将导线和实体项目指定为 2，地形仍属 3。A、B 各 392 面。`node verify-scene2-clip.mjs --project 3` 39/39 脚本断言通过，非全部业务场景。700×700×5=2450000 m³，五层合计误差小于 1e-6 m³。平衡标高 1004.680 m，差率 0.0674%。见 `verify-scene2-result.json`。
- 同编号重建 A 期得到 DTM #4 v2；数据库中既有结果 #3、#4 上下期 2/1、is_valid=false。浏览器选 2/4 重新计算，结果 #5 is_valid=true，净量仍为 2450000 m³。见 `recalc.png`、`surface-volume.png`、`surface-balance.png`。重建未改变高程，不能证明改点后数值更新。
- 测量技术员从重建后的详情页下载 `terrain.dxf`，独立读出 10 条普通等高线、2 条计曲线、1 个标注，audit 0 错误。未覆盖真实地形异常边界、删旧版、全交互 WebGL 或目标 CAD 打印，M4 遗留未关闭。

## S3 地下测量与出图：计量追溯待整改

- `node verify-scene3-arch-clip.mjs --project 2` 25/25 断言通过。原四条 T500 导线的 level_id 为空。交叉后主巷 4049.241 m³、拱巷 499.452 m³，2026-12 台账合计 4548.693 m³。见 `verify-scene3-result.json`、`survey-junction.png`。
- **P1 成果追溯缺口**：数据库两行均有 project_id=2、solid_id=1/4，但 tunnel_id 和 level_id 为空。地质技术员下载 `quantity.xlsx`，G5/G6 为 4049.24、499.45，G9 为 4548.69，符合两位小数。两行期间相同，中段、巷道编号、名称、长度均空，无实体标识，F9 却显示 0。无法仅凭文件唯一回查 S-1/S-4，不宜直接结算。`internal/output/report_fetch.go:432` 只取可选巷道关联等字段；应复验未关联时标识保留及空值与零值区分。
- **P2 权限提示**：测量角色可打开 PG-71 并预览，点击导出返回 403；地质角色成功。`web/src/router/routes.ts:54` 入口使用 run，`internal/output/report_http.go` 导出要求 export，0027 仅授 R-GEO。后端按约束拒绝正常，问题是前端仍允许提交。`sur-quantity.png` 为预览，不是下载成功证明。
- 原四条未绑定中段的导线在 PG-65 出图准备返回 400，符合 S3-28 过滤要求，见 `prepare.png`。通过 API 用 T500-1 同源测站与支距另建 M8-T1，显式指定 500 中段，生成顶板腰线 101 点，S3-25 期望 81 点仍未满足。重新登录后由测量技术员在浏览器准备 1:1000 图纸并下载 `survey.dxf`。`prepare-positive.png` 统计 104 项；`drawing.png` 和 DXF 各有导线 1、断面 81、腰线 1、测量点 21 个十字共 42 条线。audit 0 错误、0 修复。此图是带中段对照样本，不是已裁剪四条巷道的成图。
- 未完成改 20 组支距后重算再计量、断面套绘与覆盖导出。正式签认前须用同一批带中段且关联巷道的数据检查图、台账、报表逐行对应。
