// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

import { test, expect } from '../lib/fixtures.js'
import { createTask, getTask, unique } from '../lib/app.js'

// A new workspace's delay, which every message here is sent under.
const DELAY_MS = 5_000

const open = async (context, url) => {
  const tab = await context.newPage()
  await tab.goto(url)
  await expect(tab.locator('form textarea').last()).toBeEnabled()
  return tab
}
const write = async (tab, text) => {
  const box = tab.locator('form textarea').last()
  await box.fill(text)
  await box.press('Control+Enter')
  await expect(tab.getByText(/Sending in \ds/)).toBeVisible()
}

test.describe('a message counting down for the send delay', () => {
  let url
  let posted
  test.beforeEach(async ({ page, workspace }) => {
    expect(workspace.inputSendDelaySeconds).toBe(DELAY_MS / 1000)
    const { id } = await createTask(page, workspace.id, unique('send-delay'), 'ongoing', { assignee: 'human' })
    url = `/workspaces/${workspace.id}/tasks/${id}`
    posted = async () => ((await (await getTask(page, workspace.id, id)).json()).task.messages ?? []).map((m) => m.text)
  })

  for (const how of ['reloaded', 'closed']) {
    test(`is there again after its tab was ${how}, and waits for the person`, async ({ context }) => {
      let tab = await open(context, url)
      await write(tab, 'take this back?')
      if (how === 'reloaded') {
        await tab.reload()
      } else {
        await tab.close({ runBeforeUnload: false })
        tab = await open(context, url)
      }
      await expect(tab.getByText('take this back?')).toHaveCount(1)
      await expect(tab.getByText('Not delivered · Send Now sends it')).toBeVisible()
      await tab.waitForTimeout(DELAY_MS + 3_000)
      expect(await posted()).toEqual([])

      await tab.getByRole('button', { name: 'Send Now' }).click()
      await expect.poll(posted).toEqual(['take this back?'])
      await expect(tab.getByText('Not delivered · Send Now sends it')).toHaveCount(0)
      await expect(tab.getByText('take this back?')).toHaveCount(1)
      await tab.close()
    })
  }

  test('is sent once with the task open in two tabs, which one of them counts', async ({ context }) => {
    const [one, two] = [await open(context, url), await open(context, url)]
    await write(one, 'only once')
    await expect(two.getByText('only once')).toBeVisible()
    await expect(two.getByText('Sending…')).toBeVisible()
    await expect(two.getByRole('button', { name: 'Send Now' })).toHaveCount(0)
    await expect.poll(posted, { timeout: 15_000 }).toEqual(['only once'])
    await two.waitForTimeout(DELAY_MS + 3_000)
    expect(await posted()).toEqual(['only once'])
    for (const tab of [one, two]) await expect(tab.getByText('only once')).toHaveCount(1)
    await Promise.all([one.close(), two.close()])
  })

  test('is sent once when its tab is closed and both other tabs send it at the same moment', async ({ context }) => {
    const [one, two, three] = [await open(context, url), await open(context, url), await open(context, url)]
    await write(one, 'only once')
    await expect(two.getByText('only once')).toBeVisible()
    await expect(three.getByText('only once')).toBeVisible()
    await one.close()
    const buttons = [two, three].map((tab) => tab.getByRole('button', { name: 'Send Now' }))
    for (const button of buttons) await button.waitFor()
    await Promise.all([two, three].map((tab) => tab.evaluate(() => {
      const button = [...document.querySelectorAll('button')].find((b) => b.textContent.trim() === 'Send Now')
      setTimeout(() => button.click(), 1000 - (Date.now() % 1000))
    })))
    await expect.poll(posted, { timeout: 15_000 }).toEqual(['only once'])
    await two.waitForTimeout(DELAY_MS)
    expect(await posted()).toEqual(['only once'])
    for (const tab of [two, three]) await expect(tab.getByText('only once')).toHaveCount(1)
    await Promise.all([two.close(), three.close()])
  })
})
