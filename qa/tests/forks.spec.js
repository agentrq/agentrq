// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

import { test, expect } from '../lib/fixtures.js'
import { createTask, forkWorkspace, getTask, mergeFork, nextResponse, setTaskStatus, unique, watchTraffic } from '../lib/app.js'

// Opens the sidebar if it is folded to icons, so the workspace rows show.
async function openSidebar(page) {
  const expand = page.getByTitle('Expand sidebar')
  if (await expand.isVisible()) await expand.click()
}

// Opens a sidebar row's menu with its ⋯ button, the way touch and keyboard
// users reach Fork and Merge. Opening it re-reads the workspace list, and a
// click that lands while the sidebar is still settling can lose the menu, so
// it is clicked again until the menu shows.
async function openRowMenu(page, name) {
  await expect(async () => {
    if (!(await page.getByRole('menu').isVisible())) {
      await page.getByRole('button', { name: `${name} actions`, exact: true }).click()
    }
    await expect(page.getByRole('menu')).toBeVisible({ timeout: 2_000 })
  }, `the menu of ${name}`).toPass({ timeout: 20_000 })
}

// A workspace fork end to end: forked from the sidebar menu, refused a merge
// while one of its tasks is unfinished, then merged back with its task moving
// into the parent.
test('a workspace forked from the sidebar merges back into its parent, but not while a task is unfinished', async ({ page, workspace: parent }) => {
  const traffic = watchTraffic(page)
  await page.goto(`/workspaces/${parent.id}`)
  await openSidebar(page)

  await openRowMenu(page, parent.name)
  await page.getByRole('menuitem', { name: 'Fork workspace' }).click()
  const name = page.getByLabel('Name')
  await expect(name, 'the fork is offered the parent\'s name with -fork001').toHaveValue(`${parent.name}-fork001`)
  // A fork counts against the two-workspaces-a-minute limit. Refused, the
  // dialog stays open and says so, and the fork is tried again.
  let forkRes
  for (const deadline = Date.now() + 90_000; ;) {
    const forked = nextResponse(page, 'POST', `/workspaces/${parent.id}/forks`)
    await page.getByRole('button', { name: 'Fork', exact: true }).click()
    forkRes = await forked
    if (forkRes.status() !== 429 || Date.now() > deadline) break
    await expect(page.getByText('rate limit exceeded').last(), 'a refused fork says why').toBeVisible()
    await page.waitForTimeout(5_000)
  }
  expect(forkRes.status(), 'the fork request').toBe(201)
  const fork = (await forkRes.json()).workspace
  expect(fork.forkOfId, 'the fork names its parent').toBe(parent.id)
  // Under its parent, a fork is listed without the parent's name in front.
  const forkRow = page.locator('[data-test="sidebar-fork"]').filter({ has: page.locator('span.truncate', { hasText: /^fork001$/ }) })
  await expect(forkRow, 'the fork is listed under its parent, as "fork001"').toBeVisible()

  // Its menu opens the parent's new task form with the fork already picked.
  await openRowMenu(page, fork.name)
  await page.getByRole('menuitem', { name: 'New task' }).click()
  await expect(page).toHaveURL(new RegExp(`/workspaces/${parent.id}/tasks/new\\?fork=${fork.id}$`))
  await expect(page.locator('[data-test="fork-picker"]'), 'the form is on the fork').toHaveAttribute('aria-label', 'Goes to fork001')
  await page.getByPlaceholder('Task Title (optional)').fill('a task that must move to the parent')
  await page.locator('#taskForm textarea').fill('Created by the QA suite')
  const created = nextResponse(page, 'POST', `/workspaces/${fork.id}/tasks`)
  await page.locator('#taskForm textarea').press('Control+Enter')
  const createRes = await created
  expect(createRes.ok(), 'the new task request').toBe(true)
  const { task } = await createRes.json()

  // With a task its row opens that, so its menu is the way to start its agent.
  await page.reload()
  await openSidebar(page)
  await openRowMenu(page, fork.name)
  await page.getByRole('menuitem', { name: 'Start agent' }).click()
  await expect(page).toHaveURL(`/workspaces/${fork.id}`)
  await expect(page.getByText('This workspace is offline. Set up a machine to run its agent.'), 'the page that starts the fork\'s agent').toBeVisible()

  // An unfinished task keeps the fork from merging: the menu says why, and the
  // server refuses too when asked directly.
  await openRowMenu(page, fork.name)
  const merge = page.getByRole('menuitem', { name: new RegExp(`Merge into ${parent.name}`) })
  await expect(merge, 'Merge is offered but disabled while a task is unfinished').toBeDisabled()
  await expect(merge, 'the disabled Merge says why').toContainText('1 task is not finished')
  await page.keyboard.press('Escape')
  const refused = await page.request.post(`/api/v1/workspaces/${fork.id}/merge`, { data: { deleteFolder: false } })
  expect(refused.status(), 'merging a fork with an unfinished task').toBe(409)
  expect((await refused.json()).error.message).toBe('1 task in this fork is not finished')

  // Finished, it merges, and its task is the parent's now.
  await setTaskStatus(page, fork.id, task.id, 'completed')
  await page.reload()
  await openSidebar(page)
  await openRowMenu(page, fork.name)
  await expect(merge, 'Merge is enabled once every task is finished').toBeEnabled()
  await merge.click()
  await expect(page.getByTestId('merge-message'), 'the confirmation says how many tasks move').toContainText('1 task moves')
  const merged = nextResponse(page, 'POST', `/workspaces/${fork.id}/merge`)
  await page.getByRole('button', { name: 'Merge', exact: true }).click()
  const mergeRes = await merged
  expect(mergeRes.status(), 'the merge request').toBe(200)
  expect(await mergeRes.json(), 'the merge answer').toMatchObject({ parentId: parent.id, movedTasks: 1 })
  await expect(forkRow, 'the merged fork is gone from the sidebar').toHaveCount(0)
  expect((await getTask(page, parent.id, task.id)).status(), 'the fork\'s task, read from the parent').toBe(200)

  // Allowed: a fork refused for the rate limit, and the merged fork's own page
  // reading it once more before the app moves to the parent (the list is
  // refreshed before the navigation, so the page sees its workspace vanish).
  traffic.expectClean({ allow: ['429 /forks', `404 /workspaces/${fork.id}`] })
})

