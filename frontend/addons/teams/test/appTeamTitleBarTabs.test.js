// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * The macOS title bar's workspace tabs on a team page: the team's copy of the
 * workspace, so the page joins its tab and starts at the height a Me
 * workspace page does. Read-only, so no + to fork, and a tab stays in the team.
 */

import { describe, it, expect, vi, afterEach } from 'vitest'
import { createApp, h, nextTick } from 'vue'
import { createPinia } from 'pinia'

const route = vi.hoisted(() => ({ params: {}, path: '/', fullPath: '/', query: {}, meta: {}, matched: [] }))
const router = vi.hoisted(() => ({ push: vi.fn(), replace: () => {}, afterEach: () => {}, beforeEach: () => {}, currentRoute: { value: route } }))
vi.mock('vue-router', () => ({
  useRoute: () => route,
  useRouter: () => router,
  RouterView: { render: () => null },
  RouterLink: { render: () => null },
}))
vi.mock('../../../src/useEventBus', async () => {
  const { ref } = await import('vue')
  return { useEventBus: () => ({ connect() {}, disconnect() {}, isConnected: ref(false), events: ref([]), onEvent() {} }) }
})
vi.mock('../../../src/api', async (importOriginal) => {
  const real = await importOriginal()
  const stubbed = Object.fromEntries(Object.entries(real).map(([name, value]) => [name, typeof value === 'function' ? vi.fn(async () => null) : value]))
  // Teams is on: a team page's sidebar reads the team's workspaces.
  stubbed.fetchUser = vi.fn(async () => ({ id: 'me', addons: ['teams'] }))
  stubbed.fetchWorkspaces = vi.fn(async () => ({ workspaces: [
    { id: 'A', name: 'agentrq' },
    { id: 'A1', name: 'agentrq-docs', forkOfId: 'A' },
  ] }))
  return stubbed
})
vi.mock('../api', async (importOriginal) => ({
  ...(await importOriginal()),
  fetchTeamWorkspaces: vi.fn(async () => ({ workspaces: [
    { id: 'B', name: 'billing', owner: { userId: 'u2' } },
    { id: 'B1', name: 'billing-fix', forkOfId: 'B', owner: { userId: 'u2' } },
  ] })),
}))

const { default: App } = await import('../../../src/App.vue')
const { usePlatformStore } = await import('../../../src/stores/platformStore')

let app, el
afterEach(() => {
  app?.unmount()
  el?.remove()
  router.push.mockClear()
})

async function mountAt(path, params) {
  Object.assign(route, { path, fullPath: path, params, matched: [{ path: path.startsWith('/teams/') ? '/teams/:teamId/workspaces/:id' : '/workspaces/:id' }] })
  el = document.createElement('div')
  document.body.appendChild(el)
  app = createApp({ render: () => h(App) })
  const pinia = createPinia()
  app.use(pinia)
  usePlatformStore(pinia).setPlatform('desktop', 'darwin')
  app.component('RouterView', { render: () => null })
  app.component('RouterLink', { render: () => null })
  app.directive('click-outside', {})
  app.config.globalProperties.$route = route
  app.config.globalProperties.$router = router
  app.mount(el)
  for (let i = 0; i < 6; i++) await nextTick()
}

const tabs = () => [...el.querySelectorAll('[data-workspace-tabs] button:not([data-test="title-bar-new-fork"])')]
const plus = () => el.querySelector('[data-test="title-bar-new-fork"]')
const main = () => el.querySelector('main')

describe('the title bar tabs on a team page', () => {
  it('are the team workspace and its forks, so the page starts under them as a Me one does', async () => {
    await mountAt('/teams/tm1/workspaces/B', { teamId: 'tm1', id: 'B' })
    expect(tabs().map((t) => t.textContent.trim())).toEqual(['billing', 'fix'])
    expect(main().classList).not.toContain('md:pt-4')
    expect(plus()).toBeNull()

    tabs()[1].click()
    expect(router.push).toHaveBeenCalledWith({ path: '/teams/tm1/workspaces/B1', query: {} })
  })

  it('are still your own workspace and its forks on a Me page, with the + to fork', async () => {
    await mountAt('/workspaces/A', { id: 'A' })
    expect(tabs().map((t) => t.textContent.trim())).toEqual(['agentrq', 'docs'])
    expect(main().classList).not.toContain('md:pt-4')
    expect(plus()).not.toBeNull()

    tabs()[1].click()
    expect(router.push).toHaveBeenCalledWith({ path: '/workspaces/A1', query: {} })
  })
})
