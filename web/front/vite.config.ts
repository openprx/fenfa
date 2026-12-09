import { defineConfig } from 'vite'
import react from '@vitejs/plugin-react'

export default defineConfig({
  plugins: [react()],
  base: '/static/front/',
  server: {
    port: 5173,
    proxy: {
      '/api': 'http://localhost:8000',
      '/events': 'http://localhost:8000',
      '/d': 'http://localhost:8000',
      '/ios': 'http://localhost:8000',
      '/udid': 'http://localhost:8000',
      '/icon': 'http://localhost:8000',
    },
  },
  build: {
    outDir: '../../internal/web/dist/front',
    emptyOutDir: true,
  },
})
