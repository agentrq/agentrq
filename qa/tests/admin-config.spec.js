// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

import { test, expect } from '../lib/fixtures.js'
import { clientAddress } from '../lib/app.js'
import { rootToken } from '../lib/settings.js'

// However long a block's form, its Cancel and Save stay in view at the
// bottom, on a wide window and on a phone.
test('the config page keeps Cancel and Save at the bottom of the window', async ({ page }) => {
  await page.setExtraHTTPHeaders({ 'X-Real-IP': clientAddress() })
  await page.goto('/admin/login')
  await page.getByPlaceholder('Paste access token...').fill(rootToken)
  await page.getByRole('button', { name: 'Sign in' }).click()
  await expect(page).toHaveURL(/\/admin\/stats$/)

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
  await expect(page.getByTestId('admin-nav')).not.toContainText('Stats')
  await page.getByTestId('admin-collapse').click()
  await expect(page.getByTestId('admin-nav')).toContainText('Stats')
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
  await expect(page).toHaveURL(/\/admin\/stats$/)
  expect(await (await page.request.get('/api/v1/auth/config')).json()).toMatchObject({ regions: [], region: '' })

  await page.goto('/admin/config')
  await page.locator('#config-tab-regions').click()
  await expect(page.getByTestId('region-own')).toContainText('set AGENTRQ_REGION')
  await expect(page.getByTestId('config-list-add')).toHaveCount(0)
  await expect(page.getByTestId('config-save')).toHaveCount(0)
})
