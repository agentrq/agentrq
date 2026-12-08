// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

import { test, expect } from '../lib/fixtures.js'
import { unique } from '../lib/app.js'
import { signInAs } from '../lib/users.js'

// Opening a menu in Projects never changes the page: no scrollbar appears,
// nothing moves, nothing scrolls, and the menu sits inside the window. It was
// reported on the assignee picker, whose menu ran past the right edge and
// gave the page a horizontal scrollbar. Every picker, on a window narrow
// enough to put it near the edge and on a phone, with a long member name.

const API = '/api/v1'
const LONG = 'Maximiliana Wolkenstein-Abernathy of the Northern Release Train'
const MARGIN = 8

async function ok(res, what) {
  if (!res.ok()) throw new Error(`${what} answered ${res.status()}: ${await res.text()}`)
  return res.status() === 204 ? null : res.json()
}
const versionOf = async (page, teamId) => (await ok(await page.request.get(`${API}/teams/${teamId}`), 'reading the team')).version
const theme = (page, dark) => page.evaluate((d) => {
  localStorage.setItem('theme', d ? 'dark' : 'light')
  document.documentElement.classList.toggle('dark', d)
}, dark)
const day = (offset) => new Date(Date.now() + offset * 86400000).toISOString().slice(0, 10)

// The page's size, and every pane that scrolls: how far its content runs and
// where it is scrolled to. The reported scrollbar was the page pane's, not
// the window's, so each pane counts.
const layoutOf = (page) => page.evaluate(() => {
  const d = document.documentElement
  const scrolls = (v) => v === 'auto' || v === 'scroll'
  const panes = [...document.querySelectorAll('*')].filter((el) => {
    const st = getComputedStyle(el)
    return el.closest('[role=listbox]') === null && (scrolls(st.overflowX) || scrolls(st.overflowY))
  }).map((el) => `${el.tagName}.${String(el.className).slice(0, 60)} ${el.scrollWidth}x${el.scrollHeight} in ${el.clientWidth}x${el.clientHeight} at ${el.scrollLeft},${el.scrollTop}`)
  return { scrollWidth: d.scrollWidth, scrollHeight: d.scrollHeight, clientWidth: d.clientWidth, x: window.scrollX, y: window.scrollY, panes }
})

// Opens the picker, checks the page did not change and the menu is inside
// the window, and closes it with Escape, focus back on the trigger.
async function opensInPlace(page, trigger, menu, what) {
  await trigger.scrollIntoViewIfNeeded()
  const before = await layoutOf(page)
  const box = await trigger.boundingBox()
  await trigger.click()
  await expect(menu, what).toBeVisible()
  const after = await layoutOf(page)
  expect(after, `${what}: the page stays as it was`).toEqual(before)
  expect(after.scrollWidth, `${what}: no horizontal scrollbar`).toBeLessThanOrEqual(after.clientWidth)
  expect(await trigger.boundingBox(), `${what}: the trigger stays put`).toEqual(box)
  const view = page.viewportSize()
  const m = await menu.boundingBox()
  expect(m.x, `${what}: inside the left edge`).toBeGreaterThanOrEqual(MARGIN - 0.5)
  expect(m.x + m.width, `${what}: inside the right edge`).toBeLessThanOrEqual(view.width - MARGIN + 0.5)
  expect(m.y, `${what}: inside the top`).toBeGreaterThanOrEqual(MARGIN - 0.5)
  expect(m.y + m.height, `${what}: inside the bottom`).toBeLessThanOrEqual(view.height - MARGIN + 0.5)
  return async () => {
    await page.keyboard.press('Escape')
    await expect(menu).toBeHidden()
    await expect(trigger).toBeFocused()
  }
}

