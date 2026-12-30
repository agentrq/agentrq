// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * Page modes: core's task pages under a route prefix, read through the mode.
 * An add-on brings one (Teams' team mode, tested with Teams); this one, of
 * no add-on, proves the pages read the mode and nothing of a team.
 */

import { describe, it, expect, vi, beforeEach } from 'vitest'
import { createApp, defineComponent, h, reactive, ref } from 'vue'
import { createPinia } from 'pinia'

const push = vi.fn()
const route = reactive({ params: { filter: 'active' }, query: {}, path: '/tasks/active' })
vi.mock('vue-router', () => ({
  useRoute: () => route,
  useRouter: () => ({ push, replace: vi.fn(), currentRoute: ref(route) }),
}))

const busEvents = ref([])
vi.mock('../src/useEventBus', () => ({
  useEventBus: () => ({ connect() {}, disconnect() {}, onEvent: () => () => {}, events: busEvents, isConnected: ref(false) }),
}))
vi.mock('../src/composables/useCachedTasks', () => ({ cacheTasks() {}, sharedCache: () => null }))
vi.mock('../src/composables/useCachedReads', () => ({ readAllCachedTasks: async () => [], shouldPaintCache: () => false }))
const fetchGlobalTasks = vi.fn(async () => ({ tasks: [] }))
vi.mock('../src/api', async (importOriginal) => ({
  ...(await importOriginal()),
  fetchGlobalTasks: (...a) => fetchGlobalTasks(...a),
  fetchWorkspaces: async () => ({ workspaces: [] }),
  fetchTaskCounts: async () => ({}),
}))

const { addPageModes, pageModeAt, pageModeRoutes, pageModes, stripMode } = await import('../src/pageModes')
const { boardReturnPath } = await import('../src/utils/boardReturn')
const { taskListPath, taskPagePath } = await import('../src/composables/taskListPath')
const { default: TaskListView } = await import('../src/views/TaskListView.vue')

// A mode: its prefix, its key, its words, and writable.
const DEMO = /^\/demo\/([^/]+)(?=\/|$)/
const demoWorkspaces = ref(null)
const leave = vi.fn()
const demo = {
  name: 'demo',
  prefix: '/demo/:demoId',
  keyOf: (path) => DEMO.exec(path)?.[1] || '',
  strip: (path) => path.replace(DEMO, '') || '/',
  to: (to, key) => {
    const loc = typeof to === 'string' ? { path: to, query: {} } : { ...to, query: { ...(to.query || {}) } }
    loc.path = `/demo/${key}${stripMode(loc.path)}`
    return loc
  },
  routes: [{ path: '/things', component: { render: () => null } }],
  readOnly: false,
  hiddenViews: ['kanban'],
  title: (query) => (query.room ? `Room ${query.room}` : ''),
  filters: (query) => ({ room: query.room || '' }),
  event: (ev, key) => (ev?.type?.startsWith(`demo.${key}.`) ? { ...ev, type: ev.type.slice(`demo.${key}.`.length) } : null),
  lost: (err) => err?.status === 410,
  use: () => ({ leave }),
  listTasks: vi.fn(async () => ({ tasks: [{ id: 'd1', workspaceId: 'dw', status: 'ongoing', title: 'demo task', createdAt: '2026-09-01T00:00:00Z' }] })),
  workspaces: () => demoWorkspaces.value || [],
  loadedWorkspaces: () => demoWorkspaces.value !== null,
  loadWorkspaces: vi.fn(async () => { demoWorkspaces.value = [{ id: 'dw', name: 'Demo room' }] }),
  parts: {
    actions: defineComponent({ render: () => h('div', { 'data-test': 'demo-actions' }) }),
    empty: defineComponent({ props: { modeKey: String }, render() { return h('p', { 'data-test': 'demo-empty' }, this.modeKey) } }),
  },
}
addPageModes([demo])

const settle = () => new Promise((resolve) => setTimeout(resolve, 30))
let apps = []
async function mount(component) {
  const el = document.createElement('div')
  document.body.appendChild(el)
  const app = createApp({ render: () => h(component) })
  app.use(createPinia())
  app.component('RouterView', { render: () => null })
  app.component('RouterLink', { render: () => null })
  app.directive('click-outside', {})
  app.mount(el)
  apps.push(app)
  await settle()
  return el
}

beforeEach(() => {
  apps.forEach((a) => a.unmount())
  apps = []
  document.body.innerHTML = ''
  vi.clearAllMocks()
  busEvents.value = []
  demoWorkspaces.value = null
  route.params = { filter: 'active' }
  route.query = {}
  route.path = '/demo/k1/tasks/active'
})

describe('the page mode registry', () => {
  it('holds the modes added, none of its own, and a mode of a name already there once', () => {
    addPageModes([{ ...demo, prefix: '/other' }])
    expect(pageModes().map((m) => m.name)).toEqual(['demo'])
    expect(pageModes()[0].prefix).toBe('/demo/:demoId')
  })

  it('finds the mode a path is in, and its key', () => {
    expect(pageModeAt('/teams/tm1/kanban')).toEqual({ mode: null, key: '' })
    expect(pageModeAt('/demo/k1/tasks/active')).toMatchObject({ mode: { name: 'demo' }, key: 'k1' })
    expect(pageModeAt('/tasks/active')).toEqual({ mode: null, key: '' })
    expect(stripMode('/demo/k1/workspaces/w1')).toBe('/workspaces/w1')
    expect(stripMode('/teams/tm1/pano')).toBe('/teams/tm1/pano')
    expect(stripMode('/kanban')).toBe('/kanban')
  })

  it('mounts core\'s task pages under each mode, then its own', () => {
    const page = (path, extra = {}) => ({ path, component: { render: () => null }, ...extra })
    const core = [
      page('/tasks/:filter'), page('/kanban'), page('/kanban/chat/:workspaceId/:taskId'), page('/machines'),
      page('/workspaces/:id', { children: [page('tasks/:taskId'), page('board'), page('settings')] }),
    ]
    const routes = pageModeRoutes(core).filter((r) => r.path.startsWith('/demo/'))
    expect(routes.map((r) => r.path)).toEqual([
      '/demo/:demoId/tasks/:filter', '/demo/:demoId/kanban', '/demo/:demoId/kanban/chat/:workspaceId/:taskId',
      '/demo/:demoId/workspaces/:id', '/demo/:demoId/things',
    ])
    expect(routes[3].children.map((c) => c.path)).toEqual(['tasks/:taskId'])
    expect(routes[0].meta).toBeUndefined()
  })

  it('draws an add-on\'s mode\'s pages only while it is on', async () => {
    const Page = { render: () => null }
    const on = new Set(['rooms'])
    addPageModes([{ ...demo, name: 'room', addOn: 'rooms', prefix: '/rooms/:roomId', routes: [] }])
    const core = [
      { path: '/kanban/chat/:workspaceId/:taskId', components: { default: async () => Page, chat: async () => Page } },
      { path: '/workspaces/:id', component: async () => Page, meta: { remount: true }, children: [{ path: 'tasks/:taskId', component: async () => Page }, { path: 'board' }] },
    ]
    const routes = pageModeRoutes(core, async (name) => on.has(name)).filter((r) => r.path.startsWith('/rooms/'))
    expect(routes.map((r) => [r.path, r.meta])).toEqual([
      ['/rooms/:roomId/kanban/chat/:workspaceId/:taskId', { addOn: 'rooms' }],
      ['/rooms/:roomId/workspaces/:id', { remount: true, addOn: 'rooms' }],
    ])
    expect(routes[1].children.map((c) => [c.path, c.meta])).toEqual([['tasks/:taskId', { addOn: 'rooms' }]])
    expect(await routes[0].components.chat()).toBe(Page)
    expect(await routes[1].children[0].component()).toBe(Page)
    on.clear()
    expect((await routes[1].component()).name).toBe('NotFoundView')
    expect((await routes[0].components.default()).name).toBe('NotFoundView')
  })

  it('keeps the back arrow, the full page and a form\'s board in the mode', () => {
    expect(taskListPath({ path: '/demo/k1/tasks/active/w1/t1', params: { filter: 'active' }, query: { room: '2' } }))
      .toEqual({ path: '/demo/k1/tasks/active', query: { room: '2' } })
    expect(taskPagePath({ path: '/demo/k1/kanban/chat/w1/t1', params: { workspaceId: 'w1', taskId: 't1' } }))
      .toEqual({ path: '/demo/k1/workspaces/w1/tasks/t1', query: {} })
    expect(boardReturnPath('/demo/k1/kanban?room=2')).toBe('/demo/k1/kanban?room=2')
    expect(boardReturnPath('/workspaces/w1/board')).toBe('/workspaces/w1/board')
    // A mode has no workspace's Board tab.
    expect(boardReturnPath('/demo/k1/workspaces/w1/board')).toBe('')
    expect(boardReturnPath('/tasks/active')).toBe('')
  })
})

describe('the task list in a page mode', () => {
  it('reads its tasks and workspaces through the mode, under its title and controls', async () => {
    route.query = { room: '2' }
    const el = await mount(TaskListView)
    expect(demo.loadWorkspaces).toHaveBeenCalled()
    expect(demo.listTasks).toHaveBeenCalledWith('k1', expect.objectContaining({ limit: 10, offset: 0 }), route.query)
    expect(fetchGlobalTasks).not.toHaveBeenCalled()
    expect(el.querySelector('h1').textContent).toBe('Room 2')
    expect(el.querySelector('[data-test="demo-actions"]')).not.toBeNull()
    expect(el.querySelector('[data-test="new-task"]')).toBeNull()
    expect(el.textContent).toContain('demo task')
    expect(el.textContent).toContain('Demo room')
  })

  it('offers nothing to do to a task where the mode only shows them', async () => {
    const actions = async () => (await mount(TaskListView)).querySelectorAll('h3.truncate ~ button, .group button[title]').length
    expect(await actions()).toBeGreaterThan(0)
    demo.readOnly = true
    try {
      expect(await actions()).toBe(0)
    } finally {
      demo.readOnly = false
    }
  })

  it('leaves the workspace off the rows of a page titled by it', async () => {
    demo.loadWorkspaces.mockImplementationOnce(async () => { demoWorkspaces.value = [{ id: 'dw', name: 'Room 2' }] })
    route.query = { room: '2' }
    const el = await mount(TaskListView)
    expect(el.querySelector('h1').textContent).toBe('Room 2')
    expect(el.textContent.match(/Room 2/g)).toHaveLength(1)
  })

  it('shows the mode\'s empty part once it has no workspace', async () => {
    demo.loadWorkspaces.mockImplementationOnce(async () => { demoWorkspaces.value = [] })
    const el = await mount(TaskListView)
    expect(el.querySelector('[data-test="demo-empty"]').textContent).toBe('k1')
  })

  it('opens a task in the mode, with its filters', async () => {
    route.query = { room: '2' }
    const el = await mount(TaskListView)
    el.querySelector('h3.truncate').closest('.group').click()
    expect(push).toHaveBeenCalledWith({ path: '/demo/k1/tasks/active/dw/d1', query: { room: '2' } })
  })

  it('reads its own live events only, and leaves a key that is lost', async () => {
    await mount(TaskListView)
    demo.listTasks.mockClear()
    busEvents.value = [{ type: 'task.created', payload: { id: 'x' } }]
    await settle()
    expect(demo.listTasks).not.toHaveBeenCalled()
    busEvents.value = [...busEvents.value, { type: 'demo.k1.task.created', payload: { id: 'x', workspaceId: 'dw', status: 'ongoing' } }]
    await settle()
    expect(demo.listTasks).toHaveBeenCalled()

    demo.listTasks.mockRejectedValueOnce(Object.assign(new Error('gone'), { status: 410 }))
    route.query = { room: '3' }
    await settle()
    expect(leave).toHaveBeenCalled()
  })

  it('waits for its workspaces while the server is away, and lists its tasks without them when they fail', async () => {
    vi.useFakeTimers()
    const at = async (ms) => { await vi.advanceTimersByTimeAsync(ms) }
    demo.loadWorkspaces.mockRejectedValueOnce(new TypeError('Failed to fetch'))
    const mounting = mount(TaskListView)
    await at(30)
    const el = await mounting
    expect(el.textContent).toContain('The server is not available right now')
    await at(1000)
    await at(30)
    expect(el.textContent).toContain('demo task')

    demoWorkspaces.value = null
    demo.loadWorkspaces.mockRejectedValueOnce(Object.assign(new Error('no'), { status: 500 }))
    const again = mount(TaskListView)
    await at(30)
    expect((await again).textContent).toContain('demo task')
    vi.useRealTimers()
  })

  it('is your own list out of every mode', async () => {
    route.path = '/tasks/active'
    const el = await mount(TaskListView)
    expect(fetchGlobalTasks).toHaveBeenCalled()
    expect(demo.listTasks).not.toHaveBeenCalled()
    expect(el.querySelector('[data-test="demo-actions"]')).toBeNull()
  })
})
