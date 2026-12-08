// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

import { test, expect } from '../lib/fixtures.js'
import { createWorkspace, nextResponse, unique } from '../lib/app.js'
import { signInAs } from '../lib/users.js'

// "Blocked by" between a team's issues, walked by two members: Ada marks
// PLT-7 blocked by PLT-3 from its page, and Bea, on the project's list and
// board, sees the blocked mark arrive with no reload. The reverse, PLT-3
// blocked by PLT-7, is refused on the page and over REST, naming the path.
// Work on it warns of what PLT-7 waits on. Ada completes PLT-3, and the mark
// leaves Bea's board as it happens; the filter menu's Blocked and Not blocked
// narrow the list.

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
async function shots(page, name, loc = null) {
  for (const b of await page.getByRole('button', { name: 'Dismiss' }).all()) await b.click().catch(() => {})
  await page.waitForTimeout(500)
  const target = loc || page
  await target.screenshot({ path: test.info().outputPath(`${name}-light.png`), animations: 'disabled' })
  await theme(page, true)
  await page.waitForTimeout(250)
  await target.screenshot({ path: test.info().outputPath(`${name}-dark.png`), animations: 'disabled' })
  await theme(page, false)
}
// Issue creation is limited per account: wait out a 429 and try again.
async function file(page, teamId, data) {
  for (let i = 0; i < 20; i += 1) {
    const res = await page.request.post(`${API}/teams/${teamId}/issues`, { data })
    if (res.status() !== 429) return (await ok(res, `creating ${data.title}`)).issue
    await page.waitForTimeout(6000)
  }
  throw new Error(`creating ${data.title} kept answering 429`)
}
const row = (page, ident) => page.getByTestId('issue-row').filter({ hasText: new RegExp(`${ident}(?!\\d)`) })
const card = (page, ident) => page.getByTestId('board-card').filter({ hasText: new RegExp(`${ident}(?!\\d)`) })

