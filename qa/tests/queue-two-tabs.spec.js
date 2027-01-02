// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

import { test, expect } from '../lib/fixtures.js'

// Two tabs of a browser run in processes of their own, and each hears of the
// other's writes to localStorage late: only a real browser shows what is lost.
test('a message queued in one tab stays while another tab sends its own', async ({ page, context, workspace }) => {
  const other = await context.newPage()
  for (const tab of [page, other]) {
    await tab.goto(`/workspaces/${workspace.id}`)
    await tab.evaluate(async (to) => {
      const { useQueuedMessages } = await import('/src/composables/useQueuedMessages.js')
      window.queue = useQueuedMessages({ target: () => to })
    }, { workspaceId: 'qa-tabs', taskId: 'qa-tabs' })
  }

  const rounds = 200
  const [, written] = await Promise.all([
    page.evaluate(async (n) => {
      const to = { workspaceId: 'qa-tabs', taskId: 'qa-tabs' }
      for (let i = 0; i < n; i += 1) {
        window.queue.enqueue({ text: `sent ${i}` })
        const item = window.queue.queued.value.find((m) => m.text === `sent ${i}`)
        if (item) await window.queue.send(item, to, { post: () => new Promise((resolve) => { setTimeout(resolve, 3, { task: {} }) }), messages: [] })
      }
    }, rounds),
    other.evaluate(async (n) => {
      const texts = []
      for (let i = 0; i < n; i += 1) {
        window.queue.enqueue({ text: `kept ${i}` })
        texts.push(`kept ${i}`)
        await new Promise((resolve) => { setTimeout(resolve, 5) })
      }
      return texts
    }, rounds),
  ])

  const left = (tab) => tab.evaluate(() => window.queue.queued.value.map((m) => m.text).filter((t) => t.startsWith('kept')))
  await expect.poll(async () => (await left(page)).length, { timeout: 5_000 }).toBe(rounds)
  expect(await left(page)).toEqual(written)
  expect(await left(other)).toEqual(written)
  await other.close()
})
