// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

import { test, expect } from '../lib/fixtures.js'
import { clientAddress, signIn } from '../lib/app.js'
import { rootToken } from '../lib/settings.js'

const LICENSE = '/admin/v1/license'
const BLOCK = '/admin/v1/configurations/license'

test('an admin chooses the license before anything else, and a licensed edition needs a genuine key', async ({ page }) => {
  await page.setExtraHTTPHeaders({ 'X-Real-IP': clientAddress() })
  await page.goto('/admin/login')
  await page.getByPlaceholder('Paste access token...').fill(rootToken)
  await page.getByRole('button', { name: 'Sign in' }).click()
  await expect(page).toHaveURL(/\/admin\/hooks$/)

  // A server no admin chose a license for yet.
  const cleared = await page.request.put(BLOCK, { data: { value: { edition: '', key: '' }, reason: 'QA: start over' } })
  expect(cleared.status(), 'clearing the edition').toBe(200)
  expect(await (await page.request.get(LICENSE)).json()).toMatchObject({ edition: '', setupRequired: true, status: 'unset' })

  await page.goto('/admin/config')
  await expect(page, 'setup comes first').toHaveURL(/\/admin\/setup$/)
  await expect(page.getByRole('heading', { name: 'Choose the license' })).toBeVisible()
  await expect(page.getByTestId('license-status')).toContainText('No license chosen yet')
  await page.screenshot({ path: test.info().outputPath('license-setup.png'), fullPage: true })

  // A licensed edition is refused without a genuine key, saying why.
  await page.getByTestId('license-edition-commercial').click()
  await expect(page.getByTestId('license-save')).toBeDisabled()
  await page.getByTestId('license-key').fill('not-a-key')
  await page.getByTestId('license-save').click()
  await page.getByTestId('config-reason').fill('QA: a key that is none')
  await page.getByTestId('config-reason-confirm').click()
  await expect(page.getByTestId('license-error')).toContainText('license.key: the license key is not genuine')
  await page.screenshot({ path: test.info().outputPath('license-refused.png'), fullPage: true })
  expect((await (await page.request.get(LICENSE)).json()).status, 'nothing was saved').toBe('unset')

  // The AGPLv3 needs no key, and opens the admin pages.
  await page.getByTestId('license-edition-agplv3').click()
  await expect(page.getByTestId('license-key')).toHaveCount(0)
  await page.getByTestId('license-save').click()
  // The reason a refused save was given is still there.
  await expect(page.getByTestId('config-reason')).toHaveValue('QA: a key that is none')
  await page.getByTestId('config-reason').fill('QA: the AGPLv3')
  await page.getByTestId('config-reason-confirm').click()
  // The regions come next; a server told of no region of its own has none.
  await expect(page).toHaveURL(/\/admin\/setup\?step=regions$/)
  await expect(page.getByRole('heading', { name: 'Regions (optional)' })).toBeVisible()
  await page.screenshot({ path: test.info().outputPath('license-regions.png'), fullPage: true })
  await page.getByTestId('setup-skip').click()
  await expect(page).toHaveURL(/\/admin\/hooks$/)
  expect(await (await page.request.get(LICENSE)).json()).toMatchObject({ edition: 'agplv3', setupRequired: false, status: 'notNeeded' })

  // The License tab comes first on the config page.
  await page.goto('/admin/config')
  await expect(page).toHaveURL(/\/admin\/config$/)
  await expect(page.getByTestId('license-panel')).toBeVisible()
  await expect(page.getByTestId('license-status')).toContainText('runs under the GNU AGPLv3')
  await page.screenshot({ path: test.info().outputPath('license-config.png'), fullPage: true })

  await page.setViewportSize({ width: 390, height: 844 })
  await page.screenshot({ path: test.info().outputPath('license-config-phone.png'), fullPage: true })
})

// The server's lock is in the backend's own tests: a lock needs a key that
// does not hold, and saving one is refused. This shows what a user then sees,
// from the answers a locked server gives.
test('a user sees the grace banner, and then the locked page', async ({ page }) => {
  await signIn(page)
  const user = await (await page.request.get('/api/v1/auth/user')).json()
  const locksAt = new Date(Date.now() + 3 * 86400e3).toISOString()
  let license = { locked: false, message: "This server's license has expired. Ask the server's admin to renew it.", locksAt }
  await page.route('**/api/v1/auth/user', (route) => route.fulfill({ json: { ...user, license } }))

  await page.goto('/')
  await expect(page.getByTestId('license-grace')).toContainText('The server locks on')
  await page.screenshot({ path: test.info().outputPath('license-grace.png') })

  license = { locked: true, message: license.message }
  await page.route('**/api/v1/workspaces*', (route) => route.fulfill({
    status: 403, headers: { 'X-AgentRQ-License': 'locked' }, json: { error: { message: license.message, code: 403 } },
  }))
  await page.goto('/kanban')
  await expect(page).toHaveURL(/\/license-locked$/)
  await expect(page.getByTestId('license-locked')).toContainText('This server is locked')
  await expect(page.getByTestId('license-locked')).toContainText('has expired')
  await page.screenshot({ path: test.info().outputPath('license-locked.png') })
  await page.setViewportSize({ width: 390, height: 844 })
  await page.screenshot({ path: test.info().outputPath('license-locked-phone.png') })
})
