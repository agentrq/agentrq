// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * Teams on and off, as the server says in the signed-in user's `addons`.
 * Off: no team UI anywhere, and a team page shows what an unknown path does.
 * On: the same app as before Teams was an add-on.
 */

import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { createApp, h, nextTick } from 'vue'
import { createPinia } from 'pinia'

const user = vi.hoisted(() => ({ value: null }))
const route = vi.hoisted(() => ({ params: {}, path: '/', fullPath: '/', query: {}, meta: {}, matched: [] }))
const router = vi.hoisted(() => ({ push: vi.fn(), replace: vi.fn(), afterEach: () => {}, beforeEach: () => {}, currentRoute: { value: route } }))
vi.mock('vue-router', async (importOriginal) => ({
  ...(await importOriginal()),
  useRoute: () => route,
  useRouter: () => router,
}))
vi.mock('../../../src/useEventBus', async () => {
  const { ref } = await import('vue')
  return { useEventBus: () => ({ connect() {}, disconnect() {}, isConnected: ref(false), events: ref([]), onEvent: () => () => {} }) }
})
// Every call answers nothing, but who is signed in and their workspaces.
const WORKSPACE = { id: 'w1', name: 'ops', workingDirectory: '/srv/ops', agentConnected: false }
vi.mock('../../../src/api', async (importOriginal) => {
  const real = await importOriginal()
  const stubbed = Object.fromEntries(Object.entries(real).map(([name, value]) => [name, typeof value === 'function' ? vi.fn(async () => null) : value]))
  stubbed.fetchUser = vi.fn(async () => user.value)
  stubbed.fetchWorkspaces = vi.fn(async () => ({ workspaces: [WORKSPACE] }))
  stubbed.getWorkspace = vi.fn(async () => ({ workspace: { ...WORKSPACE } }))
  return stubbed
})
vi.mock('../api', async (importOriginal) => {
  const real = await importOriginal()
  const stubbed = Object.fromEntries(Object.entries(real).map(([name, value]) => [name, typeof value === 'function' ? vi.fn(async () => null) : value]))
  stubbed.listTeams = vi.fn(async () => ({ teams: [{ id: 'tm1', name: 'Core', version: 1 }] }))
  stubbed.listMyInvitations = vi.fn(async () => ({ invitations: [] }))
  stubbed.fetchTeamWorkspaces = vi.fn(async () => ({ workspaces: [] }))
  return stubbed
})

const { routes } = await import('../../../src/app')
const { shellPartsOn } = await import('../../../src/shellParts')
const { listTeams } = await import('../api')
const { default: App } = await import('../../../src/App.vue')
const { default: WorkspaceSettingsView } = await import('../../../src/views/WorkspaceSettingsView.vue')

const ON = { id: 'me', addons: ['teams'] }
const OFF = { id: 'me', addons: [] }

let app, el
beforeEach(() => {
  user.value = ON
  vi.clearAllMocks()
})
afterEach(() => {
  app?.unmount()
  el?.remove()
  app = null
})

async function mountAt(component, path, query = {}) {
  Object.assign(route, { path, fullPath: path, params: { id: 'w1' }, query, meta: {}, matched: [{ path }] })
  el = document.createElement('div')
  document.body.appendChild(el)
  app = createApp({ render: () => h(component) })
  app.use(createPinia())
  app.component('RouterView', { render: () => null })
  app.component('RouterLink', { props: ['to'], setup: (p, { slots }) => () => h('a', { href: String(p.to) }, slots.default?.()) })
  app.directive('click-outside', {})
  app.config.globalProperties.$route = route
  app.config.globalProperties.$router = router
  app.mount(el)
  for (let i = 0; i < 8; i++) await nextTick()
  await new Promise((resolve) => setTimeout(resolve, 20))
}

const $ = (test) => el.querySelector(`[data-test="${test}"]`)
const text = (n) => (n?.textContent ?? '').replace(/\s+/g, ' ').trim()

