// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * Pages opened, or read again, while the server is away: each says so, shows
 * itself once the server answers, and never drops what somebody is typing. An
 * answer such as "gone" is still said at once.
 */

import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { createApp, h, nextTick, reactive, ref } from 'vue'
import { createPinia } from 'pinia'

const push = vi.fn()
const route = reactive({ path: '', params: {}, query: {}, fullPath: '' })
vi.mock('vue-router', () => ({
  useRoute: () => route,
  useRouter: () => ({ push, replace: vi.fn(), back: vi.fn(), currentRoute: ref(route) }),
}))

const isConnected = ref(false)
const connect = vi.fn()
vi.mock('../src/useEventBus', () => ({
  useEventBus: () => ({ connect, disconnect() {}, onEvent: () => () => {}, events: ref([]), isConnected }),
}))
vi.mock('../src/composables/useSpeechToText', () => ({
  useSpeechToText: () => ({
    isRecording: ref(false), isTranscribing: ref(false), isModelLoading: ref(false), modelProgress: ref(0),
    error: ref(null), isSupported: ref(false), toggleRecording: vi.fn(),
  }),
}))
vi.mock('../src/composables/useCachedTasks', async (importOriginal) => ({
  ...(await importOriginal()),
  cacheTask() {}, cacheTasks() {}, cacheTaskUpdate: (_c, now, next) => ({ ...now, ...next }), sharedCache: () => null,
}))

/** What the server does with every read: answers, or fails with this error. */
let failure = null
const cache = vi.hoisted(() => ({ tasks: [], paint: false }))
vi.mock('../src/composables/useCachedReads', async (importOriginal) => ({
  ...(await importOriginal()),
  readAllCachedTasks: async () => cache.tasks,
  readCachedTasks: async () => cache.tasks,
  readCachedTask: async (_db, _w, id) => cache.tasks.find((t) => t.id === id) ?? null,
  shouldPaintCache: () => cache.paint,
}))
const away = () => Object.assign(new Error('Failed'), { status: 502 })
const answers = (body) => vi.fn(async () => {
  if (failure) throw failure
  return structuredClone(body)
})
const WORKSPACE = { id: 'w1', name: 'ops', description: 'the mission', workingDirectory: '/srv/ops', slack: { enabled: true, installed: false } }
const TASK = { id: 't1', workspaceId: 'w1', title: 'Ship it', body: 'the body', status: 'notstarted', assignee: 'human', messages: [], toolCalls: [], createdAt: '2026-12-01T00:00:00Z' }
const api = {
  getWorkspace: answers({ workspace: WORKSPACE }),
  fetchWorkspaces: answers({ workspaces: [WORKSPACE] }),
  getTask: answers({ task: TASK }),
  fetchTasks: answers({ tasks: [TASK] }),
  fetchGlobalTasks: answers({ tasks: [TASK] }),
  fetchTaskCounts: answers({ notstarted: 1 }),
  fetchTaskOverview: answers({ workspaces: [{ workspaceId: 'w1', tasks: [TASK], counts: { notstarted: 1 } }] }),
  fetchWorkspaceSession: answers({ id: 's1', kind: 'claude-code', status: 'running' }),
  updateScheduledTask: vi.fn(async () => ({ task: TASK })),
  respondToTask: vi.fn(async () => ({ task: TASK })),
  fetchGlobalTaskStats: answers({ pendingTasks: 0 }),
  fetchEvents: answers({ events: [{ id: 'e1', name: 'shipped' }] }),
  fetchWorkflows: answers({ workflows: [{ id: 'f1', name: 'release' }] }),
  fetchUser: answers({ id: 'u1', name: 'Ada', email: 'ada@example.org' }),
  getGitHubConnection: answers({ enabled: true, installations: [] }),
  getGitLabConnection: answers({ enabled: false }),
  setWorkspaceSlackChannel: vi.fn(async () => ({})),
}
vi.mock('../src/api', async (importOriginal) => ({
  ...(await importOriginal()),
  ...Object.fromEntries(Object.keys(api).map((name) => [name, (...a) => api[name](...a)])),
  fetchMachines: async () => ({ machines: [] }),
  getTaskPlan: async () => null,
}))

