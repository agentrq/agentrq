// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * Ways through the shell without the workspaces page: the folded sidebar's
 * workspaces icon, Analytics, and a fork's tab in the desktop title bar.
 */

import { describe, it, expect, vi, afterEach } from 'vitest'
import { createApp, h, nextTick } from 'vue'
import { createPinia } from 'pinia'

const nav = vi.hoisted(() => ({ route: null, push: null }))
vi.mock('vue-router', async () => {
  const { reactive } = await import('vue')
  nav.route = reactive({ params: {}, path: '/pano', fullPath: '/pano', query: {}, meta: {}, matched: [] })
  nav.push = vi.fn()
  const router = { push: (...a) => nav.push(...a), replace: () => {}, afterEach: () => {}, beforeEach: () => {}, resolve: () => ({ meta: {} }), currentRoute: { value: nav.route }, options: { history: { location: '/' } } }
  return { useRoute: () => nav.route, useRouter: () => router, RouterView: { render: () => null }, RouterLink: { render: () => null } }
})
vi.mock('../src/useEventBus', async () => {
  const { ref } = await import('vue')
  return { reopenStreams() {}, useEventBus: () => ({ connect() {}, disconnect() {}, isConnected: ref(false), events: ref([]), onEvent: () => () => {} }) }
})
const FAMILY = [{ id: 'p1', name: 'ops' }, { id: 'f1', name: 'ops-one', forkOfId: 'p1' }, { id: 'f2', name: 'ops-two', forkOfId: 'p1' }]
const overview = vi.hoisted(() => ({ workspaces: ['p1', 'f1'].map((workspaceId) => ({ workspaceId, counts: { ongoing: 1 }, tasks: [{ id: `t-${workspaceId}`, title: 'Ship it', status: 'ongoing' }] })) }))
vi.mock('../src/api', async (importOriginal) => {
  const real = await importOriginal()
  return {
    ...Object.fromEntries(Object.entries(real).map(([name, value]) => [name, typeof value === 'function' ? vi.fn(async () => null) : value])),
    fetchUser: vi.fn(async () => ({ id: 'u1', name: 'Dev' })),
    fetchWorkspaces: vi.fn(async () => ({ workspaces: FAMILY.map((w) => ({ ...w })) })),
    fetchTaskOverview: vi.fn(async () => overview),
  }
})
vi.mock('../src/components/DesktopTitleBar.vue', () => ({
  default: { emits: ['open-workspace'], setup: (_, { emit }) => () => h('div', FAMILY.map((w) => h('button', { 'data-tab': w.id, onClick: () => emit('open-workspace', w.id) }))) },
}))

const { default: App } = await import('../src/App.vue')
const { usePlatformStore } = await import('../src/stores/platformStore')
const { TOOLBAR_ICONS } = await import('../src/utils/toolbarIcons')

let app, el
afterEach(() => { app?.unmount(); el?.remove(); nav.push.mockClear() })
const settle = () => new Promise((r) => setTimeout(r, 30))
async function mount(platform = 'web', os = '') {
  el = document.body.appendChild(document.createElement('div'))
  app = createApp({ render: () => h(App) })
  const pinia = createPinia()
  app.use(pinia)
  usePlatformStore(pinia).setPlatform(platform, os)
  app.component('RouterView', { render: () => null })
  app.component('RouterLink', { props: ['to'], setup: (p, { slots, attrs }) => () => h('a', { ...attrs, href: String(p.to) }, slots.default?.()) })
  app.directive('click-outside', {})
  app.config.globalProperties.$route = nav.route
  app.config.globalProperties.$router = { push: nav.push }
  app.mount(el)
  await settle()
}
const $ = (sel) => el.querySelector(sel)
const hover = async (n, type = 'mouseenter') => { n.dispatchEvent(new MouseEvent(type)); await nextTick() }

describe('the shell without a workspaces page', () => {
  it('folded, says what its icons are, and unfolds for the workspaces', async () => {
    await mount()
    $('button[title="Collapse sidebar"]').click()
    await nextTick()
    const analytics = $('a[href="/analytics"]')
    expect(analytics.textContent.trim()).toBe('')
    await hover(analytics)
    expect(document.body.textContent).toContain('Analytics')
    await hover(analytics, 'mouseleave')
    const unfold = $('[data-test=sidebar-unfold-workspaces]')
    await hover(unfold)
    await hover(unfold, 'mouseleave')
    unfold.click()
    await nextTick()
    expect($('[data-test=sidebar-unfold-workspaces]')).toBe(null)
    expect($('[data-test=sidebar-workspace]')).not.toBe(null)
  })

  it('draws Analytics with the icon a workspace\'s own Analytics button has', async () => {
    await mount()
    expect($('a[href="/analytics"] path').getAttribute('d')).toBe(TOOLBAR_ICONS.analytics)
  })

  it('lights Analytics on its page, and titles the page', async () => {
    await mount()
    expect($('a[href="/analytics"]').classList.contains('bg-gray-200')).toBe(false)
    Object.assign(nav.route, { path: '/analytics', fullPath: '/analytics' })
    await nextTick()
    await nextTick()
    expect($('a[href="/analytics"]').classList.contains('bg-gray-200')).toBe(true)
    expect(document.title).toBe('Analytics | AgentRQ')
    Object.assign(nav.route, { path: '/pano', fullPath: '/pano' })
  })

  it('opens a fork\'s tab on the task it is on, and any other on its page', async () => {
    await mount('desktop', 'darwin')
    for (const id of ['f1', 'f2', 'p1']) $(`[data-tab=${id}]`).click()
    expect(nav.push.mock.calls.map(([to]) => to.path ?? to)).toEqual(['/workspaces/f1/tasks/t-f1', '/workspaces/f2', '/workspaces/p1'])
  })
})
