// Keep a fresh Go checkout runnable without a JavaScript toolchain.
import { gzipSync } from 'node:zlib'
import { readFileSync, writeFileSync, copyFileSync } from 'node:fs'
for (const file of ['app.js', 'app.css']) {
  writeFileSync('static/' + file + '.gz', gzipSync(readFileSync('dist/' + file), { level: 9 }))
}
copyFileSync('dist/index.html', 'static/index.html')
// Serve the player offline, without sending viewer data to another CDN.
writeFileSync(
  'static/hls.min.js.gz',
  gzipSync(readFileSync('node_modules/hls.js/dist/hls.min.js'), { level: 9 }),
)
copyFileSync('node_modules/hls.js/LICENSE', 'static/hls.LICENSE')
