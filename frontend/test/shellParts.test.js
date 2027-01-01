// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * Shell parts: what an add-on adds to the app's shell. An add-on that is not
 * Teams proves the shell reads the parts and nothing of a team: its pages (a
 * public one signed out), its switch, its guards, its read at sign-in, and
 * its page mode's sidebar and bar.
 */

import { describe, it, expect, vi, afterEach, beforeEach } from 'vitest'
import { createApp, defineComponent, h, nextTick } from 'vue'
import { createPinia } from 'pinia'

const signedIn = vi.hoisted(() => vi.fn())
const landing = vi.hoisted(() => vi.fn(() => undefined))
const visited = vi.hoisted(() => vi.fn())
vi.mock('../addons/index.js', async () => {
  const { defineComponent: dc, h: hh } = await import('vue')
  const part = (test) => dc({ props: { collapsed: Boolean, expanded: Boolean, showTooltip: Function, hideTooltip: Function }, render: () => hh('div', { 'data-test': test }) })
  const RE = /^\/rooms\/([^/]+)(?=\/|$)/
  return {
    default: [{
      name: 'rooms',
      pages: [
        { path: '/rooms/new', component: part('rooms-new') },
        { path: '/join', component: part('rooms-join'), meta: { public: true } },
      ],
      shell: { switcher: part('rooms-switch'), landing, visited, signedIn, signInPaths: ['/join'] },
      pageModes: [{
        name: 'rooms',
        prefix: '/rooms/:roomId',
        keyOf: (path) => RE.exec(path)?.[1] || '',
        strip: (path) => path.replace(RE, '') || '/',
        to: (to) => to,
        readOnly: true,
        event: () => null,
        lost: () => false,
        workspaces: () => [],
        loadedWorkspaces: () => true,
        parts: { sidebar: part('rooms-sidebar'), bar: part('rooms-bar') },
      }],
    }],
  }
})

const route = vi.hoisted(() => ({ params: {}, path: '/', fullPath: '/', query: {}, meta: {}, matched: [] }))
const router = vi.hoisted(() => ({ push: vi.fn(), replace: () => {}, afterEach: () => {}, beforeEach: () => {}, currentRoute: { value: route } }))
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
const user = vi.hoisted(() => ({ value: null }))
vi.mock('../src/api', async (importOriginal) => {
  const real = await importOriginal()
  const stubbed = Object.fromEntries(Object.entries(real).map(([name, value]) => [name, typeof value === 'function' ? vi.fn(async () => null) : value]))
  stubbed.fetchUser = vi.fn(async () => user.value)
  stubbed.fetchWorkspaces = vi.fn(async () => ({ workspaces: [] }))
  return stubbed
})

const { shellParts, shellPartsOn, shellSignInPaths } = await import('../src/shellParts')
const { pageModes } = await import('../src/pageModes')
const { routes } = await import('../src/app')
const { default: App } = await import('../src/App.vue')

let app, el
beforeEach(() => {
  user.value = { id: 'u1', addons: ['rooms'] }
  signedIn.mockClear()
  landing.mockClear()
  visited.mockClear()
})
afterEach(() => {
  app?.unmount()
  el?.remove()
})

async function mountAt(path) {
  Object.assign(route, { path, fullPath: path, params: {}, meta: {}, matched: [{ path }] })
  el = document.createElement('div')
  document.body.appendChild(el)
  app = createApp({ render: () => h(App) })
  app.use(createPinia())
  app.component('RouterView', { render: () => null })
  app.component('RouterLink', { render: () => null })
  app.directive('click-outside', {})
  app.config.globalProperties.$route = route
  app.config.globalProperties.$router = router
  app.mount(el)
  for (let i = 0; i < 8; i++) await nextTick()
  await new Promise((resolve) => setTimeout(resolve, 20))
}

const resolved = async (record) => {
  const c = record.component
  return typeof c === 'function' ? c() : c
}

