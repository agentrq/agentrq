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
async function seed(page) {
  const team = await ok(await page.request.post(`${API}/teams`, { data: { name: 'Platform' } }), 'creating the team')
  const created = await ok(await page.request.post(`${API}/teams/${team.id}/projects`, {
    data: { name: 'Team projects', status: 'ongoing', priority: 'high', issueKey: 'PLT', teamVersion: await versionOf(page, team.id) },
  }), 'creating the project')
  await ok(await page.request.post(`${API}/teams/${team.id}/issues`, { data: { projectId: created.project.id, title: 'Title actions show on hover' } }), 'filing the issue')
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
