// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

import { test, expect } from '../lib/fixtures.js'
import { signIn, watchTraffic } from '../lib/app.js'

// Two browsers on one workspace's settings. What one saves, the other shows
// without a reload, and the other's Save puts nothing back.
test('a settings page left open does not put back what was changed elsewhere', async ({ browser, page, workspace }) => {
  const otherBrowser = await browser.newContext()
  const other = await otherBrowser.newPage()
  await signIn(other)
  const settings = `/workspaces/${workspace.id}/settings`
  const read = async () => (await (await page.request.get(`/api/v1/workspaces/${workspace.id}`)).json()).workspace
  const save = async (p) => {
    await p.getByRole('button', { name: 'Update Workspace' }).click()
    await expect(p.getByRole('button', { name: 'Update Workspace' })).toBeEnabled()
  }
  await page.goto(settings)
  await other.goto(settings)
  const traffic = watchTraffic(page)
  const strategy = (p) => p.getByLabel('Self-Learning Strategy')
  const mission = (p) => p.getByLabel('Mission Description')

  // The first page holds an edit of its own while the other saves two things.
  await mission(page).fill('the first page’s mission')
  await strategy(other).fill('the second page’s strategy')
  await save(other)
  await other.getByRole('tab', { name: 'Automations' }).click()
  await other.getByRole('switch').first().click()
  await save(other)

  await expect(strategy(page), 'an untouched field shows the new value').toHaveValue('the second page’s strategy')
  await expect(mission(page), 'a touched one keeps what was typed').toHaveValue('the first page’s mission')
  await save(page)
  await expect.poll(async () => (await read()).description).toBe('the first page’s mission')
  expect(await read()).toMatchObject({ selfLearningLoopNote: 'the second page’s strategy', allowAllCommands: true })

  // The same field in both: nothing is written until one is chosen.
  await mission(page).fill('typed on the first page')
  await other.getByRole('tab', { name: 'General' }).click()
  await expect(mission(other)).toHaveValue('the first page’s mission')
  await mission(other).fill('saved on the second page')
  await save(other)

  const clash = page.getByTestId('conflict-description')
  await expect(clash).toContainText('saved on the second page')
  await expect(clash).toContainText('typed on the first page')
  await save(page)
  expect((await read()).description).toBe('saved on the second page')
  await clash.getByRole('button', { name: 'Keep mine' }).click()
  await save(page)
  await expect.poll(async () => (await read()).description).toBe('typed on the first page')

  // Left as it was found, for the tests that share this workspace.
  await page.request.patch(`/api/v1/workspaces/${workspace.id}`, { data: { workspace: { allowAllCommands: false } } })
  await otherBrowser.close()
  traffic.expectClean()
})
