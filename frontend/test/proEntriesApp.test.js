// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * The sidebar's Pro entries (src/proEntries.js): core's Me | Team switch and
 * the Projects row, drawn only while the server's `linkedAddons` lacks the
 * add-on; none on a server that has it, on or off, nor on an older one.
 */

import { describe, it, expect, vi, afterEach } from 'vitest'
import { createApp, h, nextTick, reactive } from 'vue'
import { createPinia } from 'pinia'

const user = vi.hoisted(() => ({ value: null }))
const route = vi.hoisted(() => ({ params: {}, path: '/pano', fullPath: '/pano', query: {}, meta: {}, matched: [] }))
const router = vi.hoisted(() => ({ push: vi.fn(), replace: () => {}, afterEach: () => {}, beforeEach: () => {}, resolve: () => ({ meta: {} }), currentRoute: { value: route }, options: { history: { location: '/' } } }))
vi.mock('vue-router', () => ({
  useRoute: () => route,
  useRouter: () => router,
  RouterView: { render: () => null },
  RouterLink: { render: () => null },
}))
vi.mock('../src/useEventBus', async () => {
  const { ref } = await import('vue')
  return { useEventBus: () => ({ connect() {}, disconnect() {}, isConnected: ref(false), events: ref([]), onEvent() {} }) }
})
vi.mock('../src/api', async (importOriginal) => {
  const real = await importOriginal()
  const stubbed = Object.fromEntries(Object.entries(real).map(([name, value]) => [name, typeof value === 'function' ? vi.fn(async () => null) : value]))
  stubbed.fetchUser = vi.fn(async () => user.value)
  return stubbed
})

const { default: App } = await import('../src/App.vue')

let app, el
afterEach(() => {
  app?.unmount()
  el?.remove()
  app = null
})

async function mount(signedIn) {
  user.value = signedIn
  el = document.createElement('div')
  document.body.appendChild(el)
  app = createApp({ render: () => h(App) })
  app.use(createPinia())
  app.component('RouterView', { render: () => null })
  app.component('RouterLink', {
    props: ['to'],
    setup: (p, { slots, attrs }) => () => h('a', { ...attrs, href: String(p.to) }, slots.default?.()),
  })
  app.directive('click-outside', {})
  app.config.globalProperties.$route = reactive({ ...route })
  app.config.globalProperties.$router = router
  app.mount(el)
  for (let i = 0; i < 4; i++) await nextTick()
}

const $ = (test) => document.querySelector(`[data-test="${test}"]`)
const expand = async () => {
  el.querySelector('button[title="Expand sidebar"]').click()
  await nextTick()
}

describe('the Pro entries in the sidebar', () => {
  it('are drawn on a server without teams or projects, the note opening from each', async () => {
    await mount({ id: 'me', addons: [], linkedAddons: [] })
    await expand()
    expect($('pro-team-switch')).not.toBeNull()
    expect($('team-switcher')).toBeNull()
    // Projects is under Workspaces and Pano.
    const rows = [...el.querySelectorAll('nav a, nav [data-test=pro-projects]')].map((n) => n.textContent.replace(/\s+/g, ' ').trim())
    expect(rows.slice(0, 3)).toEqual(['Workspaces', 'Pano', 'ProjectsPro'])

    $('pro-switch-team').click()
    await nextTick(); await nextTick()
    expect($('pro-team-note').textContent).toContain('Teams and Projects are part of AgentRQ Pro')
    document.body.click()
    await nextTick()
    expect($('pro-team-note')).toBeNull()

    $('pro-projects').click()
    await nextTick(); await nextTick()
    expect($('pro-projects-note').textContent).toContain('Projects is part of AgentRQ Pro')
    expect($('pro-ask').getAttribute('href')).toMatch(/^mailto:license@agentrq\.com\?/)
  })

  it('in the folded sidebar, are icons, the team icon opening the note beside it', async () => {
    await mount({ id: 'me', addons: [], linkedAddons: ['webhook'] })
    expect($('pro-switch-team')).toBeNull()
    expect($('pro-projects').getAttribute('aria-label')).toBe('Projects')
    $('pro-team-icon').click()
    await nextTick(); await nextTick()
    expect($('pro-team-note').className).toContain('left-full')
    expect(document.activeElement).toBe($('pro-ask'))
  })

  it('draw only the one whose add-on the server lacks', async () => {
    await mount({ id: 'me', addons: [], linkedAddons: ['projects'] })
    expect($('pro-team-switch')).not.toBeNull()
    expect($('pro-projects')).toBeNull()
  })

  it('are not drawn on a server that has the add-ons but has them off', async () => {
    await mount({ id: 'me', addons: [], linkedAddons: ['teams', 'projects'] })
    await expand()
    expect($('pro-team-switch')).toBeNull()
    expect($('team-switcher')).toBeNull()
    expect($('pro-projects')).toBeNull()
  })

  it('are not drawn on an older server, which sends no linkedAddons', async () => {
    await mount({ id: 'me', addons: [] })
    await expand()
    expect($('pro-team-switch')).toBeNull()
    expect($('pro-projects')).toBeNull()
  })
})
