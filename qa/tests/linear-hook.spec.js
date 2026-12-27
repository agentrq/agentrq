// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

import { buildWasmHooks } from '../lib/wasmhooks.js'
import { createHmac } from 'node:crypto'
import { readFileSync } from 'node:fs'
import { join } from 'node:path'
import { fileURLToPath } from 'node:url'
import { gzipSync } from 'node:zlib'
import { test, expect } from '../lib/fixtures.js'
import { clientAddress, nextResponse, notStartedTasks, unique, watchTraffic } from '../lib/app.js'
import { rootToken } from '../lib/settings.js'

const repo = fileURLToPath(new URL('../..', import.meta.url))

// The linear hook is built-in: the operator adds it, and admin-hooks.spec.js
// deletes every hook on a reused server. So the test adds it when missing.
test.beforeAll(async ({ browser }) => {
  buildWasmHooks(repo)
  const page = await browser.newPage({ extraHTTPHeaders: { 'X-Real-IP': clientAddress() } })
  expect((await page.request.post('/auth/admin/login', { data: { rootToken } })).status(), 'admin sign-in').toBe(200)
  const { hooks } = await (await page.request.get('/admin/v1/hooks')).json()
  if (!hooks.some((h) => h.name === 'linear' && h.enabled)) {
    const res = await page.request.post('/admin/v1/hooks', {
      headers: { 'Content-Type': 'application/wasm', 'Content-Encoding': 'gzip' },
      data: gzipSync(readFileSync(join(repo, 'wasm-hooks', 'dist', 'linear.wasm'))),
    })
    expect(res.status(), `adding the linear hook: ${await res.text()}`).toBe(201)
  }
  await page.close()
})

// docs/LINEAR.md's setup, as written: Linear shows the signing secret only
// once its webhook is saved, so the registration starts with a stand-in and
// takes the real secret through Edit registration.
test('a Linear webhook, set up as LINEAR.md says, turns an issue labelled for the agent into one task', async ({ page, workspace, playwright }) => {
  test.setTimeout(90_000)
  const traffic = watchTraffic(page)

  const name = unique('linear').replace('-', '_')
  const created = await page.request.post('/api/v1/events', { data: { name, payloadGuidelines: 'The Linear issue' } })
  expect(created.status(), await created.text()).toBe(201)
  const { event } = await created.json()
  const trigger = await page.request.post(`/api/v1/events/${event.id}/triggers`, {
    data: { workspaceId: workspace.id, title: '{{EVENT_SUBJECT}}', body: 'Work on it.\n\n{{EVENT_PAYLOAD}}', assignee: 'agent', cronSchedule: '', allowAllCommands: false },
  })
  expect(trigger.status()).toBe(201)

  // Step 4: register the hook, with a stand-in secret.
  const me = '2f6e8a1c-4b3d-4e5f-9a7b-1c2d3e4f5a6b'
  await page.goto('/events/hooks/new')
  await page.getByTestId('reg-name').fill(`qa ${name}`)
  await page.getByTestId('reg-hook').filter({ hasText: 'linear' }).click()
  // Linear issues the secret: the form asks for it, never generates one.
  await expect(page.getByTestId('reg-generate-webhookSecret')).toHaveCount(0)
  await page.getByTestId('reg-input-webhookSecret').fill('pending')
  await page.getByTestId('reg-input-assignees').fill(me)
  await page.getByTestId('reg-input-actors').fill(me)
  await page.getByTestId('reg-input-labels').fill('agent')
  await page.getByTestId('reg-input-fields').fill('labels')
  await page.getByTestId('reg-route-linear.issue.updated').selectOption({ label: name })
  const registered = nextResponse(page, 'POST', '/hooks/registrations')
  await page.getByTestId('reg-submit').click()
  expect((await registered).status()).toBe(201)
  await expect(page.getByTestId('reg-token-once')).toBeVisible()
  const url = (await page.getByTestId('reg-url').textContent()).trim()
  const id = url.split('?')[0].split('/').pop()

  await expect(page.getByTestId('reg-token-once'), 'broken on purpose, with a token on the page').toHaveText('no such text')

  // Step 5: Linear's webhook, signing with the secret it made.
  const signingSecret = `lin_wh_${name}`
  const provider = await playwright.request.newContext()
  let deliveries = 0
  const send = (body) => {
    const raw = JSON.stringify({ ...body, webhookTimestamp: Date.now() })
    return provider.post(url, {
      headers: {
        'Content-Type': 'application/json',
        'Linear-Event': body.type,
        'Linear-Delivery': `${name}-${++deliveries}`,
        'Linear-Signature': createHmac('sha256', signingSecret).update(raw).digest('hex'),
      },
      data: raw,
    })
  }
  const identifier = `ENG-${Date.now() % 100000}`
  const labelled = (from) => ({
    action: 'update', type: 'Issue', actor: { id: me, name: 'QA' },
    url: `https://linear.app/acme/issue/${identifier}/login-fails`,
    data: {
      identifier, title: 'Login fails', url: `https://linear.app/acme/issue/${identifier}/login-fails`, assigneeId: me,
      team: { key: 'ENG', name: 'Engineering' }, labels: [{ name: 'agent' }], description: 'Steps: open the app.',
    },
    updatedFrom: from,
  })

  // Before the real secret is pasted, Linear's requests are rejected.
  expect((await send(labelled({ labelIds: [] }))).status()).toBe(202)

  await page.getByTestId('reg-edit').click()
  await page.getByTestId('reg-input-webhookSecret').fill(signingSecret)
  const saved = nextResponse(page, 'PATCH', `/hooks/registrations/${id}`)
  await page.getByTestId('reg-submit').click()
  expect((await saved).status()).toBe(200)

  // Try it: the label added fires; a move on the board fires nothing.
  expect((await send(labelled({ labelIds: [] }))).status()).toBe(202)
  expect((await send(labelled({ sortOrder: 1, updatedAt: 'x' }))).status()).toBe(202)
  const title = `Linear issue ${identifier}: Login fails`
  await expect.poll(async () => {
    const tasks = await notStartedTasks(page, workspace.id)
    return tasks.filter((t) => t.title === title).map((t) => t.body)
  }, { message: 'the task the hook fired', timeout: 30_000 }).toEqual([expect.stringContaining(`Linear issue ${identifier} updated by QA: Login fails`)])

  // The board move left no row: a delivery with nothing to fire is not kept.
  await expect.poll(async () => {
    const { deliveries } = await (await page.request.get(`/api/v1/hooks/registrations/${id}/deliveries`)).json()
    return deliveries.map((d) => `${d.status} ${d.error}`.trim()).sort()
  }, { timeout: 30_000 }).toEqual(['published', 'rejected Linear-Signature does not match the signing secret'])
  await page.reload()
  await page.getByTestId('reg-tab-runs').click()
  for (const status of ['published', 'rejected']) await expect(page.getByTestId(`runs-group-${status}`)).toBeVisible()
  await page.getByTestId('reg-tab-configure').click()

  // Deleted, which frees the hook for admin-hooks.spec.js on a reused server.
  await page.getByTestId('reg-delete').click()
  const deleted = nextResponse(page, 'DELETE', `/hooks/registrations/${id}`)
  await page.getByRole('button', { name: 'Delete', exact: true }).last().click()
  expect((await deleted).status()).toBe(204)
  await provider.dispose()

  traffic.expectClean()
})
