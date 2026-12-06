import { defineConfig, loadEnv } from 'vite'
import vue from '@vitejs/plugin-vue'

// 前端已并入后端仓库，API 目标不得写死某个部署环境的域名。
// 默认指向本机 Nginx 回环入口（deploy/nginx/nginx.conf.template 的 127.0.0.1:8080）；
// 需要联调远端时通过环境变量或 .env 覆盖，例如 VITE_API_TARGET=https://your-api-host npm run dev。
export default defineConfig(({ mode }) => {
  const env = loadEnv(mode, process.cwd(), '')
  const apiTarget = env.VITE_API_TARGET || 'http://127.0.0.1:8080'
  const proxyOptions = { target: apiTarget, changeOrigin: true, secure: false }

  return {
    plugins: [vue()],
    base: '/',
    build: {
      outDir: 'dist',
      sourcemap: false,
      // 生产构建移除 console/debugger，避免泄露调试信息
      esbuild: {
        drop: ['console', 'debugger']
      },
      chunkSizeWarningLimit: 1024,
      rollupOptions: {
        output: {
          manualChunks: {
            'element-plus': ['element-plus', '@element-plus/icons-vue'],
            'vue-vendor': ['vue', 'vue-router', 'pinia']
          }
        }
      }
    },
    server: {
      host: true,
      proxy: {
        '/api': { ...proxyOptions },
        '/healthz': { ...proxyOptions },
        '/readyz': { ...proxyOptions },
        '/metrics': { ...proxyOptions }
      }
    }
  }
})
