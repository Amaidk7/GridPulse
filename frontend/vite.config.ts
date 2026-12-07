import { defineConfig } from 'vite'
import react from '@vitejs/plugin-react'

// Dev server teen backends ko proxy karta hai, isliye browser ko CORS ki zarurat nahi.
export default defineConfig({
  plugins: [react()],
  server: {
    port: 5173,
    proxy: {
      '/api': { target: 'http://127.0.0.1:8080', changeOrigin: true },
      '/stream': { target: 'http://127.0.0.1:8081', changeOrigin: true },
      '/sim': {
        target: 'http://127.0.0.1:9100',
        changeOrigin: true,
        rewrite: (path) => path.replace(/^\/sim/, ''),
      },
    },
  },
})