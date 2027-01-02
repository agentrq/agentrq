// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

import { test, expect } from '../lib/fixtures.js'
import { createTask, createTaskAsAgent, unique, watchTraffic } from '../lib/app.js'
import { mcpPost, openSession, openStream, workspaceToken } from '../lib/mcp.js'
import { apiPort } from '../lib/settings.js'

// A tab in the background, with notifications allowed and no Web Push: the
// system notifications it raises are recorded rather than shown. `visible`
// flips it back to the foreground.
async function backgroundTab(page) {
  await page.addInitScript(() => {
    window.__notifications = []
    window.__hidden = true
    Object.defineProperty(document, 'hidden', { get: () => window.__hidden })
    const record = (title, options) => window.__notifications.push({ title, ...options })
    window.Notification = class {
      static permission = 'granted'
      constructor(title, options) { record(title, options) }
    }
    if (navigator.serviceWorker) {
      navigator.serviceWorker.getRegistration = async () => ({ showNotification: async (title, options) => record(title, options) })
      navigator.serviceWorker.ready = Promise.resolve({ pushManager: { getSubscription: async () => null } })
    }
  })
}

test('a tab in the background raises a system notification for the news a toast carries', async ({ page, workspace }) => {
  const traffic = watchTraffic(page)
  await backgroundTab(page)
  const streaming = page.waitForResponse((res) => res.url().includes('/api/v1/events/stream'))
  await page.goto(`/workspaces/${workspace.id}`)
  await streaming

  const title = unique('a task the agent opened in the background')
  await createTaskAsAgent(page, workspace.id, title)

  await expect.poll(() => page.evaluate((t) => window.__notifications.filter((n) => n.title === t), title), 'the system notification')
    .toEqual([expect.objectContaining({ title, body: expect.stringContaining('The agent opened a new task.'), data: { url: expect.stringMatching(new RegExp(`^/workspaces/${workspace.id}/tasks/\\w+$`)) } })])

  // In the foreground the toast is enough.
  await page.evaluate(() => { window.__hidden = false })
  const second = unique('a task the agent opened in the foreground')
  await createTaskAsAgent(page, workspace.id, second)
  await expect(page.locator('.toast', { hasText: second }).first(), 'the toast').toBeVisible()
  expect(await page.evaluate((t) => window.__notifications.filter((n) => n.title === t).length, second), 'a notification in the foreground').toBe(0)
  traffic.expectClean()
})

// Parallel tool calls: the requests are stored together, and each is announced.
test('permission requests made at the same moment are each announced once', async ({ page, workspace }) => {
  const origin = `http://localhost:${apiPort}`
  const task = await createTask(page, workspace.id, unique('three approvals at once'), 'ongoing')
  const token = await workspaceToken(page, workspace.id)
  const session = await openSession(origin, token)
  const stream = await openStream(origin, token, session, { live: true })
  expect(await stream.next(5_000), 'the agent, connected').toBe(': ok')

  const traffic = watchTraffic(page)
  await backgroundTab(page)
  const open = async (go) => {
    const streaming = page.waitForResponse((res) => res.url().includes('/api/v1/events/stream'))
    await go()
    await streaming
  }
  await open(() => page.goto(`/workspaces/${workspace.id}`))

  const tools = ['Bash', 'Edit', 'Read']
  await Promise.all(tools.map((tool) => mcpPost(origin, token, {
    jsonrpc: '2.0', method: 'notifications/claude/channel/permission_request',
    params: { request_id: `at-once-${tool}`, task_id: task.id, tool_name: tool, description: 'At once', input_preview: '{"command":"true"}' },
  }, { session })))

  const asked = () => page.evaluate((t) => window.__notifications.filter((n) => n.title === t), task.title)
  const tool = (n) => n.body.replace(/.*Permission required: /, '')
  await expect.poll(async () => (await asked()).map(tool).sort(), 'the system notifications').toEqual(tools)
  expect(new Set((await asked()).map((n) => n.tag)).size, 'none replaces another').toBe(tools.length)
  for (const name of tools) {
    await expect(page.locator('.toast', { hasText: `Permission required: ${name}` }), `the toast for ${name}`).toHaveCount(1)
  }
  await page.screenshot({ path: test.info().outputPath('three-at-once.png') })

  // All three still wait. A page that connects again announces only what is new.
  await open(() => page.reload())
  const title = unique('opened after the page came back')
  await createTaskAsAgent(page, workspace.id, title)
  await expect.poll(() => page.evaluate((t) => window.__notifications.some((n) => n.title === t), title), 'the new task').toBe(true)
  expect(await asked(), 'the old requests').toEqual([])
  stream.close()
  traffic.expectClean()
})
