import { defineConfig } from 'vite'
import react from '@vitejs/plugin-react'
import tailwindcss from '@tailwindcss/vite'

// 后端默认端口 8421；dev 模式下 /api 与 /ws 代理到本地后端
const BACKEND = 'http://127.0.0.1:8421'

export default defineConfig({
  plugins: [react(), tailwindcss()],
  server: {
    proxy: {
      '/api': { target: BACKEND, changeOrigin: true },
      '/ws': { target: BACKEND, ws: true },
    },
  },
  build: {
    outDir: 'dist',
    // 沙箱环境的删除护栏会拦截 rmSync，改为覆盖写入
    emptyOutDir: false,
  },
})
