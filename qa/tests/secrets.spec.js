// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

import { test, expect } from '../lib/fixtures.js'
import { agentSession, createTask, getTask, unique, watchTraffic } from '../lib/app.js'
import { rootToken } from '../lib/settings.js'

const API = '/api/v1'

// A name of this run's own, so a reused data dir never finds it taken.
const secretName = () => `QA_${unique('s').replace(/[^A-Za-z0-9]/g, '_').toUpperCase()}`.slice(0, 64)

test('a secret is added, rotated and deleted on Settings › Secrets, never shown again', async ({ page }) => {
  const traffic = watchTraffic(page)
  const name = secretName()
  await page.goto('/settings?tab=secrets')
  await expect(page.getByText('agents only ever see the name'), 'the tab').toBeVisible()

  const add = page.getByTestId('secret-add').or(page.getByTestId('secret-add-empty'))
  await add.first().click()
  const dialog = page.getByRole('dialog')
  await dialog.getByTestId('secret-name-input').fill(name.toLowerCase())
  await expect(dialog.getByTestId('secret-name-input'), 'the name, made one the server takes').toHaveValue(name)
  await dialog.getByTestId('secret-value').fill('first-value')
  await dialog.getByTestId('secret-save').click()
  await expect(dialog, 'the dialog, closed').toHaveCount(0)

  const row = page.getByTestId('secret-row').filter({ hasText: name })
  await expect(row, 'the new secret').toBeVisible()
  await expect(row.getByTestId('secret-uses'), 'nothing uses it yet').toHaveText('Not used')
  await expect(page.getByText('first-value'), 'the value, never shown').toHaveCount(0)
  const listed = await (await page.request.get(`${API}/secrets`)).text()
  expect(listed, 'the list').toContain(name)
  expect(listed, 'the list, without the value').not.toContain('first-value')

  await row.hover()
  await row.getByTestId('secret-rotate').click()
  await expect(dialog, 'the rotate dialog').toContainText(`Rotate ${name}`)
  await expect(dialog.getByTestId('secret-rotate-uses'), 'no hook named, as none uses it').toHaveCount(0)
  await dialog.getByTestId('secret-value').fill('second-value')
  await dialog.getByTestId('secret-save').click()
  await expect(page.getByText(`Saved a new value for ${name}.`), 'the toast').toBeVisible()
  await row.hover()
  await page.screenshot({ path: test.info().outputPath('secrets-settings.png') })

  await row.hover()
  await row.getByTestId('secret-delete').click()
  await page.getByRole('dialog').getByRole('button', { name: 'Delete' }).click()
  await expect(row, 'the secret, gone').toHaveCount(0)
  traffic.expectClean()
})

test('an agent asks for a secret by link and is told only its name', async ({ page, workspace }) => {
  const traffic = watchTraffic(page)
  const name = secretName()
  const task = await createTask(page, workspace.id, unique('a task needing a secret'))

  const call = await agentSession(page, workspace.id)
  const asked = call('elicit', { taskId: task.id, message: 'The **PagerDuty** hook needs its webhook secret.', mode: 'secret', secretName: name })
  await expect.poll(async () => (await (await getTask(page, workspace.id, task.id)).json()).task.messages?.length ?? 0, 'the question, posted').toBeGreaterThan(0)

  await page.goto(`/workspaces/${workspace.id}/tasks/${task.id}`)
  await expect(page.getByText(`The agent asks for the secret ${name}.`), 'the card').toBeVisible()
  const open = page.getByTestId('elicit-secret-open')
  const link = await open.getAttribute('href')
  expect(link, 'the link').toMatch(/^\/secrets\/request\/[^/]+$/)
  await open.click()

  // The token leaves the address bar, and the history, at once.
  await expect(page).toHaveURL(/\/secrets\/request$/)
  const card = page.getByTestId('secret-request')
  await expect(card, 'the request').toHaveAttribute('data-state', 'ready')
  await expect(card.getByTestId('secret-request-name')).toHaveText(name)
  await expect(card.getByTestId('secret-request-message').locator('strong')).toHaveText('PagerDuty')
  await expect(card.getByTestId('secret-request-heading')).toHaveText(/asks for a secret$/)
  await expect(card.getByTestId('secret-request-private')).toHaveText('The agent gets the name, never the value.')
  await expect(card.getByTestId('secret-request-expires')).toHaveText(/Expires in 1[45] min/)
  await card.getByTestId('secret-value').fill('pd-webhook-s3cr3t')
  await page.screenshot({ path: test.info().outputPath('secret-request.png') })
  await card.getByTestId('secret-request-save').click()
  await expect(card, 'saved').toHaveAttribute('data-state', 'saved')
  await expect(card.getByTestId('secret-request-done')).toHaveText(`Saved as ${name}`)

  const answer = await asked
  expect(answer, 'what the agent was told').toContain('accept')
  expect(answer, 'the name').toContain(name)
  expect(answer, 'never the value').not.toContain('pd-webhook-s3cr3t')
  const listed = await (await page.request.get(`${API}/secrets`)).text()
  expect(listed, 'saved to the account').toContain(name)

  // Single use: the link now reads as gone.
  await page.goto(link)
  await expect(page.getByTestId('secret-request'), 'the used link').toHaveAttribute('data-state', 'gone')
  traffic.expectClean({ allow: ['404 /api/v1/secret-requests/'] })
})

test('a secret request opened signed out comes back to itself after the sign-in', async ({ page, browser, workspace }) => {
  const name = secretName()
  const task = await createTask(page, workspace.id, unique('a task needing a secret'))
  const call = await agentSession(page, workspace.id)
  const asked = call('elicit', { taskId: task.id, message: 'Needs a token.', mode: 'secret', secretName: name })
  let link = ''
  await expect.poll(async () => {
    const t = (await (await getTask(page, workspace.id, task.id)).json()).task
    link = t.messages?.map((m) => m.metadata?.url).find(Boolean) || ''
    return link
  }, 'the link').toMatch(/\/secrets\/request\//)

  const signedOut = await browser.newContext({ baseURL: test.info().project.use.baseURL })
  const guest = await signedOut.newPage()
  await guest.goto(new URL(link).pathname)
  const card = guest.getByTestId('secret-request')
  await expect(card, 'the sign-in, on the page itself').toHaveAttribute('data-state', 'signedOut')
  await expect(guest).toHaveURL(/\/secrets\/request$/)
  await card.getByTestId('secret-request-sign-in').click()
  await expect(guest).toHaveURL(/\/login\?redirect_url=/)
  await guest.getByPlaceholder('Paste access token...').fill(rootToken)
  await guest.getByRole('button', { name: /access/i }).click()
  await expect(card, 'back on the request').toHaveAttribute('data-state', 'ready')
  await expect(card.getByTestId('secret-request-name')).toHaveText(name)
  await card.getByTestId('secret-request-decline').click()
  await expect(card).toHaveAttribute('data-state', 'declined')
  expect(await asked, 'what the agent was told').toContain('decline')
  await signedOut.close()
})
