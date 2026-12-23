// Read-only browser smoke test against a running MPS API and an ordinary user key.
import assert from 'node:assert/strict'
import { chromium } from 'playwright-core'
import { checkLoginLanguage, checkWorkspaceLanguage } from './smoke-i18n.mjs'

const {
  OPENVAAS_ACCESS_KEY_ID: id,
  OPENVAAS_ACCESS_KEY_SECRET: secret,
  OPENVAAS_MPS_ENDPOINT: endpoint,
} = process.env
assert(id && secret, 'Set OPENVAAS_ACCESS_KEY_ID and OPENVAAS_ACCESS_KEY_SECRET')
const browser = await chromium.launch({ channel: 'chrome' })
try {
  const page = await browser.newPage()
  const errors = []
  page.on('pageerror', (e) => errors.push(e.message))
  page.on('response', (r) => {
    if (r.url().endsWith('/api/call') && !r.ok()) errors.push(r.status())
  })
  const base = new URL('/console/', endpoint || 'http://127.0.0.1:8090')
  await page.goto(base.href)
  await page.locator('#AccessKeyId').fill(id)
  await page.locator('#AccessKeySecret').fill(secret)
  await page.locator('button[type=submit]').click()
  await page.getByRole('heading', { name: '媒体处理概览' }).waitFor()
  await page.waitForLoadState('networkidle')
  assert.equal(await page.evaluate(() => localStorage.length + sessionStorage.length), 0)
  const cookie = (await page.context().cookies()).find((c) => c.name === 'openvaas_mps')
  assert(cookie?.httpOnly && cookie.sameSite === 'Strict')
  const pages = {
    jobs: '任务管理', pipes: '管道管理', templates: '模板管理', flows: '工作流',
    buckets: '存储管理', notices: '消息通知', keys: '访问密钥', explorer: '接口调试台',
  }
  for (const [hash, title] of Object.entries(pages)) {
    await page.evaluate((h) => (location.hash = h), hash)
    await page.getByRole('heading', { name: title, exact: true }).waitFor()
    await page.waitForLoadState('networkidle')
    assert.equal(await page.locator('.ant-alert-error').count(), 0, hash)
  }
  await page.setViewportSize({ width: 390, height: 844 })
  await page.goto(base.href + '#overview')
  await page.getByRole('heading', { name: '媒体处理概览' }).waitFor()
  assert(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth))
  await checkWorkspaceLanguage(page, false)
  await checkLoginLanguage(page)
  assert.deepEqual(errors, [])
  console.log('Console smoke test passed')
} finally {
  await browser.close()
}
