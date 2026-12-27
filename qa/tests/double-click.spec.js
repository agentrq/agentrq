// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

import { test, expect } from '../lib/fixtures.js'
import { createTask, finishOngoingTasks, getTask, unique, watchTraffic } from '../lib/app.js'
import { mcpPost, openSession, openStream, workspaceToken } from '../lib/mcp.js'
import { apiPort } from '../lib/settings.js'

// An answered card goes at once and the next one moves under the pointer. No
// answer meant for one may reach the other.
const STOOD = 700

const screens = {
  'a mouse': { use: {} },
  'a finger on a phone': { use: { viewport: { width: 390, height: 844 }, hasTouch: true, isMobile: true }, touch: true },
}

for (const [hand, { use, touch }] of Object.entries(screens)) {
  test.describe(`answering with ${hand}`, () => {
    test.use(use)

    test('a double click answers one card, and never the one that took its place', async ({ page, workspace }) => {
      const origin = `http://localhost:${apiPort}`
      await finishOngoingTasks(page, workspace.id)
      const token = await workspaceToken(page, workspace.id)
      const session = await openSession(origin, token)
      const stream = await openStream(origin, token, session)
      expect(await stream.next(5_000), 'the agent, connected').toBe(': ok')

      // Alike but for one letter, so each card's Allow stands where the last did.
      const cards = []
      for (const letter of ['a', 'b', 'c']) {
        await page.waitForTimeout(1100) // the server takes one new task a second
        const task = await createTask(page, workspace.id, unique(`card ${letter}`), 'ongoing')
        await mcpPost(origin, token, {
          jsonrpc: '2.0', method: 'notifications/claude/channel/permission_request',
          params: { request_id: `twice-${task.id}`, task_id: task.id, tool_name: 'Bash', description: 'Runs one', input_preview: `{"command":"run ${letter}"}` },
        }, { session })
        cards.push({ task, command: `run ${letter}` })
      }
      const verdict = async ({ task }) => (await (await getTask(page, workspace.id, task.id)).json()).task.messages
        ?.find((m) => m.metadata?.type === 'permission_request')?.metadata.status
      for (const card of cards) await expect.poll(() => verdict(card), 'asked').toBe('pending')

      const traffic = watchTraffic(page)
      const inputs = page.getByTestId('list-input')
      const allow = page.getByTestId('list-allow').first()
      await page.goto('/tasks/pending')
      await expect.poll(async () => (await inputs.allTextContents()).slice(0, 3).sort()).toEqual(['run a', 'run b', 'run c'])
      const [first, second, third] = (await inputs.allTextContents()).map((command) => cards.find((c) => c.command === command))
      await page.waitForTimeout(STOOD)

      const box = await allow.boundingBox()
      const at = [box.x + box.width / 2, box.y + box.height / 2]
      // The `count`th click of a run of clicks, at one spot.
      const press = async (count = 1) => {
        if (touch) return page.touchscreen.tap(...at)
        await page.mouse.move(...at)
        await page.mouse.down({ clickCount: count })
        await page.mouse.up({ clickCount: count })
      }
      // As soon as a card has gone, before the next has stood.
      const gone = (card) => page.waitForFunction((command) => ![...document.querySelectorAll('[data-test="list-input"]')]
        .some((el) => el.textContent === command), card.command, { polling: 'raf' })

      await press(1)
      await gone(first)
      expect(await allow.boundingBox(), 'the next card, under the same spot').toEqual(box)
      await press(2)
      await page.waitForTimeout(STOOD)
      await page.screenshot({ path: test.info().outputPath('after-a-double-click.png') })
      expect(await verdict(first)).toBe('allow')
      expect(await verdict(second), 'the second click of the double click').toBe('pending')

      // Answered elsewhere just before a single click: the card under the
      // pointer is another one by then.
      await page.request.post(`/api/v1/workspaces/${workspace.id}/tasks/${second.task.id}/permission`, {
        headers: { 'X-Requested-With': 'XMLHttpRequest' },
        data: { requestId: `twice-${second.task.id}`, behavior: 'deny' },
      }).then((res) => expect(res.ok(), 'answered elsewhere').toBe(true))
      // Clicked in the page, so it is in the very frame the card moved.
      await page.waitForFunction(([command, x, y]) => {
        if ([...document.querySelectorAll('[data-test="list-input"]')].some((el) => el.textContent === command)) return false
        const there = document.elementFromPoint(x, y)?.closest('[data-test="list-allow"]')
        there?.click()
        return !!there
      }, [second.command, ...at], { polling: 'raf' })
      await page.waitForTimeout(STOOD)
      expect(await verdict(third), 'a click as the card moved there').toBe('pending')

      // Having stood there, it takes one click.
      await press(1)
      await expect.poll(() => verdict(third)).toBe('allow')
      stream.close()
      traffic.expectClean()
    })
  })
}

test('the keyboard follows the same rule, on the page of a task', async ({ page, workspace }) => {
  const origin = `http://localhost:${apiPort}`
  await finishOngoingTasks(page, workspace.id)
  const token = await workspaceToken(page, workspace.id)
  const session = await openSession(origin, token)
  const stream = await openStream(origin, token, session)
  expect(await stream.next(5_000), 'the agent, connected').toBe(': ok')
  const task = await createTask(page, workspace.id, unique('two cards in one thread'), 'ongoing')
  for (const n of [1, 2]) {
    await mcpPost(origin, token, {
      jsonrpc: '2.0', method: 'notifications/claude/channel/permission_request',
      params: { request_id: `keys-${task.id}-${n}`, task_id: task.id, tool_name: 'Bash', description: 'Runs one', input_preview: `{"command":"run ${n}"}` },
    }, { session })
  }
  const verdicts = async () => (await (await getTask(page, workspace.id, task.id)).json()).task.messages
    ?.filter((m) => m.metadata?.type === 'permission_request').map((m) => m.metadata.status)
  await expect.poll(verdicts).toEqual(['pending', 'pending'])

  const traffic = watchTraffic(page)
  await page.goto(`/workspaces/${workspace.id}/tasks/${task.id}`)
  const allow = page.getByRole('button', { name: 'Allow Once' })
  await expect(allow).toHaveCount(2)
  await page.waitForTimeout(STOOD)
  await allow.first().press('Enter')
  // The other card has moved up; Enter pressed at once is not for it yet.
  await page.waitForFunction(() => {
    const left = [...document.querySelectorAll('button')].filter((b) => b.textContent.trim() === 'Allow Once')
    if (left.length !== 1) return false
    left[0].focus({ preventScroll: true })
    return true
  }, null, { polling: 'raf' })
  await page.keyboard.press('Enter')
  await page.waitForTimeout(STOOD)
  expect(await verdicts()).toEqual(['allow', 'pending'])
  await allow.press('Enter')
  await expect.poll(verdicts).toEqual(['allow', 'allow'])
  stream.close()
  traffic.expectClean({ allow: ['404 /plan'] })
})
