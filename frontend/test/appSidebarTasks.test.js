// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * Your own sidebar's Tasks, as a team's: the Kanban icon, lit on the board and
 * the Active list, opening the board when it was the last pick on a large
 * screen and the list otherwise.
 */

import { describe, it, expect, vi, afterEach } from 'vitest'
import { createApp, h, nextTick, reactive } from 'vue'
import { createPinia } from 'pinia'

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
  return Object.fromEntries(Object.entries(real).map(([name, value]) => [name, typeof value === 'function' ? vi.fn(async () => null) : value]))
})

const { default: App } = await import('../src/App.vue')
const { useTaskView } = await import('../src/composables/useTaskView')

let app, el
afterEach(() => {
  app?.unmount()
  el?.remove()
  useTaskView().rememberBoard(false)
})

const press = async (title) => { el.querySelector(`button[title="${title}"]`).click(); await nextTick() }

async function mount(path) {
  const $route = reactive({ ...route, path, fullPath: path })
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
  app.config.globalProperties.$route = $route
  app.config.globalProperties.$router = router
  app.mount(el)
  await nextTick()
  await nextTick()
  return el.querySelector('[data-test=sidebar-tasks]')
}

const lit = (a) => a.classList.contains('bg-gray-200')

describe('your own sidebar\'s Tasks', () => {
  it('replaces Kanban, with its icon, at every width', async () => {
    let tasks = await mount('/pano')
    await press('Collapse sidebar')
    // Folded to icons, it says nothing; opened, Tasks.
    expect(tasks.textContent.trim()).toBe('')
    await press('Expand sidebar')
    tasks = el.querySelector('[data-test=sidebar-tasks]')
    expect(tasks.textContent.trim()).toBe('Tasks')
    expect(tasks.className).not.toContain('hidden')
    expect(tasks.querySelector('path').getAttribute('d')).toMatch(/^M4 5a1 1 0 011-1h3/)
    expect([...el.querySelectorAll('a')].some((a) => a.textContent.trim() === 'Kanban')).toBe(false)
    expect(lit(tasks)).toBe(false)
  })

  it('starts open where a page has room beside it, and as icons on less', async () => {
    const { innerWidth } = window
    try {
      for (const [width, title] of [[1024, 'Collapse sidebar'], [1023, 'Expand sidebar']]) {
        window.innerWidth = width
        await mount('/pano')
        expect(el.querySelector(`button[title="${title}"]`), `at ${width}px`).not.toBeNull()
        app.unmount()
        el.remove()
      }
    } finally {
      window.innerWidth = innerWidth
    }
  })

  it('lists the tasks by status only while folded to icons', async () => {
    const lists = () => ['scheduled', 'pending', 'notstarted', 'ongoing', 'completed']
      .filter((s) => el.querySelector(`a[href="/tasks/${s}"]`))
    await mount('/pano')
    await press('Collapse sidebar')
    expect(lists()).toEqual(['scheduled', 'pending', 'notstarted', 'ongoing', 'completed'])
    await press('Expand sidebar')
    expect(lists()).toEqual([])
    expect([...el.querySelectorAll('span')].some((s) => s.textContent.trim() === 'Tasks' && s.classList.contains('text-[11px]'))).toBe(false)
  })

  it('is lit on the board and the Active list, not on a list with its own entry', async () => {
    expect(lit(await mount('/kanban/chat/w1/t1'))).toBe(true)
    app.unmount(); el.remove()
    expect(lit(await mount('/tasks/active'))).toBe(true)
    app.unmount(); el.remove()
    expect(lit(await mount('/tasks/ongoing'))).toBe(false)
  })

  it('opens the list, or the board once that was the last pick on a large screen', async () => {
    expect((await mount('/pano')).getAttribute('href')).toBe('/tasks/active')
    app.unmount(); el.remove()
    useTaskView().rememberBoard(true)
    expect((await mount('/pano')).getAttribute('href')).toBe('/kanban')
    app.unmount(); el.remove()
    const width = window.innerWidth
    Object.defineProperty(window, 'innerWidth', { configurable: true, value: 900 })
    try {
      expect((await mount('/pano')).getAttribute('href')).toBe('/tasks/active')
    } finally {
      Object.defineProperty(window, 'innerWidth', { configurable: true, value: width })
    }
  })
})
