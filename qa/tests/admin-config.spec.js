// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

import { test, expect } from '../lib/fixtures.js'
import { clientAddress } from '../lib/app.js'
import { restartBackend } from '../lib/mcp.js'
import { rootToken } from '../lib/settings.js'

// However long a block's form, its Cancel and Save stay in view at the
// bottom, on a wide window and on a phone.
test('the config page keeps Cancel and Save at the bottom of the window', async ({ page }) => {
  await page.setExtraHTTPHeaders({ 'X-Real-IP': clientAddress() })
  await page.goto('/admin/login')
  await page.getByPlaceholder('Paste access token...').fill(rootToken)
  await page.getByRole('button', { name: 'Sign in' }).click()
  await expect(page).toHaveURL(/\/admin\/hooks$/)

  for (const [name, size] of [['wide', { width: 1400, height: 900 }], ['phone', { width: 390, height: 844 }]]) {
    await page.setViewportSize(size)
    await page.goto('/admin/config')
    await expect(page.getByTestId('license-panel')).toBeVisible()
    if (name === 'phone') await page.getByTestId('config-tab-select').selectOption('app')
    else await page.locator('#config-tab-app').click()

    const field = page.getByTestId('config-panel').locator('input[type="text"], input:not([type])').first()
    await field.fill(`${await field.inputValue()}x`)
    const bar = page.getByTestId('sticky-actions')
    await expect(bar.getByRole('button', { name: 'Save' })).toBeEnabled()
    await expect(bar.getByRole('button', { name: 'Cancel' })).toBeEnabled()
    const box = await bar.boundingBox()
    expect(box.y + box.height, 'the bar sits at the bottom of the window').toBeLessThanOrEqual(size.height)
    expect(box.y + box.height, 'the bar sits at the bottom of the window').toBeGreaterThan(size.height - 80)
    await page.screenshot({ path: test.info().outputPath(`config-actions-${name}.png`) })

    await bar.getByRole('button', { name: 'Cancel' }).click()
    await expect(bar.getByRole('button', { name: 'Save' })).toBeDisabled()
  }

  // Only the panel scrolls: the page's header stays put.
  await page.setViewportSize({ width: 1400, height: 900 })
  await page.locator('#config-tab-app').click()
  await page.getByTestId('config-panel').evaluate((el) => el.scrollTo(0, el.scrollHeight))
  await expect(page.getByRole('heading', { name: 'Config', exact: true })).toBeInViewport()

  // The sidebar starts collapsed, and expands.
  await expect(page.getByTestId('admin-nav')).not.toContainText('Hooks')
  await page.getByTestId('admin-collapse').click()
  await expect(page.getByTestId('admin-nav')).toContainText('Hooks')
  await page.getByTestId('admin-collapse').click()

  // The License tab, too.
  await page.goto('/admin/config')
  await expect(page.getByTestId('license-panel')).toBeVisible()
  await expect(page.getByTestId('sticky-actions').getByRole('button', { name: 'Cancel' })).toBeDisabled()
  await page.screenshot({ path: test.info().outputPath('config-actions-license.png') })
})

// A server told of no region of its own can list none: the tab says how to,
// with nothing to save.
test('the Regions tab says how to use regions on a server with none', async ({ page }) => {
  await page.setExtraHTTPHeaders({ 'X-Real-IP': clientAddress() })
  await page.goto('/admin/login')
  await page.getByPlaceholder('Paste access token...').fill(rootToken)
  await page.getByRole('button', { name: 'Sign in' }).click()
  await expect(page).toHaveURL(/\/admin\/hooks$/)
  expect(await (await page.request.get('/api/v1/auth/config')).json()).toMatchObject({ regions: [], region: '' })

  await page.goto('/admin/config')
  await page.locator('#config-tab-regions').click()
  await expect(page.getByTestId('region-own')).toContainText('set AGENTRQ_REGION')
  await expect(page.getByTestId('config-list-add')).toHaveCount(0)
  await expect(page.getByTestId('config-save')).toHaveCount(0)
})

test('a saved setting says it waits for a restart, until the server has had one', async ({ page }) => {
  await page.setExtraHTTPHeaders({ 'X-Real-IP': clientAddress() })
  await page.goto('/admin/login')
  await page.getByPlaceholder('Paste access token...').fill(rootToken)
  await page.getByRole('button', { name: 'Sign in' }).click()
  await expect(page).toHaveURL(/\/admin\/hooks$/)
  const CONFIGS = '/admin/v1/configurations'
  const smtp = async () => (await (await page.request.get(CONFIGS)).json()).configurations.find((b) => b.key === 'smtp')
  const put = async (change) => {
    const { value } = await smtp()
    const res = await page.request.put(`${CONFIGS}/smtp`, { data: { value: { ...value, ...change }, reason: 'QA' } })
    expect(res.status()).toBe(200)
  }
  const { value: before, waitsForRestart } = await smtp()
  expect(waitsForRestart).toEqual([])
  const shot = (name) => page.screenshot({ path: test.info().outputPath(`${name}.png`), animations: 'disabled' })

  try {
    await put({ host: 'relay.example.com', password: 'a-secret-of-this-test' })
    expect((await smtp()).waitsForRestart).toEqual(['host', 'password'])
    const answer = await (await page.request.get(CONFIGS)).text()
    expect(answer).not.toContain('a-secret-of-this-test')

    await page.goto('/admin/config')
    await page.getByTestId('config-tab-smtp').click()
    await expect(page.getByTestId('config-waiting')).toHaveText('Waiting for a restart: SMTP')
    await expect(page.getByTestId('config-waits')).toHaveCount(2)
    await shot('waits')
    await page.evaluate(() => localStorage.setItem('theme', 'dark'))
    await page.reload()
    await page.getByTestId('config-tab-smtp').click()
    await expect(page.getByTestId('config-waits')).toHaveCount(2)
    await shot('waits-dark')
    await page.setViewportSize({ width: 390, height: 844 })
    await shot('waits-phone-dark')

    // The page is left open, with something typed, and looked at again after
    // the restart: the marks go, what is typed stays.
    await page.getByTestId('config-smtp.host').fill('typed.example.com')
    await restartBackend()
    await expect(page.getByTestId('config-waiting')).toHaveText('Waiting for a restart: SMTP')
    await page.evaluate(() => window.dispatchEvent(new Event('focus')))
    await expect(page.getByTestId('config-waiting')).toHaveText('')
    await expect(page.getByTestId('config-waits')).toHaveCount(0)
    await expect(page.getByTestId('config-smtp.host')).toHaveValue('typed.example.com')
    expect(await smtp()).toMatchObject({ value: { host: 'relay.example.com' }, waitsForRestart: [] })
  } finally {
    await put({ host: before.host, password: '' })
    await restartBackend()
  }
})

