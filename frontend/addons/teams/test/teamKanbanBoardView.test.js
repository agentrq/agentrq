// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * The team's board (/teams/<id>/kanban), mounted with Teams on: the team's
 * tasks, read-only, its filters and its live updates.
 */

import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { createApp, h, reactive, ref } from 'vue'
import { createPinia } from 'pinia'

// The board under a workspace has `id` in the route; on /kanban it has none.
// Reactive, as the router's is: the board follows its query.
const route = reactive({ params: { id: 'ws1' }, query: {} })
const push = vi.fn()
const replace = vi.fn()
vi.mock('vue-router', () => ({
  useRoute: () => route,
  useRouter: () => ({ push, replace }),
}))

const events = ref([])
const isConnected = ref(false)
vi.mock('../../../src/useEventBus', () => ({
  useEventBus: () => ({ connect() {}, disconnect() {}, onEvent: () => () => {}, events, isConnected }),
}))

vi.mock('../../../src/composables/useCachedTasks', () => ({
  cacheTasks: () => {},
  sharedCache: () => null,
}))
const readAllCachedTasks = vi.fn(() => Promise.resolve([]))
vi.mock('../../../src/composables/useCachedReads', () => ({
  readCachedTasks: () => Promise.resolve([]),
  readAllCachedTasks: (...args) => readAllCachedTasks(...args),
  shouldPaintCache: () => false,
}))

let byStatus = {}
const updateTaskStatus = vi.fn()
const updateTaskAssignee = vi.fn(() => Promise.resolve({}))
const sendPermissionVerdict = vi.fn(() => Promise.resolve({}))
const updateTaskOrder = vi.fn(() => Promise.resolve({}))
const fetchTasks = vi.fn((_ws, { status }) => Promise.resolve({ tasks: byStatus[status] || [] }))
const fetchGlobalTasks = vi.fn(({ status }) => Promise.resolve({ tasks: byStatus[status] || [] }))
const moveTask = vi.fn(() => Promise.resolve({}))
const forkWorkspace = vi.fn(() => Promise.resolve({ workspace: { id: 'f1', name: 'task-n1' } }))
const launchAgent = vi.fn(() => Promise.resolve({ session: { id: 's1' } }))
let workspaceList = []
const fetchWorkspaces = vi.fn(() => Promise.resolve({ workspaces: workspaceList }))
const fetchTeamTasks = vi.fn((_team, { status }) => Promise.resolve({ tasks: byStatus[status] || [] }))
const fetchTeamWorkspaces = vi.fn(() => Promise.resolve({ workspaces: [{ id: 'theirs', name: 'api', sharedName: 'Backend' }] }))

vi.mock('../../../src/api', async (importOriginal) => ({
  ...(await importOriginal()),
  fetchTasks: (...args) => fetchTasks(...args),
  fetchGlobalTasks: (...args) => fetchGlobalTasks(...args),
  fetchWorkspaces: (...args) => fetchWorkspaces(...args),
  fetchUser: () => Promise.resolve({ id: 'me', addons: ['teams'] }),
  moveTask: (...args) => moveTask(...args),
  fetchMachines: () => Promise.resolve({ machines: [{ id: 'm1', name: 'pi', enabled: true, online: true, version: '0.9.3' }] }),
  forkWorkspace: (...args) => forkWorkspace(...args),
  launchAgent: (...args) => launchAgent(...args),
  recordTelemetry: () => {},
  updateTaskStatus: (...args) => updateTaskStatus(...args),
  updateTaskAssignee: (...args) => updateTaskAssignee(...args),
  sendPermissionVerdict: (...args) => sendPermissionVerdict(...args),
  updateTaskOrder: (...args) => updateTaskOrder(...args),
}))

vi.mock('../api', async (importOriginal) => ({
  ...(await importOriginal()),
  fetchTeamTasks: (...args) => fetchTeamTasks(...args),
  fetchTeamWorkspaces: (...args) => fetchTeamWorkspaces(...args),
}))

// The bundle's add-ons, registered as the app registers them: team mode with them.
await import('../../../src/addons')
const { default: KanbanBoardView } = await import('../../../src/views/KanbanBoardView.vue')
const { default: KanbanView } = await import('../../../src/views/KanbanView.vue')
const { useWorkspaceStore } = await import('../../../src/stores/workspaceStore')

const settle = () => new Promise((resolve) => setTimeout(resolve, 30))

