// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * The lists behind the sidebar's links, and a workspace's own list, offer the
 * same row actions and the same load more.
 *
 * They drifted once: the sidebar's rows had no edit or delete, and its load more
 * blanked the list while the next page loaded.
 */

import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { createApp, h, reactive, ref } from 'vue'
import { createPinia } from 'pinia'

const push = vi.fn()
const replace = vi.fn()
const route = reactive({ params: { filter: 'notstarted' }, query: {} })
vi.mock('vue-router', () => ({
  useRoute: () => route,
  useRouter: () => ({ push, replace, currentRoute: ref(route) }),
}))

const busEvents = ref([])
const busConnected = ref(false)
vi.mock('../src/useEventBus', () => ({
  useEventBus: () => ({ connect() {}, disconnect() {}, onEvent: () => () => {}, events: busEvents, isConnected: busConnected }),
}))

vi.mock('../src/composables/useCachedTasks', () => ({
  cacheTasks() {},
  sharedCache: () => null,
}))

const readAllCachedTasks = vi.fn(async () => [])
vi.mock('../src/composables/useCachedReads', () => ({
  readAllCachedTasks: (...a) => readAllCachedTasks(...a),
  shouldPaintCache: () => false,
}))

const task = (id, workspaceId = 'w1', status = 'notstarted') => ({
  id, workspaceId, status, title: `task ${id}`, assignee: 'agent', createdAt: '2026-09-01T00:00:00Z',
})

const WORKSPACES = [
  { id: 'w1', name: 'Ops' },
  { id: 'w2', name: 'Old', archivedAt: '2026-01-01T00:00:00Z' },
  { id: 'w3', name: 'Billing' },
]

let pages = []
const byPage = async ({ offset }) => ({ tasks: pages[offset === 0 ? 0 : 1] || [] })
const fetchGlobalTasks = vi.fn(byPage)
let fetchTasksPages = []
let notStartedCount = 12
const fetchTasks = vi.fn(async () => ({ tasks: fetchTasksPages.shift() || [] }))
const deleteTask = vi.fn(async () => ({}))
const moveTask = vi.fn(async () => ({}))
const updateTaskOrder = vi.fn(async () => ({}))
const updateTaskAssignee = vi.fn(async () => ({}))
const updateTaskStatus = vi.fn(async () => ({}))
const sendPermissionVerdict = vi.fn(async () => ({}))
const fetchTeamTasks = vi.fn(async () => ({ tasks: [] }))
const fetchTeamWorkspaces = vi.fn(async () => ({ workspaces: [] }))

vi.mock('../src/api', async (importOriginal) => ({
  ...(await importOriginal()),
  fetchGlobalTasks: (...a) => fetchGlobalTasks(...a),
  fetchWorkspaces: async () => ({ workspaces: WORKSPACES }),
  fetchTasks: (...a) => fetchTasks(...a),
  fetchTaskCounts: async () => ({ notstarted: notStartedCount }),
  deleteTask: (...a) => deleteTask(...a),
  moveTask: (...a) => moveTask(...a),
  updateTaskOrder: (...a) => updateTaskOrder(...a),
  updateTaskAssignee: (...a) => updateTaskAssignee(...a),
  updateTaskStatus: (...a) => updateTaskStatus(...a),
  sendPermissionVerdict: (...a) => sendPermissionVerdict(...a),
  fetchTeamTasks: (...a) => fetchTeamTasks(...a),
  fetchTeamWorkspaces: (...a) => fetchTeamWorkspaces(...a),
}))

const { default: TaskListView } = await import('../src/views/TaskListView.vue')
const { default: TaskFeed } = await import('../src/components/TaskFeed.vue')
const { useWorkspaceStore } = await import('../src/stores/workspaceStore')
const { openRow } = await import('../src/components/TaskSwipeRow.vue')

const settle = () => new Promise((resolve) => setTimeout(resolve, 30))
let apps = []

async function mount(component, props = {}) {
  const el = document.createElement('div')
  document.body.appendChild(el)
  const app = createApp({ render: () => h(component, props) })
  app.use(createPinia())
  app.component('RouterView', { render: () => null })
  app.component('RouterLink', { render: () => null })
  app.directive('click-outside', {})
  app.mount(el)
  apps.push(app)
  await settle()
  return el
}

