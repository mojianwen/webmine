/**
 * 关于构建时的 chunk 体积警告（three.module 约 688 kB / gzip 177 kB）：
 *   这是**已知且接受**的代价。three 只在钻孔三维页按需 `import()`，天然单独成 chunk，
 *   主包仍是 291 kB，首屏不加载它。所以不要去"消警告"（调大 chunkSizeWarningLimit、
 *   或者硬塞进 manualChunks 让别的包替它背）——那只会让下一个**真正**变大的包失去提示。
 *
 *   2026-11-10 事故备忘：这条警告走的是 **stderr**，而 scripts/webmine.ps1 当时是
 *   $ErrorActionPreference='Stop' + `2>&1 | Out-Null`，PowerShell 5.1 把 stderr 的每一行
 *   包装成 ErrorRecord 直接中止了脚本——表现为"重启服务报错"，实际 npm run build 退出码是 0。
 *   脚本侧已改成统一走 Invoke-Native（继续执行 + 只认 $LASTEXITCODE），
 *   **不要把启动脚本的健壮性建立在"第三方工具不写 stderr"这个假设上**。
 */
import { defineConfig } from 'vite'
import vue from '@vitejs/plugin-vue'
import tailwindcss from '@tailwindcss/vite'
import { fileURLToPath, URL } from 'node:url'

export default defineConfig({
  plugins: [vue(), tailwindcss()],
  resolve: {
    alias: {
      // 组件库内部沿用 @mo/* 别名，重定向到本地 src（迁移后自包含）。
      // 顺序敏感：更具体的子路径必须排在 '@mo/components' 之前，否则会被前缀规则吞掉。
      '@mo/components/lib/utils': fileURLToPath(new URL('./src/lib/utils.ts', import.meta.url)),
      '@mo/components': fileURLToPath(new URL('./src/index.ts', import.meta.url)),
      '@mo/layouts': fileURLToPath(new URL('./src/layouts/index.ts', import.meta.url)),
      '@mo/tokens': fileURLToPath(new URL('./src/tokens.css', import.meta.url)),
      '@': fileURLToPath(new URL('./src', import.meta.url)),
    },
  },
  server: {
    host: '127.0.0.1',
    port: 5219,
    strictPort: true,
    // 开发期代理：/api → 本地 Go 后端（8080）
    proxy: {
      '/api': {
        target: 'http://localhost:8080',
        changeOrigin: true,
      },
    },
  },
})