const stub = { render: () => null }
vi.mock('../src/components/StartAgentPanel.vue', () => ({ default: stub }))

const views = {}
for (const [name, load] of Object.entries({
  workspace: () => import('../src/views/WorkspaceDetailView.vue'),
  task: () => import('../src/views/TaskDetailView.vue'),
  settings: () => import('../src/views/WorkspaceSettingsView.vue'),
  form: () => import('../src/views/TaskFormView.vue'),
  list: () => import('../src/views/TaskListView.vue'),
  board: () => import('../src/views/KanbanBoardView.vue'),
  home: () => import('../src/views/WorkspaceView.vue'),
  account: () => import('../src/views/AccountSettingsView.vue'),
  feed: () => import('../src/components/TaskFeed.vue'),
})) views[name] = (await load()).default
const { resetGitHosts } = await import('../src/composables/useGitHosts')
const { SERVER_AWAY } = await import('../src/composables/useServerWait')
const { useWorkspaceStore } = await import('../src/stores/workspaceStore')
const { useToasts } = await import('../src/composables/useToasts')

const pass = async (ms = 0) => { for (let i = 0; i < 6; i += 1) { await vi.advanceTimersByTimeAsync(i ? 0 : ms); await nextTick() } }
const back = async () => { failure = null; await pass(2000); await pass(4000) }
let app
let el
let pinia

async function open(name, at, { props = {}, child = stub, keep = false } = {}) {
  Object.assign(route, { params: {}, query: {}, ...at, fullPath: at.path })
  el = document.createElement('div')
  document.body.append(el)
  app = createApp({ render: () => h(views[name], props) })
  if (!keep) pinia = createPinia()
  app.use(pinia)
  app.component('RouterLink', { setup: (_, { slots }) => () => h('a', {}, slots.default?.()) })
  app.component('RouterView', child)
  app.directive('click-outside', {})
  app.mount(el)
  await pass(30)
}
const type = async (field, text) => { field.value = text; field.dispatchEvent(new Event('input')); await nextTick() }
const field = (selector) => el.querySelector(selector)

beforeEach(() => {
  vi.useFakeTimers()
  vi.clearAllMocks()
  vi.spyOn(console, 'error').mockImplementation(() => {})
  vi.spyOn(Math, 'random').mockReturnValue(0)
  // A call not mocked above would fail in its own time, and trip the breaker every read waits on.
  vi.stubGlobal('fetch', vi.fn(() => new Promise(() => {})))
  failure = null
  cache.tasks = []
  cache.paint = false
  resetGitHosts()
  isConnected.value = false
  localStorage.clear()
  useToasts().toasts.value = []
})
afterEach(() => {
  app?.unmount()
  el?.remove()
  vi.useRealTimers()
  vi.unstubAllGlobals()
  vi.restoreAllMocks()
})

const PAGES = {
  workspace: { at: { path: '/workspaces/w1', params: { id: 'w1' } }, shown: () => field('h1')?.textContent.includes('ops') },
  task: { at: { path: '/workspaces/w1/tasks/t1', params: { id: 'w1', taskId: 't1' } }, shown: () => el.textContent.includes('Ship it') },
  settings: { at: { path: '/workspaces/w1/settings', params: { id: 'w1' } }, shown: () => field('#workspaceName')?.value === 'ops' },
  list: { at: { path: '/tasks/notstarted', params: { filter: 'notstarted' } }, shown: () => el.textContent.includes('Ship it') },
  board: { at: { path: '/workspaces/w1/board', params: { id: 'w1' } }, shown: () => el.textContent.includes('Ship it') },
  home: { at: { path: '/' }, shown: () => el.textContent.includes('ops') },
}