let app
async function mount({ component = KanbanBoardView, workspaces } = {}) {
  const el = document.createElement('div')
  document.body.appendChild(el)
  app = createApp({ render: () => h(component) })
  const pinia = createPinia()
  app.use(pinia)
  // Copied: the store writes into the array it is given, and a later case must not see it.
  if (workspaces) useWorkspaceStore(pinia).workspaces = workspaces.map((w) => ({ ...w }))
  app.directive('click-outside', {})
  app.mount(el)
  await settle()

  const column = (title) =>
    [...el.querySelectorAll('h3')].find((n) => n.textContent.trim() === title).closest('.rounded-xl')
  const inColumn = (title, text) =>
    [...column(title).querySelectorAll('[draggable]')].some((c) => c.textContent.includes(text))
  const card = (text) => [...el.querySelectorAll('[draggable]')].find((c) => c.textContent.includes(text))

  const fire = (target, type) => {
    const e = new Event(type, { bubbles: true, cancelable: true })
    e.dataTransfer = { setData() {}, effectAllowed: '' }
    e.clientY = 0
    target.dispatchEvent(e)
  }
  /** Drag `text`'s card and drop it just above `beforeText`'s, or at the end of `colTitle`. */
  const drag = async (text, { before, into }) => {
    fire(card(text), 'dragstart')
    await settle()
    if (before) fire(card(before), 'dragover')
    else fire(column(into), 'dragover')
    await settle()
    fire(before ? card(before) : column(into), 'drop')
    await settle()
  }
  return { el, inColumn, drag, card, fire }
}

const task = (id, status, extra = {}) => ({
  id,
  title: `Task ${id}`,
  status,
  assignee: 'agent',
  workspaceId: 'ws1',
  createdAt: '2026-09-20T10:00:00Z',
  messages: [],
  ...extra,
})

const order = (text, el) =>
  [...el.querySelectorAll('[draggable]')].map((c) => c.textContent).findIndex((t) => t.includes(text))

