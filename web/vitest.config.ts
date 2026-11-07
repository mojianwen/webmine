import { defineConfig } from 'vitest/config'
import vue from '@vitejs/plugin-vue'
import { fileURLToPath, URL } from 'node:url'

export default defineConfig({
  plugins: [vue()],
  resolve: {
    alias: {
      '@mo/components': fileURLToPath(new URL('./src/index.ts', import.meta.url)),
      '@mo/components/lib/utils': fileURLToPath(new URL('./src/lib/utils.ts', import.meta.url)),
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
