// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

import { test, expect } from '../lib/fixtures.js'
import { clientAddress, createTask, forkWorkspace, openSidebar, signIn, unique, watchTraffic } from '../lib/app.js'
import { rootToken } from '../lib/settings.js'

// The arrow that folds the sidebar, the logo and the name stand on one line with
// the title row of every page: its title, status dot, way back and buttons. Each
// is placed by paddings of its own, so a change to either side moves it off the
// line unnoticed.

// Moves inside the app, as a click on a link does.
const switchTo = (page, path) => page.evaluate((to) => document.querySelector('#app').__vue_app__.config.globalProperties.$router.push(to), path)

// Draws the window as the macOS desktop app does, its title bar in the page.
const asMacDesktop = (page) => page.evaluate(() => {
  Object.assign(document.querySelector('#app').__vue_app__.config.globalProperties.$pinia.state.value.platform, { platform: 'desktop', os: 'darwin' })
})

const sidebar = (page) => page.locator('#app > nav')
const logo = (page) => sidebar(page).locator('svg').first()
const name = (page) => sidebar(page).getByText('AgentRQ', { exact: true })
const foldArrow = (page) => sidebar(page).getByTitle('Collapse sidebar').locator('svg')
const backArrow = (page) => page.getByTestId('task-back').locator('svg')
const title = (page) => page.getByTestId('task-title')

// To a hundredth of a pixel: the arrow turns as the sidebar folds, and a turning
// box is measured a millionth off.
async function centre(locator) {
  const box = await locator.boundingBox()
  return Math.round((box.y + box.height / 2) * 100) / 100
}

// Polled: the sidebar takes a moment to fold and unfold.
async function expectLevel(page, parts) {
  for (const [what, part] of Object.entries(parts)) {
    await expect.poll(async () => Math.abs(await centre(part) - await centre(backArrow(page))), { message: `${what}, px off the back arrow's line` }).toBeLessThanOrEqual(0.5)
  }
}

const expectOneLine = (page) => expectLevel(page, { 'the fold arrow': foldArrow(page), 'the logo': logo(page), 'the name': name(page), 'the task title': title(page) })

const ok = async (res, what) => {
  expect(res.ok(), `${what} answered ${res.status()}`).toBe(true)
  return res.json()
}

// What the pages show, made once for the whole file: a user may create only so
// many workspaces a minute, and a fork counts as one.
let seeded
async function seed(page, workspace) {
  return seeded ??= await (async () => {
    const post = async (path, data) => ok(await page.request.post(`/api/v1${path}`, { data }), `creating ${path}`)
    const name = `line_${Date.now().toString(36)}`
    const { event } = await post('/events', { name, payloadGuidelines: 'What the reader needs' })
    const { workflow } = await post('/workflows', { name, description: 'From a report to a fix', startEventId: event.id })
    const note = await post('/pano', { title: unique('A note to line up'), markdown: '- [ ] one' })
    const task = await createTask(page, workspace.id, unique('a task to line up'))
    const scheduled = await createTask(page, workspace.id, unique('a schedule to line up'), 'cron', { cronSchedule: '0 9 * * *' })
    const fork = await forkWorkspace(page, workspace.id, 'lined-up')
    return { event, workflow, note: note.doc ?? note, task, scheduled, fork }
  })()
}

// A machine, its terminal and a hook take a daemon and a compiled hook to make;
// only how their pages are laid out is looked at here.
async function standIns(page, workspace) {
  const machine = { id: 'm1', name: 'build-box', os: 'linux', arch: 'arm64', version: '9.9.9', online: true }
  const session = { id: 's1', machineId: 'm1', machineName: 'build-box', workspaceId: workspace.id, workspaceName: workspace.name, kind: 'claude', status: 'running' }
  const hook = { id: 'r1', hookId: 'h1', hookName: 'github', hookAvailable: true, name: 'Our repository', enabled: true, url: 'https://example.test/hooks/r1', inputs: {}, routes: {} }
  const answers = { 'machines/m1': { machine }, 'machines/m1/sessions': { sessions: [session] }, 'sessions/s1': { session }, 'hooks/registrations/r1': hook, 'hooks/registrations/r1/deliveries': { deliveries: [] } }
  for (const [path, json] of Object.entries(answers)) await page.route((url) => url.pathname === `/api/v1/${path}`, (route) => route.fulfill({ json }))
}

