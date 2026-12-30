// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

import { test, expect } from '../lib/fixtures.js'
import { clientAddress } from '../lib/app.js'
import { apiPort, rootToken } from '../lib/settings.js'
import { mcpPost, openSession, workspaceToken } from '../lib/mcp.js'

const PATH = '/admin/v1/maintenance'
// Set, a run keeps its pictures there.
const pictures = process.env.QA_MAINTENANCE_PICTURES

async function picture(page, name) {
  if (!pictures) return
  for (const scheme of ['light', 'dark']) {
    await page.emulateMedia({ colorScheme: scheme })
    await page.screenshot({ path: `${pictures}/${name}-${scheme}.png`, animations: 'disabled' })
  }
  await page.emulateMedia({ colorScheme: 'light' })
}

// The admin's own browser: it signs in while everybody else is shut out.
async function admin(browser) {
  const context = await browser.newContext({ extraHTTPHeaders: { 'X-Real-IP': clientAddress() } })
  const page = await context.newPage()
  await page.goto('/admin/login')
  await page.getByPlaceholder(/token/i).fill(rootToken)
  await page.getByRole('button', { name: /sign in/i }).click()
  await expect(page).toHaveURL(/\/admin\/hooks/)
  return { page, context }
}

// The run's one server is everybody's: it is never left in maintenance.
let operator
test.afterEach(async () => {
  await operator?.page.request.post(`${PATH}/end`).catch(() => {})
  await operator?.context.close()
  operator = null
})

test('maintenance shuts everybody but the admin out, says why, and ends by itself on every page', async ({ page, workspace, browser }) => {
  test.setTimeout(240_000)
  const token = await workspaceToken(page, workspace.id)
  const origin = `http://localhost:${apiPort}`
  const session = await openSession(origin, token)
  const call = () => mcpPost(origin, token, { jsonrpc: '2.0', id: 5, method: 'tools/call', params: { name: 'help', arguments: {} } }, { session })

  await page.goto(`/workspaces/${workspace.id}/tasks/new`)
  const typed = page.locator('textarea').first()
  await typed.fill('Half a sentence')

  operator = await admin(browser)
  await operator.page.goto('/admin/maintenance')
  await operator.page.getByTestId('maintenance-text').fill('We move to a new server.')
  await picture(operator.page, 'admin-off')
  await operator.page.getByTestId('maintenance-on').click()
  await picture(operator.page, 'admin-ask')
  await operator.page.getByTestId('maintenance-confirm-on').click()

  // The open page hears it by its stream, with no call of its own.
  await expect(page.getByTestId('maintenance')).toContainText('We move to a new server.')
  await expect(operator.page.getByTestId('maintenance-status')).toContainText('a copy can begin', { timeout: 40_000 })
  await picture(operator.page, 'admin-on')
  await picture(page, 'page')

  const refused = await call()
  expect(refused.status).toBe(503)
  expect(refused.message).toMatchObject({ id: 5, error: { message: expect.stringContaining('nothing was saved') } })
  expect((await fetch(`${origin}/healthz`)).status).toBe(200)
  expect((await fetch(`${origin}/readyz`)).status).toBe(200)

  // Somebody not signed in, on a phone, and a page opened only now.
  const visitor = await browser.newContext({ viewport: { width: 390, height: 844 } })
  const stranger = await visitor.newPage()
  await stranger.goto('/login')
  await expect(stranger.getByTestId('maintenance')).toBeVisible()
  await picture(stranger, 'phone')
  const late = await page.context().newPage()
  await late.goto(`/workspaces/${workspace.id}`)
  await expect(late.getByTestId('maintenance')).toBeVisible()

  // An admin signs in, and finds the switch, in the middle of it.
  const second = await admin(browser)
  await second.page.goto('/admin/maintenance')
  await expect(second.page.getByTestId('maintenance-off')).toBeVisible()
  await operator.page.setViewportSize({ width: 390, height: 844 })
  await picture(operator.page, 'admin-phone')
  await second.page.getByTestId('maintenance-off').click()
  await expect(second.page.getByTestId('maintenance-on')).toBeVisible()
  await second.context.close()

  for (const p of [page, stranger, late]) await expect(p.getByTestId('maintenance')).toBeHidden({ timeout: 40_000 })
  await expect(typed, 'what was typed is still there').toHaveValue('Half a sentence')
  await expect(stranger).toHaveURL(/\/login/)
  await expect(late).toHaveURL(new RegExp(`/workspaces/${workspace.id}`))
  expect((await call()).status, 'the agent goes on in its session').toBe(200)
  expect((await page.request.get('/api/v1/workspaces')).status()).toBe(200)
  await visitor.close()
})
