# WebMine 浏览器交付验证

配置变更专项（TC-M1-09/10）：`web/e2e/project-settings.e2e.ts` 会实际写入数据，仅限可丢弃库。使用本地 API `127.0.0.1:58139` 挂载最新 `web/dist`，测试管理员有矿山 2 的配置权限。矿山须有三个基准（含 VD、F7A），唯一当前项，且有源图层 F7 的映射和代号 F7 的中段。将管理员测试口令通过环境变量 `WEBMINE_SETTINGS_PASSWORD` 注入，设置 `WEBMINE_DISPOSABLE_SETTINGS=1` 后执行 `npm --prefix web run verify`。桌面和窄屏共享账号与数据，串行运行。未启用时此专项跳过，不计为通过。完成后清除这两个环境变量，停用测试实例。

Windows：若 `PLAYWRIGHT_BROWSERS_PATH` 指向其他项目且报找不到浏览器，可在当前 PowerShell 会话执行 `Remove-Item Env:PLAYWRIGHT_BROWSERS_PATH -ErrorAction SilentlyContinue`，让安装与测试共用默认缓存。这不修改系统设置。

从仓库根目录进入 `web`。首次安装或锁文件变化后运行 `npm ci`，再运行 `npx playwright install --only-shell chromium`。Linux CI 加 `--with-deps`。

在 `web` 运行 `npm run verify`，依次执行 ESLint、Vitest、构建、Playwright，任一失败即中止。只重跑浏览器测试时先确保 `dist` 已重新构建，再运行 `npm run test:e2e`。测试独占 `127.0.0.1:4173`，不要手动启动预览服务。

`e2e/*.e2e.ts` 在桌面和窄屏 Chromium 上运行，不用 `.test.ts` 或 `.spec.ts`，以免 Vitest 重复收集。当前验证未登录跳转、表单必填校验和密码可见性，不需要 Go 或数据库，不覆盖真实登录、授权后的业务或 WebGL。新增业务场景使用隔离数据，不写入真实账号或令牌。

失败时运行 `npx playwright show-report` 查看截图和 trace；修复后用 `npm run test:e2e -- --project=narrow` 等命令定位复测，最后重跑完整 `npm run verify`。GitHub Actions 在前端任务中保存 HTML 报告 7 天，浏览器验证失败则不上传 `web-dist`。发布前还需确认后端和迁移任务通过。