describe('the shell part registry', () => {
  it('holds each add-on\'s part, none of core\'s own, shown only while it is on', () => {
    expect(shellParts().map((p) => p.name)).toEqual(['addon-rooms'])
    expect(shellPartsOn([]).map((p) => p.name)).toEqual([])
    expect(shellPartsOn(['rooms']).map((p) => p.name)).toEqual(['addon-rooms'])
    expect(shellSignInPaths()).toEqual(['/join'])
    expect(pageModes().map((m) => [m.name, m.addOn])).toEqual([['rooms', 'rooms']])
  })

  it('mounts every part\'s pages, an add-on\'s once it is on, a public one signed out', async () => {
    const page = (path) => routes.find((r) => r.path === path)
    expect(page('/invite')).toBeUndefined()
    expect(page('/rooms/new').meta).toEqual({ addOn: 'rooms' })
    expect((await resolved(page('/rooms/new'))).render).toBeTypeOf('function')
    user.value = { id: 'u1', addons: [] }
    expect((await resolved(page('/rooms/new'))).name).toBe('NotFoundView')
    user.value = null
    expect(page('/join').meta).toEqual({ public: true, addOn: 'rooms' })
    expect((await resolved(page('/join'))).name).not.toBe('NotFoundView')
  })

  it('runs an add-on\'s guards only while it is on, and never on a public page', async () => {
    const part = shellParts().find((p) => p.name === 'addon-rooms')
    await part.landing({ path: '/', meta: {} }, { matched: [] })
    expect(landing).toHaveBeenCalledTimes(1)
    await part.landing({ path: '/join', meta: { public: true } }, { matched: [] })
    user.value = { id: 'u1', addons: [] }
    await part.landing({ path: '/', meta: {} }, { matched: [] })
    expect(landing).toHaveBeenCalledTimes(1)
    user.value = { id: 'u1', addons: ['rooms'] }
    part.visited({ path: '/kanban', meta: {} })
    part.visited({ path: '/join', meta: { public: true } })
    await new Promise((resolve) => setTimeout(resolve, 0))
    expect(visited).toHaveBeenCalledTimes(1)
  })
})

describe('an add-on\'s part, read from its slots', () => {
  it('is its pages alone when it has no shell, a redirect kept as it is', async () => {
    const { addOnShellParts } = await import('../src/addons')
    const [part] = addOnShellParts([{ name: 'bare', pages: [{ path: '/bare', redirect: '/' }] }], async () => true)
    expect(part).toEqual({ name: 'addon-bare', addOn: 'bare', pages: [{ path: '/bare', redirect: '/', meta: { addOn: 'bare' } }], landing: undefined, visited: undefined })
  })

  it('is its shell alone when it has no pages', async () => {
    const { addOnShellParts } = await import('../src/addons')
    const signedIn = () => {}
    const [part] = addOnShellParts([{ name: 'quiet', shell: { signedIn } }], async () => true)
    expect(part).toMatchObject({ name: 'addon-quiet', addOn: 'quiet', pages: [], signedIn })
  })
})

describe('the shell with an add-on\'s part', () => {
  it('shows its switch and reads it at sign-in, while it is on', async () => {
    await mountAt('/kanban')
    expect(el.querySelector('[data-test="rooms-switch"]')).not.toBeNull()
    expect(signedIn).toHaveBeenCalled()
    expect(el.querySelector('[data-test="rooms-sidebar"]')).toBeNull()
  })

  it('shows neither while it is off', async () => {
    user.value = { id: 'u1', addons: [] }
    await mountAt('/kanban')
    expect(el.querySelector('[data-test="rooms-switch"]')).toBeNull()
    expect(signedIn).not.toHaveBeenCalled()
  })

  it('shows its page mode\'s sidebar and bar under the mode\'s prefix', async () => {
    await mountAt('/rooms/r1/kanban')
    expect(el.querySelector('[data-test="rooms-sidebar"]')).not.toBeNull()
    expect(el.querySelector('[data-test="rooms-bar"]')).not.toBeNull()
  })

  it('shows no part of its page mode while it is off', async () => {
    user.value = { id: 'u1', addons: [] }
    await mountAt('/rooms/r1/kanban')
    expect(el.querySelector('[data-test="rooms-sidebar"]')).toBeNull()
    expect(el.querySelector('[data-test="rooms-bar"]')).toBeNull()
  })
})
