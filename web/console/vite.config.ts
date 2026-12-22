import { defineConfig } from 'vite'
const vod = process.env.OPENVAAS_CONSOLE_SERVICE === 'VOD'
const target = vod
  ? process.env.OPENVAAS_VOD_ENDPOINT || 'http://127.0.0.1:8080'
  : process.env.OPENVAAS_MPS_ENDPOINT || 'http://127.0.0.1:8090'
export default defineConfig({
  plugins: [
    {
      name: 'console-development-service',
      apply: 'serve',
      transformIndexHtml: (html) =>
        vod
          ? html
              .replace('data-service="MPS"', 'data-service="VOD"')
              .replace('媒体处理控制台', '视频点播控制台')
          : html,
    },
  ],
  base: '/console/',
  server: {
    proxy: {
      '/console/api/': target,
      '/console/openvaas.svg': target,
      ...(vod && {
        '/console/hls.min.js': target,
        '/play': target,
        '/api/playinfo': target,
        '/upload/': target,
      }),
    },
  },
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