describe('a page opened while the server is away', () => {
  it.each(Object.entries(PAGES))('%s says so, and shows itself once the server answers', async (name, { at, shown }) => {
    failure = away()
    await open(name, at)
    expect(el.textContent).toContain(SERVER_AWAY)
    expect(shown()).toBeFalsy()
    await back()
    expect(shown()).toBe(true)
    expect(el.textContent).not.toContain(SERVER_AWAY)
    expect(useToasts().toasts.value).toEqual([])
    expect(push).not.toHaveBeenCalled()
  })

  it('draws the connections of a page opened on them', async () => {
    api.getGitHubConnection.mockImplementation(async () => { if (failure) throw failure; return { enabled: true, installations: [{ installationId: 7, account: 'octo-ops' }] } })
    failure = away()
    await open('account', { path: '/settings', query: { tab: 'connections' } })
    expect(el.textContent).not.toContain('octo-ops')
    await back()
    expect(el.textContent).toContain('octo-ops')
    api.getGitHubConnection.mockImplementation(async () => { if (failure) throw failure; return { enabled: true, installations: [] } })
  })

  it('names the tasks\' workspaces on the board of every workspace', async () => {
    failure = away()
    await open('board', { path: '/kanban' })
    await back()
    await back()
    expect(el.textContent).toContain('Ship it')
    expect(el.textContent).toContain('ops')
  })

  it.each([['board', { path: '/kanban' }], ['list', PAGES.list.at]])('%s shows its tasks when only the workspaces fail outright', async (name, at) => {
    api.fetchWorkspaces.mockRejectedValueOnce(Object.assign(new Error('Failed'), { status: 500 }))
    await open(name, at)
    expect(el.textContent).toContain('Ship it')
  })

  it('keeps the workspaces it asked for when it is left before they arrive', async () => {
    let answer
    api.fetchWorkspaces.mockImplementationOnce(() => new Promise((resolve) => { answer = resolve }))
    await open('home', { path: '/' })
    const store = useWorkspaceStore(pinia)
    app.unmount()
    app = null
    answer({ workspaces: [WORKSPACE] })
    await pass()
    expect(store.workspaces.map((w) => w.id)).toEqual(['w1'])
    expect(store.loading).toBe(false)
  })

  it('fills in the account\'s profile, and offers its connections', async () => {
    failure = away()
    await open('account', { path: '/settings', query: { tab: 'profile' } })
    expect(field('[data-test="profile-email"]').value).toBe('')
    expect(field('[data-test="settings-tab-connections"]')).toBeNull()
    await back()
    expect(field('[data-test="profile-email"]').value).toBe('ada@example.org')
    expect(field('[data-test="settings-tab-connections"]')).not.toBeNull()
  })

  it('says the task list is not there yet, rather than that it is empty', async () => {
    failure = new TypeError('Failed to fetch')
    await open('feed', { path: '/workspaces/w1' }, { props: { workspaceId: 'w1' } })
    expect(el.textContent).toContain(SERVER_AWAY)
    expect(el.textContent).not.toContain('No ongoing tasks found.')
    await back()
    expect(el.textContent).toContain('Ship it')
    expect(useToasts().toasts.value).toEqual([])
  })
})