test('one member marks an issue blocked by another, the other sees it live, a loop is refused naming its path, and completing the blocker clears it', async ({ browser }) => {
  test.setTimeout(300_000)
  const adaContext = await browser.newContext({ viewport: { width: 1400, height: 900 } })
  const beaContext = await browser.newContext({ viewport: { width: 1400, height: 900 } })
  const ada = await adaContext.newPage()
  const bea = await beaContext.newPage()
  await signInAs(adaContext, { email: `${unique('ada')}@qa.agentrq.local`, name: 'Ada' })
  const beaWho = await signInAs(beaContext, { email: `${unique('bea')}@qa.agentrq.local`, name: 'Bea' })

  const team = await ok(await ada.request.post(`${API}/teams`, { data: { name: 'Platform' } }), 'creating the team')
  const sent = await ok(await ada.request.post(`${API}/teams/${team.id}/invitations`, { data: { email: beaWho.email, version: await versionOf(ada, team.id) } }), 'inviting Bea')
  await ok(await bea.request.post(`${API}/invitations/accept`, { data: { token: sent.link.split('#')[1] } }), 'Bea accepting')
  const ws = await createWorkspace(ada, unique('agentrq-code'))
  await ok(await ada.request.put(`${API}/workspaces/${ws.id}/shares/${team.id}`, { data: { version: await versionOf(ada, team.id) } }), 'sharing the workspace')
  const created = await ok(await ada.request.post(`${API}/teams/${team.id}/projects`, {
    data: { name: 'Team projects', status: 'ongoing', priority: 'high', issueKey: 'PLT', teamVersion: await versionOf(ada, team.id) },
  }), 'creating the project')
  const projectId = created.project.id

  const seed = [
    { title: 'REST: issue search and filters', status: 'completed', priority: 'high' },
    { title: 'Issue status follows its tasks', status: 'ongoing', priority: 'urgent' },
    { title: 'Schema for issue blockers', status: 'ongoing', priority: 'high' },
    { title: 'Projects in the command palette', status: 'notstarted', priority: 'low' },
    { title: 'Hold-the-lock tests for the lock order', status: 'notstarted', priority: 'medium' },
    { title: 'MCP tools: blockers', status: 'backlog', priority: 'medium' },
    { title: 'Blocked by on the issue page', status: 'notstarted', priority: 'high' },
  ]
  const issues = []
  for (const i of seed) issues.push(await file(ada, team.id, { projectId, ...i }))
  expect(issues.map((i) => i.identifier)).toEqual(['PLT-1', 'PLT-2', 'PLT-3', 'PLT-4', 'PLT-5', 'PLT-6', 'PLT-7'])
  const [, , plt3, , , plt6, plt7] = issues

  // Bea watches the list: nothing is blocked yet, and every row keeps the
  // mark's slot, so the title column is where it will stay.
  await bea.goto(`/teams/${team.id}/projects/${projectId}?tab=issues`)
  await bea.getByTestId('view-list').click()
  await expect(row(bea, 'PLT-7')).toBeVisible()
  await expect(bea.getByTestId('blocked-mark')).toHaveCount(0)
  const titleBefore = await row(bea, 'PLT-7').getByTestId('issue-title').boundingBox()

  // Ada opens PLT-7 and adds PLT-3 by its identifier, with the keys.
  await ada.goto(`/teams/${team.id}/issues/PLT-7`)
  await expect(ada.getByTestId('issue-heading')).toHaveText('Blocked by on the issue page')
  await expect(ada.getByTestId('issue-waiting')).toHaveCount(0)
  const blockedBy = ada.getByTestId('issue-blockedBy')
  await blockedBy.getByTestId('add-blockedBy').click()
  const search = blockedBy.getByTestId('property-search')
  await expect(search).toBeFocused()
  await expect(search).toHaveAttribute('placeholder', 'Title or PLT-12')
  // The issue itself is never offered.
  await expect(blockedBy.getByTestId('property-option').filter({ hasText: 'PLT-7' })).toHaveCount(0)
  // Typed and entered at once, before the search for it answers: the
  // issue typed is the one added, never the first of the opening list.
  await expect(blockedBy.getByTestId('property-option').first()).toBeVisible()
  const adding = nextResponse(ada, 'POST', `/teams/${team.id}/issues/${plt7.id}/blockers`)
  await search.pressSequentially('PLT-3')
  await search.press('Enter')
  expect((await adding).status()).toBe(201)
  await expect(blockedBy.getByTestId('add-blockedBy')).toBeFocused()
  await expect(blockedBy.getByTestId('blocker-row')).toHaveCount(1)
  await expect(blockedBy.getByTestId('blocker-row')).toContainText('PLT-3')
  await expect(ada.getByTestId('issue-waiting')).toHaveText('Waiting on PLT-3')
  await expect(ada.getByTestId('history-row').filter({ hasText: 'Ada marked it blocked by PLT-3' })).toHaveCount(1)

  // A second blocker, by title: the line counts the rest.
  await blockedBy.getByTestId('add-blockedBy').click()
  await search.fill('MCP tools')
  await expect(blockedBy.getByTestId('property-option')).toHaveCount(1)
  await search.press('Enter')
  await expect(blockedBy.getByTestId('blocker-row')).toHaveCount(2)
  await expect(ada.getByTestId('issue-waiting')).toHaveText('Waiting on PLT-3 and 1 more')
  await ada.getByTestId('issue-waiting-more').click()
  await expect(blockedBy.getByTestId('blocker-row').first()).toBeFocused()
  await shots(ada, 'blk-issue')
  await shots(ada, 'blk-props', ada.getByTestId('issue-props'))

  // Bea sees the mark arrive on PLT-7's row with no reload, and nothing moves.
  const mark = row(bea, 'PLT-7').getByTestId('blocked-mark')
  await expect(mark).toBeVisible()
  await expect(mark).toHaveAttribute('aria-label', 'Blocked by PLT-3, PLT-6')
  const titleAfter = await row(bea, 'PLT-7').getByTestId('issue-title').boundingBox()
  expect(titleAfter.x).toBe(titleBefore.x)
  await mark.hover()
  // The tip, the only text on the page that says it (the mark's is a label).
  await expect(bea.getByText('Blocked by PLT-3, PLT-6', { exact: true })).toBeVisible()
  await shots(bea, 'blk-list')

  // The filter menu narrows to it, and away from it.
  await bea.getByTestId('filter-priority').click()
  await bea.getByRole('option', { name: 'Blocked', exact: true }).click()
  await expect(bea.getByTestId('issue-row')).toHaveCount(1)
  await expect(bea.getByTestId('filter-priority')).toContainText('Blocked')
  await bea.getByTestId('filter-priority').click()
  await bea.getByRole('option', { name: 'Not blocked' }).click()
  await expect(row(bea, 'PLT-7')).toHaveCount(0)
  await expect(row(bea, 'PLT-3')).toBeVisible()
  await bea.getByTestId('filter-priority').click()
  await bea.getByRole('option', { name: 'Not blocked' }).click()
  await expect(row(bea, 'PLT-7')).toBeVisible()

  // And on her board.
  await bea.getByTestId('view-board').click()
  await expect(card(bea, 'PLT-7').getByTestId('blocked-mark')).toBeVisible()
  await shots(bea, 'blk-board')

  // On PLT-3's page, Blocks lists PLT-7; PLT-3 blocked by PLT-7 would close
  // a loop, and is refused under the picker, naming its path.
  await ada.goto(`/teams/${team.id}/issues/PLT-3`)
  await expect(ada.getByTestId('issue-blocks').getByTestId('blocker-row')).toContainText('PLT-7')
  await expect(ada.getByTestId('history-row').filter({ hasText: 'Ada marked it as blocking PLT-7' })).toHaveCount(1)
  const own = ada.getByTestId('issue-blockedBy')
  await own.getByTestId('add-blockedBy').click()
  await own.getByTestId('property-search').fill('PLT-7')
  await expect(own.getByTestId('property-option')).toHaveCount(1)
  const refused = nextResponse(ada, 'POST', `/teams/${team.id}/issues/${plt3.id}/blockers`)
  await own.getByTestId('property-search').press('Enter')
  expect((await refused).status()).toBe(422)
  const refusal = own.getByTestId('blocker-refusal')
  await expect(refusal).toBeVisible()
  await expect(refusal).toContainText('PLT-7')
  await expect(refusal).toContainText('PLT-3')
  await expect(refusal.getByTestId('blocker-path').getByRole('link')).toHaveCount(2)
  await expect(own.getByTestId('blocker-row')).toHaveCount(0)
  await shots(ada, 'blk-cycle', ada.getByTestId('issue-props'))

  // Over REST too, with the path.
  const reverse = await ada.request.post(`${API}/teams/${team.id}/issues/${plt3.id}/blockers`, { data: { blockerId: 'PLT-7' } })
  expect(reverse.status()).toBe(422)
  const body = await reverse.json()
  expect(body.error.code).toBe('cycle')
  expect(body.error.path).toContain('PLT-7')
  // Itself, too.
  expect((await ada.request.post(`${API}/teams/${team.id}/issues/${plt3.id}/blockers`, { data: { blockerId: plt3.id } })).status()).toBe(422)

  // Work on it says what PLT-7 waits on, and still starts.
  await ada.goto(`/teams/${team.id}/issues/PLT-7`)
  await ada.getByTestId('issue-header').getByTestId('work-open').click()
  const work = ada.getByTestId('work-modal')
  await expect(work.getByTestId('work-waits')).toHaveText('Waits on PLT-3 (Ongoing) and PLT-6 (Backlog). You can still start.')
  await expect(work.getByTestId('work-submit')).toBeEnabled()
  await shots(ada, 'blk-work')
  await work.getByRole('button', { name: 'Cancel' }).click()

  // PLT-6 removed with its labelled button; then PLT-3 completed: the mark
  // leaves Bea's board as it happens, and PLT-7's line goes with it.
  // With the keys: the focus stays in the list, on the row left.
  await ada.getByRole('button', { name: 'Remove PLT-6 from blocked by' }).focus()
  await ada.keyboard.press('Enter')
  await expect(ada.getByTestId('issue-blockedBy').getByTestId('blocker-row')).toHaveCount(1)
  await expect(ada.getByTestId('issue-blockedBy').getByTestId('blocker-row')).toBeFocused()
  await expect(card(bea, 'PLT-7').getByTestId('blocked-mark')).toHaveAttribute('aria-label', 'Blocked by PLT-3')
  await ok(await ada.request.patch(`${API}/teams/${team.id}/issues/${plt3.id}`, { data: { status: 'completed', version: (await ok(await ada.request.get(`${API}/teams/${team.id}/issues/${plt3.id}`), 'reading PLT-3')).issue.version } }), 'completing PLT-3')
  await expect(card(bea, 'PLT-7').getByTestId('blocked-mark')).toHaveCount(0)
  await expect(ada.getByTestId('issue-waiting')).toHaveCount(0)
  // Resolved, it stays listed, muted.
  await expect(ada.getByTestId('issue-blockedBy').getByTestId('blocker-row')).not.toHaveAttribute('data-open', 'true')
  await shots(ada, 'blk-resolved', ada.getByTestId('issue-props'))

  // On a phone, with touch: the properties fold under the title, the
  // blockers with them, and each row's remove button is always shown.
  await ok(await ada.request.post(`${API}/teams/${team.id}/issues/${plt7.id}/blockers`, { data: { blockerId: plt6.id } }), 'blocking PLT-7 on PLT-6 again')
  const phone = { viewport: { width: 390, height: 844 }, isMobile: true, hasTouch: true, deviceScaleFactor: 2 }
  const adaPhoneContext = await browser.newContext({ ...phone, storageState: await adaContext.storageState() })
  const adaPhone = await adaPhoneContext.newPage()
  await adaPhone.goto(`/teams/${team.id}/issues/PLT-7`)
  await expect(adaPhone.getByTestId('issue-waiting')).toHaveText('Waiting on PLT-6')
  await expect(adaPhone.getByRole('button', { name: 'Remove PLT-6 from blocked by' })).toBeVisible()
  await shots(adaPhone, 'blk-issue-phone')
  const beaPhoneContext = await browser.newContext({ ...phone, storageState: await beaContext.storageState() })
  const beaPhone = await beaPhoneContext.newPage()
  await beaPhone.goto(`/teams/${team.id}/projects/${projectId}?tab=issues`)
  await beaPhone.getByTestId('view-list').click()
  await expect(row(beaPhone, 'PLT-7').getByTestId('blocked-mark')).toBeVisible()
  await shots(beaPhone, 'blk-list-phone')
  await beaPhone.getByTestId('view-board').click()
  await expect(card(beaPhone, 'PLT-7').getByTestId('blocked-mark')).toBeVisible()
  await shots(beaPhone, 'blk-board-phone')
  await adaPhoneContext.close()
  await beaPhoneContext.close()

  await adaContext.close()
  await beaContext.close()
})
