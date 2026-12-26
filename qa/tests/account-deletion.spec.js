// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

import { test, expect } from '@playwright/test'
import { createTask, createWorkspace, nextResponse, unique, watchTraffic } from '../lib/app.js'
import { canRestartBackend, restartBackend } from '../lib/mcp.js'
import { signInAs } from '../lib/users.js'

const theme = (page, dark) => page.evaluate((d) => {
  localStorage.setItem('theme', d ? 'dark' : 'light')
  document.documentElement.classList.toggle('dark', d)
}, dark)

async function shots(page, name) {
  for (const [size, width, height] of [['', 1400, 900], ['-phone', 390, 844]]) {
    await page.setViewportSize({ width, height })
    const danger = page.getByRole('dialog').or(page.getByTestId('delete-account')).first()
    await danger.scrollIntoViewIfNeeded()
    for (const mode of ['light', 'dark']) {
      await theme(page, mode === 'dark')
      await page.screenshot({ path: test.info().outputPath(`${name}-${mode}${size}.png`), animations: 'disabled' })
    }
  }
  await theme(page, false)
  await page.setViewportSize({ width: 1400, height: 900 })
}

// A person of their own deletes their account, never the run's: the button
// waits for the sentence, the account's other session stops working too, and
// the same address signs up again as somebody new, with nothing.
// Only a sign-in add-on lets in anyone but root, so the server restarts with the
// QA build's stand-in on for this check.
test.beforeEach(async () => {
  test.skip(!canRestartBackend(), 'the backend is not this run\'s to restart')
  await restartBackend({ AGENTRQ_QA_SIGNIN: 'true' })
})
test.afterEach(async () => {
  if (canRestartBackend()) await restartBackend()
})

test('a person deletes their account, and every session of it stops', async ({ browser }) => {
  const email = `${unique('leaver')}@example.com`
  const context = await browser.newContext()
  const { userId } = await signInAs(context, { email, name: 'Lee Leaver' })
  const other = await browser.newContext()
  await signInAs(other, { email, name: 'Lee Leaver' })
  const page = await context.newPage()
  const traffic = watchTraffic(page)

  await page.goto('/')
  const workspace = await createWorkspace(page, unique('leaving'))
  await createTask(page, workspace.id, 'Pack my things')
  expect((await other.request.get('/api/v1/workspaces')).status()).toBe(200)

  await page.goto('/settings?tab=danger')
  await expect(page.getByTestId('delete-account')).toBeEnabled()
  await shots(page, 'delete-account')
  await page.getByTestId('delete-account').click()
  const dialog = page.getByRole('dialog')
  await expect(page.getByTestId('delete-account-kept')).toContainText('email address and picture are erased too')
  const confirm = dialog.getByRole('button', { name: 'Delete my account' })
  await expect(confirm).toBeDisabled()
  await dialog.getByTestId('confirm-text').fill('DELETE ALL MY')
  await expect(confirm).toBeDisabled()
  await dialog.getByTestId('confirm-text').fill('DELETE ALL MY DATA')
  await expect(confirm).toBeEnabled()
  await shots(page, 'delete-account-dialog')

  // Checked before: after it, whatever the page still had open is refused.
  traffic.expectClean()
  const deleted = nextResponse(page, 'DELETE', '/account')
  await confirm.click()
  expect((await deleted).status()).toBe(204)
  await expect(page).toHaveURL(/\/login/)

  expect((await other.request.get('/api/v1/workspaces')).status(), 'the other session').toBe(401)

  const back = await browser.newContext()
  const again = await signInAs(back, { email, name: 'Lee Leaver' })
  expect(again.userId).not.toBe(userId)
  const mine = await (await back.request.get('/api/v1/workspaces')).json()
  expect(mine.workspaces.map((w) => w.id)).not.toContain(workspace.id)
  await Promise.all([context.close(), other.close(), back.close()])
})
