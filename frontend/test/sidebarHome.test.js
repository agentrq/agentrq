// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * What took the place of the workspaces page: the tasks as the home page, the
 * archived workspaces at the end of the sidebar, and Analytics.
 */

import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { createApp, h } from 'vue'
import { createPinia } from 'pinia'

const route = { path: '/tasks/active', params: {}, query: {} }
vi.mock('vue-router', async (importOriginal) => ({ ...(await importOriginal()), useRoute: () => route, useRouter: () => ({ push: vi.fn() }) }))
const api = vi.hoisted(() => ({ fetchWorkspaces: vi.fn(), unarchiveWorkspace: vi.fn(), recordTelemetry: vi.fn() }))
vi.mock('../src/api', async (importOriginal) => ({
  ...(await importOriginal()),
  fetchWorkspaces: (...a) => api.fetchWorkspaces(...a),
  unarchiveWorkspace: (...a) => api.unarchiveWorkspace(...a),
  recordTelemetry: (...a) => api.recordTelemetry(...a),
}))
vi.mock('../src/components/AccountStats.vue', () => ({ default: { render: () => h('p', 'Every workspace') } }))

const { homeLanding } = await import('../src/app')
const { default: SidebarWorkspaces } = await import('../src/components/SidebarWorkspaces.vue')
const { default: AnalyticsView } = await import('../src/views/AnalyticsView.vue')
const { useTaskView } = await import('../src/composables/useTaskView')
const { useWorkspaceStore } = await import('../src/stores/workspaceStore')
const { useToasts } = await import('../src/composables/useToasts')

const LIVE = { id: 'p1', name: 'ops' }
const OLD = { id: 'o1', name: 'Old Site', archivedAt: '2026-10-01T00:00:00Z' }
const settle = () => new Promise((r) => setTimeout(r, 30))
const $ = (sel) => document.querySelector(sel)
const $$ = (sel) => [...document.querySelectorAll(sel)]
const text = (n) => n.textContent.replace(/\s+/g, ' ').trim()
const click = async (n) => { n.click(); await settle() }
let app, store
async function mount(component, props = {}) {
  app = createApp({ render: () => h(component, props) })
  const pinia = createPinia()
  app.use(pinia)
  store = useWorkspaceStore(pinia)
  store.workspaces = [{ ...LIVE }]
  store.hasArchived = true
  app.component('RouterLink', { props: ['to'], setup: (p, { slots, attrs }) => () => h('a', { ...attrs, href: String(p.to), onClick: (e) => { e.preventDefault(); attrs.onClick?.(e) } }, slots.default?.()) })
  app.directive('click-outside', {})
  app.mount(document.body.appendChild(document.createElement('div')))
  await settle()
}

let archived
beforeEach(() => {
  archived = [{ ...OLD }]
  api.fetchWorkspaces.mockImplementation(async (all) => ({ workspaces: [{ ...LIVE }, ...(all ? archived : [])], hasArchived: archived.length > 0 }))
  api.unarchiveWorkspace.mockImplementation(async () => { archived = [] })
})
afterEach(() => {
  app?.unmount()
  app = null
  document.body.innerHTML = ''
  vi.clearAllMocks()
  useTaskView().rememberBoard(false)
})

describe('the home page', () => {
  it('opens the tasks as they were last looked at, with what the address asks', () => {
    const { innerWidth } = window
    window.innerWidth = 1400
    expect(homeLanding({ path: '/', query: { shortcut: 'new-task' } })).toEqual({ path: '/tasks/active', query: { shortcut: 'new-task' }, replace: true })
    useTaskView().rememberBoard(true)
    expect(homeLanding({ path: '/', query: {} }).path).toBe('/kanban')
    window.innerWidth = 390
    expect(homeLanding({ path: '/', query: {} }).path).toBe('/tasks/active')
    window.innerWidth = innerWidth
    expect(homeLanding({ path: '/pano', query: {} })).toBeUndefined()
  })
})