const rows = (el) => [...el.querySelectorAll('h3.truncate')].map((n) => n.textContent.trim())
const rowOf = (el, title) => [...el.querySelectorAll('h3.truncate')].find((n) => n.textContent.trim() === title).closest('.group')
const button = (el, text) => [...document.querySelectorAll('button')].find((b) => b.textContent.trim() === text)

beforeEach(() => {
  apps.forEach((a) => a.unmount())
  apps = []
  document.body.innerHTML = ''
  localStorage.clear()
  vi.clearAllMocks()
  notStartedCount = 12
  route.params = { filter: 'notstarted' }
  route.query = {}
  route.path = '/tasks/notstarted'
  busEvents.value = []
  busConnected.value = false
  fetchGlobalTasks.mockImplementation(byPage)
  readAllCachedTasks.mockImplementation(async () => [])
  pages = [
    [...Array.from({ length: 9 }, (_, i) => task(`a${i}`)), task('arch', 'w2')],
    [task('b0'), task('b1')],
  ]
})

describe('the sidebar task list', () => {
  it('asks the shell for a new task, on every filter', async () => {
    const opened = vi.fn()
    window.addEventListener('open-new-task', opened)
    try {
      for (const filter of ['active', 'scheduled', 'pending', 'notstarted', 'ongoing', 'completed']) {
        route.params = { filter }
        const el = await mount(TaskListView)
        el.querySelector('[data-test="new-task"]').click()
      }
      expect(opened).toHaveBeenCalledTimes(6)
    } finally {
      window.removeEventListener('open-new-task', opened)
    }
  })

  it('offers edit and delete on a row, as a workspace list does', async () => {
    const el = await mount(TaskListView)
    const row = rowOf(el, 'task a0')
    expect(row.querySelector('[title="Edit Task"]')).not.toBeNull()
    expect(row.querySelector('[title="Delete Task"]')).not.toBeNull()

    row.querySelector('[title="Edit Task"]').click()
    expect(push).toHaveBeenCalledWith('/workspaces/w1/tasks/a0/edit')
  })

  it('leaves an archived workspace’s task read-only', async () => {
    const el = await mount(TaskListView)
    const row = rowOf(el, 'task arch')
    expect(row.querySelector('[title="Edit Task"]')).toBeNull()
    expect(row.querySelector('[title="Delete Task"]')).toBeNull()
    expect(row.querySelector('[title="Move Up"]')).toBeNull()
    expect(row.querySelector('[title="Move Task"]')).toBeNull()

    row.dispatchEvent(new MouseEvent('contextmenu', { bubbles: true }))
    await settle()
    expect(button(el, 'Move Task')).toBeUndefined()
  })

  it('deletes after the confirmation, and the row goes', async () => {
    const el = await mount(TaskListView)
    rowOf(el, 'task a1').querySelector('[title="Delete Task"]').click()
    await settle()
    button(el, 'Delete').click()
    await settle()

    expect(deleteTask).toHaveBeenCalledWith('w1', 'a1')
    expect(rows(el)).not.toContain('task a1')
  })

  it('draws every title at a workspace list\'s weight, the open one too', async () => {
    route.params = { filter: 'notstarted', workspaceId: 'w1', taskId: 'a1' }
    const el = await mount(TaskListView)
    const titles = [...el.querySelectorAll('h3.truncate')]
    expect(titles.length).toBeGreaterThan(1)
    for (const h of titles) {
      expect(h.classList.contains('font-medium')).toBe(true)
      expect(h.className).not.toMatch(/font-(semibold|bold|light)/)
    }
  })

  it('closes the open task’s pane when that task is deleted', async () => {
    route.params = { filter: 'notstarted', workspaceId: 'w1', taskId: 'a1' }
    const el = await mount(TaskListView)
    rowOf(el, 'task a1').querySelector('[title="Delete Task"]').click()
    await settle()
    button(el, 'Delete').click()
    await settle()
    expect(push).toHaveBeenCalledWith({ path: '/tasks/notstarted', query: {} })
  })

  it('says so when a delete fails, and keeps the row', async () => {
    deleteTask.mockRejectedValueOnce(new Error('network unreachable'))
    const { useToasts } = await import('../src/composables/useToasts')
    const el = await mount(TaskListView)
    rowOf(el, 'task a1').querySelector('[title="Delete Task"]').click()
    await settle()
    button(el, 'Delete').click()
    await settle()
    expect(useToasts().toasts.value.at(-1).message).toContain('network unreachable')
    expect(rows(el)).toContain('task a1')
  })

  it('moves a task to another workspace from the right-click menu', async () => {
    const el = await mount(TaskListView)
    rowOf(el, 'task a2').dispatchEvent(new MouseEvent('contextmenu', { bubbles: true }))
    await settle()
    button(el, 'Move Task').click()
    await settle()
    button(el, 'Billing').click()
    await settle()
    button(el, 'Move').click()
    await settle()

    expect(moveTask).toHaveBeenCalledWith('w1', 'a2', 'w3')
    expect(rows(el)).not.toContain('task a2')
  })

  it('moves a task from its row too, then Edit and Delete', async () => {
    const el = await mount(TaskListView)
    const row = rowOf(el, 'task a2')
    const titles = [...row.querySelectorAll('button[title]')].map((b) => b.title)
    expect(titles.slice(-3)).toEqual(['Move Task', 'Edit Task', 'Delete Task'])

    row.querySelector('[title="Move Task"]').click()
    await settle()
    button(el, 'Billing').click()
    await settle()
    button(el, 'Move').click()
    await settle()

    expect(moveTask).toHaveBeenCalledWith('w1', 'a2', 'w3')
    expect(rows(el)).not.toContain('task a2')
  })

  it('says so when a move fails', async () => {
    moveTask.mockRejectedValueOnce(new Error('refused'))
    const { useToasts } = await import('../src/composables/useToasts')
    const el = await mount(TaskListView)
    rowOf(el, 'task a2').dispatchEvent(new MouseEvent('contextmenu', { bubbles: true }))
    await settle()
    button(el, 'Move Task').click()
    await settle()
    button(el, 'Billing').click()
    await settle()
    button(el, 'Move').click()
    await settle()
    expect(useToasts().toasts.value.at(-1).message).toContain('refused')
  })

  it('loads more without blanking the rows already shown', async () => {
    let release
    const el = await mount(TaskListView)
    fetchGlobalTasks.mockImplementationOnce(() => new Promise((r) => { release = r }))
    button(el, 'Load More').click()
    await settle()

    expect(rows(el)).toHaveLength(10)
    expect(button(el, 'Loading…')).not.toBeUndefined()

    release({ tasks: pages[1] })
    await settle()
    expect(rows(el)).toHaveLength(12)
    expect(button(el, 'Load More')).toBeUndefined()
  })

  // One piece of activity arrives as a burst of events, each a refresh of its own.
  it('shows each task once when refreshes overlap', async () => {
    const el = await mount(TaskListView)
    const answers = []
    fetchGlobalTasks.mockImplementation(() => new Promise((r) => answers.push(r)))

    busEvents.value = [...busEvents.value, { type: 'reply.received' }]
    await settle()
    busEvents.value = [...busEvents.value, { type: 'task.updated' }]
    await settle()
    expect(answers).toHaveLength(2)

    answers[0]({ tasks: pages[0] })
    await settle()
    answers[1]({ tasks: pages[0] })
    await settle()
    expect(rows(el)).toHaveLength(10)
  })

  it('drops an older refresh that answers after a newer one', async () => {
    const el = await mount(TaskListView)
    const answers = []
    fetchGlobalTasks.mockImplementation(() => new Promise((r) => answers.push(r)))

    busEvents.value = [...busEvents.value, { type: 'task.updated' }]
    await settle()
    busEvents.value = [...busEvents.value, { type: 'task.deleted' }]
    await settle()

    answers[1]({ tasks: [task('fresh')] })
    await settle()
    answers[0]({ tasks: pages[0] })
    await settle()
    expect(rows(el)).toEqual(['task fresh'])
  })

  it('asks the server once when a newer refresh starts during the cache read', async () => {
    await mount(TaskListView)
    let releaseCache
    readAllCachedTasks.mockImplementationOnce(() => new Promise((r) => { releaseCache = r }))
    fetchGlobalTasks.mockClear()

    busEvents.value = [...busEvents.value, { type: 'task.updated' }]
    await settle()
    busEvents.value = [...busEvents.value, { type: 'reply.received' }]
    await settle()
    releaseCache([])
    await settle()

    expect(fetchGlobalTasks).toHaveBeenCalledTimes(1)
  })

  it('drops a load more that answers after a refresh began', async () => {
    const el = await mount(TaskListView)
    const answers = []
    fetchGlobalTasks.mockImplementation(() => new Promise((r) => answers.push(r)))

    button(el, 'Load More').click()
    await settle()
    busEvents.value = [...busEvents.value, { type: 'task.created' }]
    await settle()

    answers[1]({ tasks: pages[0] })
    await settle()
    answers[0]({ tasks: pages[1] })
    await settle()
    expect(rows(el)).toHaveLength(10)
  })
})

