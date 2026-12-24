// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

import { test, expect } from '../lib/fixtures.js'
import { clientAddress, signIn } from '../lib/app.js'
import { goodKey, otherServerKey } from '../lib/license.js'
import { rootToken } from '../lib/settings.js'

const LICENSE = '/admin/v1/license'
const BLOCK = '/admin/v1/configurations/license'

async function adminSignIn(page) {
  const res = await page.request.post('/auth/admin/login', { data: { rootToken }, headers: { 'X-Real-IP': clientAddress() } })
  expect(res.ok(), `the admin sign-in answered ${res.status()}`).toBe(true)
}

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

// What a user sees through the grace of an expired key and then once it locks,
// from the answers such a server gives: no key here can expire on time.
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

// The admin's way out of a lock: the pages where a new key is saved stay open,
// in a browser that has never been here, signed in or not.
test('the admin pages stay open on a locked server, and a good key saved there unlocks it', async ({ page, browser }) => {
  await adminSignIn(page)
  const save = async (value, reason) => {
    const res = await page.request.put(BLOCK, { data: { value, reason } })
    expect(res.status(), `${reason}: ${await res.text()}`).toBe(200)
  }
  await save({ edition: 'commercial', key: otherServerKey }, 'QA: a key naming another server')

  try {
    expect(await (await page.request.get(LICENSE)).json()).toMatchObject({ status: 'otherServer', locked: true })
    expect((await page.request.get('/api/v1/workspaces')).status(), 'a user call on the locked server').toBe(403)

    // Opens path in a browser context of its own and follows it to rest: every
    // page it went through, and every call it made to the users' API.
    const open = async (path, { signedIn = false } = {}) => {
      const context = await browser.newContext({ extraHTTPHeaders: { 'X-Real-IP': clientAddress() } })
      const fresh = await context.newPage()
      if (signedIn) await adminSignIn(fresh)
      const visited = []
      const userCalls = []
      fresh.on('framenavigated', (frame) => { if (frame === fresh.mainFrame()) visited.push(new URL(frame.url()).pathname) })
      fresh.on('request', (req) => {
        const { pathname } = new URL(req.url())
        if (pathname.startsWith('/api/v1/') && !pathname.startsWith('/api/v1/auth/')) userCalls.push(pathname)
      })
      await fresh.goto(path)
      return { context, fresh, visited, userCalls }
    }

    for (const [path, signedIn, end] of [
      ['/admin', false, /\/admin\/login$/],
      ['/admin/login', false, /\/admin\/login$/],
      ['/admin/config', false, /\/admin\/login$/],
      ['/admin', true, /\/admin\/hooks$/],
      ['/admin/config', true, /\/admin\/config$/],
    ]) {
      const { context, fresh, visited, userCalls } = await open(path, { signedIn })
      const what = `${path}, ${signedIn ? 'signed in' : 'signed out'}`
      await expect.soft(fresh, what).toHaveURL(end, { timeout: 5_000 })
      // A refusal of a call made as the page opened lands after it has.
      await fresh.waitForTimeout(1_000)
      expect.soft(visited.filter((p) => !p.startsWith('/admin')), `${what}: pages outside the admin's`).toEqual([])
      expect.soft(userCalls, `${what}: calls to the users' API`).toEqual([])
      await context.close()
    }

    // Every other page still shows the lock.
    const { context, fresh } = await open('/admin/config')
    await expect(fresh.getByRole('heading', { name: 'Admin sign in' })).toBeVisible()
    await fresh.screenshot({ path: test.info().outputPath('locked-admin-login.png') })
    await fresh.getByPlaceholder('Paste access token...').fill(rootToken)
    await fresh.getByRole('button', { name: 'Sign in' }).click()
    await expect(fresh).toHaveURL(/\/admin\/hooks$/)
    await fresh.goto('/admin/config')
    await expect(fresh.getByTestId('license-panel').getByTestId('license-status')).toContainText('The server is locked')
    await fresh.screenshot({ path: test.info().outputPath('locked-admin-config.png') })
    await page.goto('/kanban')
    await expect(page).toHaveURL(/\/license-locked$/)

    await fresh.getByTestId('license-key').fill(goodKey)
    await fresh.getByTestId('license-save').click()
    await fresh.getByTestId('config-reason').fill('QA: a key that holds')
    await fresh.getByTestId('config-reason-confirm').click()
    await expect(fresh.getByTestId('license-panel').getByTestId('license-status')).toHaveAttribute('data-status', 'ok')
    await expect(fresh.getByTestId('admin-license-banner'), 'the banner over every admin page').toHaveCount(0)
    await fresh.screenshot({ path: test.info().outputPath('unlocked-admin-config.png') })
    expect(await (await page.request.get(LICENSE)).json()).toMatchObject({ status: 'ok' })
    await context.close()

    await page.getByTestId('try-again').click()
    await expect(page, 'the app opens again').not.toHaveURL(/license-locked/)
    expect((await page.request.get('/api/v1/workspaces')).status()).toBe(200)
  } finally {
    // The run's other tests use this server.
    await save({ edition: 'agplv3', key: '' }, 'QA: back to the AGPLv3')
  }
})