describe('the archived workspaces', () => {
  const open = async () => { await mount(SidebarWorkspaces); await click($('[data-test=sidebar-archived-toggle]')) }

  it('are asked for only once opened, and lead to their page', async () => {
    await mount(SidebarWorkspaces)
    expect(api.fetchWorkspaces).not.toHaveBeenCalled()
    await click($('[data-test=sidebar-archived-toggle]'))
    expect(api.fetchWorkspaces).toHaveBeenCalledExactlyOnceWith(true)
    expect($$('[data-test=sidebar-archived-workspace]').map(text)).toEqual(['old-site'])
    expect($('[data-test=sidebar-archived] a').getAttribute('href')).toBe('/workspaces/o1')
    await click($('[data-test=sidebar-archived-toggle]'))
    expect($('[data-test=sidebar-archived-workspace]')).toBe(null)
  })

  it('are none where the server says nothing', async () => {
    api.fetchWorkspaces.mockResolvedValue({})
    await open()
    expect(text($('[data-test=sidebar-archived-note]'))).toBe('None.')
  })

  it('have no row where there are none, and one once a workspace is archived', async () => {
    const kept = archived
    archived = []
    await mount(SidebarWorkspaces)
    await store.fetchWorkspaces()
    await settle()
    expect($('[data-test=sidebar-archived]')).toBe(null)
    archived = kept
    await store.fetchWorkspaces()
    await settle()
    expect($('[data-test=sidebar-archived-toggle]').getAttribute('aria-expanded')).toBe('false')
  })

  it('keep their row where an older server does not say', async () => {
    api.fetchWorkspaces.mockResolvedValue({ workspaces: [{ ...LIVE }] })
    await mount(SidebarWorkspaces)
    store.hasArchived = false
    await store.fetchWorkspaces()
    await settle()
    expect($('[data-test=sidebar-archived]')).not.toBe(null)
  })

  it('come back to the list when restored', async () => {
    await open()
    await click($('[data-test=sidebar-restore]'))
    expect(api.unarchiveWorkspace).toHaveBeenCalledWith('o1')
    expect($('[data-test=sidebar-archived]')).toBe(null)
    expect(useToasts().toasts.value.at(-1).message).toBe('Restored Old Site')
  })

  it('say why one was not restored, and keep it', async () => {
    await open()
    api.unarchiveWorkspace.mockRejectedValueOnce(new Error('Not now'))
    await click($('[data-test=sidebar-restore]'))
    expect(useToasts().toasts.value.at(-1).message).toBe('Not now')
    expect($('[data-test=sidebar-archived-workspace]')).not.toBe(null)
  })

  it('are read again when a workspace joins or leaves the list, and say when they cannot be', async () => {
    await mount(SidebarWorkspaces)
    store.workspaces = [{ ...LIVE }, { id: 'n1', name: 'new' }]
    await settle()
    expect(api.fetchWorkspaces).not.toHaveBeenCalled()
    await click($('[data-test=sidebar-archived-toggle]'))
    api.fetchWorkspaces.mockRejectedValueOnce(new Error('away'))
    store.workspaces = [{ ...LIVE }]
    await settle()
    expect(text($('[data-test=sidebar-archived-note]'))).toBe('Could not load them.')
  })
})

describe('a task named in the sidebar', () => {
  it('is counted against its workspace as it is opened', async () => {
    await mount(SidebarWorkspaces, { workspaces: [LIVE], overview: new Map([['p1', { counts: { ongoing: 1 }, tasks: [{ id: 't1', title: 'Ship it', status: 'ongoing' }] }]]) })
    await click($('a[href="/workspaces/p1/tasks/t1"]'))
    expect(api.recordTelemetry).toHaveBeenCalledExactlyOnceWith('ui_overview_task_open', 'p1')
  })

  it('is not, where a fork is on none', async () => {
    await mount(SidebarWorkspaces, { workspaces: [LIVE, { id: 'f1', name: 'ops-one', forkOfId: 'p1' }] })
    await click($('[data-test=sidebar-fork] a'))
    expect(api.recordTelemetry).not.toHaveBeenCalled()
  })
})

describe('Analytics', () => {
  it('is the account\'s own page', async () => {
    await mount(AnalyticsView)
    expect([text($('h1')), text($('p'))]).toEqual(['Analytics', 'Every workspace'])
  })
})
