// By default use only read operations. Set OPENVAAS_SMOKE_VIDEO to exercise
// upload, automatic transcoding, playback and cleanup on an isolated account.
import assert from 'node:assert/strict'
import { randomUUID } from 'node:crypto'
import { statSync } from 'node:fs'
import { chromium } from 'playwright-core'
import { checkLoginLanguage, checkWorkspaceLanguage } from './smoke-i18n.mjs'

const {
  OPENVAAS_ACCESS_KEY_ID: id,
  OPENVAAS_ACCESS_KEY_SECRET: secret,
  OPENVAAS_VOD_ENDPOINT: endpoint,
  OPENVAAS_SMOKE_VIDEO: file,
} = process.env
assert(id && secret, 'Set OPENVAAS_ACCESS_KEY_ID and OPENVAAS_ACCESS_KEY_SECRET')
const resume = process.env.OPENVAAS_SMOKE_RESUME === '1'
if (resume) assert(file && statSync(file).size > 16 * 1024 * 1024, 'Resume test needs a video larger than 16 MiB')
const base = new URL('/console/', endpoint || 'http://127.0.0.1:8080')
const browser = await chromium.launch({ channel: 'chrome' })
const page = await browser.newPage({ viewport: { width: 1440, height: 900 } })
const errors = []
page.on('pageerror', (err) => errors.push(err.name))
page.on('response', (r) => {
  if (r.url().endsWith('/api/call') && !r.ok()) errors.push([r.request().postDataJSON().Action, r.status()])
  if (r.url().includes('/upload/')) assert(!new URL(r.url()).searchParams.has('token'))
})
async function visit(hash, title) {
  await page.evaluate((h) => (location.hash = h), hash)
  await page.getByRole('heading', { name: title, exact: true }).first().waitFor()
  await page.waitForLoadState('networkidle')
  assert.equal(await page.locator('.ant-alert-error').count(), 0, hash)
  assert(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth), hash)
}
async function uploadVideo() {
  const title = 'console-smoke-' + randomUUID()
  const button = (name) => page.getByRole('button', { name })
  await button('上传视频').click()
  const drawer = page.locator('.ant-drawer-content-wrapper')
  await drawer.locator('input[type=file]').setInputFiles(file)
  await drawer.locator('#Title').fill(title)
  await drawer.locator('.ant-select').last().click()
  await page.locator('.ant-select-item-option').filter({ hasText: '默认' }).first().click()
  const sent = []
  if (resume) {
    assert(await page.evaluate(() => !!globalThis.crypto?.subtle), 'Resume test requires HTTPS or localhost')
    let interrupted = false
    await page.route('**/upload/video/**', async (route) => {
      const part = new URL(route.request().url()).searchParams.get('part')
      if (part) sent.push(part)
      if (part === '2' && !interrupted) {
        interrupted = true
        return route.abort('connectionfailed')
      }
      return route.continue()
    })
  }
  await button('开始上传').click()
  if (resume) {
    await drawer.getByText('网络连接中断，请重试').waitFor()
    await drawer.getByRole('button', { name: '继续上传' }).click()
    await drawer.waitFor({ state: 'hidden', timeout: 120000 })
    assert.deepEqual(sent.slice(0, 3), ['1', '2', '2'])
    assert.equal(sent.filter((n) => n === '1').length, 1)
    console.log('Verified interruption and resume without sending the confirmed part again')
  }
  const card = page.locator('.vod-tile').filter({ hasText: title })
  await card.waitFor({ timeout: 60000 })
  try {
    await card.getByText('正常', { exact: true }).waitFor({ timeout: 180000 })
    await card.locator('.vod-thumb').click()
    const frame = page.frameLocator('iframe')
    await frame.getByText('自动 / HLS').waitFor()
    const video = frame.locator('video')
    await video.evaluate((el) => {
      el.muted = true
      return el.play()
    })
    await page.waitForFunction(() => {
      const v = document.querySelector('iframe')?.contentDocument?.querySelector('video')
      return v && v.readyState >= 2 && v.currentTime > 0
    })
    await page.keyboard.press('Escape')
    await card.locator('img').waitFor()
    assert(await card.locator('img').evaluate((img) => img.naturalWidth > 0))
  } finally {
    if (await drawer.isVisible()) await page.keyboard.press('Escape')
    await button('管理 ' + title).click()
    await page.getByRole('menuitem', { name: '删除视频' }).click()
    await page.locator('.ant-modal .ant-btn-dangerous').click()
    await card.waitFor({ state: 'detached' })
  }
}
try {
  await page.goto(base.href)
  await page.locator('#AccessKeyId').fill(id)
  await page.locator('#AccessKeySecret').fill(secret)
  await page.locator('button[type=submit]').click()
  await visit('overview', '视频点播概览')
  const cookie = (await page.context().cookies()).find((c) => c.name === 'openvaas_vod')
  assert(cookie?.httpOnly && cookie.sameSite === 'Strict')
  const pages = {
    videos: '视频管理',
    assets: '图片与辅助文件',
    categories: '分类管理',
    tasks: '处理任务',
    groups: '模板与水印',
    domains: '播放域名',
    cache: '刷新与预热',
    usage: '用量统计',
    callbacks: '事件回调',
    keys: '访问密钥',
    explorer: '接口调试台',
  }
  if (await page.getByRole('menuitem', { name: '操作审计' }).count()) pages.audit = '操作审计'
  for (const [hash, title] of Object.entries(pages)) {
    await visit(hash, title)
    if (hash === 'videos' && file) await uploadVideo()
    for (const tab of await page.getByRole('tab').all()) {
      await tab.click()
      await page.waitForLoadState('networkidle')
      assert.equal(await page.locator('.ant-alert-error').count(), 0, hash)
    }
  }
  await page.setViewportSize({ width: 390, height: 844 })
  for (const hash of ['overview', 'videos', 'tasks', 'callbacks', 'explorer'])
    await visit(hash, pages[hash] || '视频点播概览')
  assert.equal(await page.evaluate(() => localStorage.length + sessionStorage.length), 0)
  await checkWorkspaceLanguage(page, true)
  await checkLoginLanguage(page)
  assert.deepEqual(errors, [])
  console.log('VOD console smoke test passed' + (file ? ' including upload and HLS playback' : ''))
} finally {
  await browser.close()
}
