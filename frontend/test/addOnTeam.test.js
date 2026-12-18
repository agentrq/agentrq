// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * An add-on's parts of team mode (addOnFixture.js's "boards", on): its team
 * pages, its section in the sidebar and the bar, the switch's landing in it,
 * its part of the settings header, and its keyboard shortcuts.
 */

import { describe, it, expect, vi, afterEach } from 'vitest'
import { createApp, h, nextTick } from 'vue'
import { createPinia, setActivePinia } from 'pinia'
import { createRouter, createMemoryHistory, RouterView } from 'vue-router'

vi.mock('../src/api', async (importOriginal) => ({
  ...(await importOriginal()),
  fetchUser: vi.fn(async () => ({ id: 'me', addons: ['boards'] })),
  listTeams: vi.fn(async () => ({ teams: [{ id: 'tm1', name: 'Core', version: 1 }] })),
  listMyInvitations: vi.fn(async () => ({ invitations: [] })),
  fetchWorkspaces: vi.fn(async () => ({ workspaces: [] })),
  fetchTeamWorkspaces: vi.fn(async () => ({ workspaces: [] })),
  getTeam: vi.fn(async () => ({ id: 'tm1', name: 'Core', version: 1 })),
  listTeamMembers: vi.fn(async () => ({ members: [] })),
  listTeamInvitations: vi.fn(async () => ({ invitations: [] })),
  fetchTeamActivities: vi.fn(async () => ({ activities: [] })),
}))
vi.mock('../src/useEventBus', () => ({
  useEventBus: () => ({ connect: () => {}, disconnect: () => {}, onEvent: () => () => {} }),
}))
vi.mock('../addons/index.js', async () => ({ default: [(await import('./addOnFixture.js')).boards] }))

import { routes } from '../src/app'
import { switchTarget, teamSectionAt } from '../src/composables/useTeamMode'
import { useTeamStore } from '../src/stores/teamStore'
import { useTooltipStore } from '../src/stores/tooltipStore'
import TeamSidebar from '../src/components/TeamSidebar.vue'
import TeamModeBar from '../src/components/TeamModeBar.vue'
import TeamSettingsView from '../src/views/TeamSettingsView.vue'
import ShortcutsHelp from '../src/components/ShortcutsHelp.vue'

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

describe('an add-on\'s keyboard shortcuts', () => {
  it('are on the ? sheet under their own heading, after core\'s', async () => {
    await mount(ShortcutsHelp, { props: { show: true } })
    const sheet = $('[data-test=shortcuts-help]')
    expect([...sheet.querySelectorAll('h4')].map((x) => x.textContent.trim())).toEqual(['Anywhere', 'In a task', 'On Events, Hooks and Workflows', "On a team's boards"])
    expect([...sheet.querySelectorAll('section')].at(-1).textContent).toContain('New board')
  })
})

describe('the tooltip', () => {
  it('sits left of what is at a row\'s end, and on any other side asked for', () => {
    setActivePinia(createPinia())
    const tip = useTooltipStore()
    const at = { currentTarget: { getBoundingClientRect: () => ({ top: 100, bottom: 120, left: 200, right: 260, width: 60, height: 20 }) } }
    tip.show(at, 'left of it', 'left')
    expect(tip.style).toEqual({ top: '110px', left: '188px', transform: 'translate(-100%, -50%)' })
    tip.show(at, 'over it', 'top')
    expect(tip.style).toEqual({ top: '92px', left: '230px', transform: 'translate(-50%, -100%)' })
    tip.show(at, 'under it', 'bottom')
    expect(tip.style).toEqual({ top: '128px', left: '230px', transform: 'translateX(-50%)' })
    tip.show(at, 'beside it')
    expect(tip.style).toEqual({ top: '110px', left: '272px', transform: 'translateY(-50%)' })
    expect(tip.text).toBe('beside it')
    tip.hide()
    expect(tip.visible).toBe(false)
  })
})