describe('what a page waits for beside its content', () => {
  const cached = { ...TASK, title: 'From this device' }

  it('shows the board kept on this device meanwhile, and follows the stream at once', async () => {
    cache.tasks = [cached]
    cache.paint = true
    failure = away()
    await open('board', { path: '/kanban' })
    expect(el.textContent).toContain('From this device')
    expect(connect).toHaveBeenCalled()
  })

  it('loads more once the first page is there, and not before', async () => {
    cache.tasks = Array.from({ length: 30 }, (_, i) => ({ ...cached, id: `c${i}` }))
    cache.paint = true
    failure = away()
    await open('list', PAGES.list.at)
    const more = () => [...el.querySelectorAll('button')].find((b) => /load more/i.test(b.textContent))
    more().click()
    await pass()
    const page = (n) => ({ tasks: Array.from({ length: 50 }, (_, i) => ({ ...TASK, id: `${n}-${i}` })) })
    api.fetchGlobalTasks.mockImplementation(async ({ offset }) => { if (failure) throw failure; return page(offset) })
    await back()
    api.fetchGlobalTasks.mockClear()
    more().click()
    await pass()
    expect(api.fetchGlobalTasks.mock.calls.map(([q]) => q.offset)).toEqual([50])
  })

  it('keeps the button of a newer load more when an older one ends', async () => {
    const page = (n) => ({ tasks: Array.from({ length: 10 }, (_, i) => ({ ...TASK, id: `${n}-${i}` })) })
    const late = []
    api.fetchGlobalTasks.mockImplementation(({ offset }) => (offset === 0 ? Promise.resolve(page(0)) : new Promise((resolve) => { late.push(() => resolve(page(offset))) })))
    await open('list', PAGES.list.at)
    const more = async () => { [...el.querySelectorAll('button')].find((b) => /load/i.test(b.textContent))?.click(); await pass() }
    await more()
    route.params = { filter: 'completed' }
    await pass()
    await more()
    expect(late.length).toBe(2)
    late[0]()
    await pass()
    await more()
    expect(late.length).toBe(2)
    api.fetchGlobalTasks.mockImplementation(async () => { if (failure) throw failure; return structuredClone({ tasks: [TASK] }) })
  })

  it('keeps the home page\'s list up when it is opened again', async () => {
    await open('home', { path: '/' })
    app.unmount()
    el.remove()
    failure = away()
    await open('home', { path: '/' }, { keep: true })
    expect(PAGES.home.shown()).toBe(true)
    expect(el.textContent).not.toContain(SERVER_AWAY)
  })

  it('sends nothing of the task opened meanwhile, whose turn never ended', async () => {
    const working = { ...TASK, status: 'ongoing', assignee: 'agent', messages: [{ id: 'm1', sender: 'human', text: 'go on', createdAt: '2026-12-01T00:00:00Z' }] }
    api.getWorkspace.mockResolvedValueOnce({ workspace: { ...WORKSPACE, agentConnected: true, agentSupportsStop: true } })
    api.getTask.mockResolvedValueOnce({ task: working })
    localStorage.setItem('agentrq:queued:w1:t2', JSON.stringify([{ id: 'q1', text: 'for later', atts: [] }]))
    await open('task', PAGES.task.at)
    expect(el.textContent).toContain('go on')
    failure = away()
    route.params = { id: 'w1', taskId: 't2' }
    await pass(10)
    expect(el.textContent).not.toContain('go on')
    expect(api.respondToTask).not.toHaveBeenCalled()
    expect(localStorage.getItem('agentrq:queued:w1:t2')).toContain('for later')
  })

  it('fills the home page\'s cards', async () => {
    failure = away()
    await open('home', { path: '/' })
    const tries = api.fetchTaskOverview.mock.calls.length
    await back()
    expect(api.fetchTaskOverview.mock.calls.length).toBeGreaterThan(tries)
  })

  it('offers Git Sync in the settings', async () => {
    failure = away()
    await open('settings', PAGES.settings.at)
    await back()
    expect(el.textContent).toContain('Git Sync')
  })

  it('shows the task opened meanwhile, never the one before under its address', async () => {
    await open('task', PAGES.task.at)
    expect(el.textContent).toContain('Ship it')
    failure = away()
    route.params = { id: 'w1', taskId: 't2' }
    await pass(10)
    expect(el.textContent).not.toContain('Ship it')
    expect(el.textContent).toContain(SERVER_AWAY)

    cache.tasks = [{ ...cached, id: 't3' }]
    route.params = { id: 'w1', taskId: 't3' }
    await pass(10)
    expect(el.textContent).toContain('From this device')
  })
})

