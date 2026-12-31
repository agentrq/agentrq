// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * A workspace's page shows its list or the open task, never both, and the list
 * holds its forks' tasks: a fork has no list, and its own page starts its agent.
 */

import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { createApp, h, nextTick, reactive, ref } from 'vue'
import { createPinia } from 'pinia'

const route = reactive({ params: {}, path: '', query: {} })
const router = { push: vi.fn(), replace: vi.fn(), currentRoute: { value: route } }
vi.mock('vue-router', () => ({ useRoute: () => route, useRouter: () => router, RouterLink: { render: () => null } }))
const events = ref([])
const streams = []
vi.mock('../src/useEventBus', () => ({
  useEventBus: (ws) => { streams.push(ws); return { connect() {}, disconnect() {}, onEvent: () => () => {}, events, isConnected: ref(true) } },
}))

const at = '2026-12-01T10:00:00Z'
const task = (id, workspaceId, status = 'notstarted', more = {}) => ({ id, workspaceId, title: `Task ${id}`, status, assignee: 'agent', createdBy: 'human', createdAt: at, updatedAt: at, messages: [], ...more })
const TASKS = [task('own', 'p1', 'notstarted', { sortOrder: 10 }), task('a', 'f1', 'notstarted', { sortOrder: 20 }), task('own2', 'p1', 'notstarted', { sortOrder: 30 }), task('b', 'f2', 'ongoing'), task('nightly', 'f1', 'cron', { cronSchedule: '0 0 * * *' })]
const api = vi.hoisted(() => ({}))
vi.mock('../src/api', async (importOriginal) => Object.assign(api, {
  fetchTasks: vi.fn(), fetchTaskCounts: vi.fn(async () => ({ notstarted: 3, ongoing: 1 })), deleteTask: vi.fn(async () => ({})), moveTask: vi.fn(async () => ({ task: {} })),
  updateTaskOrder: vi.fn(async () => ({})), getWorkspace: vi.fn(), recordTelemetry: () => {},
}) && { ...(await importOriginal()), ...api })
vi.mock('../src/components/StartAgentPanel.vue', () => ({ default: { render: () => h('div', { 'data-test': 'start-panel' }) } }))

const { default: WorkspaceDetailView } = await import('../src/views/WorkspaceDetailView.vue')
const { default: KanbanBoardView } = await import('../src/views/KanbanBoardView.vue')
const { useWorkspaceStore } = await import('../src/stores/workspaceStore')

const FAMILY = [
  { id: 'p1', name: 'ops', agentConnected: true }, { id: 'f1', name: 'ops-one', forkOfId: 'p1', agentConnected: true },
  { id: 'f2', name: 'ops-two', forkOfId: 'p1', agentConnected: false }, { id: 'w1', name: 'web', agentConnected: true },
]
const settle = () => new Promise((r) => setTimeout(r, 30))
let app, el, store

async function open(path, component = WorkspaceDetailView, workspaces = FAMILY) {
  go(path)
  el = document.body.appendChild(document.createElement('div'))
  app = createApp({ render: () => h(component) })
  const pinia = createPinia()
  app.use(pinia)
  store = useWorkspaceStore(pinia)
  store.workspaces = workspaces.map((w) => ({ ...w }))
  app.component('RouterView', { render: () => h('div', { 'data-test': 'open-task' }) })
  app.component('RouterLink', { props: ['to'], setup: (p, { slots }) => () => h('a', {}, slots.default?.()) })
  app.directive('click-outside', {})
  app.mount(el)
  await settle()
}
function go(path) {
  const [p, search = ''] = path.split('?')
  const m = /^\/workspaces\/([^/]+)(?:\/(?:tasks|board\/chat)\/([^/]+))?/.exec(p)
  Object.assign(route, { path: p, params: { id: m[1], taskId: m[2] }, query: Object.fromEntries(new URLSearchParams(search)) })
}
const $ = (sel) => el.querySelector(sel)
const shown = (sel) => !!$(sel) && $(sel).style.display !== 'none'
const row = (title) => [...el.querySelectorAll('h3')].find((n) => n.textContent.trim() === title)?.closest('.group')
const live = async (ev) => { events.value.push(ev); await settle() }

beforeEach(() => {
  api.fetchTasks.mockImplementation(async (id, { status }) => ({ tasks: status ? TASKS.filter((t) => status.split(',').includes(t.status)) : TASKS }))
  api.getWorkspace.mockImplementation(async (id) => ({ workspace: { ...FAMILY.find((w) => w.id === id) } }))
})
afterEach(() => { app?.unmount(); el?.remove(); events.value = []; streams.length = 0; vi.clearAllMocks() })