// Every page with a title row: where it is, how many parts that row has at the
// least, title included, and the title where it is no h1.
function titledPages(workspace, { event, workflow, note, task, scheduled, fork }) {
  const own = `/workspaces/${workspace.id}`
  const crumb = 'header span.truncate'
  return [
    [own, 2], [`/workspaces/${fork.id}`, 2], [`${own}/board`, 2], [`${own}/analytics`, 2], [`${own}/settings`, 2],
    [`${own}/tasks/${task.id}`, 3], [`${own}/tasks/${scheduled.id}/instances`, 2],
    ['/tasks/active', 2], ['/tasks/pending', 2], ['/tasks/scheduled', 2], ['/tasks/completed', 2], ['/tasks/paused', 1], ['/kanban', 2],
    ['/analytics', 1], ['/events', 2], [`/events/${event.id}`, 3], ['/events/hooks', 2], ['/events/hooks/new', 2], ['/events/hooks/r1', 2],
    ['/workflows', 2], [`/workflows/${workflow.id}`, 3], ['/machines', 2], ['/machines/m1', 2], ['/sessions/s1', 4],
    ['/pano', 1], [`/pano/${note.id}`, 3, 'a[href="/pano"]'], ['/pano/new', 1, 'a[href="/pano"]'],
    ['/settings', 1], ['/workspaces/new', 2, crumb], [`${own}/tasks/new`, 3, crumb], [`${own}/tasks/${task.id}/edit`, 3, crumb],
    // A chat beside the page: two titles, and a page as narrow as a phone's.
    [`${own}/board/chat/${task.id}`, 5], [`/pano/chat/${workspace.id}/${task.id}`, 4],
  ]
}

// The tabs of these two make way for the name, where it was cut off.
test('a workflow\'s and an event\'s name are whole on the narrowest window with a sidebar', async ({ page, workspace }) => {
  const { event, workflow } = await seed(page, workspace)
  await page.setViewportSize({ width: 768, height: 900 })
  for (const [path, name] of [[`/workflows/${workflow.id}`, workflow.name], [`/events/${event.id}`, event.name]]) {
    await page.goto(path)
    await openSidebar(page)
    const title = page.locator('#app > main h1').filter({ hasText: name })
    await expect(title).toBeVisible()
    expect(await title.evaluate((el) => el.scrollWidth - el.clientWidth), `what is cut off ${name}`).toBeLessThanOrEqual(0)
  }
})

// What of the title row is off the line of the sidebar's arrow, and how many
// parts are on it. A part is of that row when the line crosses it; the title
// counts wherever it is.
const titleRow = (page, titles, arrow) => page.evaluate(({ titles, arrow }) => {
  const centre = (el) => { const box = el.getBoundingClientRect(); return box.top + box.height / 2 }
  const line = centre(document.querySelector(arrow))
  const off = []
  let on = 0
  for (const column of document.querySelectorAll('#app > [data-pano-chat], #app > main, [data-test="admin-surface"]')) {
    // The page makes way for a chat beside it on a narrow window.
    if (!column.getClientRects().length) continue
    const title = [...column.querySelectorAll(titles)].find((el) => el.getClientRects().length)
    if (!title) {
      // A board too narrow beside its chat shows no header at all.
      const header = column.querySelector('[data-test="workspace-header"]')
      if (header && !header.getClientRects().length) continue
      return { off: ['no title yet'], on }
    }
    const parts = column.querySelectorAll('button, label, a:not(h1 a, p a), p:has(> a), [data-test="workspace-status-dot"]')
    for (const el of new Set([title, ...parts])) {
      const box = el.getBoundingClientRect()
      if (el !== title && (!box.height || box.height > 48 || box.top > line || box.bottom < line)) continue
      if (el === title && box.width < 40) off.push('the title has no room')
      const px = Math.round((centre(el) - line) * 100) / 100
      if (Math.abs(px) <= 0.5) on++
      else off.push(`${el.dataset.test || el.title || el.textContent.trim()}: ${px}px`)
    }
  }
  return { off, on }
}, { titles, arrow })

// Polled: a page draws its title row once it has loaded.
async function expectTitleRow(page, [path, parts, titles = 'h1'], where = '', arrow = '#app > nav [title="Collapse sidebar"] svg') {
  await expect(async () => {
    const { off, on } = await titleRow(page, titles, arrow)
    expect(off, `off the line on ${path} ${where}`).toEqual([])
    expect(on, `parts of the title row on ${path} ${where}`).toBeGreaterThanOrEqual(parts)
  }).toPass({ timeout: 15_000, intervals: [50, 100, 250] })
}

// Every page in turn. The address changes once a page's code is there, and what
// the last page drew goes with it.
async function expectEveryTitleRow(page, pages, where) {
  for (const spec of pages) {
    await switchTo(page, spec[0])
    await expect(page).toHaveURL((url) => url.pathname === spec[0])
    await expectTitleRow(page, spec, where)
  }
}

test('the sidebar\'s arrow and a task\'s back arrow are on one line', async ({ page, workspace }) => {
  const traffic = watchTraffic(page)
  const task = await createTask(page, workspace.id, unique('a task to line up'))
  await page.goto(`/workspaces/${workspace.id}/tasks/${task.id}`)
  // From the width where the sidebar stands beside the page.
  for (const width of [768, 1400]) {
    await page.setViewportSize({ width, height: 900 })
    await openSidebar(page)
    await expectOneLine(page)
  }

  // Folded, the arrow has a row of its own, and the logo keeps the line.
  await sidebar(page).getByTitle('Collapse sidebar').click()
  await expectLevel(page, { 'the folded sidebar\'s logo': logo(page) })
  await openSidebar(page)

  // The sidebar stays where it is on every other page.
  const there = await centre(foldArrow(page))
  for (const path of ['/tasks/active', `/workspaces/${workspace.id}`, '/settings']) {
    await switchTo(page, path)
    await expect(page.locator('#app > main h1').first()).toBeVisible()
    expect(await centre(foldArrow(page)), `the fold arrow on ${path}`).toBe(there)
  }
  traffic.expectClean()
})