describe('an answer that comes late', () => {
  const later = () => {
    let settle
    const promise = new Promise((resolve, reject) => { settle = { resolve, reject } })
    return { promise, ...settle }
  }
  const page = (id) => ({ tasks: Array.from({ length: 10 }, (_, i) => ({ ...TASK, id: `${id}-${i}`, title: `${id} task ${i}` })) })
  const more = () => [...el.querySelectorAll('button')].find((b) => /load/i.test(b.textContent))

  it('never shows the task left again under the address of the one gone back to', async () => {
    await open('task', PAGES.task.at)
    const other = later()
    api.getTask.mockImplementationOnce(() => other.promise)
    route.params = { id: 'w1', taskId: 't2' }
    await pass()
    route.params = { id: 'w1', taskId: 't1' }
    await pass()
    other.resolve({ task: { ...TASK, id: 't2', title: 'The other one' } })
    await pass()
    expect(el.textContent).toContain('Ship it')
    expect(el.textContent).not.toContain('The other one')
  })

  it.each([
    ['feed', 'fulfilled'], ['feed', 'rejected'], ['board', 'fulfilled'], ['board', 'rejected'],
  ])('leaves no page of the workspace before in the %s (%s)', async (name, outcome) => {
    const late = later()
    api.fetchTasks.mockImplementation((id, { offset }) => (offset ? late.promise : Promise.resolve(page(id))))
    const props = reactive({ workspaceId: 'w1' })
    await open(name, PAGES.board.at, { props: name === 'feed' ? props : {} })
    more().click()
    await pass()
    props.workspaceId = 'w2'
    route.params = { id: 'w2' }
    await pass()
    expect(el.textContent).toContain('w2 task 1')
    if (outcome === 'fulfilled') late.resolve(page('late'))
    else late.reject(away())
    await pass()
    expect(el.textContent).not.toContain('late task')
    expect(useToasts().toasts.value).toEqual([])
    api.fetchTasks.mockImplementation(async () => { if (failure) throw failure; return structuredClone({ tasks: [TASK] }) })
  })
})

describe('a task that cannot be read', () => {
  const status = (n) => Object.assign(new Error('Failed to fetch task'), { status: n })
  const visit = async (id) => { route.params = { id: 'w1', taskId: id }; await pass(10) }

  it.each([[404, 'Task not found'], [500, 'The task didn\'t load']])('takes the one before off the screen (%i)', async (code, says) => {
    await open('task', PAGES.task.at)
    api.getTask.mockRejectedValueOnce(status(code))
    await visit('t2')
    expect(el.textContent).not.toContain('Ship it')
    expect(el.textContent).toContain(says)
    expect(field('textarea')).toBeNull()
  })

  it('is not shown as this device last had it, with no way to try again', async () => {
    await open('task', PAGES.task.at)
    cache.tasks = [{ ...TASK, id: 't2', title: 'From this device' }]
    api.getTask.mockRejectedValueOnce(status(500))
    await visit('t2')
    expect(el.textContent).not.toContain('From this device')
    expect(field('[data-test="task-retry"]')).not.toBeNull()
  })

  it('is gone, though it was on screen before the one opened meanwhile', async () => {
    await open('task', PAGES.task.at)
    api.getTask.mockRejectedValueOnce(status(500))
    await visit('t2')
    cache.tasks = [{ ...TASK, title: 'From this device' }]
    api.getTask.mockRejectedValueOnce(status(404))
    await visit('t1')
    expect(el.textContent).toContain('Task not found')
    expect(el.textContent).not.toContain('From this device')
  })

  it('sends one queued message, not two, when the answer ends a turn this device thought was running', async () => {
    const message = (n, more) => ({ id: `m${n}`, text: `said ${n}`, createdAt: `2026-12-01T00:00:0${n}Z`, ...more })
    const running = { ...TASK, id: 't2', status: 'ongoing', assignee: 'agent', messages: [message(1, { sender: 'human' })] }
    const ended = { ...running, messages: [...running.messages, message(2, { sender: 'agent' })] }
    api.getWorkspace.mockImplementation(async () => ({ workspace: { ...WORKSPACE, agentConnected: true, agentSupportsStop: true } }))
    cache.tasks = [running]
    localStorage.setItem('agentrq:queued:w1:t2', JSON.stringify([{ id: 'q1', text: 'first', atts: [] }, { id: 'q2', text: 'second', atts: [] }]))
    await open('task', PAGES.task.at)
    let answer
    api.getTask.mockImplementationOnce(() => new Promise((resolve) => { answer = resolve }))
    await visit('t2')
    await pass(300)
    expect(el.textContent).toContain('said 1')
    expect(api.respondToTask).not.toHaveBeenCalled()
    answer({ task: ended })
    await pass(10)
    expect(api.respondToTask.mock.calls.map((c) => c[3])).toEqual(['first'])
    api.getWorkspace.mockImplementation(async () => { if (failure) throw failure; return structuredClone({ workspace: WORKSPACE }) })
  })

  it('is tried again by hand', async () => {
    api.getTask.mockRejectedValueOnce(status(500))
    await open('task', PAGES.task.at)
    field('[data-test="task-retry"]').click()
    await pass(10)
    expect(el.textContent).toContain('Ship it')
    expect(field('[data-test="task-failed"]')).toBeNull()
  })

  it('is not shown from this device once the server says it is gone', async () => {
    cache.tasks = [{ ...TASK, title: 'From this device' }]
    api.getTask.mockRejectedValueOnce(status(404))
    await open('task', PAGES.task.at)
    expect(el.textContent).not.toContain('From this device')
    expect(el.textContent).toContain('Task not found')
  })

  it.each([404, 500])('stays while it is on screen already (%i)', async (code) => {
    await open('task', PAGES.task.at)
    isConnected.value = true
    await pass(10)
    isConnected.value = false
    await pass()
    api.getTask.mockRejectedValueOnce(status(code))
    isConnected.value = true
    await pass(10)
    expect(api.getTask.mock.calls.length).toBeGreaterThan(1)
    expect(el.textContent).toContain('Ship it')
    expect(useToasts().toasts.value.length).toBe(1)
  })

  it('takes the one before off the screen when its answer is slow to come', async () => {
    await open('task', PAGES.task.at)
    api.getTask.mockImplementationOnce(() => new Promise(() => {}))
    await visit('t2')
    expect(el.textContent).toContain('Ship it')
    await pass(300)
    expect(el.textContent).not.toContain('Ship it')
  })
})