describe('the sidebar task list, when the stream reconnects', () => {
  // Nothing replays what was sent while the stream was down: a task a
  // schedule started meanwhile is on the list only if the list is read again.
  it('re-reads its tasks when the stream reconnects', async () => {
    const el = await mount(TaskListView)
    busConnected.value = true
    await settle()
    expect(fetchGlobalTasks).toHaveBeenCalledTimes(1)

    pages = [[task('cron-run'), ...pages[0]], pages[1]]
    busConnected.value = false
    await settle()
    busConnected.value = true
    await settle()

    expect(fetchGlobalTasks).toHaveBeenCalledTimes(2)
    expect(rows(el)).toContain('task cron-run')
  })

  // A live event while the re-read is in flight starts a newer read: the
  // re-read's older answer, arriving last, is dropped rather than shown.
  it('keeps the read a live event started over a re-read still in flight', async () => {
    const el = await mount(TaskListView)
    busConnected.value = true
    await settle()

    const answers = []
    fetchGlobalTasks.mockImplementation(() => new Promise((r) => answers.push(r)))
    busConnected.value = false
    await settle()
    busConnected.value = true
    await settle()
    busEvents.value = [...busEvents.value, { type: 'task.created' }]
    await settle()
    expect(answers).toHaveLength(2)

    answers[1]({ tasks: [task('cron-run'), ...pages[0]] })
    await settle()
    answers[0]({ tasks: pages[0] })
    await settle()
    expect(rows(el)).toContain('task cron-run')
  })
})

