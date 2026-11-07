import { defineConfig } from 'vite'
import vue from '@vitejs/plugin-vue'
import tailwindcss from '@tailwindcss/vite'
import { fileURLToPath, URL } from 'node:url'

export default defineConfig({
  plugins: [vue(), tailwindcss()],
  resolve: {
    alias: {
      // 组件库内部沿用 @mo/* 别名，重定向到本地 src（迁移后自包含）
      '@mo/components': fileURLToPath(new URL('./src/index.ts', import.meta.url)),
      '@mo/components/lib/utils': fileURLToPath(new URL('./src/lib/utils.ts', import.meta.url)),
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