describe('beside what is on screen', () => {
  it('writes the counts during a burst of events that outpaces their read', async () => {
    let n = 0
    api.fetchTaskCounts.mockImplementation(() => new Promise((resolve) => { setTimeout(() => resolve({ ongoing: (n += 1) + 40 }), 300) }))
    const props = reactive({ workspaceId: 'w1', liveEvents: [] })
    await open('feed', { path: '/workspaces/w1' }, { props })
    for (let i = 0; i < 5; i += 1) {
      props.liveEvents = [...props.liveEvents, { type: 'task.updated', payload: { ...TASK, id: `e${i}`, updatedAt: `2026-12-02T00:00:0${i}Z` } }]
      await pass(200)
    }
    expect(el.textContent).toMatch(/4[1-9]/)
    api.fetchTaskCounts.mockImplementation(async () => { if (failure) throw failure; return { notstarted: 1 } })
  })

  it('drags no card on the board of every workspace before its workspace is known', async () => {
    api.fetchWorkspaces.mockImplementationOnce(async () => { throw Object.assign(new Error('Failed'), { status: 500 }) })
    await open('board', { path: '/kanban' })
    expect(el.textContent).toContain('Ship it')
    expect(el.querySelector('[draggable="true"]')).toBeNull()
    app.unmount()
    el.remove()
    await open('board', { path: '/kanban' })
    expect(el.querySelector('[draggable="true"]')).not.toBeNull()
  })
})