for (const width of [768, 1400]) {
  test(`every page's title row is on that line, ${width}px wide`, async ({ page, workspace }) => {
    const pages = titledPages(workspace, await seed(page, workspace))
    await standIns(page, workspace)
    await page.setViewportSize({ width, height: 900 })
    await page.goto('/tasks/active')
    await openSidebar(page)
    await expectEveryTitleRow(page, pages)
  })
}

test('so is an admin page\'s', async ({ page }) => {
  await page.goto('/admin/login')
  const res = await page.request.post('/auth/admin/login', { headers: { 'X-Real-IP': clientAddress() }, data: { rootToken } })
  expect(res.status(), 'admin sign-in').toBe(200)
  for (const path of ['/admin/config', '/admin/admins', '/admin/maintenance', '/admin/hooks']) {
    await page.goto(path)
    await page.getByTestId('admin-collapse').click()
    await expectTitleRow(page, [path, 1], '', '[data-test="admin-collapse"] svg')
  }
})

test('they are on one line on the macOS desktop, and nothing moves with the tabs', async ({ page, workspace }) => {
  const task = await createTask(page, workspace.id, unique('a task to line up'))
  const card = page.locator('#app > main > div').first()
  await page.goto(`/workspaces/${workspace.id}/tasks/${task.id}`)
  await openSidebar(page)
  await asMacDesktop(page)
  const tabs = page.locator('[data-workspace-tabs]')
  await expect(tabs).toBeVisible()
  await expectOneLine(page)
  const withTabs = { card: (await card.boundingBox()).y, arrow: await centre(foldArrow(page)) }

  await switchTo(page, '/tasks/active')
  await expect(tabs).toHaveCount(0)
  expect({ card: (await card.boundingBox()).y, arrow: await centre(foldArrow(page)) }, 'without tabs').toEqual(withTabs)

  // The side panel's card starts level with the page's.
  await page.locator('[data-side-panel-toggle]').first().click()
  await expect.poll(async () => (await page.locator('aside > div').last().boundingBox())?.y, { message: 'the top of the side panel' }).toBe(withTabs.card)
})

for (const zoom of [0.8, 1.25, 1.5]) {
  test(`they are on one line with the page zoomed to ${zoom * 100}%`, async ({ browser, workspace }) => {
    // What a browser's zoom does to a page: fewer, larger pixels to lay out in.
    const page = await browser.newPage({ deviceScaleFactor: zoom, viewport: { width: Math.round(1400 / zoom), height: Math.round(900 / zoom) } })
    await signIn(page)
    const task = await createTask(page, workspace.id, unique('a task to line up'))
    await page.goto(`/workspaces/${workspace.id}/tasks/${task.id}`)
    await openSidebar(page)
    await expectOneLine(page)
    const pages = titledPages(workspace, await seed(page, workspace))
    await standIns(page, workspace)
    await expectEveryTitleRow(page, pages, `at ${zoom * 100}%`)
    await page.close()
  })
}

test('the phone\'s drawer keeps its own padding', async ({ page }) => {
  await page.setViewportSize({ width: 390, height: 844 })
  await page.goto('/tasks/active')
  // Not before the page is there: its arrival closes the drawer.
  await expect(page.getByRole('heading', { name: 'Active Tasks' })).toBeVisible()
  await page.getByRole('button', { name: 'Menu' }).click()
  await expect(logo(page)).toBeVisible()
  // 16px of padding, 4px around the logo and half of its 32px.
  await expect.poll(() => centre(logo(page))).toBe(36)
})

// None of the above is for a phone, whose title row has no sidebar beside it.
test('a phone\'s title rows stay where they were', async ({ page, workspace }) => {
  const { event, note, task } = await seed(page, workspace)
  await standIns(page, workspace)
  await page.setViewportSize({ width: 390, height: 844 })
  await page.goto('/tasks/active')
  const tops = {
    '/tasks/active': ['h1', 24],
    [`/workspaces/${workspace.id}`]: ['h1', 24],
    [`/workspaces/${workspace.id}/tasks/${task.id}`]: ['h1', 22.75],
    [`/events/${event.id}`]: ['h1', 24.25],
    '/events/hooks/new': ['h1', 40.5],
    '/machines/m1': ['h1', 40.5],
    '/sessions/s1': ['h1', 40.5],
    [`/pano/${note.id}`]: ['a[href="/pano"]', 34.5],
    '/settings': ['h1', 24],
  }
  for (const [path, [titles, top]] of Object.entries(tops)) {
    await switchTo(page, path)
    await expect.poll(async () => (await page.locator(`#app > main ${titles}`).filter({ visible: true }).first().boundingBox({ timeout: 1000 }).catch(() => null))?.y, { message: `the title's top on ${path}` }).toBe(top)
  }
})
