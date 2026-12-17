// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

import { test, expect } from '../lib/fixtures.js'
import { agentSession, createTask, getTask, unique, watchTraffic } from '../lib/app.js'
import { canRestartBackend, mcpPost, openSession, restartBackend, workspaceToken } from '../lib/mcp.js'
import { apiPort } from '../lib/settings.js'

// The page's live stream never delivers anything: the card has to change on
// the server's answer to the click alone, the way it must when an event is
// lost on the way.
async function silenceLiveStream(page) {
  await page.addInitScript(() => {
    window.EventSource = class {
      constructor(url) { this.url = url; this.readyState = 0 }
      close() { this.readyState = 2 }
      addEventListener() {}
      removeEventListener() {}
    }
  })
}

test('answering a question shows it answered without a reload', async ({ page, workspace }) => {
  const traffic = watchTraffic(page)
  await silenceLiveStream(page)
  const task = await createTask(page, workspace.id, unique('a task with a question'))

  const call = await agentSession(page, workspace.id)
  const asked = call('elicit', { taskId: task.id, message: 'Open the link, then say when you are done.', mode: 'url', url: 'https://example.com/' })
  await expect.poll(async () => (await (await getTask(page, workspace.id, task.id)).json()).task.messages?.length ?? 0, 'the question, posted').toBeGreaterThan(0)

  await page.goto(`/workspaces/${workspace.id}/tasks/${task.id}`)
  const done = page.getByRole('button', { name: "I'm Done" })
  await expect(done, 'the question').toBeVisible()
  await done.click()

  expect(await asked, 'what the agent was told').toContain('accept')
  await expect(page.getByText('Answered', { exact: true }), 'the card, answered').toBeVisible()
  await expect(done, 'the button, gone').toHaveCount(0)
  await page.screenshot({ path: test.info().outputPath('elicit-answered.png') })
  traffic.expectClean()
})

// Asks a question over plain HTTP, so a test can drop the connection it
// waits on, and opens its task once the question shows.
async function askOverHTTP(page, workspace, signal) {
  const task = await createTask(page, workspace.id, unique('a task with a question'))
  const origin = `http://localhost:${apiPort}`
  const token = await workspaceToken(page, workspace.id)
  const session = await openSession(origin, workspace.id, token)
  const asked = mcpPost(origin, workspace.id, token, {
    jsonrpc: '2.0', id: 2, method: 'tools/call',
    params: { name: 'task', arguments: { action: 'elicit', payload: { taskId: task.id, message: 'Open the link.', mode: 'url', url: 'https://example.com/', timeoutSeconds: 3600 } } },
  }, { session, signal }).catch((err) => err)
  await page.goto(`/workspaces/${workspace.id}/tasks/${task.id}`)
  const done = page.getByRole('button', { name: "I'm Done" })
  await expect(done, 'the question').toBeVisible()
  const status = async () => (await (await getTask(page, workspace.id, task.id)).json()).task.messages[0].metadata.status
  return { asked, done, status }
}

test('a question closes when the agent that asked it disconnects', async ({ page, workspace }) => {
  const connection = new AbortController()
  const { done, status } = await askOverHTTP(page, workspace, connection.signal)
  expect(await status(), 'the question, while its agent waits').toBe('pending')
  connection.abort()
  await expect(done, 'the button, gone without a reload').toHaveCount(0)
  expect(await status(), 'the question, once its agent left').toBe('cancel')
  await page.screenshot({ path: test.info().outputPath('elicit-disconnected.png') })
})

test('a restart closes an open question and tells its agent', async ({ page, workspace }) => {
  test.skip(!canRestartBackend(), 'the backend is not this run\'s to restart')
  const { asked, status } = await askOverHTTP(page, workspace)
  await restartBackend()
  expect((await asked).text, 'what the agent was told').toContain('ask again in a moment')
  expect(await status(), 'the question, after the restart').toBe('cancel')
})
