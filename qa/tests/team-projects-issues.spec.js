// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

import { test, expect } from '../lib/fixtures.js'
import { agentSession, createWorkspace, nextResponse, unique } from '../lib/app.js'
import { signInAs } from '../lib/users.js'

// A team's issues, walked by two members: Ada files an issue and a
// sub-issue; Bea sets herself as its assignee; Ada works on it in her
// workspace. The task's agent moves it, and the issue moves live on Bea's
// board, where it cannot be dragged while the task is open. A link in the
// agent's reply shows on the issue live; one removed stays removed. The task
// completes and the issue with it, and its history shows each step, the
// agent's in its workspace.

const API = '/api/v1'

async function ok(res, what) {
  if (!res.ok()) throw new Error(`${what} answered ${res.status()}: ${await res.text()}`)
  return res.status() === 204 ? null : res.json()
}

const versionOf = async (page, teamId) => (await ok(await page.request.get(`${API}/teams/${teamId}`), 'reading the team')).version
const theme = (page, dark) => page.evaluate((d) => {
  localStorage.setItem('theme', d ? 'dark' : 'light')
  document.documentElement.classList.toggle('dark', d)
}, dark)
// Light and dark, and the page left as it was.
async function shots(page, name) {
  // The toasts the walk raised would cover the page.
  for (const b of await page.getByRole('button', { name: 'Dismiss' }).all()) await b.click().catch(() => {})
  await page.waitForTimeout(500)
  await page.screenshot({ path: test.info().outputPath(`${name}-light.png`), animations: 'disabled' })
  await theme(page, true)
  await page.waitForTimeout(250)
  await page.screenshot({ path: test.info().outputPath(`${name}-dark.png`), animations: 'disabled' })
  await theme(page, false)
}
// One section, light and dark.
async function sectionShots(page, loc, name) {
  for (const b of await page.getByRole('button', { name: 'Dismiss' }).all()) await b.click().catch(() => {})
  await page.mouse.move(0, 0)
  await page.waitForTimeout(500)
  await loc.screenshot({ path: test.info().outputPath(`${name}-light.png`), animations: 'disabled' })
  await theme(page, true)
  await page.waitForTimeout(250)
  await loc.screenshot({ path: test.info().outputPath(`${name}-dark.png`), animations: 'disabled' })
  await theme(page, false)
}
const tall = async (loc) => Math.round((await loc.boundingBox()).height)
const day = (offset) => new Date(Date.now() + offset * 86400000).toISOString().slice(0, 10)
// PLT-1, and not PLT-10.
const PLT1 = /PLT-1(?!\d)/

