import { defineConfig } from 'vitest/config'
import vue from '@vitejs/plugin-vue'
import { fileURLToPath, URL } from 'node:url'

export default defineConfig({
  plugins: [vue()],
  resolve: {
    alias: {
      // 顺序敏感：更具体的子路径必须排在 '@mo/components' 之前
      '@mo/components/lib/utils': fileURLToPath(new URL('./src/lib/utils.ts', import.meta.url)),
      '@mo/components': fileURLToPath(new URL('./src/index.ts', import.meta.url)),
      '@mo/layouts': fileURLToPath(new URL('./src/layouts/index.ts', import.meta.url)),
      '@mo/tokens': fileURLToPath(new URL('./src/tokens.css', import.meta.url)),
      '@': fileURLToPath(new URL('./src', import.meta.url)),
    },
  },
  test: {
    environment: 'jsdom',
    include: ['src/**/*.test.ts'],
  },
})
