// Keep a fresh Go checkout runnable without a JavaScript toolchain.
import { gzipSync } from 'node:zlib'
import { readFileSync, writeFileSync, copyFileSync } from 'node:fs'
for (const file of ['app.js', 'app.css']) {
  writeFileSync('static/' + file + '.gz', gzipSync(readFileSync('dist/' + file), { level: 9 }))
}
copyFileSync('dist/index.html', 'static/index.html')
