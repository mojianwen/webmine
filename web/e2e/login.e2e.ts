import { expect, test } from '@playwright/test'

test('未登录访问首页会转到登录页，空表单在本地校验', async ({ page }) => {
  const errors: string[] = []
  page.on('pageerror', error => errors.push(error.message))
  page.on('console', message => {
    if (message.type() === 'error') errors.push(message.text())
  })
  await page.route('**/api/**', route => {
    errors.push(`Unexpected API request: ${route.request().method()}`)
    return route.abort()
  })
  await page.goto('/')
  await expect(page).toHaveURL(/#\/login\?redirect=/)
  const submit = page.getByRole('button', { name: /登\s*录/ })
  await submit.click()
  await expect(page.getByText('请输入账号', { exact: true })).toBeVisible()
  await page.getByPlaceholder('请输入账号').fill('demo')
  await submit.click()
  await expect(page.getByText('请输入密码', { exact: true })).toBeVisible()
  expect(errors).toEqual([])
})

test('登录页支持显示和隐藏密码', async ({ page }) => {
  await page.goto('/#/login')
  const password = page.getByPlaceholder('请输入密码')
  await expect(password).toHaveAttribute('type', 'password')
  await page.getByRole('button', { name: '显示密码' }).click()
  await expect(password).toHaveAttribute('type', 'text')
  await page.getByRole('button', { name: '隐藏密码' }).click()
  await expect(password).toHaveAttribute('type', 'password')
})