describe('a new or edited task', () => {
  it('starts from the defaults the app knows when the workspace cannot be read', async () => {
    pinia = createPinia()
    useWorkspaceStore(pinia).workspaces = [{ ...WORKSPACE, allowAllCommands: true }]
    failure = Object.assign(new Error('Failed'), { status: 500 })
    await open('form', { path: '/workspaces/w1/tasks/new', params: { id: 'w1' } }, { keep: true })
    expect(field('[data-test="task-yolo"]').classList.contains('bg-gray-900')).toBe(true)
  })

  it('leaves a switch off that was turned off by hand before the workspace was read', async () => {
    api.getWorkspace.mockImplementation(async () => { if (failure) throw failure; return { workspace: { ...WORKSPACE, allowAllCommands: true } } })
    failure = away()
    await open('form', { path: '/workspaces/w1/tasks/new', params: { id: 'w1' } })
    const yolo = () => field('[data-test="task-yolo"]')
    yolo().click()
    await nextTick()
    yolo().click()
    await back()
    await pass()
    expect(yolo().classList.contains('bg-gray-900')).toBe(false)
    api.getWorkspace.mockImplementation(async () => { if (failure) throw failure; return structuredClone({ workspace: WORKSPACE }) })
  })

  it('takes the workspace\'s other default when one switch is on already', async () => {
    api.getWorkspace.mockImplementation(async () => { if (failure) throw failure; return { workspace: { ...WORKSPACE, clearContextDefault: true } } })
    failure = away()
    await open('form', { path: '/workspaces/w1/tasks/new', params: { id: 'w1' } })
    const on = (name) => field(`[data-test="${name}"]`).classList.contains('bg-gray-900')
    field('[data-test="task-yolo"]').click()
    await back()
    await pass()
    expect([on('task-yolo'), on('task-clear-context')]).toEqual([true, true])
    api.getWorkspace.mockImplementation(async () => { if (failure) throw failure; return structuredClone({ workspace: WORKSPACE }) })
  })

  it('is opened without the session, whose clear context it then keeps as it was', async () => {
    api.fetchWorkspaceSession.mockImplementation(async () => { throw away() })
    api.getTask.mockResolvedValueOnce({ task: { ...TASK, clearContext: true, cronSchedule: '0 9 * * *' } })
    await open('form', { path: '/workspaces/w1/tasks/t1/edit', params: { id: 'w1', taskId: 't1' } })
    expect(field('#taskForm').style.display).toBe('')
    field('#taskForm input').value = 'Renamed'
    field('#taskForm input').dispatchEvent(new Event('input', { bubbles: true }))
    api.getTask.mockResolvedValueOnce({ task: { ...TASK, clearContext: true, cronSchedule: '0 9 * * *' } })
    await pass()
    field('#taskForm').dispatchEvent(new Event('submit', { cancelable: true }))
    await pass()
    expect(api.updateScheduledTask.mock.calls[0][7]).toBe(true)
    api.fetchWorkspaceSession.mockImplementation(async () => { if (failure) throw failure; return null })
  })

  it('knows of the session it can clear once the server is back', async () => {
    failure = away()
    await open('form', { path: '/workspaces/w1/tasks/t1/edit', params: { id: 'w1', taskId: 't1' } })
    await back()
    await back()
    expect(api.fetchWorkspaceSession.mock.calls.length).toBeGreaterThan(1)
  })
})

