import tailwindcss from '@tailwindcss/vite'
import react from '@vitejs/plugin-react'
import { defineConfig } from 'vite'

export default defineConfig(({ mode }) => ({
  plugins: [react(), tailwindcss()],
  // The desktop app (desktop/) embeds its own build.
  build: mode === 'desktop' ? { outDir: '../desktop/assets/dist', emptyOutDir: true } : undefined,
  server: {
    proxy: { '/api': 'http://localhost:8080' },
  },
}))
