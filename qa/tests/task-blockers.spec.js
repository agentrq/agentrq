// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

import { test, expect } from '../lib/fixtures.js'
import { createTask, setTaskStatus, unique, watchTraffic } from '../lib/app.js'

const shot = (page, name) => page.screenshot({ path: test.info().outputPath(`${name}.png`) })

test('a new task waits for the ones picked, and says so until they are completed', async ({ page, workspace }) => {
  const traffic = watchTraffic(page)
  const build = await createTask(page, workspace.id, unique('Build the release'))
  const notes = await createTask(page, workspace.id, unique('Write the release notes'))
  const title = unique('Announce the release')

  await page.goto(`/workspaces/${workspace.id}/tasks/new`)
  await page.getByPlaceholder('Task Title (optional)').fill(title)
  await page.getByPlaceholder('Provide detailed context or instructions...').fill('Post it once the build and the notes are done.')
  await page.getByTestId('task-wait-for').click()
  for (const blocker of [build, notes]) {
    await page.getByTestId('blocker-search').fill(blocker.title)
    await page.getByTestId('blocker-option').filter({ hasText: blocker.title }).click()
  }
  await expect(page.getByTestId('task-wait-chosen'), 'the tasks picked').toHaveCount(2)
  // Escape shuts the menu, and leaves the form with what was typed.
  await page.getByTestId('blocker-search').press('Escape')
  await expect(page.getByTestId('blocker-search')).toHaveCount(0)
  await expect(page.getByPlaceholder('Task Title (optional)')).toHaveValue(title)
  await page.getByTestId('task-wait-for').click()
  await expect(page.getByTestId('task-wait-count')).toHaveText('2')
  await page.getByTestId('blocker-search').fill('')
  await shot(page, 'new-task')

  // The server takes a few new tasks a minute: refused, the form stays as it was.
  let task
  await expect(async () => {
    const created = page.waitForResponse((r) => r.request().method() === 'POST' && r.url().endsWith('/tasks'))
    await page.locator('#taskForm button[type="submit"]').click()
    task = (await (await created).json()).task
    expect(task, 'the task made').toBeTruthy()
  }).toPass({ intervals: [5_000], timeout: 90_000 })

  // Last in the list, which shows ten at a time.
  const row = page.getByTestId('task-waiting-on')
  const more = page.getByRole('button', { name: 'Load More' })
  await expect(async () => {
    if (!(await row.count())) await more.last().click({ timeout: 2_000 })
    await expect(row, 'the row of the held task').toHaveText('Waiting on 2', { timeout: 2_000 })
  }).toPass({ timeout: 30_000 })
  await shot(page, 'list')

  await page.goto(`/workspaces/${workspace.id}/tasks/${task.id}`)
  const waits = page.getByTestId('task-blocked-by')
  await expect(waits, 'what the task waits on').toContainText('Waiting on 2')
  await expect(waits.getByTestId('blocker-chip')).toHaveCount(2)
  await shot(page, 'task-page')

  // Changed by an agent elsewhere: only the live stream can tell this page.
  await setTaskStatus(page, workspace.id, build.id, 'completed')
  await expect(waits, 'one of the two completed').toContainText('Waiting on 1')

  await waits.getByTestId('blocker-remove').last().click()
  await expect(waits.getByTestId('blocker-chip'), 'the link taken away').toHaveCount(1)
  await waits.getByTestId('blocker-add').click()
  await waits.getByTestId('blocker-search').fill(notes.title)
  await waits.getByTestId('blocker-option').filter({ hasText: notes.title }).click()
  await expect(waits.getByTestId('blocker-chip'), 'and put back').toHaveCount(2)
  await shot(page, 'task-page-one-done')

  await page.goto(`/workspaces/${workspace.id}/tasks/${notes.id}`)
  await expect(page.getByTestId('task-blocks'), 'the task that needs it').toContainText(title)
  await shot(page, 'needed-by')

  // The same link, taken away and put back from this end, in the Links panel of a phone.
  await page.setViewportSize({ width: 390, height: 844 })
  const links = page.locator('[data-testid="task-links"]:not([data-pinned])')
  await expect(links.locator('[data-testid="task-links-summary"]')).toContainText('Needed by 1')
  await links.locator('[data-testid="task-links-toggle"]').click()
  const needs = links.getByTestId('task-blocks')
  await needs.getByTestId('needed-by-remove').click()
  await expect(needs.getByTestId('needed-by-chip'), 'no longer needed').toHaveCount(0)
  await needs.getByTestId('needed-by-add').click()
  await needs.getByTestId('blocker-search').fill(title)
  await needs.getByTestId('blocker-option').filter({ hasText: title }).click()
  await expect(needs.getByTestId('needed-by-chip'), 'needed again').toContainText(title)
  await shot(page, 'needed-by-phone')
  traffic.expectClean({ allow: ['404 /plan', '429 /tasks'] })
})
