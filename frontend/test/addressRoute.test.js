// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * The shell while the first page's files are still loading: the menu is the
 * one of the page the address names, never your own in place of a team's.
 */

import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { defineComponent, h } from 'vue'
import { createMemoryHistory, useRoute } from 'vue-router'

const user = vi.hoisted(() => ({ read: null }))
vi.mock('../src/useEventBus', async () => {
  const { ref } = await import('vue')
  return { useEventBus: () => ({ connect() {}, disconnect() {}, isConnected: ref(false), events: ref([]), onEvent: () => () => {} }), reopenStreams() {} }
})
vi.mock('../src/api', async (importOriginal) => {
  const real = await importOriginal()
  const mocked = Object.fromEntries(Object.entries(real).map(([name, value]) => [name, typeof value === 'function' ? vi.fn(async () => null) : value]))
  mocked.fetchUser = vi.fn(() => user.read)
  mocked.fetchMachines = vi.fn(async () => ({ machines: [{ id: 'm1' }] }))
  mocked.fetchWorkspaces = vi.fn(async () => ({ workspaces: [] }))
  return mocked
})
vi.mock('../src/composables/useCachedTasks', async (importOriginal) => ({ ...(await importOriginal()), connectCache: vi.fn(async () => null) }))

const { addPageModes } = await import('../src/pageModes')
const { addShellParts } = await import('../src/shellParts')

// What a part of the shell sees of the route.
const seen = (test) => defineComponent({
  setup() {
    const route = useRoute()
    return () => h('div', { 'data-test': test }, `${route.path} ${route.params.roomId ?? ''} ${route.query.q ?? ''}`.trim())
  },
})
const ROOM = /^\/rooms\/([^/]+)(?=\/|$)/
let openPage
const held = new Promise((resolve) => { openPage = () => resolve({ render: () => h('p', { 'data-test': 'page' }, 'page') }) })
addPageModes([{
  name: 'room', addOn: 'rooms', prefix: '/rooms/:roomId',
  keyOf: (path) => ROOM.exec(path)?.[1] || '',
  strip: (path) => path.replace(ROOM, '') || '/',
  to: (to) => to,
  // One whose files are held back, and one for the add-on off: a page loaded
  // in one test stays loaded in the next.
  routes: [{ path: '/held', component: () => held }, { path: '/off', component: () => held }],
  parts: { sidebar: seen('room-sidebar'), bar: seen('room-bar') },
}])
const last = { room: '' }
addShellParts([
  { name: 'plain', pages: [{ path: '/plain', component: { render: () => null } }] },
  { name: 'rooms', addOn: 'rooms', switcher: seen('room-switch'), landing: async (to) => (to.path === '/' && (await last.room) ? { path: `/rooms/${await last.room}/held` } : undefined) },
])
const { createAgentRQApp } = await import('../src/app')
const { setRegisteredAddOns } = await import('../src/addOnRegistry')
setRegisteredAddOns([{ name: 'rooms' }])

const settle = () => new Promise((resolve) => setTimeout(resolve, 30))
const $ = (test) => document.querySelector(`[data-test="${test}"]`)
const ownMenu = () => !!document.querySelector('nav a[href="/pano"]')
let app
async function open(address) {
  const history = createMemoryHistory()
  history.replace(address)
  const made = createAgentRQApp({ history })
  app = made.app
  const el = document.createElement('div')
  document.body.appendChild(el)
  app.mount(el)
  await settle()
  return made.router
}

beforeEach(() => {
  user.read = Promise.resolve({ id: 'u1', name: 'Ada', addons: ['rooms'] })
  last.room = ''
})
afterEach(() => {
  app?.unmount()
  document.body.innerHTML = ''
})

describe('the shell before the first page has loaded', () => {
  it('has no menu until the user is read, on a page of an add-on', async () => {
    let answer
    user.read = new Promise((resolve) => { answer = resolve })
    await open('/rooms/r1/held')
    expect(ownMenu()).toBe(false)
    expect($('room-sidebar')).toBeNull()
    answer({ id: 'u1', addons: ['rooms'] })
    await settle()
    expect(ownMenu()).toBe(false)
    expect($('room-sidebar').textContent).toBe('/rooms/r1/held r1')
  })

  it('has your own menu at once on a page of yours', async () => {
    user.read = new Promise(() => {})
    await open('/pano')
    expect(ownMenu()).toBe(true)
  })

  it('has your own menu on an add-on\'s page while the add-on is off', async () => {
    user.read = Promise.resolve({ id: 'u1', addons: [] })
    await open('/rooms/r1/off')
    expect(ownMenu()).toBe(true)
    expect($('room-sidebar')).toBeNull()
  })

  it('has the menu of where a shell part sends the home page, and none until that is known', async () => {
    let answer
    last.room = new Promise((resolve) => { answer = resolve })
    await open('/')
    expect($('room-switch')).not.toBeNull()
    expect(ownMenu()).toBe(false)
    answer('r2')
    await settle()
    expect($('page')).toBeNull()
    expect(ownMenu()).toBe(false)
    expect($('room-sidebar').textContent).toBe('/rooms/r2/held r2')
  })

  it('has your own menu once the home page is known to lead to a page of yours', async () => {
    await open('/')
    expect(ownMenu()).toBe(true)
  })

  it('has no menu on the way to the sign-in page', async () => {
    user.read = Promise.resolve(null)
    await open('/rooms/r1/held')
    expect(ownMenu()).toBe(false)
  })

  // Last: it lets the page load, for good.
  it('gives every part of the add-on\'s the address, and keeps them as the page opens', async () => {
    const router = await open('/rooms/r1/held?q=a')
    expect($('page')).toBeNull()
    for (const part of ['room-sidebar', 'room-switch', 'room-bar']) expect($(part).textContent, part).toBe('/rooms/r1/held r1 a')
    const sidebar = $('room-sidebar')
    openPage()
    await settle()
    expect($('page')).not.toBeNull()
    expect($('room-sidebar')).toBe(sidebar)
    await router.push('/rooms/r3/held')
    await settle()
    expect($('room-sidebar').textContent).toBe('/rooms/r3/held r3')
    // Out of the add-on's pages and in again, with the app long open.
    await router.push('/plain')
    await settle()
    expect(ownMenu()).toBe(true)
    await router.push('/rooms/r4/held')
    await settle()
    expect($('room-sidebar').textContent).toBe('/rooms/r4/held r4')
  })
})
