// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

import { test, expect } from '../lib/fixtures.js'
import { signInAs } from '../lib/users.js'
import { unique } from '../lib/app.js'

// A project's and an issue's Edit, Archive and Delete stay out of the way
// until wanted: hidden while the pointer is elsewhere, shown while it is over
// the header or focus is inside it, and always shown on a touch screen, which
// cannot hover. They fade in place, so the title never moves.

const API = '/api/v1'

async function ok(res, what) {
  if (!res.ok()) throw new Error(`${what} answered ${res.status()}: ${await res.text()}`)
  return res.status() === 204 ? null : res.json()
}

const versionOf = async (page, teamId) => (await ok(await page.request.get(`${API}/teams/${teamId}`), 'reading the team')).version
const opacity = (loc) => loc.evaluate((el) => getComputedStyle(el).opacity)
const box = async (loc) => {
  const b = await loc.boundingBox()
  return { x: Math.round(b.x), y: Math.round(b.y), width: Math.round(b.width), height: Math.round(b.height) }
}
const theme = (page, dark) => page.evaluate((d) => {
  localStorage.setItem('theme', d ? 'dark' : 'light')
  document.documentElement.classList.toggle('dark', d)
}, dark)
const shot = async (page, loc, name) => {
  await page.waitForTimeout(250)
  await loc.screenshot({ path: test.info().outputPath(`${name}.png`) })
}

// A team with a project and one issue in it.
async function seed(page, title = 'Title actions show on hover') {
  const team = await ok(await page.request.post(`${API}/teams`, { data: { name: 'Platform' } }), 'creating the team')
  const created = await ok(await page.request.post(`${API}/teams/${team.id}/projects`, {
    data: { name: 'Team projects', status: 'ongoing', priority: 'high', issueKey: 'PLT', teamVersion: await versionOf(page, team.id) },
  }), 'creating the project')
  await ok(await page.request.post(`${API}/teams/${team.id}/issues`, { data: { projectId: created.project.id, title } }), 'filing the issue')
  return { team, projectId: created.project.id }
}

const PAGES = [
  { name: 'project', path: ({ team, projectId }) => `/teams/${team.id}/projects/${projectId}`, title: 'project-title', buttons: ['project-edit', 'project-archive', 'project-delete'] },
  { name: 'issue', path: ({ team }) => `/teams/${team.id}/issues/PLT-1`, title: 'issue-heading', buttons: ['issue-edit', 'issue-delete'] },
]

test('a project\'s and an issue\'s header actions show on hover or focus, and always on touch', async ({ browser }) => {
  const context = await browser.newContext({ viewport: { width: 1400, height: 900 } })
  const page = await context.newPage()
  const ada = { email: `${unique('ada')}@qa.agentrq.local`, name: 'Ada' }
  await signInAs(context, ada)
  const data = await seed(page)

  for (const p of PAGES) {
    await page.goto(p.path(data))
    const header = page.getByTestId(`${p.name}-header`)
    const actions = page.getByTestId(`${p.name}-actions`)
    const title = page.getByTestId(p.title)
    await expect(title).toBeVisible()

    // At rest: hidden, but still there for a screen reader and the Tab key.
    await page.mouse.move(1, 899)
    await expect.poll(() => opacity(actions)).toBe('0')
    for (const b of p.buttons) {
      await expect(page.getByTestId(b)).toHaveAttribute('aria-label', /\S/)
      expect(await page.getByTestId(b).evaluate((el) => getComputedStyle(el).display)).not.toBe('none')
    }
    const atRest = await box(title)
    const actionsAtRest = await box(actions)
    await shot(page, header, `${p.name}-rest-light`)

    // The pointer over the header's title, not over the icons: shown, and
    // nothing moved.
    await title.hover()
    await expect.poll(() => opacity(actions)).toBe('1')
    expect(await box(title)).toEqual(atRest)
    expect(await box(actions)).toEqual(actionsAtRest)
    await shot(page, header, `${p.name}-hover-light`)
    await theme(page, true)
    await shot(page, header, `${p.name}-hover-dark`)
    await page.mouse.move(1, 899)
    await expect.poll(() => opacity(actions)).toBe('0')
    await shot(page, header, `${p.name}-rest-dark`)
    await theme(page, false)

    // Keyboard: Tab reaches each button with the pointer away, and they show
    // while focus is anywhere inside the header.
    await page.getByTestId(p.buttons[0]).focus()
    await expect.poll(() => opacity(actions)).toBe('1')
    for (const b of p.buttons.slice(1)) {
      await page.keyboard.press('Tab')
      await expect(page.getByTestId(b)).toBeFocused()
      expect(await opacity(actions)).toBe('1')
    }
    await shot(page, header, `${p.name}-focus-light`)
    await page.locator(':focus').blur()
    await expect.poll(() => opacity(actions)).toBe('0')

    // A short fade, held still when the person asks for less motion.
    expect(await actions.evaluate((el) => getComputedStyle(el).transitionDuration)).toBe('0.15s')
    await page.emulateMedia({ reducedMotion: 'reduce' })
    expect(await actions.evaluate((el) => getComputedStyle(el).transitionProperty)).toBe('none')
    await page.emulateMedia({ reducedMotion: 'no-preference' })
  }
  await context.close()

  // A phone cannot hover: the actions are always there.
  const phone = await browser.newContext({ viewport: { width: 390, height: 844 }, hasTouch: true, isMobile: true })
  const tap = await phone.newPage()
  await signInAs(phone, ada)
  for (const p of PAGES) {
    await tap.goto(p.path(data))
    await expect(tap.getByTestId(p.title)).toBeVisible()
    expect(await tap.evaluate(() => matchMedia('(pointer: coarse)').matches)).toBe(true)
    await expect.poll(() => opacity(tap.getByTestId(`${p.name}-actions`))).toBe('1')
    await shot(tap, tap.getByTestId(`${p.name}-header`), `${p.name}-phone-light`)
  }
  await phone.close()
})

