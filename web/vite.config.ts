import { defineConfig } from 'vite'
import react from '@vitejs/plugin-react'
import tailwindcss from '@tailwindcss/vite'
import { writeFileSync } from 'node:fs'
import { resolve } from 'node:path'

let distDir = ''

// 后端默认端口 8421；dev 模式下 /api 与 /ws 代理到本地后端
const BACKEND = 'http://127.0.0.1:8421'

export default defineConfig({
  plugins: [
    react(),
    tailwindcss(),
    {
      name: 'keep-embed-placeholder',
      configResolved(config) {
        distDir = config.build.outDir
      },
      closeBundle() {
        // emptyOutDir 会清空 dist；go:embed 要求 web/dist 至少保留一个文件
        writeFileSync(resolve(distDir, '.gitkeep'), '')
      },
    },
  ],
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
    // 每次构建清空旧哈希产物，避免残留文件被 //go:embed all:web/dist 打进二进制
    emptyOutDir: true,
  },
})