test('a saved secret never reaches the page: it is replaced or removed there, not shown', async ({ page, browser }) => {
  const headers = { 'X-Real-IP': clientAddress() }
  await page.setExtraHTTPHeaders(headers)
  await page.goto('/admin/login')
  await page.getByPlaceholder('Paste access token...').fill(rootToken)
  await page.getByRole('button', { name: 'Sign in' }).click()
  await expect(page).toHaveURL(/\/admin\/hooks$/)
  // Everything the server sends the page from here on.
  const answers = []
  page.on('response', (r) => { if (r.url().includes('/admin/v1/')) answers.push(r.text().catch(() => '')) })
  const FIRST = 'first-secret-of-this-test'
  const SECOND = 'second-secret-of-this-test'
  const none = async (...secrets) => {
    const seen = (await Promise.all(answers)).join('\n') + (await page.content())
      + (await page.locator('input, textarea').evaluateAll((all) => all.map((f) => f.value).join('\n')))
    for (const s of secrets) expect(seen).not.toContain(s)
  }
  const password = page.getByTestId('config-smtp.password')
  const eye = page.getByTestId('config-reveal-smtp.password')
  const remove = page.getByTestId('config-remove-smtp.password')
  const saved = page.getByText('Saved SMTP.')
  const save = () => page.getByTestId('config-save').click()
  const open = async () => {
    await page.goto('/admin/config')
    await page.getByTestId('config-tab-smtp').click()
  }
  const shot = (name) => page.screenshot({ path: test.info().outputPath(`${name}.png`), animations: 'disabled' })

  await open()
  await expect(eye).toHaveCount(0)
  await expect(remove).toHaveCount(0)
  await password.fill(FIRST)
  await eye.click()
  await expect(password).toHaveAttribute('type', 'text')
  await shot('typed')
  await save()
  await expect(saved).toBeVisible()
  await expect(password).toHaveValue('')
  await expect(password).toHaveAttribute('placeholder', 'Set. Type a new value to replace it')
  await expect(eye).toHaveCount(0)
  await none(FIRST)

  // Somebody else saves meanwhile: this save is refused, and shows nothing of theirs.
  const other = await browser.newContext({ extraHTTPHeaders: headers, storageState: await page.context().storageState(), baseURL: new URL(page.url()).origin })
  const url = '/admin/v1/configurations'
  const smtp = (await (await other.request.get(url)).json()).configurations.find((b) => b.key === 'smtp')
  expect((await other.request.put(`${url}/smtp`, { data: { value: { ...smtp.value, password: SECOND }, reason: 'QA' } })).status()).toBe(200)
  await page.getByTestId('config-smtp.host').fill('relay.example.com')
  await save()
  await expect(page.getByTestId('config-error')).toContainText('changed meanwhile')
  await none(FIRST, SECOND)
  await open()
  await expect(password).toHaveValue('')
  await none(FIRST, SECOND)

  await remove.click()
  await shot('remove')
  await page.getByRole('dialog').getByRole('button', { name: 'Remove' }).click()
  await expect(password).toHaveAttribute('placeholder', 'Removed when you save')
  await save()
  await expect(saved).toBeVisible()
  await expect(remove).toHaveCount(0)
  expect((await (await other.request.get(url)).json()).configurations.find((b) => b.key === 'smtp').value.password).toBe('')

  // Beside Generate, Remove and Keep stand in one line with it, as high.
  const token = 'prometheus.token'
  await page.getByTestId('config-tab-prometheus').click()
  await page.getByTestId(`config-generate-${token}`).click()
  await page.getByTestId('config-save').click()
  await page.getByTestId('config-reason').fill('QA')
  await page.getByTestId('config-reason-confirm').click()
  const inLine = async () => {
    const [a, b] = await Promise.all(['generate', 'remove'].map((n) => page.getByTestId(`config-${n}-${token}`).boundingBox()))
    expect([b.y, b.height]).toEqual([a.y, a.height])
  }
  await inLine()
  await page.getByTestId(`config-remove-${token}`).click()
  await page.getByRole('dialog').getByRole('button', { name: 'Remove' }).click()
  await expect(page.getByTestId(`config-remove-${token}`)).toHaveText('Keep')
  await inLine()
  await page.setViewportSize({ width: 390, height: 844 })
  await inLine()
  await page.setViewportSize({ width: 1280, height: 720 })
  await save()

  // The history names the setting, never what it was.
  await page.getByTestId('config-tab-history').click()
  await expect(page.getByTestId('config-version').first()).toBeVisible()
  await none(FIRST, SECOND)
  await other.close()
})
