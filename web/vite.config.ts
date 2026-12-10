import { defineConfig, loadEnv } from 'vite'
import vue from '@vitejs/plugin-vue'

export default defineConfig(({ command, mode }) => {
  const isDev = command === 'serve'
  const env = loadEnv(mode, process.cwd(), '')
  const apiTarget = env.VITE_APP_API_URL || 'http://localhost:8081'

  return {
    envPrefix: 'VITE_',
    plugins: [vue()],
    build: {
      outDir: 'dist',
      assetsDir: 'static',
    },
    server: {
      port: 3000,
      proxy: {
        '/api': {
          target: apiTarget,
          changeOrigin: true,
        },
      },
    },
  }
})