describe('a workspace task list', () => {
  it('uses the same load more, one per group', async () => {
    fetchTasksPages = [Array.from({ length: 10 }, (_, i) => task(`n${i}`)), [task('n10')]]
    const el = await mount(TaskFeed, { workspaceId: 'w1', filter: 'notstarted' })
    expect(rows(el)).toHaveLength(10)

    button(el, 'Load More').click()
    await settle()
    expect(fetchTasks).toHaveBeenLastCalledWith('w1', { status: 'notstarted', limit: 10, offset: 10 })
    expect(rows(el)).toHaveLength(11)
    expect(button(el, 'Load More')).toBeUndefined()
  })

  it('edits under its workspace', async () => {
    fetchTasksPages = [[task('n0')]]
    const el = await mount(TaskFeed, { workspaceId: 'w1', filter: 'notstarted' })
    rowOf(el, 'task n0').querySelector('[title="Edit Task"]').click()
    expect(push).toHaveBeenCalledWith('/workspaces/w1/tasks/n0/edit')
  })

  it('moves from the row, then Edit and Delete', async () => {
    fetchTasksPages = [[task('n0')]]
    const el = await mount(TaskFeed, { workspaceId: 'w1', filter: 'notstarted' })
    const row = rowOf(el, 'task n0')
    const titles = [...row.querySelectorAll('button[title]')].map((b) => b.title)
    expect(titles.slice(-3)).toEqual(['Move Task', 'Edit Task', 'Delete Task'])

    row.querySelector('[title="Move Task"]').click()
    await settle()
    button(el, 'Billing').click()
    await settle()
    button(el, 'Move').click()
    await settle()

    expect(moveTask).toHaveBeenCalledWith('w1', 'n0', 'w3')
    expect(rows(el)).not.toContain('task n0')
  })
})

