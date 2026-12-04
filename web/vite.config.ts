import { defineConfig } from 'vite'
import react from '@vitejs/plugin-react'
import tailwindcss from '@tailwindcss/vite'

// 后端默认端口 8421；dev 模式下 /api 与 /ws 代理到本地后端
const BACKEND = 'http://127.0.0.1:8421'

export default defineConfig({
  plugins: [react(), tailwindcss()],
  // @xterm/xterm 6.0.0 发布的是已压缩的 ESM；Vite 默认用 esbuild 再次压缩
  // 时会把 InputHandler.requestMode 闭包引用的参数名改坏（上游 issue #5800），
  // 运行时在首个 DECRQM 查询（vim/htop 等全屏 TUI 启动必发）抛
  // "ReferenceError: i is not defined"，DCS 处理链死亡后写入队列永久停摆，
  // 表现为 vi 打开后输出不再渲染。禁用标识符压缩即可规避。
  esbuild: { minifyIdentifiers: false },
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