// An issue's primary action, Work on it, sits at the right of its title row
// and is always shown: not one of the hover-only icons, and they fade in
// beside it without moving it. Its label shortens on a phone, where the
// title wraps beside it. S opens it too.
test('an issue\'s Work on it is always shown at the right of its title row', async ({ browser }) => {
  const context = await browser.newContext({ viewport: { width: 1400, height: 900 } })
  const page = await context.newPage()
  const ada = { email: `${unique('ada')}@qa.agentrq.local`, name: 'Ada' }
  await signInAs(context, ada)
  // A long title, to see how it wraps on a phone.
  const data = await seed(page, 'Work on it becomes the primary action in the title row of an issue')

  await page.goto(`/teams/${data.team.id}/issues/PLT-1`)
  const header = page.getByTestId('issue-header')
  const work = header.getByTestId('work-open')
  await page.mouse.move(1, 899)
  await expect.poll(() => opacity(page.getByTestId('issue-actions'))).toBe('0')
  await expect(work).toBeVisible()
  await expect(work).toBeEnabled()
  await expect(work.locator('span:visible')).toHaveText('Work on it in my workspace')
  await expect(work).toHaveAccessibleName('Work on it in my workspace')
  expect(await opacity(work)).toBe('1')
  // At the right of the row, level with the hover icons, at the standard 32px.
  const atRest = await box(work)
  const headerBox = await box(header)
  const actions = await box(page.getByTestId('issue-actions'))
  expect(atRest.height).toBe(32)
  expect(atRest.y).toBe(actions.y)
  expect(atRest.x).toBeGreaterThan(actions.x)
  expect(headerBox.x + headerBox.width - (atRest.x + atRest.width)).toBeLessThanOrEqual(17)
  // The section below has no second way to do it, and points up here.
  await expect(page.getByTestId('issue-no-tasks')).toHaveText("No one yet. Use Work on it above, and your workspace's agent picks it up.")
  await expect(page.getByTestId('issue-working').getByRole('button', { name: 'Work on it in my workspace' })).toHaveCount(0)
  await shot(page, header, 'work-rest-light')

  // The icons fade in beside it; it stays put. Its tooltip names the key.
  await page.getByTestId('issue-heading').hover()
  await expect.poll(() => opacity(page.getByTestId('issue-actions'))).toBe('1')
  expect(await box(work)).toEqual(atRest)
  await work.hover()
  await expect(page.getByText('Work on it in my workspace · S')).toBeVisible()
  await shot(page, header, 'work-hover-light')
  await theme(page, true)
  await shot(page, header, 'work-hover-dark')
  await page.mouse.move(1, 899)
  await shot(page, header, 'work-rest-dark')
  await theme(page, false)

  // S opens the same dialog, Esc closes it.
  await page.keyboard.press('s')
  await expect(page.getByTestId('work-modal')).toBeVisible()
  await page.keyboard.press('Escape')
  await expect(page.getByTestId('work-modal')).toBeHidden()

  // Not while typing, nor over another dialog.
  await page.getByTestId('issue-edit').click()
  const edit = page.getByRole('dialog')
  const field = edit.locator('input').first()
  await field.press('End')
  await field.press('s')
  await expect(field).toHaveValue(/s$/)
  await expect(page.getByTestId('work-modal')).toBeHidden()
  await edit.getByRole('button', { name: /cancel/i }).first().focus()
  await page.keyboard.press('s')
  await expect(page.getByTestId('work-modal')).toBeHidden()
  await page.keyboard.press('Escape')
  await expect(edit).toBeHidden()
  await context.close()

  // A phone: the short label, the title wrapping beside it.
  const phone = await browser.newContext({ viewport: { width: 390, height: 844 }, hasTouch: true, isMobile: true })
  const tap = await phone.newPage()
  await signInAs(phone, ada)
  await tap.goto(`/teams/${data.team.id}/issues/PLT-1`)
  const short = tap.getByTestId('issue-header').getByTestId('work-open')
  await expect(short.locator('span:visible')).toHaveText('Work on it')
  await expect(short).toHaveAccessibleName('Work on it in my workspace')
  const heading = await box(tap.getByTestId('issue-heading'))
  const button = await box(short)
  // The breadcrumb shares the top line with it; the title takes the width under them.
  const crumb = await box(tap.getByTestId('issue-project-crumb'))
  expect(crumb.x + crumb.width).toBeLessThanOrEqual(button.x)
  expect(Math.abs(crumb.y + crumb.height / 2 - (button.y + button.height / 2))).toBeLessThanOrEqual(1)
  expect(heading.y).toBeGreaterThanOrEqual(button.y + button.height)
  expect(heading.x + heading.width).toBeGreaterThan(button.x + button.width - 2)
  expect(button.x + button.width).toBeLessThanOrEqual(390)
  await shot(tap, tap.getByTestId('issue-header'), 'work-phone-light')
  await theme(tap, true)
  await shot(tap, tap.getByTestId('issue-header'), 'work-phone-dark')
  await phone.close()
})
