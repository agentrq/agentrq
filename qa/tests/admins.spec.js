// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

import { test, expect } from '../lib/fixtures.js'
import { clientAddress } from '../lib/app.js'
import { startOidc } from '../lib/oidc.js'
import { apiPort, rootToken } from '../lib/settings.js'

test('the superadmin adds an admin, who signs in with OIDC until deleted', async ({ page, browser, baseURL }) => {
  const email = `ada-${Date.now()}@example.com`
  const provider = await startOidc(email)
  const context = await browser.newContext({ baseURL })
  const admin = await context.newPage()
  try {
    await page.setExtraHTTPHeaders({ 'X-Real-IP': clientAddress() })
    await page.goto('/admin/login')
    await page.getByPlaceholder('Paste access token...').fill(rootToken)
    await page.getByRole('button', { name: 'Sign in' }).click()
    await expect(page).toHaveURL(/\/admin\/hooks$/)

    await page.goto('/admin/admins')
    const toggle = page.getByTestId('oidc-enabled')
    await expect(toggle).toBeVisible()
    if (await toggle.getAttribute('aria-checked') !== 'true') await toggle.click()
    await expect(page.getByTestId('oidc-callback').first()).toHaveText(`http://localhost:${apiPort}/auth/admin/oidc/callback`)
    await page.getByTestId('oidc-name').fill('Example ID')
    await page.getByTestId('oidc-issuer').fill('https://localhost:1')
    await page.getByTestId('oidc-clientId').fill('agentrq-admin')
    await page.getByTestId('oidc-clientSecret').fill('qa-secret')
    await page.getByTestId('oidc-save').click()
    await expect(page.getByTestId('oidc-form').getByTestId('field-error'), 'an issuer that does not answer').toContainText('could not be read')
    await page.getByTestId('oidc-issuer').fill(provider.issuer)
    await page.getByTestId('oidc-save').click()
    await expect(page.getByText('Admins can sign in with Example ID.')).toBeVisible()
    await page.screenshot({ path: test.info().outputPath('admins-oidc.png'), animations: 'disabled' })

    // Signed in at the provider, but on no list: refused, saying why.
    const signIn = async () => {
      await admin.goto('/admin/login')
      await admin.getByRole('link', { name: 'Continue with Example ID' }).click()
      await admin.waitForURL((url) => url.pathname === '/admin/login' ? url.search !== '' : url.pathname === '/admin/hooks')
    }
    const refused = 'This account is not an admin of this server.'
    await signIn()
    await admin.goto(new URL(admin.url()).pathname + new URL(admin.url()).search)
    await expect(admin.getByText(refused)).toBeVisible()

    await page.getByTestId('admins-tab-users').click()
    await page.getByTestId('admin-email').fill(email)
    await page.getByTestId('admin-add').click()
    const row = page.getByTestId('admin-row').filter({ hasText: email })
    await expect(row).toContainText('Never signed in')

    // On the list, the same person gets in, and may read this page only.
    await signIn()
    await admin.goto('/admin/admins')
    await expect(admin.getByTestId('admins-readonly')).toBeVisible()
    await expect(admin.getByTestId('oidc-save')).toHaveCount(0)
    await admin.getByTestId('admins-tab-users').click()
    await expect(admin.getByTestId('admin-row').filter({ hasText: email })).toContainText('You')
    await expect(admin.getByTestId('admin-add-form')).toHaveCount(0)
    expect((await admin.request.post('/admin/v1/admins', { data: { email: 'eve@example.com' } })).status(), 'an admin adding one').toBe(403)
    expect((await admin.request.get('/admin/v1/configurations')).status(), "the server's config, as an admin").toBe(200)

    // Turned off, the provider's sessions end, and turning it on brings none back.
    const settings = { name: 'Example ID', issuer: provider.issuer, clientId: 'agentrq-admin' }
    for (const enabled of [false, true]) {
      expect((await page.request.put('/admin/v1/oidc', { data: { ...settings, enabled } })).status()).toBe(200)
      expect((await admin.request.get('/admin/v1/session')).status(), `provider on: ${enabled}`).toBe(401)
    }
    await signIn()
    await expect(admin).toHaveURL(/\/admin\/hooks$/)

    // Deleted, the session they have open ends, and they cannot sign in again.
    await page.reload()
    await page.getByTestId('admins-tab-users').click()
    await expect(row).toContainText('Last signed in')
    await page.screenshot({ path: test.info().outputPath('admins-users.png'), animations: 'disabled' })
    const [, id] = (await row.innerText()).match(/ID ([0-9A-Za-z]{11})/)
    await row.getByTestId('admin-delete').click()
    const dialog = page.getByRole('dialog')
    await expect(dialog).toContainText('Their email address is erased.')
    await page.screenshot({ path: test.info().outputPath('admins-delete.png'), animations: 'disabled' })
    await dialog.getByRole('button', { name: 'Delete' }).click()
    // The record stays, and nothing of the address with it.
    const gone = page.getByTestId('admin-row').filter({ hasText: `${id}@deleted` })
    await expect(gone).toContainText('Deleted')
    await expect(row).toHaveCount(0)
    await page.screenshot({ path: test.info().outputPath('admins-deleted.png'), animations: 'disabled' })
    await admin.goto('/admin/admins')
    await expect(admin, 'a deleted admin is signed out').toHaveURL(/\/admin\/login$/)
    await signIn()
    await admin.goto(new URL(admin.url()).pathname + new URL(admin.url()).search)
    await expect(admin.getByText(refused)).toBeVisible()
  } finally {
    // Off again, so other tests see the sign-in page as it ships.
    await page.request.put('/admin/v1/oidc', { data: { enabled: false } })
    await context.close()
    await provider.close()
  }
})
