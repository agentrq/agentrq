// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

import { test, expect } from '../lib/fixtures.js'
import { clientAddress } from '../lib/app.js'
import { rootToken } from '../lib/settings.js'

const CONFIGS = '/admin/v1/configurations'
const HISTORIES = '/admin/v1/configuration-histories'

test('a config save keeps the version it replaces, and a rollback puts it back', async ({ page }) => {
  await page.setExtraHTTPHeaders({ 'X-Real-IP': clientAddress() })
  await page.goto('/admin/login')
  await page.getByPlaceholder('Paste access token...').fill(rootToken)
  await page.getByRole('button', { name: 'Sign in' }).click()
  await expect(page).toHaveURL(/\/admin\/hooks$/)
  const read = async (url) => (await page.request.get(url)).json()
  const smtp = async () => (await read(CONFIGS)).configurations.find((b) => b.key === 'smtp').value
  const host = (await smtp()).host ?? ''
  // A server this suite reuses has versions already.
  const { currentVersion: first } = await read(HISTORIES)

  const refused = await page.request.put(`${CONFIGS}/smtp`, { data: { value: { ...(await smtp()), host: 'nowhere' } } })
  expect(refused.status(), 'a save without a reason').toBe(422)

  const shot = (name) => page.screenshot({ path: test.info().outputPath(`${name}.png`), animations: 'disabled' })
  await page.goto('/admin/config')
  await page.getByTestId('config-tab-smtp').click()
  await page.getByTestId('config-smtp.host').fill('relay.example.com')
  await page.getByTestId('config-save').click()
  await expect(page.getByTestId('config-reason')).toBeFocused()
  await expect(page.getByTestId('config-reason-confirm')).toBeDisabled()
  await page.getByTestId('config-reason').fill('Move mail to the new relay')
  await shot('reason')
  await page.getByTestId('config-reason-confirm').click()
  await expect(page.getByText('Saved SMTP.')).toBeVisible()
  expect((await smtp()).host).toBe('relay.example.com')

  await page.getByTestId('config-tab-history').click()
  await expect(page.getByTestId('config-version-current')).toContainText(`Version ${first + 1}`)
  const row = page.getByTestId('config-version').first()
  await expect(row).toContainText(`Version ${first}`)
  await expect(row).toContainText('by Superadmin')
  await expect(row).toContainText('Move mail to the new relay')

  await row.getByTestId('config-rollback').click()
  await page.getByTestId('config-reason').fill('The relay drops mail')
  await shot('rollback')
  await page.getByTestId('config-reason-confirm').click()
  await expect(page.getByTestId('config-version-current')).toContainText(`Version ${first + 2}`)
  await expect(row).toContainText('[ROLLBACK] The relay drops mail')
  expect((await smtp()).host ?? '').toBe(host)
  await shot('history')
  await page.getByTestId('config-tab-smtp').click()
  await expect(page.getByTestId('config-smtp.host')).toHaveValue(host)

  await page.getByTestId('config-tab-history').click()
  await expect(row).toBeVisible()
  await page.emulateMedia({ colorScheme: 'dark' })
  await page.evaluate(() => localStorage.setItem('theme', 'dark'))
  await page.reload()
  await page.getByTestId('config-tab-history').click()
  await expect(row).toBeVisible()
  await shot('history-dark')
  await row.getByTestId('config-rollback').click()
  await shot('rollback-dark')
  await page.getByTestId('config-reason-cancel').click()

  await page.setViewportSize({ width: 390, height: 844 })
  await expect(row).toBeVisible()
  await shot('history-phone')
})