// The quick actions on a task waiting on you. One an agent made and gave you,
// not started, is handed over with Assign to agent and stays not started, so
// the agent's queue sends it, body and all; set ongoing, it was never sent.
describe('Assign to agent, Deny and Allow', () => {
  const handed = (id) => ({ ...task(id), assignee: 'human', createdBy: 'agent' })
  const asking = (id) => ({
    ...task(id, 'w1', 'ongoing'),
    messages: [{ id: 'm1', metadata: { type: 'permission_request', status: 'pending', request_id: 'r1' } }],
  })
  const views = {
    'the sidebar list': {
      mount: async () => {
        const el = await mount(TaskListView)
        useWorkspaceStore().updateAgentStatus('w1', true)
        await settle()
        return el
      },
      serve: (tasks) => { pages = [tasks] },
      allow: '[data-test="list-allow"]',
    },
    'a workspace feed': {
      mount: () => mount(TaskFeed, { workspaceId: 'w1', filter: 'pending', isAgentConnected: true }),
      serve: (tasks) => { fetchTasksPages = [tasks] },
      allow: '[data-test="feed-allow"]',
    },
  }

  beforeEach(() => {
    route.params = { filter: 'pending' }
    route.path = '/tasks/pending'
    fetchTasksPages = []
  })

  for (const [name, view] of Object.entries(views)) {
    describe(name, () => {
      it('assigns the task to the agent and leaves it not started', async () => {
        view.serve([handed('h1')])
        const el = await view.mount()
        const btn = rowOf(el, 'task h1').querySelector(view.allow)
        expect(btn.textContent.trim()).toBe('Assign to agent')
        btn.click()
        await settle()
        expect(updateTaskAssignee).toHaveBeenCalledWith('w1', 'h1', 'agent')
        expect(updateTaskStatus).not.toHaveBeenCalled()
      })

      it('rejects it on Deny', async () => {
        view.serve([handed('h1')])
        const el = await view.mount()
        ;[...rowOf(el, 'task h1').querySelectorAll('button')].find((b) => b.textContent.trim() === 'Deny').click()
        await settle()
        expect(updateTaskStatus).toHaveBeenCalledWith('w1', 'h1', 'rejected')
        expect(updateTaskAssignee).not.toHaveBeenCalled()
      })

      it('keeps Allow for a permission request, and answers it', async () => {
        view.serve([asking('p1')])
        const el = await view.mount()
        const btn = rowOf(el, 'task p1').querySelector(view.allow)
        expect(btn.textContent.trim()).toBe('Allow')
        btn.click()
        await settle()
        expect(sendPermissionVerdict).toHaveBeenCalledWith('w1', 'p1', 'r1', 'allow')
      })
    })
  }
})

// Not Started shows the lowest sort order first. The bug: a step set the task
// just the far side of its neighbour's order from where it meant to go, so it
// stayed below the task it was moved up past.
describe('Move Up and Move Down', () => {
  const ordered = () => [
    { ...task('a'), sortOrder: 10 },
    { ...task('b'), sortOrder: 20 },
    { ...task('c'), sortOrder: 30 },
  ]
  const lists = {
    'the sidebar task list': async () => {
      pages = [ordered()]
      return mount(TaskListView)
    },
    'a workspace task list': async () => {
      fetchTasksPages = [ordered(), ordered()]
      return mount(TaskFeed, { workspaceId: 'w1', filter: 'notstarted' })
    },
  }

  for (const [name, open] of Object.entries(lists)) {
    describe(name, () => {
      it('puts a task moved up between the two tasks above it', async () => {
        const el = await open()
        rowOf(el, 'task c').querySelector('[title="Move Up"]').click()
        await settle()
        expect(updateTaskOrder).toHaveBeenCalledWith('w1', 'c', 15)
      })

      it('puts a task moved down between the two tasks below it', async () => {
        const el = await open()
        rowOf(el, 'task a').querySelector('[title="Move Down"]').click()
        await settle()
        expect(updateTaskOrder).toHaveBeenCalledWith('w1', 'a', 25)
      })

      it('puts a task moved up to the top before the first one', async () => {
        const el = await open()
        rowOf(el, 'task b').querySelector('[title="Move Up"]').click()
        await settle()
        expect(updateTaskOrder).toHaveBeenCalledWith('w1', 'b', 9)
      })

      it('leaves the first task where it is when moved up', async () => {
        const el = await open()
        rowOf(el, 'task a').querySelector('[title="Move Up"]').click()
        await settle()
        expect(updateTaskOrder).not.toHaveBeenCalled()
      })

      it('offers no Move Up or Move Down to a lone task', async () => {
        pages = [[{ ...task('a'), sortOrder: 10 }]]
        fetchTasksPages = [[{ ...task('a'), sortOrder: 10 }]]
        notStartedCount = 1
        const el = await (name === 'the sidebar task list'
          ? mount(TaskListView)
          : mount(TaskFeed, { workspaceId: 'w1', filter: 'notstarted' }))
        expect(rowOf(el, 'task a').querySelector('[title="Move Up"]')).toBeNull()
        expect(rowOf(el, 'task a').querySelector('[title="Move Down"]')).toBeNull()
      })

      it('says so when the move fails', async () => {
        updateTaskOrder.mockRejectedValueOnce(new Error('database unavailable'))
        const { useToasts } = await import('../src/composables/useToasts')
        const el = await open()
        rowOf(el, 'task c').querySelector('[title="Move Up"]').click()
        await settle()
        expect(useToasts().toasts.value.at(-1).message).toBe('Reorder Error: database unavailable')
      })
    })
  }
})

