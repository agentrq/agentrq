// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * The team's task list (/teams/<id>/tasks), mounted with Teams on: the
 * team's tasks with no way to change them, its filters and its events.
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
vi.mock('../../../src/useEventBus', () => ({
  useEventBus: () => ({ connect() {}, disconnect() {}, onEvent: () => () => {}, events: busEvents, isConnected: busConnected }),
}))

vi.mock('../../../src/composables/useCachedTasks', () => ({
  cacheTasks() {},
  sharedCache: () => null,
}))

const readAllCachedTasks = vi.fn(async () => [])
vi.mock('../../../src/composables/useCachedReads', () => ({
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

vi.mock('../../../src/api', async (importOriginal) => ({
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
  fetchUser: async () => ({ id: 'me', addons: ['teams'] }),
}))
vi.mock('../api', async (importOriginal) => ({
  ...(await importOriginal()),
  fetchTeamTasks: (...a) => fetchTeamTasks(...a),
  fetchTeamWorkspaces: (...a) => fetchTeamWorkspaces(...a),
}))

// The bundle's add-ons, registered as the app registers them: team mode with them.
await import('../../../src/addons')

const { default: TaskListView } = await import('../../../src/views/TaskListView.vue')
const { default: TaskFeed } = await import('../../../src/components/TaskFeed.vue')
const { useWorkspaceStore } = await import('../../../src/stores/workspaceStore')
const { openRow } = await import('../../../src/components/TaskSwipeRow.vue')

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