test('a menu in Projects stays inside the window and never changes the page', async ({ browser }) => {
  test.setTimeout(180_000)
  const context = await browser.newContext({ viewport: { width: 1160, height: 760 } })
  const longContext = await browser.newContext()
  const page = await context.newPage()
  const ada = await signInAs(context, { email: `${unique('ada')}@qa.agentrq.local`, name: 'Ada' })
  const max = await signInAs(longContext, { email: `${unique('max')}@qa.agentrq.local`, name: LONG })
  const maxPage = await longContext.newPage()

  const team = await ok(await page.request.post(`${API}/teams`, { data: { name: 'Platform' } }), 'creating the team')
  const sent = await ok(await page.request.post(`${API}/teams/${team.id}/invitations`, { data: { email: max.email, version: await versionOf(page, team.id) } }), 'inviting')
  await ok(await maxPage.request.post(`${API}/invitations/accept`, { data: { token: sent.link.split('#')[1] } }), 'accepting')
  const created = await ok(await page.request.post(`${API}/teams/${team.id}/projects`, {
    data: { name: 'Menus', status: 'ongoing', priority: 'high', leadUserId: max.userId, targetDate: day(30), issueKey: 'MNU', teamVersion: await versionOf(page, team.id) },
  }), 'creating the project')
  const projectId = created.project.id
  await ok(await page.request.post(`${API}/teams/${team.id}/projects/${projectId}/milestones`, { data: { name: 'Pages', targetDate: day(10) } }), 'adding a milestone')
  await ok(await page.request.post(`${API}/teams/${team.id}/issues`, { data: { projectId, title: 'Menus stay inside the window', status: 'notstarted', priority: 'medium', assigneeUserId: max.userId } }), 'filing the issue')
  expect(ada.userId).toBeTruthy()

  const options = page.getByTestId('property-options')
  // 1160px: the issue's properties in their column by the right edge, as reported.
  for (const [width, height] of [[1160, 760], [390, 844]]) {
    await page.setViewportSize({ width, height })

    // The issue's properties: in a column by the right edge, or under the title.
    await page.goto(`/teams/${team.id}/issues/MNU-1`)
    await expect(page.getByTestId('issue-assignee')).toContainText(LONG.slice(0, 10))
    for (const id of ['issue-assignee', 'issue-status', 'issue-priority', 'issue-milestone']) {
      const close = await opensInPlace(page, page.getByTestId(id), options, `${id} at ${width}px`)
      if (id === 'issue-assignee') {
        // The long name is cut short in the menu, and named whole on hover.
        const label = options.getByRole('option', { name: LONG }).getByTestId('property-option-label')
        expect(await label.evaluate((el) => el.scrollWidth > el.clientWidth)).toBe(true)
        await label.hover()
        await expect(label).toHaveAttribute('title', LONG)
        await page.screenshot({ path: test.info().outputPath(`assignee-${width}-light.png`) })
        await theme(page, true)
        await page.waitForTimeout(400)
        await page.screenshot({ path: test.info().outputPath(`assignee-${width}-dark.png`) })
        await theme(page, false)
      }
      await close()
    }

    // The project's facts, and the issues toolbar's filters.
    await page.goto(`/teams/${team.id}/projects/${projectId}?tab=issues`)
    for (const id of ['project-status-menu', 'project-priority-menu', 'project-lead-menu']) {
      const close = await opensInPlace(page, page.getByTestId(id), options, `${id} at ${width}px`)
      await close()
    }
    for (const id of ['filter-who', 'filter-priority', 'filter-milestone']) {
      const close = await opensInPlace(page, page.getByTestId(id), page.getByTestId(`${id}-menu`), `${id} at ${width}px`)
      await close()
    }

    // A dialog's fields: New issue's assignee.
    await page.getByTestId('new-issue').click()
    const dialog = page.getByTestId('new-issue-modal')
    await expect(dialog).toBeVisible()
    const field = dialog.getByTestId('issue-assignee')
    await field.click()
    await expect(options).toBeVisible()
    const m = await options.boundingBox()
    expect(m.x + m.width, `new issue assignee at ${width}px`).toBeLessThanOrEqual(width - MARGIN + 0.5)
    await options.getByRole('option', { name: LONG }).click()
    await expect(options).toBeHidden()
    await expect(dialog, 'picking a choice keeps the dialog open').toBeVisible()
    await expect(field).toContainText(LONG.slice(0, 10))
    await page.keyboard.press('Escape')
    await expect(dialog).toBeHidden()
  }
})
