// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

import { test, expect } from '../lib/fixtures.js'
import { createWorkspace, nextResponse, openSidebar, unique } from '../lib/app.js'
import { signInAs } from '../lib/users.js'

// A team's projects, walked by two members: Ada sets the team's issue key
// with its first project, gives it a milestone, links a Pano doc of hers and
// a URL, and puts her workspace on it; Bea, on her own screen, sees each of
// those as it happens, with no reload. Then the team reaches its project cap
// (8 here, see playwright.config.js) and New project says so instead of
// offering the form.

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
// Light, dark, and the page as it was.
async function shots(page, name) {
  await page.waitForTimeout(400)
  await page.screenshot({ path: test.info().outputPath(`${name}-light.png`), animations: 'disabled' })
  await theme(page, true)
  await page.waitForTimeout(200)
  await page.screenshot({ path: test.info().outputPath(`${name}-dark.png`), animations: 'disabled' })
  await theme(page, false)
}
const tall = async (loc) => Math.round((await loc.boundingBox()).height)
const day = (offset) => new Date(Date.now() + offset * 86400000).toISOString().slice(0, 10)

test('a project made by one member shows to the other as it is made, and the cap stops the next', async ({ browser }) => {
  const adaContext = await browser.newContext({ viewport: { width: 1400, height: 900 } })
  const beaContext = await browser.newContext({ viewport: { width: 1400, height: 900 } })
  const ada = await adaContext.newPage()
  const bea = await beaContext.newPage()
  const adaWho = await signInAs(adaContext, { email: `${unique('ada')}@qa.agentrq.local`, name: 'Ada' })
  const beaWho = await signInAs(beaContext, { email: `${unique('bea')}@qa.agentrq.local`, name: 'Bea' })

  // The team, Bea in it, and Ada's workspace shared into it, tasks visible.
  const team = await ok(await ada.request.post(`${API}/teams`, { data: { name: 'Platform' } }), 'creating the team')
  const sent = await ok(await ada.request.post(`${API}/teams/${team.id}/invitations`, { data: { email: beaWho.email, version: await versionOf(ada, team.id) } }), 'inviting Bea')
  await ok(await bea.request.post(`${API}/invitations/accept`, { data: { token: sent.link.split('#')[1] } }), 'Bea accepting')
  const ws = await createWorkspace(ada, unique('agentrq-code'))
  await ok(await ada.request.put(`${API}/workspaces/${ws.id}/shares/${team.id}`, { data: { version: await versionOf(ada, team.id) } }), 'sharing the workspace')
  const { doc } = await ok(await ada.request.post(`${API}/pano`, { data: { title: 'Team Projects: implementation plan', markdown: '# Plan\n\nFive parts.' } }), 'saving a doc')

  // Both open the team's Projects: none yet, and what a project is.
  await bea.goto(`/teams/${team.id}/projects`)
  await ada.goto(`/teams/${team.id}/tasks/active`)
  await openSidebar(ada)
  await ada.getByRole('link', { name: 'Projects' }).first().click()
  await expect(ada).toHaveURL(new RegExp(`/teams/${team.id}/projects$`))
  await expect(ada.getByTestId('projects-none')).toBeVisible()
  await expect(bea.getByTestId('projects-none')).toBeVisible()
  // Projects are the members' to change: the bar does not call them read-only.
  await expect(ada.getByTestId('team-mode-bar')).toBeVisible()
  await expect(ada.getByTestId('team-bar-read-only')).toHaveCount(0)
  await shots(ada, 'projects-empty')

  // C opens New project; the team has no key yet, so it is asked for first,
  // suggested from the team's name, and the name has the focus.
  await ada.keyboard.press('c')
  const dialog = ada.getByTestId('new-project-modal')
  await expect(dialog).toBeVisible()
  await expect(dialog.getByTestId('team-key-input')).toHaveValue('PLT')
  await expect(dialog.getByTestId('project-name')).toBeFocused()
  await dialog.getByTestId('project-name').fill('Team projects')
  await dialog.getByTestId('project-summary').fill("Projects, milestones and issues for teams, worked on through members' own tasks.")
  await dialog.getByTestId('project-priority').click()
  await dialog.getByRole('option', { name: 'High' }).click()
  await dialog.getByTestId('project-target').fill(day(30))
  await shots(ada, 'new-project')
  const creating = nextResponse(ada, 'POST', `/teams/${team.id}/projects`)
  await dialog.getByTestId('project-name').press('Enter')
  const created = await (await creating).json()
  const projectId = created.project.id
  await expect(ada).toHaveURL(new RegExp(`/teams/${team.id}/projects/${projectId}$`))
  await expect(ada.getByTestId('project-title')).toHaveText('Team projects')

  // Bea's list shows it without a reload.
  await expect(bea.getByTestId('project-row').filter({ hasText: 'Team projects' })).toBeVisible()
  await bea.getByTestId('project-row').filter({ hasText: 'Team projects' }).click()
  await expect(bea.getByTestId('project-title')).toHaveText('Team projects')

  // A milestone.
  await ada.getByTestId('add-milestone').click()
  const ms = ada.getByTestId('milestone-modal')
  await ms.getByTestId('milestone-name').fill('Schema')
  await ms.getByTestId('milestone-target').fill(day(5))
  await ms.getByTestId('milestone-save').click()
  await expect(ada.getByTestId('milestone-row').filter({ hasText: 'Schema' })).toBeVisible()
  await expect(bea.getByTestId('milestone-row').filter({ hasText: 'Schema' })).toBeVisible()

  // Her Pano doc, which linking shares with the team, as the dialog says.
  await ada.getByTestId('add-link').click()
  const linkDialog = ada.getByTestId('add-link-modal')
  await linkDialog.getByTestId('link-doc').filter({ hasText: doc.title }).click()
  await expect(linkDialog.getByTestId('link-shares')).toBeVisible()
  await linkDialog.getByTestId('link-add').click()
  await expect(linkDialog).toBeHidden()
  // And a URL.
  await ada.getByTestId('add-link').click()
  await linkDialog.getByTestId('link-kind-url').click()
  await linkDialog.getByTestId('link-url').fill('https://www.w3.org/WAI/ARIA/apg/patterns/grid/')
  await linkDialog.getByTestId('link-title').fill('ARIA grid pattern')
  await linkDialog.getByTestId('link-add').click()
  await expect(linkDialog).toBeHidden()
  await expect(bea.getByTestId('project-links').getByTestId('link-row')).toHaveCount(2)
  // The doc is now the team's to read.
  expect((await ok(await bea.request.get(`${API}/teams/${team.id}/pano`), 'Bea listing the Pano')).docs.map((d) => d.id)).toContain(doc.id)

  // Her workspace.
  await ada.getByTestId('add-my-workspace').click()
  await ada.getByTestId('workspace-candidate').filter({ hasText: ws.name }).click()
  await expect(ada.getByTestId('project-workspace')).toHaveCount(1)
  await expect(bea.getByTestId('project-workspace').filter({ hasText: ws.name })).toBeVisible()

  // A property saved where it is shown reaches Bea too.
  await ada.getByTestId('project-status-menu').click()
  await ada.getByRole('option', { name: 'Ongoing' }).click()
  await expect(bea.getByTestId('project-status-menu')).toContainText('Ongoing')
  for (const b of ['project-edit', 'project-archive', 'project-delete']) expect(await tall(ada.getByTestId(b))).toBe(32)
  await shots(ada, 'project')
  await shots(bea, 'project-bea')

  // A change from a version someone has changed since is refused, never applied.
  const stale = await ada.request.patch(`${API}/teams/${team.id}/projects/${projectId}`, { data: { priority: 'low', version: created.project.version } })
  expect(stale.status()).toBe(409)

  // Bea renames it while Ada's Edit dialog is open: Ada's page reads the new
  // version live, but her form still shows the old name, so saving it is a
  // conflict, never the old name put back over Bea's.
  await ada.getByTestId('project-edit').click()
  const edit = ada.getByTestId('edit-project-modal')
  await expect(edit.getByTestId('edit-name')).toHaveValue('Team projects')
  const current = (await ok(await bea.request.get(`${API}/teams/${team.id}/projects/${projectId}`), 'Bea reading the project')).project
  await ok(await bea.request.patch(`${API}/teams/${team.id}/projects/${projectId}`, { data: { name: 'Team projects (Bea)', version: current.version } }), 'Bea renaming')
  await expect(ada.getByTestId('project-title')).toHaveText('Team projects (Bea)')
  await edit.getByTestId('edit-summary').fill('A summary from Ada')
  const refusedEdit = nextResponse(ada, 'PATCH', `/teams/${team.id}/projects/${projectId}`)
  await edit.getByTestId('edit-save').click()
  expect((await refusedEdit).status()).toBe(409)
  await expect(edit).toContainText('Changed by someone else')
  await edit.getByRole('button', { name: 'Cancel' }).click()
  await expect(ada.getByTestId('project-title')).toHaveText('Team projects (Bea)')
  const named = (await ok(await bea.request.get(`${API}/teams/${team.id}/projects/${projectId}`), 'reading it again')).project
  await ok(await bea.request.patch(`${API}/teams/${team.id}/projects/${projectId}`, { data: { name: 'Team projects', version: named.version } }), 'Bea renaming it back')
  await expect(ada.getByTestId('project-title')).toHaveText('Team projects')

  // More of the team's work, for the list: statuses, leads, dates.
  const seed = [
    { name: 'Git Sync for teams', icon: 'sync', color: 'sky', status: 'ongoing', priority: 'medium', leadUserId: beaWho.userId, targetDate: day(20) },
    { name: 'Desktop 1.0', icon: 'desktop', color: 'pink', status: 'blocked', priority: 'urgent', leadUserId: beaWho.userId, targetDate: day(-2) },
    { name: 'Native ACP v2', icon: 'exchange', color: 'red', status: 'notstarted', priority: 'low', leadUserId: adaWho.userId, targetDate: day(80) },
    { name: 'Hooks for GitLab', icon: 'bolt', color: 'blue', status: 'notstarted', priority: 'low', targetDate: day(66) },
    { name: 'Docs refresh', icon: 'book', color: 'gray', status: 'backlog' },
    { name: 'Machines page v2', icon: 'machine', color: 'purple', status: 'completed', priority: 'medium', leadUserId: adaWho.userId },
    { name: 'Old landing page', icon: 'globe', color: 'gray', status: 'archived' },
  ]
  for (const p of seed) {
    await ada.waitForTimeout(1100)
    await ok(await ada.request.post(`${API}/teams/${team.id}/projects`, { data: p }), `creating ${p.name}`)
  }

  await ada.goto(`/teams/${team.id}/projects`)
  await expect(ada.getByTestId('project-row')).toHaveCount(6)
  // Grouped by status, Active hiding the completed one; red past its target.
  await expect(ada.getByTestId('project-group-ongoing').getByTestId('project-row')).toHaveCount(2)
  await expect(ada.getByTestId('project-row').filter({ hasText: 'Desktop 1.0' }).getByTestId('project-target')).toHaveClass(/text-red-600/)
  await shots(ada, 'projects')
  // Measured, not eyeballed: the toolbar's controls 38px, the page's button
  // 32px, every row as tall as the next.
  expect(await tall(ada.getByTestId('project-filters').getByRole('radiogroup'))).toBe(38)
  expect(await tall(ada.getByTestId('project-search'))).toBe(38)
  expect(await tall(ada.getByTestId('new-project'))).toBe(32)
  const rowHeights = new Set(await Promise.all((await ada.getByTestId('project-row').all()).map(tall)))
  expect(rowHeights.size).toBe(1)
  await ada.getByTestId('projects-all').click()
  await expect(ada.getByTestId('project-row')).toHaveCount(7)
  await ada.getByTestId('projects-active').click()

  // / searches; ↓ and Enter open the row.
  await ada.locator('body').click({ position: { x: 700, y: 20 } })
  await ada.keyboard.press('/')
  await expect(ada.getByTestId('project-search')).toBeFocused()
  await ada.keyboard.type('sync')
  await expect(ada.getByTestId('project-row')).toHaveCount(1)
  await ada.keyboard.press('ArrowDown')
  await ada.keyboard.press('Enter')
  await expect(ada.getByTestId('project-title')).toHaveText('Git Sync for teams')
  await ada.goBack()

  // The eighth project was the cap: New project explains, with the number.
  await expect(ada.getByTestId('project-row').first()).toBeVisible()
  await ada.getByTestId('new-project').click()
  await expect(ada.getByTestId('project-cap')).toHaveText('This team has reached its limit of 8 projects.')
  await expect(ada.getByTestId('new-project-modal').getByTestId('project-name')).toHaveCount(0)
  await shots(ada, 'project-cap')
  await ada.getByTestId('project-cap-close').click()
  const refused = await ada.request.post(`${API}/teams/${team.id}/projects`, { data: { name: 'One too many' } })
  expect(refused.status()).toBe(429)
  expect((await refused.json()).error.message).toContain('limit of 8 projects')

  // The key, read-only in the team's settings.
  await ada.goto(`/teams/${team.id}/settings`)
  await expect(ada.getByTestId('team-issue-key-value')).toHaveText('PLT')
  await shots(ada, 'settings-key')

  // On a phone: one column, nothing pinned to the bottom.
  await ada.setViewportSize({ width: 390, height: 844 })
  await ada.goto(`/teams/${team.id}/projects`)
  await expect(ada.getByTestId('project-row').first()).toBeVisible()
  await shots(ada, 'projects-phone')
  await ada.goto(`/teams/${team.id}/projects/${projectId}`)
  await expect(ada.getByTestId('project-title')).toBeVisible()
  await shots(ada, 'project-phone')
  await ada.getByTestId('add-milestone').scrollIntoViewIfNeeded()
  await ada.screenshot({ path: test.info().outputPath('project-phone-scrolled-light.png'), animations: 'disabled' })

  // A clean-up elsewhere sends no project event of its own: Ada stopping
  // sharing her workspace still takes it off Bea's open page, with no reload.
  await expect(bea.getByTestId('project-workspace').filter({ hasText: ws.name })).toBeVisible()
  await ok(await ada.request.delete(`${API}/workspaces/${ws.id}/shares/${team.id}?version=${await versionOf(ada, team.id)}`), 'unsharing the workspace')
  await expect(bea.getByTestId('project-workspace')).toHaveCount(0)

  await adaContext.close()
  await beaContext.close()
})
