---
name: webmine-vue
description: Use when changing WebMine Vue 3 pages, TypeScript API clients, hash routes, composables, Tailwind styles or Vitest tests.
---

# Vue 前端

以 `web/` 为工作目录。先定位 `src/pages` 中同类页面及 `src/api` 的响应类型。复用 `src/components`、`src/ui` 和 `src/tokens.css`，不要绕过已有请求封装。

1. 使用类型明确的 props、emits 与 `<script setup lang="ts">`。可复用状态放 composable；切换项目或卸载时阻止旧请求覆盖新状态，释放订阅。
2. 新增页面核对 `src/router/routes.ts`、`implemented.ts`、`index.ts` 的登记、懒加载和权限守卫。保留 hash 导航及登录后的返回地址。
3. 覆盖加载、空、错误和成功状态。交互元素提供键盘操作与可访问名称，使用实际窄屏检查溢出。
4. 运行 `npm test -- src/router` 或目标 Vitest 文件。用户路径在 `e2e/` 补 Playwright 断言，优先使用角色和标签，等待可见结果而非固定延迟。最终运行 `npm run verify`；Vite 构建不等同于类型检查。
