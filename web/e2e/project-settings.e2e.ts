import { expect, test } from '@playwright/test'

test('TC-M1-09/10：切换已有基准，编辑映射和中段并刷新回读', async ({ page }, info) => {
  test.skip(process.env.WEBMINE_DISPOSABLE_SETTINGS !== '1', '仅在本机可丢弃配置验收库执行')
  const password = process.env.WEBMINE_SETTINGS_PASSWORD
  if (!password) throw new Error('请提供测试管理员口令')
  const base = 'http://127.0.0.1:58139/#/'
  await page.addInitScript(() => localStorage.setItem('webmine-mine-id', '2'))
  await page.goto(base + 'login')
  await page.getByPlaceholder('请输入账号').fill('admin')
  await page.getByPlaceholder('请输入密码').fill(password)
  await page.getByPlaceholder('请输入密码').press('Enter')
  await page.waitForURL(url => !url.hash.includes('login'))
  await page.goto(base + 'settings/datum')
  const rows = page.locator('tbody tr')
  await expect(rows).toHaveCount(3)
  const current = rows.filter({ has: page.getByText('当前', { exact: true }) })
  await expect(current).toHaveCount(1)
  const target = (await current.getByText('VD', { exact: true }).count()) ? 'F7A' : 'VD'
  const row = rows.filter({ has: page.getByText(target, { exact: true }) })
  page.once('dialog', dialog => dialog.accept())
  await row.getByRole('button', { name: '设为当前' }).click()
  await expect(row.getByText('当前', { exact: true })).toBeVisible()
  await page.reload()
  await expect(rows.getByText('当前', { exact: true })).toHaveCount(1)
  await expect(row.getByText('当前', { exact: true })).toBeVisible()
  await page.goto(base + 'settings/layers')
  for (const [tab, label, placeholder] of [['图层映射', '编辑图层映射 F7', '2026 地形图导入'], ['中段', '编辑中段 F7', '1400 中段']]) {
    const name = `${tab}-${info.project.name}-${Date.now()}`
    await page.getByRole('tab', { name: new RegExp(tab) }).click()
    await page.getByRole('button', { name: label, exact: true }).click()
    const dialog = page.getByRole('dialog')
    await dialog.getByPlaceholder(placeholder).fill(name)
    await dialog.getByRole('button', { name: '保存', exact: true }).click()
    await expect(dialog).toBeHidden()
    await page.reload()
    await page.getByRole('tab', { name: new RegExp(tab) }).click()
    await expect(page.getByRole('cell', { name, exact: true })).toBeVisible()
  }
})
