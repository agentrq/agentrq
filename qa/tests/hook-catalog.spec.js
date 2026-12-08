// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

import { test, expect } from '../lib/fixtures.js'
import { nextResponse, unique, watchTraffic } from '../lib/app.js'

const API = '/api/v1'

// The run's catalog (lib/catalog.mjs) lists one hook, sentry, released as
// this repository builds it.
test('a hook is added from the catalog and registered with a saved secret', async ({ page }) => {
  const traffic = watchTraffic(page)
  const secret = `QA_${unique('sentry').replace(/[^A-Za-z0-9]/g, '_').toUpperCase()}`.slice(0, 64)
  const added = await page.request.post(`${API}/secrets`, { data: { name: secret, value: 'sentry-client-secret' } })
  expect(added.status(), await added.text()).toBe(201)

  await page.goto('/events/hooks/new')
  const sentry = page.locator('[data-test="catalog-entry"][data-name="sentry"]')
  await expect(sentry, 'the catalog hook').toBeVisible()
  await expect(page.getByRole('region', { name: 'Error tracking' }), 'its category').toContainText('sentry')
  await expect(sentry.getByTestId('catalog-needs'), 'what it checks with').toContainText('Client secret of the Sentry integration')
  await expect(sentry.getByTestId('catalog-events'), 'its events').toContainText('issue.created')
  await expect(sentry.locator('[data-test="hook-icon"]'), 'its icon').toBeVisible()

  await page.getByTestId('catalog-search').fill('metric_alert critical')
  await expect(page.getByTestId('catalog-entry'), 'found by an event').toHaveCount(1)
  await page.getByTestId('catalog-search').fill('nothing like this')
  await expect(page.getByTestId('catalog-none')).toBeVisible()
  await page.getByTestId('catalog-none').getByRole('button').click()
  await page.screenshot({ path: test.info().outputPath('hook-catalog.png') })

  // Add installs it, checked against its release; a reused data dir has it already.
  const pick = sentry.getByTestId('catalog-pick')
  if ((await pick.textContent()).trim() === 'Add') {
    const installed = nextResponse(page, 'POST', '/hooks/catalog/sentry/install')
    await pick.click()
    expect((await installed).status(), 'the install').toBe(200)
    await expect(page.getByText(/Installed sentry \d+\.\d+\.\d+\./), 'the toast').toBeVisible()
  } else {
    await pick.click()
  }
  await expect(page.getByTestId('reg-picked'), 'the hook, picked').toContainText('sentry')
  await expect(page).toHaveURL(/\/events\/hooks\/new\?hook=/)

  await page.getByTestId('reg-name').fill(`qa ${secret}`)
  await page.getByTestId('reg-source-clientSecret-saved').click()
  await page.getByTestId('reg-ref-clientSecret').selectOption(secret)
  await page.screenshot({ path: test.info().outputPath('hook-catalog-form.png') })
  const registered = nextResponse(page, 'POST', '/hooks/registrations')
  await page.getByTestId('reg-submit').click()
  const res = await registered
  expect(res.status()).toBe(201)
  const reg = await res.json()
  expect(reg.secretRefs, 'the input names the secret').toEqual({ clientSecret: secret })
  expect(JSON.stringify(reg), 'never its value').not.toContain('sentry-client-secret')
  await expect(page).toHaveURL(new RegExp(`/events/hooks/${reg.id}$`))

  // Installed, it is offered to use as it is.
  await page.goto('/events/hooks/new')
  await expect(sentry.getByTestId('catalog-installed')).toHaveText('installed')
  await expect(sentry.getByTestId('catalog-pick')).toHaveText('Use')
  await expect(sentry.getByTestId('catalog-upgrade'), 'nothing newer').toHaveCount(0)
  traffic.expectClean()
})