describe('the team\'s board (/teams/<id>/kanban)', () => {
  const theirs = (id, status, extra = {}) => task(id, status, { workspaceId: 'theirs', owner: { userId: 'u2', name: 'Bob' }, ...extra })

  beforeEach(() => {
    if (app) app.unmount()
    document.body.innerHTML = ''
    route.params = {}
    route.path = '/teams/tm1/kanban'
    route.query = { workspace: 'Backend' }
    push.mockClear()
    replace.mockClear()
    fetchTeamTasks.mockClear()
    fetchGlobalTasks.mockClear()
    updateTaskStatus.mockReset()
    byStatus = {
      notstarted: [theirs('n1', 'notstarted', { assignee: 'human', createdBy: 'agent' })],
      ongoing: [theirs('o1', 'ongoing')],
    }
  })

  afterEach(() => {
    route.path = '/kanban'
    route.query = {}
  })

  it('reads the team\'s tasks, read-only, each card naming whose it is', async () => {
    const { el, card, fire } = await mount({ component: KanbanView, workspaces: [{ id: 'ws1', name: 'ops' }] })
    expect(fetchTeamTasks).toHaveBeenCalledWith('tm1', expect.objectContaining({ status: 'ongoing', workspace: 'Backend', member: '' }))
    expect(fetchGlobalTasks).not.toHaveBeenCalled()
    expect([...el.querySelectorAll('a, button')].some((b) => /New task/i.test(b.textContent))).toBe(false)

    const n1 = card('Task n1')
    expect(n1.getAttribute('draggable')).toBe('false')
    expect(n1.querySelector('[data-test=card-workspace]').textContent).toMatch(/Bob|B/)
    expect(n1.querySelector('[data-test=card-workspace]').textContent).toContain('Backend')
    expect(n1.querySelector('[data-test=card-owner]')).not.toBe(null)
    // As small as the agent and assignee icons beside it.
    expect(n1.querySelector('[data-test=card-owner]').firstElementChild.className).toMatch(/\bw-3\.5 h-3\.5\b/)
    expect(n1.querySelector('[title="Spin up in a fork"]')).toBe(null)
    expect([...n1.querySelectorAll('button')].some((b) => /Allow|Assign|Deny/.test(b.textContent))).toBe(false)

    fire(n1, 'dragstart')
    fire(n1, 'contextmenu')
    await settle()
    expect(document.body.querySelector('[role=menu]')).toBe(null)

    n1.click()
    expect(push).toHaveBeenCalledWith({ path: '/teams/tm1/workspaces/theirs/tasks/n1', query: { workspace: 'Backend' } })
    expect(updateTaskStatus).not.toHaveBeenCalled()
  })

  it('is titled by the team workspace on screen, as a workspace\'s board is, or Kanban for the whole team', async () => {
    let { el } = await mount({ component: KanbanView, workspaces: [{ id: 'ws1', name: 'ops' }] })
    expect(el.querySelector('h1').textContent).toBe('Backend')
    expect(el.querySelector('h1').className).toContain('tracking-tight')
    expect(el.textContent).not.toContain('on one board')
    // The workspace page's controls, then whose and which where New Task stands.
    expect(el.querySelector('[data-test=team-analytics]')).not.toBe(null)
    expect(el.querySelector('[data-test=team-skills-link]')).not.toBe(null)
    const bar = el.querySelector('[data-test=team-task-filters]')
    expect(bar.previousElementSibling.getAttribute('aria-hidden')).toBe('true')
    route.query = {}
    ;({ el } = await mount({ component: KanbanView, workspaces: [{ id: 'ws1', name: 'ops' }] }))
    expect(el.querySelector('h1').textContent).toBe('Kanban')
    expect(el.textContent).toContain("Every shared workspace's tasks on one board.")
    expect(el.querySelector('[data-test=team-skills-link]')).toBe(null)
  })

  it('goes back to the team\'s task lists from its switcher, the board pressed, in the same filter', async () => {
    const { el } = await mount({ component: KanbanView, workspaces: [{ id: 'ws1', name: 'ops' }] })
    expect(el.querySelector('[data-test=task-view-kanban]').getAttribute('aria-pressed')).toBe('true')
    expect(el.querySelector('[data-test=task-view-pending]')).toBe(null)
    el.querySelector('[data-test=task-view-active]').click()
    expect(push).toHaveBeenLastCalledWith({ path: '/teams/tm1/tasks/active', query: { workspace: 'Backend' } })
  })

  it('ignores your own live updates, which are not the team\'s', async () => {
    const { el } = await mount({ component: KanbanView, workspaces: [{ id: 'ws1', name: 'ops' }] })
    events.value = [{ type: 'task.created', payload: task('mine', 'ongoing') }]
    await settle()
    expect(el.textContent).not.toContain('Task mine')
  })

  it('follows the team\'s live updates, inside its filters', async () => {
    const { el } = await mount({ component: KanbanView, workspaces: [{ id: 'ws1', name: 'ops' }] })
    const send = async (ev) => { events.value = [...events.value, ev]; await settle() }
    await send({ type: 'team.task.created', teamId: 'tm2', payload: theirs('other', 'ongoing', { sharedName: 'Backend' }) })
    expect(el.textContent).not.toContain('Task other')
    await send({ type: 'team.task.created', teamId: 'tm1', payload: theirs('new', 'ongoing', { sharedName: 'backend ' }) })
    expect(el.textContent).toContain('Task new')
    // Moved to another team workspace: off a board filtered to this one.
    await send({ type: 'team.task.updated', teamId: 'tm1', payload: theirs('new', 'ongoing', { sharedName: 'Web' }) })
    expect(el.textContent).not.toContain('Task new')
    await send({ type: 'team.task.deleted', teamId: 'tm1', payload: { id: 'o1' } })
    expect(el.textContent).not.toContain('Task o1')
  })

  it('offers its filters as pickers, and reads the board again when they change', async () => {
    const { el } = await mount({ component: KanbanView, workspaces: [{ id: 'ws1', name: 'ops' }] })
    expect(el.querySelector('[data-test=team-task-filters]')).not.toBe(null)
    expect(el.querySelector('[data-test=team-filter-workspace]').textContent).toContain('Backend')
    fetchTeamTasks.mockClear()

    route.query = { workspace: 'Web', member: 'u2' }
    await settle()

    expect(fetchTeamTasks).toHaveBeenCalledWith('tm1', expect.objectContaining({ workspace: 'Web', member: 'u2' }))
  })

  it('keeps a member filter to that member\'s tasks', async () => {
    route.query = { member: 'u2' }
    const { el } = await mount({ component: KanbanView, workspaces: [{ id: 'ws1', name: 'ops' }] })
    const send = async (ev) => { events.value = [...events.value, ev]; await settle() }
    await send({ type: 'team.status.updated', teamId: 'tm1', payload: theirs('cy', 'ongoing', { owner: { userId: 'u3', name: 'Cy' } }) })
    expect(el.textContent).not.toContain('Task cy')
    await send({ type: 'team.status.updated', teamId: 'tm1', payload: theirs('bob', 'ongoing') })
    expect(el.textContent).toContain('Task bob')
  })

  it('sends a phone to the team\'s task list', async () => {
    const width = window.innerWidth
    window.innerWidth = 390
    try {
      await mount({ component: KanbanView, workspaces: [{ id: 'ws1', name: 'ops' }] })
      expect(replace).toHaveBeenCalledWith({ path: '/teams/tm1/tasks/active', query: {} })
    } finally {
      window.innerWidth = width
    }
  })
})
