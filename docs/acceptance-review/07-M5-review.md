# 第六阶段 M5 地下测量与成图审查

结论：暂不通过。S3-25 与基线不符，历史腰线无法直接回看剖面；三类测高和复测闭环尚未全部核实。仅审查，未整改。复验人：Codex，业务签认待定。

环境：Windows、Go API、PostgreSQL 16 + PostGIS/SFCGAL 独立临时实例、Chromium 1560×960。基线为 fe6b991 加当前未提交改动；使用 `scripts/qa/e2e/data` 下 09 测站和 08 四组支距，不是生产实测。证据均位于 `evidence/m5/`。

## 业务复验

在单独迁移、seed 的场景库初始化 QA 矿、局部坐标和测量项目。运行 `import-scene23.mjs` 的登录及场景三部分，再运行 `verify-scene3-arch-clip.mjs` 临时副本。25/25 是脚本断言数，不是全阶段通过数。详见 `verify-scene3-result.json`。

- F-E01/02 部分通过：三条矩形巷及拱巷导入成实体。PG-61 首断面净宽 3.0 m、高 3.4 m，面积 10.20 m²，周长 12.80 m，与手算一致（`sections.png`）。未逐站反算、对比单条批量及重跑全部异常 CSV。
- F-E03/04/05 部分验证：13 条拱断面面积 8.3343 m²，符合 3×1.6+π×9/8；五点内插 8.3059 m²，偏差 0.341% < 1%，干跑不落库。不能替代三点、七点测高和 2/4 点三心拱切点独立核验。
- F-E06 / R09：主巷 4080、穿脉 612、沿脉 2856 m³ 均符合长度×10.2。出口处置后裁剪成功，未重现 70015。穿脉不变，主巷实扣 30.759，相对 3×3×3.4=30.6 偏差 0.52%，在 1% 内。PG-62 出口见 `tunnel.png`。
- S3-21/22 计量口径风险：PG-63 显示 4080−30.566=4049.434 m³ 且标“闭合”，台账和实体为 4049.241 m³。相差 0.193 < 后端容差 0.408 m³，不判计算超差。`0006_survey.up.sql` 中明细裁后量由减法生成，页面检查不独立；`internal/survey/clip_service.go:351` 使用差集实测值。签认前需说明哪个值用于验收。见 `junction.png`。
- S3-23/24 部分通过：2026-12 期 4049.241+499.452=4548.693 m³。相同输入重建 T500-4 后旧计量移除，仅余主巷；不能据此认定改 20 组支距再计量通过。见 `probe.json` 的 before/after。任务重试、重算耗时对比未专项执行。

## F-E07 / S3-25（P0 用例未通过）

对 T500-1 调用 POST `/survey/grade-lines`，以顶板为基准、加密 5 m、不延伸。21 站，951.8 → 953.8 m，平均坡度 4.99994‰，符合显示精度。平距 400 m 对应 81 点，实际剖面 101 点（`probe.json`）。里程末值 400.005 m；每段三维长约 20.00025 m，按 `internal/survey/grade_service.go:605` 逐段向上取整为 5 段，共 20×5+1。需确认要求是平距定步长还是三维最大间距，不直接认定高程错误。

**P1 回看问题**：生成后重新打开 PG-64，摘要仍有 101 点，但提示“剖面点不足”，逐段坡度 0 段，展点 0 点。`internal/survey/grade_service.go:310` 列表返回空明细；生成响应中有 21 站和 101 个剖面点。见 `grade-line.png`。复验应在不重新生成的情况下核对已有腰线。未核实 S3-26 指定测站扰动、DXF 腰线落点和延伸虚线，留待补验，不能算成图通过。

## 命令和边界

- `go test ./internal/arch -count=1` 重跑通过。独立库依次执行 `go test ./internal/platform/ -run TestMigrateUpDown`、`go test ./internal/project/ -run TestIntegration`、`go test ./internal/survey/`（75 个顶层测试）、`go test ./internal/output ./pkg/calc ./pkg/geom`，均带 `-v -count=1 -p 1`，通过。输出包初筛无匹配，不计入。单独构建 API、CLI；审查未改业务代码，未执行全仓 build/vet/race。
- `npm --prefix web run verify` 首次 spawn EPERM，重跑通过 ESLint、Vitest（69 文件、763 项，含测量 53 项）和构建，Playwright 浏览器路径错误，命令超时。改用本机浏览器缓存单跑 `npm --prefix web run test:e2e` 4/4 通过，不等于整链重跑成功。另用真实 API 登录查看 PG-61 至 PG-64，未做窄屏业务及 WebGL 全交互验收。