describe('Move Up and Move Down on a workspace task list', () => {
  const open = () => mount(TaskFeed, { workspaceId: 'w1', filter: 'notstarted' })

  it('offers them to the one task loaded when more wait on the next page', async () => {
    fetchTasksPages = [[{ ...task('a'), sortOrder: 10 }]]
    const el = await open()
    expect(rowOf(el, 'task a').querySelector('[title="Move Up"]')).not.toBeNull()
  })

  it('counts the loaded tasks when the server sends no count', async () => {
    fetchTasksPages = [[{ ...task('a'), sortOrder: 10 }]]
    notStartedCount = undefined
    const el = await open()
    expect(rowOf(el, 'task a').querySelector('[title="Move Up"]')).toBeNull()
  })
})

// On a phone the hover row's buttons sit behind the row, a swipe left away.
describe('on a phone', () => {
  const ordered = () => [
    { ...task('a'), sortOrder: 10 },
    { ...task('b'), sortOrder: 20 },
    { ...task('c'), sortOrder: 30 },
  ]
  const width = window.innerWidth
  const Observer = globalThis.ResizeObserver
  beforeEach(() => {
    openRow.value = null
    window.innerWidth = 390
    globalThis.ResizeObserver = class { constructor(cb) { this.cb = cb } observe() { this.cb([{ contentRect: { width: 390 } }]) } disconnect() {} }
  })
  afterEach(() => {
    window.innerWidth = width
    globalThis.ResizeObserver = Observer
  })

  const swipeOpen = async (el, title) => {
    const slider = rowOf(el, title).parentElement
    const fire = (type, x) => slider.dispatchEvent(new MouseEvent(type, { bubbles: true, clientX: x, clientY: 100 }))
    fire('pointerdown', 380)
    fire('pointermove', 300)
    fire('pointermove', 40)
    fire('pointerup', 40)
    await settle()
    return slider.closest('[data-test=swipe-row]').querySelector('[data-test=swipe-tray]')
  }

  const lists = {
    'the sidebar task list': async () => {
      pages = [ordered()]
      return mount(TaskListView)
    },
    'a workspace task list': async () => {
      fetchTasksPages = [ordered(), ordered()]
      return mount(TaskFeed, { workspaceId: 'w1', filter: 'notstarted', narrow: true })
    },
  }

  for (const [name, open] of Object.entries(lists)) {
    describe(name, () => {
      it('hides the hover buttons and swipes them out instead', async () => {
        const el = await open()
        expect(rowOf(el, 'task b').querySelector('button[title]')).toBeNull()
        const tray = await swipeOpen(el, 'task b')
        expect([...tray.querySelectorAll('button')].map((b) => b.title)).toEqual(['Up', 'Down', 'Move', 'Edit', 'Delete'])
      })

      it('moves a task up and down from the tray', async () => {
        const el = await open()
        ;(await swipeOpen(el, 'task c')).querySelector('[data-test=swipe-up]').click()
        await settle()
        expect(updateTaskOrder).toHaveBeenLastCalledWith('w1', 'c', 15)
        ;(await swipeOpen(el, 'task a')).querySelector('[data-test=swipe-down]').click()
        await settle()
        expect(updateTaskOrder).toHaveBeenLastCalledWith('w1', 'a', 25)
      })

      it('edits, moves and deletes from the tray', async () => {
        const el = await open()
        ;(await swipeOpen(el, 'task a')).querySelector('[data-test=swipe-edit]').click()
        expect(push).toHaveBeenLastCalledWith('/workspaces/w1/tasks/a/edit')

        ;(await swipeOpen(el, 'task a')).querySelector('[data-test=swipe-move]').click()
        await settle()
        button(el, 'Billing').click()
        await settle()
        button(el, 'Move').click()
        await settle()
        expect(moveTask).toHaveBeenCalledWith('w1', 'a', 'w3')

        ;(await swipeOpen(el, 'task b')).querySelector('[data-test=swipe-delete]').click()
        await settle()
        expect(document.body.textContent).toContain('Delete Task')
      })
    })
  }
})

