// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * An add-on's page among the operator's (addOnFixture.js's adminPage): in
 * the web build at /admin/<name>, in the menu after core's, only while the
 * server says the add-on is on.
 */
import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { createApp, h } from 'vue'
import { createMemoryHistory, createRouter, RouterView } from 'vue-router'

vi.mock('../addons/index.js', async () => ({ default: [(await import('./addOnFixture.js')).boards] }))

const SESSION = '/admin/v1/session'
let session
const settle = () => new Promise((r) => setTimeout(r, 0))
const apps = []

beforeEach(() => {
  vi.resetModules() // what is on is kept from page to page
  session = () => new Response(JSON.stringify({ id: '00000000001', role: 'sys_superadmin', addons: ['boards'] }))
  vi.stubGlobal('fetch', vi.fn(async (url) => (url === SESSION ? session() : new Response('{}', { status: 404 }))))
})
afterEach(() => {
  apps.splice(0).forEach((app) => app.unmount())
  document.body.innerHTML = ''
  vi.unstubAllGlobals()
})

async function open(path) {
  const { adminPageRoutes } = await import('../src/addons')
  const { default: AdminLayout } = await import('../src/components/AdminLayout.vue')
  const Core = { render: () => h(AdminLayout, null, () => 'core') }
  const router = createRouter({
    history: createMemoryHistory(),
    routes: [{ path: '/admin', redirect: '/admin/hooks' }, { path: '/admin/hooks', component: Core }, { path: '/admin/login', component: { render: () => h('p', 'sign in') } }, ...adminPageRoutes()],
  })
  await router.push(path)
  const el = document.createElement('div')
  document.body.append(el)
  const app = createApp({ render: () => h(RouterView) })
  app.use(router)
  app.mount(el)
  apps.push(app)
  await settle()
  return { el, router }
}
const links = (el) => [...new Set([...el.querySelectorAll('a[href^="/admin/"]')].map((a) => a.getAttribute('href')))]

describe("an add-on's page among the operator's", () => {
  it('opens, and is last in the menu, while the add-on is on', async () => {
    const { el } = await open('/admin/boards')
    expect(el.querySelector('[data-test="board-admin"]')).not.toBeNull()
    expect(links((await open('/admin/hooks')).el)).toEqual(['/admin/hooks', '/admin/config', '/admin/maintenance', '/admin/admins', '/admin/boards'])
  })

  it('goes to the first page, and is not in the menu, while the add-on is off, and opens once it is on', async () => {
    const on = session
    session = () => new Response(JSON.stringify({ id: '00000000001', role: 'sys_superadmin' }))
    const { el, router } = await open('/admin/boards')
    expect(router.currentRoute.value.path).toBe('/admin/hooks')
    expect(links(el)).toEqual(['/admin/hooks', '/admin/config', '/admin/maintenance', '/admin/admins'])
    session = on
    await router.push('/admin/boards')
    await settle()
    expect(el.querySelector('[data-test="board-admin"]')).not.toBeNull()
  })

  it('goes to the sign-in when nobody is signed in', async () => {
    session = () => new Response('{"error":"admin session required"}', { status: 401 })
    expect((await open('/admin/boards')).router.currentRoute.value.path).toBe('/admin/login')
  })

  it('opens when who is signed in cannot be read, and leaves the menu as it is', async () => {
    session = () => new Response('{}', { status: 500 })
    expect((await open('/admin/boards')).el.querySelector('[data-test="board-admin"]')).not.toBeNull()
    expect(links((await open('/admin/hooks')).el)).toEqual(['/admin/hooks', '/admin/config', '/admin/maintenance', '/admin/admins'])
  })
})

it('is in the web build alone, public to the user guard, after core\'s pages', async () => {
  const { routes, adminRoutes } = await import('../src/app')
  expect(adminRoutes.at(-1)).toMatchObject({ path: '/admin/boards', meta: { public: true } })
  expect(routes.some((r) => r.path.startsWith('/admin'))).toBe(false)
})

it('asks nobody in a bundle with no such page', async () => {
  const { setRegisteredAddOns } = await import('../src/addOnRegistry')
  const addons = await import('../src/addons')
  setRegisteredAddOns([{ name: 'plain' }])
  expect(addons.adminPageRoutes([{ name: 'plain' }])).toEqual([])
  const { default: AdminLayout } = await import('../src/components/AdminLayout.vue')
  const router = createRouter({ history: createMemoryHistory(), routes: [{ path: '/', component: AdminLayout }] })
  await router.push('/')
  const app = createApp({ render: () => h(RouterView) })
  app.use(router)
  app.mount(document.body.appendChild(document.createElement('div')))
  apps.push(app)
  await settle()
  expect(fetch.mock.calls.some(([url]) => url === SESSION)).toBe(false)
})
