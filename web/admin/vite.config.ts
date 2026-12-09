import { defineConfig } from 'vite'
import react from '@vitejs/plugin-react'

export default defineConfig({
  plugins: [react()],
  base: '/static/admin/',
  server: {
    port: 5174,
    strictPort: true,
    proxy: {
      '/api': 'http://localhost:8000',
      '/admin/api': 'http://localhost:8000',
      '/admin/exports': 'http://localhost:8000',
      '/d': 'http://localhost:8000',
      '/ios': 'http://localhost:8000',
      '/udid': 'http://localhost:8000',
      '/upload': 'http://localhost:8000',
      '/smart-upload': 'http://localhost:8000',
      '/icon': 'http://localhost:8000',
    },
  },
  build: {
    outDir: '../../internal/web/dist/admin',
    emptyOutDir: true,
  },
})