describe('the team\'s task list (/teams/<id>/tasks)', () => {
  const bob = { userId: 'u2', name: 'Bob' }
  const shared = [
    { id: 'tw1', name: 'api', sharedName: 'Backend', owner: bob },
    { id: 'tw2', name: 'site', owner: { userId: 'u3', name: 'Cy' } },
  ]
  const theirs = (id, extra = {}) => ({ ...task(id, 'tw1', 'notstarted'), owner: bob, assignee: 'human', createdBy: 'agent', ...extra })
  const options = (el, picker) => [...el.querySelectorAll(`[data-test=${picker}-option]`)]

  beforeEach(() => {
    route.params = { filter: 'pending' }
    route.path = '/teams/tm1/tasks/pending'
    route.query = { workspace: 'Backend' }
    fetchTeamWorkspaces.mockImplementation(async () => ({ workspaces: shared }))
    fetchTeamTasks.mockImplementation(async () => ({ tasks: [theirs('t1'), theirs('t2', { owner: undefined })] }))
  })

  it('reads the team\'s tasks with no way to change them', async () => {
    const el = await mount(TaskListView)
    expect(fetchTeamTasks).toHaveBeenCalledWith('tm1', expect.objectContaining({ workspace: 'Backend', member: '' }))
    expect(fetchGlobalTasks).not.toHaveBeenCalled()
    expect(rows(el)).toEqual(['task t1', 'task t2'])
    expect(el.querySelector('[data-test="new-task"]')).toBe(null)
    expect(el.querySelector('[title="Edit Task"]')).toBe(null)
    expect(el.querySelector('[title="Delete Task"]')).toBe(null)
    expect(button(el, 'Allow')).toBeUndefined()
    expect(button(el, 'Deny')).toBeUndefined()
    expect(el.querySelectorAll('[data-test=task-owner]').length).toBe(1)
    expect(el.querySelector('[data-test=task-owner]').textContent).toContain('Bob')
    expect(rowOf(el, 'task t1').textContent).toContain('api')
    // "Pending on Me" is about you: a team has no such list.
    expect([...el.querySelectorAll('button')].some((b) => /^Pending/.test(b.textContent.trim()))).toBe(false)
  })

  it('filters by member and workspace in the URL, with its own pickers, and opens a task in the team', async () => {
    const el = await mount(TaskListView)
    expect(el.querySelector('select')).toBe(null)
    expect(el.querySelector('[data-test=team-filter-workspace]').textContent).toContain('Backend')

    el.querySelector('[data-test=team-filter-member]').click()
    await settle()
    expect(options(el, 'team-filter-member').map((o) => o.dataset.value)).toEqual(['', 'u2', 'u3'])
    expect(options(el, 'team-filter-member')[1].textContent).toContain('Bob')
    options(el, 'team-filter-member')[1].click()
    expect(push).toHaveBeenLastCalledWith({ path: '/teams/tm1/tasks/pending', query: { workspace: 'Backend', member: 'u2' } })

    el.querySelector('[data-test=team-filter-workspace]').click()
    await settle()
    expect(options(el, 'team-filter-workspace').map((o) => o.dataset.value)).toEqual(['', 'Backend', 'site'])
    options(el, 'team-filter-workspace')[0].click()
    expect(push).toHaveBeenLastCalledWith({ path: '/teams/tm1/tasks/pending', query: {} })

    rowOf(el, 'task t1').click()
    expect(push).toHaveBeenLastCalledWith({ path: '/teams/tm1/tasks/pending/tw1/t1', query: { workspace: 'Backend' } })
  })

  it('is titled by the team workspace on screen, with no agent dot, or by the list for the whole team', async () => {
    let el = await mount(TaskListView)
    const h1 = () => el.querySelector('h1')
    expect(h1().textContent).toBe('Backend')
    expect(h1().className).toContain('tracking-tight')
    expect(h1().parentElement.querySelector('p')).toBe(null)
    expect(el.querySelector('[data-test=workspace-status-dot]')).toBe(null)
    // Above its controls on a phone, as a workspace's title is.
    expect(h1().parentElement.parentElement.className).toContain('flex-col @min-[40rem]:flex-row')
    // Whose and which stand where a workspace has New Task, behind a divider.
    expect(el.querySelector('[data-test=team-task-filters]').previousElementSibling.getAttribute('aria-hidden')).toBe('true')
    route.query = {}
    el = await mount(TaskListView)
    expect(h1().textContent).toBe('Pending on Me')
    expect(h1().className).not.toContain('tracking-tight')
    // Your own list keeps its one line.
    route.path = '/tasks/pending'
    el = await mount(TaskListView)
    expect(h1().parentElement.parentElement.className).toContain('flex-row items-start')
    expect(h1().parentElement.parentElement.className).not.toContain('flex-col')
  })

  it('opens the analytics of the team workspace on screen, or of the whole team', async () => {
    let el = await mount(TaskListView)
    el.querySelector('[data-test=team-analytics]').click()
    expect(push).toHaveBeenLastCalledWith({ path: '/teams/tm1/analytics', query: { workspace: 'Backend' } })
    route.query = {}
    el = await mount(TaskListView)
    el.querySelector('[data-test=team-analytics]').click()
    expect(push).toHaveBeenLastCalledWith({ path: '/teams/tm1/analytics', query: {} })
    // Your own workspaces each have theirs, on the workspace's page.
    route.path = '/tasks/pending'
    el = await mount(TaskListView)
    expect(el.querySelector('[data-test=team-analytics]')).toBe(null)
  })

  it('switches lists and opens the team board in the same filters, from one switcher with no Scheduled', async () => {
    route.query = { workspace: 'Backend', member: 'u2' }
    route.path = '/teams/tm1/tasks/ongoing'
    let el = await mount(TaskListView)
    const labels = () => [...el.querySelectorAll('[data-test=task-view-switcher] button, [data-test=team-actions-statuses] button')].map((b) => b.getAttribute('aria-label'))
    expect(labels()).toEqual(['Active', 'Not Started', 'Ongoing', 'Completed', 'Kanban board'])
    expect(el.querySelector('[data-test=task-view-ongoing]').getAttribute('aria-pressed')).toBe('true')
    el.querySelector('[data-test=task-view-kanban]').click()
    expect(push).toHaveBeenLastCalledWith({ path: '/teams/tm1/kanban', query: { member: 'u2', workspace: 'Backend' } })
    // Your own list: Pending on Me too, and the board as well.
    route.query = {}
    route.path = '/tasks/pending'
    el = await mount(TaskListView)
    expect(labels()).toEqual(['Active', 'Not Started', 'Pending on Me', 'Ongoing', 'Completed', 'Kanban board'])
    el.querySelector('[data-test=task-view-kanban]').click()
    expect(push).toHaveBeenLastCalledWith({ path: '/kanban', query: {} })
  })

  it('opens the skills of the team workspace on screen, and offers none across the team', async () => {
    let el = await mount(TaskListView)
    expect(el.querySelector('[data-test=team-skills-link]').getAttribute('title')).toBe('Skills')
    el.querySelector('[data-test=team-skills-link]').click()
    expect(push).toHaveBeenLastCalledWith({ path: '/teams/tm1/skills', query: { workspace: 'Backend' } })
    route.query = {}
    el = await mount(TaskListView)
    expect(el.querySelector('[data-test=team-skills-link]')).toBe(null)
    route.path = '/tasks/pending'
    el = await mount(TaskListView)
    expect(el.querySelector('[data-test=team-skills-link]')).toBe(null)
  })

  it('reads the list again on the team\'s events, and only those', async () => {
    await mount(TaskListView)
    const calls = fetchTeamTasks.mock.calls.length
    busEvents.value = [...busEvents.value, { type: 'task.updated' }]
    await settle()
    busEvents.value = [...busEvents.value, { type: 'team.task.updated', teamId: 'tm2' }]
    await settle()
    busEvents.value = [...busEvents.value, { type: 'team.reply.received', teamId: 'tm1' }]
    await settle()
    expect(fetchTeamTasks.mock.calls.length).toBe(calls + 1)
  })

  it('says how a team with nothing shared fills up', async () => {
    fetchTeamWorkspaces.mockImplementation(async () => ({ workspaces: [] }))
    fetchTeamTasks.mockImplementation(async () => ({ tasks: [] }))
    const el = await mount(TaskListView)
    expect(el.querySelector('[data-test=team-empty]').textContent).toContain('Nothing shared yet.')
  })

  it('goes back to Me when you are no longer in the team', async () => {
    fetchTeamTasks.mockImplementation(async () => { throw Object.assign(new Error('gone'), { status: 404 }) })
    await mount(TaskListView)
    expect(replace).toHaveBeenCalledWith('/')
  })
})