describe('what somebody is typing while the server is away', () => {
  it('stays in a workspace\'s page when its stream comes back before the server does', async () => {
    const child = { render: () => h('textarea', { id: 'draft' }) }
    await open('workspace', PAGES.task.at, { child })
    field('#draft').value = 'half a reply'
    const draft = field('#draft')
    failure = away()
    isConnected.value = true
    await pass(5000)
    expect(field('#draft'), 'the same box, never drawn again').toBe(draft)
    const { length } = api.getWorkspace.mock.calls
    await back()
    expect(api.getWorkspace.mock.calls.length).toBeGreaterThan(length)
    expect(field('#draft')).toBe(draft)
    expect(field('[data-test="workspace-error"]')).toBeNull()
  })

  it('stays when a read behind the page fails outright', async () => {
    const child = { render: () => h('textarea', { id: 'draft' }) }
    await open('workspace', PAGES.task.at, { child })
    failure = Object.assign(new Error('Failed'), { status: 500 })
    isConnected.value = true
    await pass(100)
    expect(field('#draft')).not.toBeNull()
  })

  it('stays in a new task, whose pickers fill in later', async () => {
    failure = away()
    await open('form', { path: '/workspaces/w1/tasks/new', params: { id: 'w1' } })
    await type(field('textarea'), 'a long brief')
    await back()
    expect(field('textarea').value).toBe('a long brief')
    expect(push).not.toHaveBeenCalled()
    expect(field('header').textContent).toContain('ops')
  })

  it('stays in a new task when the workspace\'s read fails outright, but not when it is gone', async () => {
    failure = Object.assign(new Error('Failed'), { status: 500 })
    await open('form', { path: '/workspaces/w1/tasks/new', params: { id: 'w1' } })
    expect(push).not.toHaveBeenCalled()
    app.unmount()
    failure = Object.assign(new Error('Failed'), { status: 404 })
    await open('form', { path: '/workspaces/w1/tasks/new', params: { id: 'w1' } })
    expect(push).toHaveBeenCalledWith('/workspaces/w1')
  })

  it('is not asked for in a task\'s edit form before the task is read', async () => {
    failure = away()
    await open('form', { path: '/workspaces/w1/tasks/t1/edit', params: { id: 'w1', taskId: 't1' } })
    expect(el.textContent).toContain(SERVER_AWAY)
    expect(field('#taskForm').style.display).toBe('none')
    await back()
    await back()
    expect(field('#taskForm').style.display).toBe('')
    expect(field('textarea').value).toBe('the body')
    expect(document.activeElement).toBe(field('textarea'))
  })

  it('is not asked for in a workspace\'s settings before they are read', async () => {
    failure = away()
    await open('settings', PAGES.settings.at)
    expect(field('form')).toBeNull()
  })

  it('stays in the settings when Slack is linked', async () => {
    await open('settings', PAGES.settings.at)
    await type(field('#workingDirectory'), '/srv/unsaved')
    const click = async (text) => { [...el.querySelectorAll('button')].find((b) => b.textContent.trim() === text).click(); await pass() }
    await click('Slack')
    await click('Advanced Option: Link Slack Channel Manually')
    await type(field('#slackChannelId'), 'C1')
    await type(field('#slackChannelName'), 'ops')
    api.getWorkspace.mockResolvedValueOnce({ workspace: { ...WORKSPACE, slack: { enabled: true, installed: true, channelId: 'C1', channelName: 'ops' } } })
    await click('Link Slack Channel')
    expect(el.textContent).toContain('Linked to Slack')
    await click('General')
    expect(field('#workingDirectory').value).toBe('/srv/unsaved')
  })
})

describe('an answer', () => {
  it('says a workspace is gone, and shows the next one opened', async () => {
    failure = Object.assign(new Error('Failed'), { status: 404 })
    await open('workspace', PAGES.workspace.at)
    expect(field('[data-test="workspace-error"]').textContent).toContain('This workspace does not exist, or it was deleted.')
    await pass(60000)
    expect(api.getWorkspace).toHaveBeenCalledTimes(1)

    failure = null
    route.params = { id: 'w2' }
    await pass(10)
    expect(field('[data-test="workspace-error"]')).toBeNull()
    expect(field('h1').textContent).toContain('ops')
  })

  it('says a task is gone, and asks no more', async () => {
    api.getTask.mockRejectedValueOnce(Object.assign(new Error('Failed'), { status: 404 }))
    await open('task', PAGES.task.at)
    expect(el.textContent).toContain('This task does not exist, or it was deleted or moved.')
    await pass(60000)
    expect(api.getTask).toHaveBeenCalledTimes(1)
    route.params = { id: 'w1', taskId: 't1b' }
    await pass(10)
    expect(el.textContent).toContain('Ship it')
  })

  it('ends the page behind an ended session at once', async () => {
    await open('workspace', PAGES.workspace.at)
    failure = Object.assign(new Error('Failed to fetch workspace'), { status: 401 })
    isConnected.value = true
    await pass(10)
    expect(field('[data-test="workspace-error"]').textContent).toContain('Failed to fetch workspace')
  })
})