test('an issue filed by one member is worked on in another\'s workspace and follows its task, live for both', async ({ browser }) => {
  test.setTimeout(240_000)
  const adaContext = await browser.newContext({ viewport: { width: 1400, height: 900 } })
  const beaContext = await browser.newContext({ viewport: { width: 1400, height: 900 } })
  const ada = await adaContext.newPage()
  const bea = await beaContext.newPage()
  const adaWho = await signInAs(adaContext, { email: `${unique('ada')}@qa.agentrq.local`, name: 'Ada' })
  const beaWho = await signInAs(beaContext, { email: `${unique('bea')}@qa.agentrq.local`, name: 'Bea' })

  // The team with its key, Bea in it, Ada's workspace shared with its tasks
  // visible, and a project with a milestone.
  const team = await ok(await ada.request.post(`${API}/teams`, { data: { name: 'Platform' } }), 'creating the team')
  const sent = await ok(await ada.request.post(`${API}/teams/${team.id}/invitations`, { data: { email: beaWho.email, version: await versionOf(ada, team.id) } }), 'inviting Bea')
  await ok(await bea.request.post(`${API}/invitations/accept`, { data: { token: sent.link.split('#')[1] } }), 'Bea accepting')
  const ws = await createWorkspace(ada, unique('agentrq-code'))
  await ok(await ada.request.put(`${API}/workspaces/${ws.id}/shares/${team.id}`, { data: { version: await versionOf(ada, team.id) } }), 'sharing the workspace')
  const created = await ok(await ada.request.post(`${API}/teams/${team.id}/projects`, {
    data: { name: 'Team projects', status: 'ongoing', priority: 'high', leadUserId: adaWho.userId, targetDate: day(30), issueKey: 'PLT', teamVersion: await versionOf(ada, team.id) },
  }), 'creating the project')
  const projectId = created.project.id
  const milestone = await ok(await ada.request.post(`${API}/teams/${team.id}/projects/${projectId}/milestones`, { data: { name: 'Pages', targetDate: day(10) } }), 'adding a milestone')

  // Both open the project's Issues: none yet, and what an issue is.
  await ada.goto(`/teams/${team.id}/projects/${projectId}`)
  await ada.getByTestId('tab-issues').first().click()
  await expect(ada).toHaveURL(/tab=issues/)
  await expect(ada.getByTestId('issues-empty')).toBeVisible()
  await expect(ada.getByTestId('issues-empty')).toContainText('An issue is one piece of the project')
  await shots(ada, 'issues-empty')
  await bea.goto(`/teams/${team.id}/projects/${projectId}?tab=issues`)
  await expect(bea.getByTestId('issues-empty')).toBeVisible()

  // C opens New issue, its title focused and its project chosen.
  await ada.locator('body').click({ position: { x: 700, y: 20 } })
  await ada.keyboard.press('c')
  const dialog = ada.getByTestId('new-issue-modal')
  await expect(dialog).toBeVisible()
  await expect(dialog.getByTestId('issue-title-input')).toBeFocused()
  await expect(dialog.getByTestId('issue-project')).toContainText('Team projects')
  await dialog.getByTestId('issue-title-input').fill('Worked on by section on the issue page')
  await dialog.getByTestId('issue-description-input').fill('The issue page lists every task linked to the issue, newest first.\n\n- The open task on top\n- Member, workspace, agent')
  await dialog.getByTestId('issue-priority').click()
  await dialog.getByRole('option', { name: 'High' }).click()
  await dialog.getByTestId('issue-milestone').click()
  await dialog.getByRole('option', { name: 'Pages' }).click()
  await shots(ada, 'new-issue')
  const creating = nextResponse(ada, 'POST', `/teams/${team.id}/issues`)
  await dialog.getByTestId('issue-title-input').press('Enter')
  const issue = (await (await creating).json()).issue
  expect(issue.identifier).toBe('PLT-1')
  await expect(dialog).toBeHidden()
  // It shows for both, with no reload.
  await expect(ada.getByTestId('issue-row').filter({ hasText: PLT1 })).toBeVisible()
  await expect(bea.getByTestId('issue-row').filter({ hasText: PLT1 })).toBeVisible()

  // More of the project's work, for the list and the board.
  const seed = [
    { title: 'Event trigger can target a project', status: 'backlog', priority: 'low' },
    { title: 'An issue keeps its identifier when it moves', status: 'backlog', priority: 'medium', milestoneId: milestone.id },
    { title: 'MCP tools: project and issue', status: 'notstarted', priority: 'high', assigneeUserId: beaWho.userId },
    { title: 'Hold-the-lock tests for the lock order', status: 'notstarted', priority: 'medium', assigneeUserId: adaWho.userId },
    { title: 'Projects in the command palette', status: 'notstarted', priority: 'low' },
    { title: 'Issue status follows its tasks', status: 'blocked', priority: 'urgent', assigneeUserId: adaWho.userId },
    { title: 'REST: issue search and filters', status: 'completed', priority: 'high', assigneeUserId: beaWho.userId },
    { title: 'Old mockup of the board', status: 'rejected', priority: 'none' },
  ]
  for (const i of seed) {
    await ada.waitForTimeout(1100)
    await ok(await ada.request.post(`${API}/teams/${team.id}/issues`, { data: { projectId, ...i } }), `creating ${i.title}`)
  }
  await expect(ada.getByTestId('issue-row')).toHaveCount(7)

  // The toolbar: every control 38px; Mine narrows to Ada's; / searches by
  // identifier; ↓ and Enter open the row.
  for (const t of ['filter-who', 'filter-priority', 'filter-milestone', 'issue-search', 'new-issue']) expect(await tall(ada.getByTestId(t)), t).toBe(38)
  await shots(ada, 'issues-list')
  await ada.getByTestId('filter-who').click()
  await ada.getByRole('option', { name: 'Mine' }).click()
  await expect(ada.getByTestId('issue-row')).toHaveCount(2)
  await ada.getByTestId('filter-who').click()
  await ada.getByRole('option', { name: 'Anyone' }).click()
  await expect(ada.getByTestId('issue-row')).toHaveCount(7)
  await ada.locator('body').click({ position: { x: 700, y: 20 } })
  await ada.keyboard.press('/')
  await expect(ada.getByTestId('issue-search')).toBeFocused()
  await ada.keyboard.type('plt-1')
  await expect(ada.getByTestId('issue-row')).toHaveCount(1)
  await ada.keyboard.press('ArrowDown')
  await ada.keyboard.press('Enter')
  await expect(ada).toHaveURL(new RegExp(`/teams/${team.id}/issues/PLT-1$`))
  await expect(ada.getByTestId('issue-heading')).toHaveText('Worked on by section on the issue page')

  // A sub-issue, from its page: one level, under PLT-1.
  await ada.getByTestId('add-subissue').click()
  const sub = ada.getByTestId('new-issue-modal')
  await expect(sub.getByTestId('issue-parent')).toContainText('PLT-1')
  await sub.getByTestId('issue-title-input').fill('Board: no drag while tasks are linked')
  await sub.getByTestId('issue-create').click()
  await expect(sub).toBeHidden()
  await expect(ada.getByTestId('issue-subissues').getByTestId('issue-row')).toHaveCount(1)
  await expect(ada.getByTestId('subissue-progress')).toContainText('0 of 1 completed')

  // Bea opens it and sets herself as its assignee; Ada sees it at once.
  await bea.goto(`/teams/${team.id}/issues/PLT-1`)
  await bea.getByTestId('issue-assignee').click()
  await bea.getByRole('option', { name: 'Bea' }).click()
  await expect(ada.getByTestId('issue-assignee')).toContainText('Bea')

  // Ada works on it in her workspace: her only one, named, not asked; the
  // assignee stays Bea's.
  await ada.getByTestId('issue-header').getByTestId('work-open').click()
  const work = ada.getByTestId('work-modal')
  await expect(work.getByTestId('work-assignee-note')).toContainText('Assigned to Bea; that stays')
  await expect(work.getByTestId('work-single')).toContainText(ws.name)
  await expect(work.getByTestId('work-title')).toHaveValue('PLT-1 Worked on by section on the issue page')
  await expect(work.getByTestId('work-body')).toHaveValue(/\/teams\/.+\/issues\/PLT-1/)
  await shots(ada, 'work-on-it')
  const starting = nextResponse(ada, 'POST', `/teams/${team.id}/issues/${issue.id}/work`)
  await work.getByTestId('work-submit').click()
  const started = await (await starting).json()
  const taskId = started.task.id
  await expect(work).toBeHidden()
  await expect(ada.getByTestId('issue-task')).toHaveCount(1)
  await expect(ada.getByTestId('work-open')).toBeDisabled()
  await expect(ada.getByTestId('open-task-note')).toHaveText(`PLT-1 already has an open task in Ada's ${ws.name}`)
  // The note says why, under the title, and the button names it.
  await expect(ada.getByTestId('issue-header').getByTestId('open-task-note')).toBeVisible()
  await expect(ada.getByTestId('work-open')).toHaveAttribute('aria-describedby', 'issue-open-note')
  await shots(ada, 'issue-open-task')
  await expect(bea.getByTestId('issue-status')).toContainText('Not started')
  await expect(bea.getByTestId('issue-status').locator('..').getByTestId('property-reason')).toHaveText("Follows Ada's open task")

  // Bea watches the board.
  await bea.goto(`/teams/${team.id}/projects/${projectId}?tab=issues`)
  await bea.getByTestId('view-board').click()
  const card = bea.getByTestId('board-card').filter({ hasText: PLT1 })
  await expect(bea.getByTestId('board-col-notstarted').getByTestId('board-card').filter({ hasText: PLT1 })).toBeVisible()

  // The task's agent starts it: the issue moves to Ongoing on Bea's board.
  const agent = await agentSession(ada, ws.id, { client: 'claude-code' })
  await agent('task', { action: 'updateStatus', payload: { taskId, status: 'ongoing' } })
  await expect(bea.getByTestId('board-col-ongoing').getByTestId('board-card').filter({ hasText: PLT1 })).toBeVisible()

  // The agent's reply names a pull request: it shows on Ada's open issue
  // page live, with the pull requests, saying which agent found it in which task.
  const PR = 'https://github.com/agentrq/agentrq/pull/1758'
  await agent('task', { action: 'reply', payload: { taskId, text: `Opened ${PR} for it.` } })
  const links = ada.getByTestId('issue-links')
  const prRow = links.getByTestId('links-pr').getByTestId('link-row')
  await expect(prRow).toHaveCount(1)
  await expect(prRow).toContainText('#1758')
  await expect(prRow.getByTestId('link-from')).toHaveText(started.task.title)
  await expect(prRow.getByTestId('link-by')).toHaveAttribute('title', `Found by Claude Code in ${ws.name}, in the task “${started.task.title}”`)
  await expect(ada.getByTestId('history-row').filter({ hasText: 'linked' })).toHaveCount(1)

  // Ada adds one by hand; only http and https are taken.
  await links.getByTestId('issue-add-link').click()
  const adding = ada.getByTestId('add-link-modal')
  await adding.getByTestId('link-kind-url').click()
  await adding.getByTestId('link-url').fill('ftp://example.com/spec')
  await expect(adding.getByTestId('link-add')).toBeDisabled()
  await adding.getByTestId('link-url').fill('https://example.com/spec')
  await adding.getByTestId('link-title').fill('The spec')
  await adding.getByTestId('link-add').click()
  await expect(adding).toBeHidden()
  const specRow = links.getByTestId('links-external').getByTestId('link-row')
  await expect(specRow).toContainText('The spec')
  await expect(specRow.getByTestId('link-by')).toHaveAttribute('title', 'Added by Ada')
  await links.scrollIntoViewIfNeeded()
  await sectionShots(ada, links, 'issue-links')

  // Removed, the pull request stays removed when the agent names it again.
  await prRow.hover()
  await prRow.getByTestId('link-remove').click()
  await expect(links.getByTestId('links-pr')).toHaveCount(0)
  // The notes arriving shows the reply was read.
  await agent('task', { action: 'reply', payload: { taskId, text: `Still ${PR}, and https://example.com/notes too.` } })
  await expect(links.getByTestId('links-external').getByTestId('link-row')).toHaveCount(2)
  await expect(links.getByTestId('links-pr')).toHaveCount(0)
  await shots(bea, 'issues-board')

  // Its status follows the task: the board will not move it.
  await expect(card).toHaveAttribute('data-locked', 'true')
  let patched = false
  bea.on('request', (r) => { if (r.method() === 'PATCH' && r.url().includes(`/issues/${issue.id}`)) patched = true })
  await card.dragTo(bea.getByTestId('board-col-backlog'))
  await bea.waitForTimeout(600)
  expect(patched).toBe(false)
  await expect(bea.getByTestId('board-col-ongoing').getByTestId('board-card').filter({ hasText: PLT1 })).toBeVisible()
  // Another issue, with no task, drags freely.
  const free = bea.getByTestId('board-card').filter({ hasText: 'Projects in the command palette' })
  const moving = nextResponse(bea, 'PATCH', '/issues/' + (await ok(await bea.request.get(`${API}/teams/${team.id}/issues/PLT-6`), 'reading PLT-6')).issue.id)
  await free.dragTo(bea.getByTestId('board-col-blocked'))
  expect((await moving).status()).toBe(200)
  await expect(bea.getByTestId('board-col-blocked').getByTestId('board-card').filter({ hasText: 'Projects in the command palette' })).toBeVisible()

  // The agent completes the task, and the issue completes with it.
  await agent('task', { action: 'updateStatus', payload: { taskId, status: 'completed' } })
  await expect(bea.getByTestId('board-col-completed').getByTestId('board-card').filter({ hasText: PLT1 })).toBeVisible()
  await expect(ada.getByTestId('issue-status')).toContainText('Completed')
  await expect(ada.getByTestId('work-open')).toBeEnabled()
  await expect(ada.getByTestId('issue-status').locator('..').getByTestId('property-reason')).toHaveText('Its tasks are closed; set it by hand. The next change to a task sets it again.')

  // Its history tells it step by step, the agent's in its workspace.
  const history = ada.getByTestId('history-row')
  await expect(history.filter({ hasText: 'Ada created the issue' })).toHaveCount(1)
  await expect(history.filter({ hasText: 'set the assignee to Bea' })).toHaveCount(1)
  await expect(history.filter({ hasText: `Ada started a task on it in ${ws.name}` })).toHaveCount(1)
  await expect(history.filter({ hasText: `Claude Code in ${ws.name} moved it to Ongoing` })).toHaveCount(1)
  await expect(history.filter({ hasText: `Claude Code in ${ws.name} moved it to Completed` })).toHaveCount(1)
  await shots(ada, 'issue')
  await ada.getByTestId('issue-history').scrollIntoViewIfNeeded()
  await shots(ada, 'issue-scrolled')

  // The sub-issue's page shows its parent's list, itself marked.
  await ada.getByTestId('issue-subissues').getByTestId('issue-row').click()
  await expect(ada.getByTestId('subissues-parent')).toHaveText('PLT-1')
  await expect(ada.getByTestId('issue-here')).toHaveText('This issue')
  await expect(ada.getByTestId('add-subissue')).toHaveText('Add to PLT-1')

  // The projects list: progress, and who is working now (none: the task is done).
  await ada.goto(`/teams/${team.id}/projects`)
  await expect(ada.getByTestId('project-row').filter({ hasText: 'Team projects' }).getByTestId('progress-count')).toHaveText('2 / 9')
  await shots(ada, 'projects')

  // A save from a version someone changed since is refused, never applied.
  const stale = await ada.request.patch(`${API}/teams/${team.id}/issues/${issue.id}`, { data: { priority: 'low', version: issue.version } })
  expect(stale.status()).toBe(409)

  // On a phone: one column, properties under the title, pickers as icons.
  await ada.setViewportSize({ width: 390, height: 844 })
  await ada.goto(`/teams/${team.id}/projects/${projectId}?tab=issues`)
  await ada.getByTestId('view-list').click()
  await expect(ada.getByTestId('issue-row').first()).toBeVisible()
  await shots(ada, 'issues-list-phone')
  await ada.getByTestId('view-board').click()
  await expect(ada.getByTestId('board-card').first()).toBeVisible()
  await shots(ada, 'issues-board-phone')
  await ada.goto(`/teams/${team.id}/issues/PLT-1`)
  await expect(ada.getByTestId('issue-heading')).toBeVisible()
  await shots(ada, 'issue-phone')
  await ada.getByTestId('issue-links').scrollIntoViewIfNeeded()
  await sectionShots(ada, ada.getByTestId('issue-links'), 'issue-links-phone')
  await ada.getByTestId('issue-header').getByTestId('work-open').click()
  await expect(ada.getByTestId('work-modal')).toBeVisible()
  await shots(ada, 'work-on-it-phone')

  await adaContext.close()
  await beaContext.close()
})