// A fork made or merged elsewhere — by the supervisor's MCP, or another tab —
// shows in the open page's sidebar without a reload.
test('a fork made and merged outside the page appears and disappears in its sidebar live', async ({ page, workspace: parent }) => {
  const traffic = watchTraffic(page)
  await page.goto(`/workspaces/${parent.id}`)
  await openSidebar(page)
  await expect(page.getByRole('button', { name: `${parent.name} actions`, exact: true })).toBeVisible()

  const fork = await forkWorkspace(page, parent.id, unique('live-fork'))
  const row = page.locator('[data-test="sidebar-fork"]').filter({ hasText: fork.name })
  await expect(row, 'the fork is listed under its parent without a reload').toBeVisible()

  await mergeFork(page, fork.id)
  await expect(row, 'the merged fork leaves the sidebar without a reload').toHaveCount(0)

  traffic.expectClean()
})

// Merge forks, in the parent's own menu, takes the forks with nothing
// unfinished and leaves the others.
test('a workspace\'s inactive forks merge back together from its menu, and a fork with an unfinished task stays', async ({ page, workspace: parent }) => {
  // Three forks, at two workspaces a minute.
  test.setTimeout(240_000)
  const traffic = watchTraffic(page)
  const done = await forkWorkspace(page, parent.id, unique('bulk-done'))
  const empty = await forkWorkspace(page, parent.id, unique('bulk-empty'))
  const busy = await forkWorkspace(page, parent.id, unique('bulk-busy'))
  const finished = await createTask(page, done.id, 'finished in a fork', 'completed', { assignee: 'human' })
  const open = await createTask(page, busy.id, 'still open in a fork', 'ongoing', { assignee: 'human' })
  await page.goto(`/workspaces/${parent.id}`)
  await openSidebar(page)

  await openRowMenu(page, parent.name)
  const item = page.getByRole('menuitem', { name: 'Merge forks' })
  await expect(item, 'Merge forks is offered while a fork is inactive').toBeEnabled()
  await item.click()
  await expect(page.getByTestId('merge-forks-list').getByRole('listitem'), 'only the inactive forks are listed').toHaveText([done.name, empty.name])
  await page.getByRole('button', { name: 'Merge', exact: true }).click()
  await expect(page.getByText(`Merged 2 forks into ${parent.name}: 1 task moved back`)).toBeVisible()

  const row = (name) => page.locator('[data-test="sidebar-fork"]').filter({ has: page.getByRole('button', { name: `${name} actions`, exact: true }) })
  await expect(row(done.name)).toHaveCount(0)
  await expect(row(empty.name)).toHaveCount(0)
  await expect(row(busy.name), 'the fork with an unfinished task is left').toBeVisible()
  expect((await getTask(page, parent.id, finished.id)).status(), 'the merged fork\'s task, read from the parent').toBe(200)

  await openRowMenu(page, parent.name)
  await expect(item, 'greyed out with no inactive fork left').toBeDisabled()
  await page.keyboard.press('Escape')

  await setTaskStatus(page, busy.id, open.id, 'completed')
  await mergeFork(page, busy.id)
  traffic.expectClean()
})