// Every route of Teams', its own pages and core's pages under a team, flattened.
function teamRoutes(list = routes) {
  return list.flatMap((r) => [r, ...teamRoutes(r.children ?? [])]).filter((r) => r.meta?.addOn === 'teams' && !r.redirect && r.component)
}

describe('a team page', () => {
  it('is Teams\' own, every page under a team and Teams\' pages', () => {
    const paths = teamRoutes().map((r) => r.path)
    expect(paths).toEqual(expect.arrayContaining(['/team/new', '/invitations', '/invite', '/teams/:teamId/settings', '/teams/:teamId/tasks/:filter', '/teams/:teamId/kanban']))
  })

  it('shows what an unknown path does while Teams is off, but the invitation link', async () => {
    user.value = OFF
    for (const r of teamRoutes()) {
      const component = await r.component()
      if (r.meta.public) expect(component.default?.name ?? component.name, r.path).not.toBe('AddOnOff')
      else expect(component.name, r.path).toBe('AddOnOff')
    }
  })

  it('is the page itself while Teams is on', async () => {
    for (const r of teamRoutes().filter((x) => !x.meta.public)) {
      expect((await r.component()).name, r.path).not.toBe('AddOnOff')
    }
  })
})

describe('the app\'s shell', () => {
  it('has the Me | Team switch while Teams is on, and reads the teams at sign-in', async () => {
    expect(shellPartsOn(['teams']).map((p) => p.addOn)).toEqual(['teams'])
    await mountAt(App, '/kanban')
    expect($('team-switcher')).not.toBeNull()
    expect(listTeams).toHaveBeenCalled()
  })

  it('has no switch, and reads no teams, while Teams is off', async () => {
    user.value = OFF
    expect(shellPartsOn([])).toEqual([])
    await mountAt(App, '/kanban')
    expect($('team-switcher')).toBeNull()
    expect(listTeams).not.toHaveBeenCalled()
  })

  // The Pro entries (src/proEntries.js) are a server's without Teams.
  it('has Teams\' own switch, not core\'s Pro entry, on a server that has Teams on', async () => {
    user.value = { ...ON, linkedAddons: ['teams'] }
    await mountAt(App, '/kanban')
    expect($('team-switcher')).not.toBeNull()
    expect($('pro-team-switch')).toBeNull()
  })

  it('has no switch at all, nor core\'s Pro entry, on a server that has Teams off', async () => {
    user.value = { ...OFF, linkedAddons: ['teams'] }
    await mountAt(App, '/kanban')
    expect($('team-switcher')).toBeNull()
    expect($('pro-team-switch')).toBeNull()
  })

  it('draws team mode\'s sidebar and bar under a team only while Teams is on', async () => {
    await mountAt(App, '/teams/tm1/tasks/active')
    expect($('team-sidebar')).not.toBeNull()
    expect($('team-mode-bar')).not.toBeNull()
    app.unmount()
    el.remove()

    user.value = OFF
    await mountAt(App, '/teams/tm1/tasks/active')
    expect($('team-sidebar')).toBeNull()
    expect($('team-mode-bar')).toBeNull()
  })
})

describe('a workspace\'s settings', () => {
  const tabs = () => [...el.querySelectorAll('[role=tab], button')].map(text)

  it('have the Sharing tab after Git Sync while Teams is on, under its own id', async () => {
    await mountAt(WorkspaceSettingsView, '/workspaces/w1/settings', { tab: 'sharing' })
    expect(tabs()).toContain('Sharing')
    expect(tabs().indexOf('Sharing')).toBeGreaterThan(tabs().indexOf('Git Sync'))
    expect($('workspace-sharing')).not.toBeNull()
  })

  it('have no Sharing tab while Teams is off', async () => {
    user.value = OFF
    await mountAt(WorkspaceSettingsView, '/workspaces/w1/settings', { tab: 'sharing' })
    expect(tabs()).not.toContain('Sharing')
    expect($('workspace-sharing')).toBeNull()
  })
})
