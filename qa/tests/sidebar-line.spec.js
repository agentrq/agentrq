// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

import { test, expect } from '../lib/fixtures.js'
import { createTask, openSidebar, signIn, unique, watchTraffic } from '../lib/app.js'

// The arrow that folds the sidebar and a task's back arrow stand on one line,
// with the logo, the name and the task's title. Each is placed by paddings of
// its own, so a change to either side moves it off the line unnoticed.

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
    await page.close()
  })
}

test('the phone\'s drawer keeps its own padding', async ({ page }) => {
  await page.setViewportSize({ width: 390, height: 844 })
  await page.goto('/tasks/active')
  await page.getByRole('button', { name: 'Menu' }).click()
  await expect(logo(page)).toBeVisible()
  // 16px of padding, 4px around the logo and half of its 32px.
  await expect.poll(() => centre(logo(page))).toBe(36)
})
