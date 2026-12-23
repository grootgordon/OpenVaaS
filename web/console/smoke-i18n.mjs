// Shared checks for the MPS and VOD browser smoke tests.
import assert from 'node:assert/strict'

async function selectLanguage(page, name, locale) {
  await page.locator('.language').click()
  await page.getByRole('menuitem', { name, exact: true }).click()
  await page.locator(`html[lang="${locale}"]`).waitFor()
}

export async function checkWorkspaceLanguage(page, vod) {
  const hash = vod ? '#videos' : '#jobs'
  await page.evaluate((hash) => (location.hash = hash), hash)
  await page.getByRole('heading', { name: vod ? '视频管理' : '任务管理' }).waitFor()
  await selectLanguage(page, 'English', 'en-US')
  const heading = page.getByRole('heading', { name: vod ? 'Videos' : 'Jobs', exact: true })
  await heading.waitFor()
  assert.equal(new URL(page.url()).hash, hash)
  assert.equal(await page.title(), (vod ? 'Video on Demand' : 'Media Processing') + ' Console · OpenVaaS')
  assert(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth))
  if (vod) {
    await page.getByPlaceholder('Search titles, tags or descriptions').waitFor()
  } else {
    await page.getByPlaceholder('Start date').waitFor()
  }
  await page.reload()
  await heading.waitFor()
  assert(
    await page.evaluate(
      () =>
        sessionStorage.length === 0 &&
        localStorage.length === 1 &&
        localStorage.getItem('openvaas.console.locale') === 'en-US',
    ),
  )
  await page.locator('.profile').click()
  await page.getByText('Sign out', { exact: true }).click()
}

export async function checkLoginLanguage(page) {
  await page.getByRole('heading', { name: 'Sign in to the console' }).waitFor()
  await page.locator('button[type=submit]').click()
  await page.getByText('Enter your AccessKey Secret', { exact: true }).waitFor()
  await page.locator('#AccessKeyId').fill('test-input')
  await selectLanguage(page, '简体中文', 'zh-CN')
  await page.getByText('请输入 AccessKey Secret', { exact: true }).waitFor()
  assert.equal(await page.locator('#AccessKeyId').inputValue(), 'test-input')
  await page.getByRole('heading', { name: '登录控制台' }).waitFor()
}
