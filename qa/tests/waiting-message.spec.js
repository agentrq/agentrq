// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

import { test, expect } from '../lib/fixtures.js'
import { createTask, finishOngoingTasks, replyToTask, setTaskStatus, unique } from '../lib/app.js'
import { nextPush, openSession, openStream, workspaceToken } from '../lib/mcp.js'
import { apiPort } from '../lib/settings.js'

const origin = `http://localhost:${apiPort}`

// Reads the agent's stream, answering its pings, until a push holds text.
async function pushed(stream, token, session, text) {
  const deadline = Date.now() + 20_000
  for (let line; (line = await nextPush(origin, token, session, stream, deadline - Date.now()));) {
    if (line.includes(text)) return true
  }
  return false
}

test('a message sent while the agent is away says so, and reaches it when it is back', async ({ page, workspace }) => {
  await finishOngoingTasks(page, workspace.id)
  const token = await workspaceToken(page, workspace.id)
  const session = await openSession(origin, token)
  let stream = await openStream(origin, token, session)
  const task = await createTask(page, workspace.id, unique('waiting'), 'notstarted')
  await setTaskStatus(page, workspace.id, task.id, 'ongoing')
  await page.goto(`/workspaces/${workspace.id}/tasks/${task.id}`)

  stream.close()
  await page.waitForTimeout(500)
  const first = unique('first')
  await replyToTask(page, workspace.id, task.id, first)
  await replyToTask(page, workspace.id, task.id, unique('second'))
  const bubble = page.locator('[data-minimap-id]', { hasText: first })
  await expect(bubble).toBeVisible()
  const lines = page.getByTestId('not-with-agent')
  expect(await lines.count(), 'lines at once').toBe(0)
  await page.waitForTimeout(1_000) // the bubble's own arrival
  // Where the bubbles are, and the room each message takes.
  const place = () => page.evaluate(() => JSON.stringify([...document.querySelectorAll('[data-minimap-id]')].map((e) => {
    const { x, width } = e.querySelector('.rounded-2xl').getBoundingClientRect()
    const { y, height } = e.getBoundingClientRect()
    return [x, y, width, height].map(Math.round)
  })))
  const before = await place()

  await expect(lines).toHaveCount(2)
  await expect(lines.first()).toHaveText('Not with the agent yet')
  expect(await place(), 'the page as the line comes').toBe(before)
  for (const [name, theme, width] of [['light', 'light', 1400], ['dark', 'dark', 1400], ['phone-light', 'light', 390], ['phone-dark', 'dark', 390]]) {
    await page.evaluate((dark) => document.documentElement.classList.toggle('dark', dark), theme === 'dark')
    await page.setViewportSize({ width, height: width === 390 ? 844 : 900 })
    await page.waitForTimeout(500)
    await expect(lines.first()).toBeInViewport()
    await page.screenshot({ path: test.info().outputPath(`waiting-${name}.png`) })
  }
  await page.evaluate(() => document.documentElement.classList.remove('dark'))
  await page.setViewportSize({ width: 1400, height: 900 })
  await page.waitForTimeout(500)
  const shown = await place()

  stream = await openStream(origin, token, session)
  expect(await pushed(stream, token, session, first), 'the agent got the message').toBe(true)
  // The ping after it is answered: the page is told without a reload.
  const answering = pushed(stream, token, session, 'nothing')
  await expect(lines).toHaveCount(0)
  expect(await place(), 'the page as the line goes').toBe(shown)
  stream.close()
  await answering
  await setTaskStatus(page, workspace.id, task.id, 'completed')
})

test('a message sent while the task page loads is shown without a reload', async ({ page, workspace }) => {
  const task = await createTask(page, workspace.id, unique('loading'), 'notstarted')
  // The first answer is held back: read before the message, seen after it.
  let release
  const released = new Promise((resolve) => { release = resolve })
  let held
  const holding = new Promise((resolve) => { held = resolve })
  await page.route(`**/api/v1/workspaces/${workspace.id}/tasks/${task.id}`, async (route) => {
    const response = await route.fetch()
    held()
    await released
    await route.fulfill({ response })
  }, { times: 1 })
  await page.goto(`/workspaces/${workspace.id}/tasks/${task.id}`)
  await holding
  const text = unique('meanwhile')
  await replyToTask(page, workspace.id, task.id, text)
  release()
  await expect(page.locator('[data-minimap-id]', { hasText: text })).toBeVisible()
  await setTaskStatus(page, workspace.id, task.id, 'completed')
})
