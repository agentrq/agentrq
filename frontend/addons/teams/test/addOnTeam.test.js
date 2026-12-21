// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * An add-on's parts of a team, in Teams' registry (addOnFixture.js's
 * "boards", on with Teams): its team pages, its section in the sidebar and
 * the bar, the switch's landing in it, and its part of the settings header.
 */

import { describe, it, expect, vi, afterEach } from 'vitest'
import { createApp, h, nextTick } from 'vue'
import { createPinia, setActivePinia } from 'pinia'
import { createRouter, createMemoryHistory, RouterView } from 'vue-router'

vi.mock('../../../src/api', async (importOriginal) => ({
  ...(await importOriginal()),
  fetchUser: vi.fn(async () => ({ id: 'me', addons: ['teams', 'boards'] })),
  fetchWorkspaces: vi.fn(async () => ({ workspaces: [] })),
}))
vi.mock('../api', async (importOriginal) => ({
  ...(await importOriginal()),
  listTeams: vi.fn(async () => ({ teams: [{ id: 'tm1', name: 'Core', version: 1 }] })),
  listMyInvitations: vi.fn(async () => ({ invitations: [] })),
  fetchTeamWorkspaces: vi.fn(async () => ({ workspaces: [] })),
  getTeam: vi.fn(async () => ({ id: 'tm1', name: 'Core', version: 1 })),
  listTeamMembers: vi.fn(async () => ({ members: [] })),
  listTeamInvitations: vi.fn(async () => ({ invitations: [] })),
  fetchTeamActivities: vi.fn(async () => ({ activities: [] })),
}))
vi.mock('../../../src/useEventBus', () => ({
  useEventBus: () => ({ connect: () => {}, disconnect: () => {}, onEvent: () => () => {} }),
}))
vi.mock('../../index.js', async () => ({ default: [(await import('../index.js')).default, (await import('../../../test/addOnFixture.js')).boards] }))

import { routes } from '../../../src/app'
import { switchTarget, teamSectionAt } from '../useTeamMode'
import { useTeamStore } from '../teamStore'
import TeamSidebar from '../components/TeamSidebar.vue'
import TeamModeBar from '../components/TeamModeBar.vue'
import TeamSettingsView from '../views/TeamSettingsView.vue'

const flush = async () => {
  for (let i = 0; i < 6; i += 1) {
    await new Promise((resolve) => setTimeout(resolve, 0))
    await nextTick()
  }
}

let app
let router

async function mount(component, { path = '/', props = {}, table } = {}) {
  const el = document.createElement('div')
  document.body.append(el)
  router = createRouter({ history: createMemoryHistory(), routes: table ?? [{ path: '/:rest(.*)*', component: { render: () => null } }] })
  await router.push(path)
  await router.isReady()
  const pinia = createPinia()
  setActivePinia(pinia)
  app = createApp({ render: () => h(component, props) }).use(pinia).use(router)
  app.directive('click-outside', {})
  app.mount(el)
  await flush()
  return el
}

afterEach(() => {
  app?.unmount()
  app = null
  document.body.innerHTML = ''
})

const $ = (sel) => document.body.querySelector(sel)
const $$ = (sel) => [...document.body.querySelectorAll(sel)]

describe('an add-on\'s team pages', () => {
  it('are routes under the team, drawn while the add-on is on', async () => {
    const pages = routes.filter((r) => r.meta?.addOn === 'boards')
    expect(pages.map((r) => r.path)).toEqual(['/teams/:teamId/boards', '/teams/:teamId/boards/:boardId'])
    expect(pages[1].meta.remount).toBe(true)
    await mount(RouterView, { path: '/teams/tm1/boards/b1', table: routes.filter((r) => r.meta?.addOn) })
    expect($('[data-test=boards-page]').textContent).toBe('Boards')
    await router.push('/teams/tm1/boards')
    await flush()
    expect($('[data-test=boards-page]')).not.toBeNull()
  })
})

describe('an add-on\'s team section', () => {
  it('is in the team sidebar, after Pano and Tasks, on its own grid', async () => {
    await mount(TeamSidebar, { path: '/teams/tm1/boards/b1' })
    const links = $$('[data-test=team-sidebar] > a')
    expect(links.map((a) => [a.textContent.trim(), a.getAttribute('href')])).toEqual([
      ['Pano', '/teams/tm1/pano'],
      ['Tasks', '/teams/tm1/tasks/active'],
      ['Boards', '/teams/tm1/boards'],
    ])
    expect(links[2].classList.contains('bg-gray-200')).toBe(true)
    expect(links[2].querySelector('svg').getAttribute('viewBox')).toBe('0 0 16 16')
    expect(links[2].querySelector('svg').getAttribute('stroke-width')).toBe('1')
    expect(links[0].querySelector('svg').getAttribute('viewBox')).toBe('0 0 24 24')
    await router.push('/teams/tm1/tasks/active')
    await flush()
    expect(links[2].classList.contains('bg-gray-200')).toBe(false)
  })

  it('is not read-only in the team bar when editable; the rest of team mode is', async () => {
    await mount(TeamModeBar, { path: '/teams/tm1/boards/b1' })
    expect($('[data-test=team-bar-read-only]')).toBeNull()
    await router.push('/teams/tm1/kanban')
    await flush()
    expect($('[data-test=team-bar-read-only]').textContent).toBe('(read-only)')
  })

  it('lands on the same section in another team, and leaves it for Me', () => {
    expect(teamSectionAt('/boards/b1').landing).toBe('/boards')
    expect(teamSectionAt('/tasks/active')).toBeNull()
    const route = { path: '/teams/tm1/boards/b1', params: { teamId: 'tm1' }, query: {} }
    expect(switchTarget(route, 'tm2')).toEqual({ path: '/teams/tm2/boards' })
    expect(switchTarget(route, '').path).not.toContain('boards')
  })
})

describe('an add-on\'s part of the team settings header', () => {
  it('is drawn with the team', async () => {
    await mount(TeamSettingsView, { path: '/teams/tm1/settings' })
    useTeamStore().teams = [{ id: 'tm1', name: 'Core', version: 1 }]
    await flush()
    expect($('[data-test=boards-part]').textContent).toBe('Boards of Core')
  })
})