describe("a workspace's page", () => {
  it('lists its own tasks and its forks\', each marked and opened in its own workspace', async () => {
    await open('/workspaces/p1')
    expect(api.fetchTasks).toHaveBeenCalledWith('p1', expect.objectContaining({ withForks: true }))
    expect(api.fetchTaskCounts).toHaveBeenCalledWith('p1', { withForks: true })
    expect(streams.every((ws) => ws === undefined)).toBe(true)
    expect(shown('[data-test=workspace-list]')).toBe(true)
    expect($('[data-test=workspace-empty-pane]').parentElement.style.display).toBe('none')
    expect(row('Task own').querySelector('[data-test=task-fork]')).toBe(null)
    expect(row('Task a').querySelector('[data-test=task-fork]').title).toBe('In the fork one')
    row('Task a').click()
    expect(router.push).toHaveBeenLastCalledWith({ path: '/workspaces/f1/tasks/a', query: {} })
    row('Task nightly').click()
    expect(router.push).toHaveBeenLastCalledWith({ path: '/workspaces/f1/tasks/nightly/instances', query: {} })
    row('Task a').querySelector('[title="Edit Task"]').click()
    expect(router.push).toHaveBeenLastCalledWith('/workspaces/f1/tasks/a/edit')
  })

  it('moves a task among its own workspace\'s only, and deletes it there', async () => {
    await open('/workspaces/p1')
    expect(row('Task a').querySelector('[title="Move Up"]')).toBe(null)
    row('Task own2').querySelector('[title="Move Up"]').click()
    await settle()
    expect(api.updateTaskOrder).toHaveBeenCalledWith('p1', 'own2', expect.any(Number))
    expect(api.updateTaskOrder.mock.calls[0][2]).toBeLessThan(10)
    row('Task a').querySelector('[title="Delete Task"]').click()
    await settle()
    ;[...document.querySelectorAll('button')].filter((b) => /delete/i.test(b.textContent)).at(-1).click()
    await settle()
    expect(api.deleteTask).toHaveBeenCalledWith('f1', 'a')
  })

  it('follows a task into a fork, and drops one that leaves for another workspace', async () => {
    await open('/workspaces/p1')
    const later = { updatedAt: '2026-12-02T10:00:00Z' }
    await live({ type: 'task.created', payload: task('new', 'f2', 'notstarted', later) })
    expect(row('Task new').querySelector('[data-test=task-fork]').title).toBe('In the fork two')
    await live({ type: 'task.updated', payload: task('other', 'w1', 'notstarted', later) })
    expect(row('Task other')).toBeUndefined()
    await live({ type: 'task.updated', payload: task('new', 'w1', 'notstarted', later) })
    expect(row('Task new')).toBeUndefined()
  })

  it('opens a task\'s menu, and keeps one the server names no workspace for as its own', async () => {
    await open('/workspaces/p1')
    await live({ type: 'task.created', payload: task('bare', undefined, 'notstarted', { updatedAt: '2026-12-02T10:00:00Z' }) })
    expect(row('Task bare').querySelector('[data-test=task-fork]')).toBe(null)
    row('Task bare').click()
    expect(router.push).toHaveBeenLastCalledWith({ path: '/workspaces/p1/tasks/bare', query: {} })
    row('Task a').dispatchEvent(new MouseEvent('contextmenu', { bubbles: true, cancelable: true }))
    await settle()
    expect(document.querySelector('[role=menu]')).toBeTruthy()
  })

  it('offers to answer a fork\'s task only while that fork\'s agent is on', async () => {
    const waits = (id, ws) => task(id, ws, 'notstarted', { assignee: 'human', createdBy: 'agent' })
    api.fetchTasks.mockImplementation(async () => ({ tasks: [waits('on', 'f1'), waits('off', 'f2'), waits('mine', 'p1')] }))
    await open('/workspaces/p1?filter=pending')
    expect(['on', 'off', 'mine'].map((id) => !!row(`Task ${id}`).querySelector('[data-test=feed-allow]'))).toEqual([true, false, true])
  })

  it('leads from its board back to the list', async () => {
    await open('/workspaces/p1/board')
    $('h1 [title="Back to the task list"]').click()
    expect(router.push).toHaveBeenLastCalledWith('/workspaces/p1')
  })

  it('keeps what it has when the workspace turns out to be a fork', async () => {
    await open('/workspaces/f2')
    api.getWorkspace.mockClear()
    store.workspaces = store.workspaces.map((w) => (w.id === 'f2' ? { ...w, forkOfId: 'w1' } : w))
    await settle()
    expect(api.getWorkspace).not.toHaveBeenCalled()
  })

  it('reads the list again once a fork is merged back, not when one is made', async () => {
    await open('/workspaces/p1')
    api.fetchTasks.mockClear()
    store.workspaces = [...store.workspaces, { id: 'f3', name: 'ops-three', forkOfId: 'p1' }]
    await settle()
    expect(api.fetchTasks).not.toHaveBeenCalled()
    store.workspaces = store.workspaces.filter((w) => w.id !== 'f1')
    await settle()
    expect(api.fetchTasks).toHaveBeenCalled()
  })

  it('gives the page to the open task, a fork\'s too, and keeps the list behind it', async () => {
    await open('/workspaces/p1')
    api.fetchTasks.mockClear()
    go('/workspaces/f1/tasks/a')
    await settle()
    expect(shown('[data-test=workspace-list]')).toBe(false)
    expect($('[data-test=open-task]')).toBeTruthy()
    expect($('[data-test=workspace-header]').classList.contains('hidden')).toBe(true)
    go('/workspaces/p1')
    await settle()
    expect(shown('[data-test=workspace-list]')).toBe(true)
    expect($('[data-test=workspace-header]').classList.contains('hidden')).toBe(false)
    expect(api.fetchTasks).not.toHaveBeenCalled()
  })

  it('sends a fork\'s page to the list, but starts its agent there while none runs', async () => {
    await open('/workspaces/f1?filter=completed&start=agent')
    expect(router.replace).toHaveBeenCalledWith({ path: '/workspaces/p1', query: { filter: 'completed' } })
    app.unmount()
    router.replace.mockClear()
    await open('/workspaces/f2')
    expect(router.replace).not.toHaveBeenCalled()
    expect(shown('[data-test=workspace-list]')).toBe(false)
    expect($('[data-test=start-panel]')).toBeTruthy()
    store.workspaces.find((w) => w.id === 'f2').agentConnected = true
    await nextTick()
    expect(router.replace).toHaveBeenCalledWith({ path: '/workspaces/p1', query: {} })
    app.unmount()
    await open('/workspaces/f2/board')
    expect(router.replace).toHaveBeenLastCalledWith({ path: '/workspaces/p1/board', query: {} })
  })

  it('keeps its board\'s header while a fork\'s card is open beside it', async () => {
    await open('/workspaces/p1/board')
    api.getWorkspace.mockClear()
    go('/workspaces/f2/board/chat/b')
    await settle()
    expect($('h1').textContent).toMatch(/^\s*ops\s*\/\s*Board\s*$/)
    expect(api.getWorkspace).not.toHaveBeenCalled()
    $('[title="New Task"]').click()
    expect(router.push).toHaveBeenLastCalledWith('/workspaces/p1/tasks/new')
    expect(router.replace).not.toHaveBeenCalled()
  })

  it('names the parent on a board link to a fork\'s card once the list is read', async () => {
    await open('/workspaces/f2/board/chat/b', WorkspaceDetailView, [])
    store.workspaces = FAMILY.map((w) => ({ ...w }))
    await settle()
    expect($('h1').textContent).toMatch(/^\s*ops\s*\/\s*Board\s*$/)
  })

  it('gives a phone the fork\'s task itself, in the fork', async () => {
    const width = window.innerWidth
    window.innerWidth = 390
    try {
      await open('/workspaces/f2/board/chat/b')
    } finally {
      window.innerWidth = width
    }
    expect(router.replace).toHaveBeenCalledWith('/workspaces/f2/tasks/b')
  })

  it('leads from a fork to its parent\'s analytics, by the button and by the address', async () => {
    await open('/workspaces/f2')
    $('[aria-label="Analytics"], [title="Analytics"]').click()
    expect(router.push).toHaveBeenLastCalledWith('/workspaces/p1/analytics')
    app.unmount()
    await open('/workspaces/f2/analytics')
    expect(router.replace).toHaveBeenLastCalledWith({ path: '/workspaces/p1/analytics', query: {} })
    app.unmount()
    router.replace.mockClear()
    await open('/workspaces/p1/analytics')
    expect(router.replace).not.toHaveBeenCalled()
  })
})

describe("a workspace's board", () => {
  it('holds its forks\' cards, marked, live, and opens each in its own workspace', async () => {
    const wide = globalThis.matchMedia
    globalThis.matchMedia = () => ({ matches: true, addEventListener() {}, removeEventListener() {} })
    try {
      await open('/workspaces/f1/board', KanbanBoardView)
      expect(api.fetchTasks).toHaveBeenCalledWith('p1', expect.objectContaining({ withForks: true }))
      expect(row('Task a').querySelector('[data-test=card-fork]').title).toBe('In the fork one')
      expect(row('Task own').querySelector('[data-test=card-fork]')).toBe(null)
      row('Task a').click()
      expect(router.push).toHaveBeenLastCalledWith({ path: '/workspaces/f1/board/chat/a', query: {} })
      await live({ type: 'task.created', payload: task('new', 'f2') })
      await live({ type: 'task.created', payload: task('other', 'w1') })
      expect([row('Task new'), row('Task other')].map(Boolean)).toEqual([true, false])
    } finally {
      globalThis.matchMedia = wide
    }
  })
})
