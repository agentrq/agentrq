// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

import { test, expect } from '../lib/fixtures.js'
import { openSidebar, watchTraffic } from '../lib/app.js'

// The Pro entries core draws on a server without Teams or Projects
// (frontend/src/proEntries.js): the Me | Team switch, its Team side opening a
// note on AgentRQ Pro, and a Projects row tagged Pro opening another. Each
// shows while the signed-in user's `linkedAddons` lacks its add-on, as the
// run's server's does. A server that has them, or an older one, is played by
// a changed /auth/user answer.

const API = '/api/v1'

// Answers /auth/user as the server does, but through `change`.
async function changeUser(page, change) {
  await page.route(`**${API}/auth/user`, async (route) => {
    const res = await route.fetch()
    await route.fulfill({ response: res, json: change(await res.json()) })
  })
}

// The mail link's address and subject.
async function mailOf(link) {
  const mail = new URL(await link.getAttribute('href'))
  return { protocol: mail.protocol, to: mail.pathname, subject: mail.searchParams.get('subject') }
}

async function openApp(page) {
  await page.goto('/kanban')
  await openSidebar(page)
  // The sidebar is drawn, with the signed-in user read.
  await expect(page.getByTestId('sidebar-tasks')).toBeVisible()
}

test('on a server without Teams or Projects, the Me | Team switch and a Projects row tell of AgentRQ Pro', async ({ page }) => {
  const traffic = watchTraffic(page)
  const user = await (await page.request.get(`${API}/auth/user`)).json()
  expect(user.linkedAddons).toEqual([])
  await openApp(page)

  // Core's switch, not the Teams add-on's: Me is where you are.
  await expect(page.getByTestId('pro-team-switch')).toBeVisible()
  await expect(page.getByTestId('team-switcher')).toHaveCount(0)
  await expect(page.getByTestId('pro-switch-me')).toHaveAttribute('aria-current', 'true')

  // Team is locked, and says why on hover.
  const team = page.getByTestId('pro-switch-team')
  await expect(team.getByTestId('pro-team-lock')).toBeVisible()
  const tip = page.getByText('Teams is only available in the AgentRQ Pro edition', { exact: true })
  await team.hover()
  await expect(tip).toBeVisible()

  // Team opens the note in place, focus on its mail link; nothing navigates.
  await team.click()
  const teamNote = page.getByRole('dialog', { name: 'Team', exact: true })
  await expect(teamNote).toContainText('Teams and Projects are part of AgentRQ Pro')
  await expect(tip).toBeHidden()
  const teamAsk = teamNote.getByRole('link', { name: 'Ask about AgentRQ Pro' })
  await expect(teamAsk).toBeFocused()
  expect(await mailOf(teamAsk)).toEqual({ protocol: 'mailto:', to: 'license@agentrq.com', subject: 'AgentRQ Pro: teams and projects' })
  await expect(page).toHaveURL(/\/kanban$/)
  await page.screenshot({ path: test.info().outputPath('pro-team-note.png'), animations: 'disabled' })
  // Escape closes it, focus back on Team.
  await page.keyboard.press('Escape')
  await expect(teamNote).toBeHidden()
  await expect(team).toBeFocused()

  // The Projects row, under Pano, tagged Pro, opens its own note.
  const projects = page.getByTestId('pro-projects')
  await expect(projects).toContainText('Projects')
  await expect(projects.getByTestId('pro-tag')).toHaveText('Pro')
  await projects.click()
  const projectsNote = page.getByRole('dialog', { name: 'Projects', exact: true })
  await expect(projectsNote).toContainText('Projects is part of AgentRQ Pro')
  const projectsAsk = projectsNote.getByRole('link', { name: 'Ask about AgentRQ Pro' })
  await expect(projectsAsk).toBeFocused()
  expect(await mailOf(projectsAsk)).toEqual({ protocol: 'mailto:', to: 'license@agentrq.com', subject: 'AgentRQ Pro: projects' })
  await expect(page).toHaveURL(/\/kanban$/)
  await page.screenshot({ path: test.info().outputPath('pro-projects-note.png'), animations: 'disabled' })
  // A second click on the row closes it.
  await projects.click()
  await expect(projectsNote).toBeHidden()

  traffic.expectClean()
})

test('a server that has Teams turned off draws no switch at all', async ({ page }) => {
  const traffic = watchTraffic(page)
  await changeUser(page, (user) => ({ ...user, linkedAddons: ['teams'] }))
  await openApp(page)

  await expect(page.getByTestId('pro-team-switch')).toHaveCount(0)
  // Projects, which it lacks, keeps its row.
  await expect(page.getByTestId('pro-projects')).toBeVisible()

  traffic.expectClean()
})

test('an older server, which sends no linkedAddons, gets no Pro entry', async ({ page }) => {
  const traffic = watchTraffic(page)
  await changeUser(page, ({ linkedAddons: _, ...older }) => older)
  await openApp(page)

  await expect(page.getByTestId('pro-team-switch')).toHaveCount(0)
  await expect(page.getByTestId('pro-projects')).toHaveCount(0)

  traffic.expectClean()
})
