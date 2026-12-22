import { defineConfig } from 'vite'
export default defineConfig({
  base: '/console/',
  server: { proxy: { '/console/api/': 'http://127.0.0.1:8090' } },
  build: {
    chunkSizeWarningLimit: 1600,
    rolldownOptions: {
      onLog(level, log, handler) {
        if (log.code === 'MODULE_LEVEL_DIRECTIVE' && log.message.includes('use client')) return
        handler(level, log)
      },
      output: { entryFileNames: 'app.js', assetFileNames: 'app.[ext]' },
    },
  },
})
