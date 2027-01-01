// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * Workspace forks on screen: the sidebar's tree and row menu, the fork and
 * merge dialogs, the Move dialog's destinations, and the menu's keyboard use.
 *
 * The rules are `workspaceForks.test.js`'s and `workspaceContextMenu.test.js`'s;
 * this is that the right ones reach the page and the right calls leave it.
 */

import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { createApp, h, reactive, ref } from 'vue'
import { createPinia } from 'pinia'

const route = { path: '/workspaces/p1', params: { id: 'p1' }, query: {} }
const push = vi.fn()
vi.mock('vue-router', () => ({
  useRoute: () => route,
  useRouter: () => ({ push }),
}))

let workspaceList = []
const fetchWorkspaces = vi.fn(() => Promise.resolve({ workspaces: workspaceList }))
const forkWorkspace = vi.fn(() => Promise.resolve({ workspace: { id: 'f9', name: 'ops fork' } }))
const mergeFork = vi.fn(() => Promise.resolve({ parentId: 'p1', movedTasks: 2 }))
const fetchTaskCounts = vi.fn(() => Promise.resolve({ ongoing: 0, notstarted: 0, scheduled: 0, completed: 2 }))
const fetchWorkspaceSession = vi.fn(async () => null)
vi.mock('../src/api', async (importOriginal) => ({
  ...(await importOriginal()),
  fetchWorkspaceSession: (...a) => fetchWorkspaceSession(...a),
  fetchWorkspaces: (...a) => fetchWorkspaces(...a),
  forkWorkspace: (...a) => forkWorkspace(...a),
  mergeFork: (...a) => mergeFork(...a),
  fetchTaskCounts: (...a) => fetchTaskCounts(...a),
}))

const { default: SidebarWorkspaces } = await import('../src/components/SidebarWorkspaces.vue')
const { default: MoveTaskModal } = await import('../src/components/MoveTaskModal.vue')
const { default: ContextMenu } = await import('../src/components/ContextMenu.vue')
const { useWorkspaceStore } = await import('../src/stores/workspaceStore')
const { useToasts } = await import('../src/composables/useToasts')
const { useTaskView } = await import('../src/composables/useTaskView')

const settle = () => new Promise((r) => setTimeout(r, 30))

const PARENT = { id: 'p1', name: 'ops', workingDirectory: '/srv/ops' }
const WEB = { id: 'w1', name: 'web' }
const FORK = { id: 'f1', name: 'ops try', forkOfId: 'p1', forkOf: { id: 'p1', name: 'ops' }, unfinishedTasks: 0, workingDirectory: '/home/me/.agentrq/forks/f1' }
const SUPERVISOR = { id: 's1', name: 'supervisor' }
const ARCHIVED = { id: 's1', name: 'old', archivedAt: '2026-01-01' }

let apps = []
function mount(component, props = {}, workspaces = [PARENT, FORK, WEB, SUPERVISOR]) {
  workspaceList = workspaces.map((w) => ({ ...w }))
  const el = document.createElement('div')
  document.body.appendChild(el)
  const pinia = createPinia()
  const app = createApp({ render: () => h(component, props) })
  app.use(pinia)
  useWorkspaceStore(pinia).workspaces = workspaces.map((w) => ({ ...w }))
  app.component('RouterLink', {
    props: ['to'],
    setup: (p, { slots, attrs }) => () => h('a', { ...attrs, href: String(p.to) }, slots.default?.()),
  })
  app.mount(el)
  apps.push(app)
  return { el, store: useWorkspaceStore(pinia) }
}

const text = (node) => (node?.textContent ?? '').replace(/\s+/g, ' ').trim()
const menuButtons = () => [...document.body.querySelectorAll('[role=menu] button')]

beforeEach(() => {
  apps.forEach((a) => a.unmount())
  apps = []
  document.body.innerHTML = ''
  localStorage.clear()
  vi.clearAllMocks()
})
afterEach(() => {
  apps.forEach((a) => a.unmount())
  apps = []
})

describe('the sidebar', () => {
  const sidebar = () => mount(SidebarWorkspaces, { workspaces: [SUPERVISOR, PARENT, FORK, WEB] })

  it('opens a workspace on its board once the board was the last pick, on a large screen only', async () => {
    const hrefs = (el) => [...el.querySelectorAll('a')].map((a) => a.getAttribute('href'))
    expect(hrefs(sidebar().el)).toEqual(['/workspaces/s1', '/workspaces/p1', '/workspaces/f1', '/workspaces/w1'])
    useTaskView().rememberBoard(true)
    const width = window.innerWidth
    try {
      expect(hrefs(sidebar().el)).toEqual(['/workspaces/s1/board', '/workspaces/p1/board', '/workspaces/f1', '/workspaces/w1/board'])
      Object.defineProperty(window, 'innerWidth', { configurable: true, value: 900 })
      expect(hrefs(sidebar().el)).toEqual(['/workspaces/s1', '/workspaces/p1', '/workspaces/f1', '/workspaces/w1'])
    } finally {
      Object.defineProperty(window, 'innerWidth', { configurable: true, value: width })
      useTaskView().rememberBoard(false)
    }
  })

  it('lists each fork under its parent, indented, with the fork mark, its name without the parent\'s', async () => {
    const { el } = sidebar()
    await settle()
    const rows = [...el.querySelectorAll('[data-test=sidebar-workspace], [data-test=sidebar-fork]')].map((r) => `${r.dataset.test}:${text(r.querySelector('span.truncate'))}`)
    expect(rows).toEqual(['sidebar-workspace:supervisor', 'sidebar-workspace:ops', 'sidebar-fork:try', 'sidebar-workspace:web'])
    const fork = el.querySelector('[data-test=sidebar-fork] a')
    expect(fork.querySelector('span').title).toBe('ops try')
    expect(fork.querySelector('svg circle')).toBeTruthy()
  })

  it('marks a row by its tasks, pulsing red when a task is ongoing with the agent offline, and counts those queued for the agent', async () => {
    const overview = new Map([
      ['p1', { counts: { pending: 1, ongoing: 1, queued: 2 } }],
      ['f1', { counts: { ongoing: 1 }, tasks: [{ id: 't1', status: 'ongoing', title: 'x' }] }],
      ['w1', { counts: { ongoing: 1 } }],
      ['s1', { counts: { ongoing: 0, queued: 0 } }],
    ])
    const list = [PARENT, { ...FORK, agentConnected: true }, { ...WEB, agentConnected: false }, { ...WEB, id: 's1', name: 'zed' }]
    const { el } = mount(SidebarWorkspaces, { workspaces: list, overview }, list)
    await settle()
    const rows = [...el.querySelectorAll('[data-test=sidebar-workspace], [data-test=sidebar-fork]')]
    const mark = (r) => r.querySelector('[data-test=sidebar-activity]')
    expect(mark(rows[0]).title).toBe('Waiting on you')
    expect(mark(rows[0]).className).toMatch(/bg-yellow-400/)
    expect(text(rows[0].querySelector('[data-test=sidebar-queued]'))).toBe('2')
    expect(rows[1].querySelector('[data-test=sidebar-mark]').dataset.tone).toBe('ongoing')
    expect(mark(rows[2]).className).toContain('bg-red-500')
    expect(mark(rows[2]).className).toContain('animate-pulse')
    expect(rows[2].querySelector('[data-test=sidebar-queued]')).toBe(null)
    expect(mark(rows[3])).toBe(null)
    expect(rows[3].querySelector('[title="Agent Offline"]')).toBeTruthy()
  })

  it('lists the online above the offline, and moves a row as its agent comes and goes', async () => {
    const list = reactive([{ ...PARENT }, { ...FORK }, { ...FORK, id: 'f2', name: 'ops two' }, { ...WEB, agentConnected: true }])
    const { el } = mount(SidebarWorkspaces, { workspaces: list }, list)
    const names = () => [...el.querySelectorAll('[data-test=sidebar-workspace], [data-test=sidebar-fork]')].map((r) => text(r.querySelector('span.truncate')))
    expect(names()).toEqual(['web', 'ops', 'try', 'two'])
    list[2].agentConnected = true
    await settle()
    expect(names()).toEqual(['ops', 'two', 'try', 'web'])
  })

  it('names each workspace\'s one current task, ongoing before blocked, which opens the task', async () => {
    const task = (id, status) => ({ id, status, title: `Task ${id}` })
    const overview = new Map([
      ['p1', { counts: { ongoing: 1, blocked: 1 }, tasks: [task('t1', 'ongoing'), task('t2', 'blocked')] }],
      ['f1', { counts: { blocked: 1 }, tasks: [task('t3', 'blocked'), task('t4', 'notstarted')] }],
      ['w1', { counts: { notstarted: 1 }, tasks: [task('t5', 'notstarted')] }],
    ])
    const list = [{ ...PARENT, agentConnected: true }, { ...FORK, agentConnected: true }, WEB]
    const { el } = mount(SidebarWorkspaces, { workspaces: list, overview }, list)
    await settle()
    expect([...el.querySelectorAll('[data-test=sidebar-task]')].map((a) => `${text(a)} ${a.getAttribute('href')}`))
      .toEqual(['Task t1 /workspaces/p1/tasks/t1', 'Task t3 /workspaces/f1/tasks/t3'])
    expect([...el.querySelectorAll('[data-test=sidebar-mark]')].map((m) => m.dataset.tone)).toEqual(['ongoing', 'blocked'])
    // The fork's row reads as its task alone, and all of it opens the task.
    const fork = el.querySelector('[data-test=sidebar-fork]')
    expect(text(fork)).toBe('Task t3')
    expect(fork.querySelectorAll('a')).toHaveLength(1)
  })

  it('names a fork on no task by its next, else by the last it completed, greyed and checked, and a workspace by neither', async () => {
    const task = (id, status) => ({ id, status, title: `Task ${id}` })
    const overview = new Map([
      ['p1', { counts: { completed: 1 }, tasks: [task('t1', 'completed')] }],
      ['f1', { counts: { completed: 2 }, tasks: [task('t2', 'completed'), task('t3', 'completed')] }],
      ['f2', { counts: { blocked: 1, completed: 1 }, tasks: [task('t4', 'blocked'), task('t5', 'completed')] }],
      ['f3', { counts: { rejected: 1 }, tasks: [task('t6', 'rejected')] }],
      ['f4', { counts: { notstarted: 2, completed: 1 }, tasks: [task('t7', 'notstarted'), task('t8', 'notstarted'), task('t9', 'completed')] }],
    ])
    const list = [PARENT, FORK, { ...FORK, id: 'f2', name: 'ops two' }, { ...FORK, id: 'f3', name: 'ops three' }, { ...FORK, id: 'f4', name: 'ops four' }]
    const { el } = mount(SidebarWorkspaces, { workspaces: list, overview }, list)
    await settle()
    expect(el.querySelector('[data-test=sidebar-own-task]')).toBe(null)
    const rows = [...el.querySelectorAll('[data-test=sidebar-fork]')]
    expect(rows.map((r) => `${text(r)} ${r.querySelector('[data-test=sidebar-mark]').dataset.tone} ${r.querySelector('a').getAttribute('href')}`))
      .toEqual(['Task t2 completed /workspaces/f1/tasks/t2', 'Task t4 blocked /workspaces/f2/tasks/t4', 'three idle /workspaces/f3', 'Task t7 notstarted /workspaces/f4/tasks/t7'])
    expect(rows.map((r) => r.querySelector('span.truncate').classList.contains('text-gray-400'))).toEqual([true, false, true, false])
    expect(rows[0].querySelector('a span').title).toBe('ops try')
    expect(rows[0].querySelector('[data-test=sidebar-mark]').getAttribute('aria-label')).toBe('Completed')
  })

  it('opens a fork with no task on its parent\'s list, or on its own page to start its agent', async () => {
    const list = [PARENT, { ...FORK, agentConnected: true }, { ...FORK, id: 'f2', name: 'ops two', agentConnected: false }]
    const { el } = mount(SidebarWorkspaces, { workspaces: list }, list)
    await settle()
    expect([...el.querySelectorAll('[data-test=sidebar-fork] a')].map((a) => a.getAttribute('href'))).toEqual(['/workspaces/p1', '/workspaces/f2'])
  })

  it('counts how many of a workspace and its forks are at work, not those waiting, offline or without forks', async () => {
    const at = (id, more) => ({ ...FORK, id, name: `ops ${id}`, agentConnected: true, ...more })
    const list = [{ ...PARENT, agentConnected: true }, at('f1'), at('f2', { agentConnected: false }), at('f3'), at('f4', { agentAsking: true }), at('f5'), { ...WEB, agentConnected: true }]
    const ongoing = (id, counts = {}) => [id, { counts: { ongoing: 1, ...counts }, tasks: [{ id: `t${id}`, status: 'ongoing', title: 'x' }] }]
    const overview = new Map([ongoing('p1'), ongoing('f1'), ongoing('f2'), ongoing('f3', { pending: 1 }), ongoing('f4'), ongoing('w1')])
    const { el } = mount(SidebarWorkspaces, { workspaces: list, overview }, list)
    await settle()
    expect([...el.querySelectorAll('[data-test=sidebar-working]')].map(text)).toEqual(['2 of 6 working'])
    expect([...el.querySelectorAll('[data-test=sidebar-fork] [data-test=sidebar-mark]')].map((m) => m.dataset.tone))
      .toEqual(['ongoing', 'pending', 'pending', 'idle', 'stalled'])
  })

  it('says a row\'s name on hover, and greys the logo of an agent that is away', async () => {
    const [showTooltip, hideTooltip] = [vi.fn(), vi.fn()]
    const agentClient = { name: 'claude-code' }
    const list = [{ ...PARENT, agentClient, agentConnected: true }, { ...FORK, agentClient }, { ...WEB, agentClient }, { ...FORK, id: 'f2', name: 'ops two', agentClient, agentConnected: true }]
    const { el } = mount(SidebarWorkspaces, { workspaces: list, showTooltip, hideTooltip }, list)
    await settle()
    const [parent, web] = el.querySelectorAll('[data-test=sidebar-workspace]')
    const [on, fork] = el.querySelectorAll('[data-test=sidebar-fork]')
    parent.dispatchEvent(new MouseEvent('mouseenter'))
    parent.dispatchEvent(new MouseEvent('mouseleave'))
    expect(showTooltip).toHaveBeenCalledWith(expect.any(Event), 'ops')
    expect(hideTooltip).toHaveBeenCalled()
    expect([parent, web, fork, on].map((r) => !!r.querySelector('.grayscale'))).toEqual([false, true, true, false])
  })

  it('opens a fork\'s menu from its button and the keyboard', async () => {
    const { el } = sidebar()
    await settle()
    el.querySelector('[aria-label="ops try actions"]').click()
    await settle()
    expect(menuButtons().map((b) => text(b.querySelector('span')))).toEqual(['New task', 'Start agent', 'Merge into ops'])
    document.body.querySelector('[role=menu]').dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', bubbles: true }))
    await settle()
    el.querySelector('[data-test=sidebar-fork] a').dispatchEvent(new KeyboardEvent('keydown', { key: 'F10', shiftKey: true, bubbles: true }))
    await settle()
    expect(menuButtons()).toHaveLength(3)
  })

  it('shows its forks when what it remembered cannot be read', async () => {
    localStorage.setItem('agentrq:sidebarCollapsedForks', 'nope')
    const { el } = sidebar()
    await settle()
    expect(el.querySelector('[data-test=sidebar-fork]')).toBeTruthy()
  })

  it('folds a parent\'s forks away, and remembers it', async () => {
    const { el } = sidebar()
    await settle()
    const fold = el.querySelector('[aria-label="Hide forks"]')
    fold.click()
    await settle()
    expect(el.querySelector('[data-test=sidebar-fork]')).toBe(null)
    expect(el.querySelector('[aria-label="Show forks"]').getAttribute('aria-expanded')).toBe('false')
    expect(JSON.parse(localStorage.getItem('agentrq:sidebarCollapsedForks'))).toEqual(['p1'])

    const again = mount(SidebarWorkspaces, { workspaces: [PARENT, FORK] }).el
    await settle()
    expect(again.querySelector('[data-test=sidebar-fork]')).toBe(null)
    again.querySelector('[aria-label="Show forks"]').click()
    await settle()
    expect(again.querySelector('[data-test=sidebar-fork]')).toBeTruthy()
  })

  it('offers Fork on a right-click, prompts on "<name>-fork001", forks and goes to it', async () => {
    const { el } = sidebar()
    await settle()
    const row = el.querySelectorAll('[data-test=sidebar-workspace] a')[1]
    row.dispatchEvent(new MouseEvent('contextmenu', { bubbles: true, cancelable: true, clientX: 30, clientY: 40 }))
    await settle()
    expect(fetchWorkspaces).toHaveBeenCalled()
    expect(menuButtons().map(text)).toEqual(['Fork workspace', 'Merge forks'])

    menuButtons()[0].click()
    await settle()
    const input = document.body.querySelector('#fork-name')
    expect(input.value).toBe('ops-fork001')
    input.value = 'Ops experiment'
    input.dispatchEvent(new Event('input'))
    await settle()
    expect(input.value).toBe('ops-experiment')
    input.value = 'ops-experiment!'
    input.dispatchEvent(new Event('input'))
    await settle()
    expect(input.value).toBe('ops-experiment') // a dropped keystroke leaves the field as it was
    input.value = ' '
    input.dispatchEvent(new Event('input'))
    await settle()
    const submit = document.body.querySelector('[data-test=fork-modal] button[type=submit]')
    expect(submit.disabled).toBe(true) // "-" is no name
    document.body.querySelector('[data-test=fork-modal] form').dispatchEvent(new Event('submit', { cancelable: true }))
    await settle()
    expect(forkWorkspace).not.toHaveBeenCalled()
    input.value = 'ops-experiment'
    input.dispatchEvent(new Event('input'))
    await settle()
    document.body.querySelector('[data-test=fork-modal] form').dispatchEvent(new Event('submit', { cancelable: true }))
    await settle()
    expect(forkWorkspace).toHaveBeenCalledWith('p1', { name: 'ops-experiment' })
    expect(push).toHaveBeenCalledWith('/workspaces/f9')
  })

  it('offers Merge on a fork, disabled with the reason while a task is unfinished', async () => {
    const blocked = { ...FORK, unfinishedTasks: 2 }
    const { el } = mount(SidebarWorkspaces, { workspaces: [PARENT, blocked] }, [PARENT, blocked])
    await settle()
    el.querySelector('[data-test=sidebar-fork] a').dispatchEvent(new MouseEvent('contextmenu', { bubbles: true, cancelable: true }))
    await settle()
    const [, , merge] = menuButtons()
    expect([...merge.querySelectorAll('span')].map(text)).toEqual(['Merge into ops', '2 tasks are not finished'])
    expect(merge.disabled).toBe(true)
    merge.click()
    await settle()
    expect(document.body.querySelector('[data-test=merge-modal]')).toBe(null)
  })

  it('opens the parent\'s new task form on the fork, though an unfinished task holds its merge', async () => {
    const busy = { ...FORK, unfinishedTasks: 2 }
    const { el } = mount(SidebarWorkspaces, { workspaces: [PARENT, busy] }, [PARENT, busy])
    await settle()
    el.querySelector('[aria-label="ops try actions"]').click()
    await settle()
    menuButtons()[0].click()
    await settle()
    expect(push).toHaveBeenCalledExactlyOnceWith({ path: '/workspaces/p1/tasks/new', query: { fork: 'f1' } })
    expect(menuButtons()).toHaveLength(0)
  })

  it('opens the terminal of the fork\'s agent, asked for only as the fork\'s menu opens', async () => {
    fetchWorkspaceSession.mockResolvedValueOnce({ id: 's7', kind: 'claude-code', status: 'running', workspaceId: 'f1' })
    const { el } = sidebar()
    await settle()
    el.querySelector('[aria-label="ops actions"]').click()
    await settle()
    expect(fetchWorkspaceSession).not.toHaveBeenCalled()
    el.querySelector('[aria-label="ops try actions"]').click()
    await settle()
    expect(fetchWorkspaceSession).toHaveBeenCalledExactlyOnceWith('f1')
    menuButtons()[1].click()
    await settle()
    expect(push).toHaveBeenCalledExactlyOnceWith('/sessions/s7')
    expect(menuButtons()).toHaveLength(0)

    // Its agent stopped since: the menu starts one, on the fork's own page.
    el.querySelector('[aria-label="ops try actions"]').click()
    await settle()
    expect(text(menuButtons()[1])).toBe('Start agent')
    menuButtons()[1].click()
    await settle()
    expect(push).toHaveBeenLastCalledWith('/workspaces/f1')
  })

  it('confirms a merge with what will happen, then says how many moved and goes to the parent', async () => {
    const { el } = sidebar()
    await settle()
    el.querySelector('[data-test=sidebar-fork] a').dispatchEvent(new MouseEvent('contextmenu', { bubbles: true, cancelable: true }))
    await settle()
    menuButtons()[2].click()
    await settle()
    const dialog = document.body.querySelector('[data-test=merge-modal]')
    expect(text(dialog.querySelector('h3'))).toBe('Merge into ops')
    expect(text(dialog.querySelector('[data-test=merge-message]'))).toBe(
      "The fork's agent is stopped, 2 tasks move back to ops, and the fork is removed. Its folder on the machine is left as it is: /home/me/.agentrq/forks/f1"
    )
    ;[...dialog.querySelectorAll('button')].find((b) => text(b) === 'Merge').click()
    await settle()
    expect(mergeFork).toHaveBeenCalledWith('f1', { deleteFolder: false })
    expect(useToasts().toasts.value.at(-1).message).toBe('Merged into ops: 2 tasks moved back')
    expect(push).toHaveBeenCalledWith('/workspaces/p1')
  })

  it('deletes the folder when the box is ticked, and starts unticked every time', async () => {
    const { el } = sidebar()
    await settle()
    const open = async () => {
      el.querySelector('[data-test=sidebar-fork] a').dispatchEvent(new MouseEvent('contextmenu', { bubbles: true, cancelable: true }))
      await settle()
      menuButtons()[2].click()
      await settle()
      return document.body.querySelector('[data-test=merge-modal]')
    }
    let dialog = await open()
    const box = dialog.querySelector('[data-test=merge-delete-folder]')
    expect(box.checked).toBe(false)
    box.click()
    await settle()
    expect(text(dialog.querySelector('[data-test=merge-message]'))).toMatch(/Its folder on the machine is deleted, and its git branch is kept: \/home\/me/)
    ;[...dialog.querySelectorAll('button')].find((b) => text(b) === 'Cancel').click()
    await settle()

    dialog = await open()
    expect(dialog.querySelector('[data-test=merge-delete-folder]').checked).toBe(false)
    dialog.querySelector('[data-test=merge-delete-folder]').click()
    await settle()
    ;[...dialog.querySelectorAll('button')].find((b) => text(b) === 'Merge').click()
    await settle()
    expect(mergeFork).toHaveBeenLastCalledWith('f1', { deleteFolder: true })
  })

  it('merges a workspace\'s inactive forks from its own menu, each named, the folders deleted once ticked', async () => {
    const list = [PARENT, FORK, { ...FORK, id: 'f2', name: 'ops idle' }, { ...FORK, id: 'f3', name: 'ops on', agentConnected: true }]
    const { el } = mount(SidebarWorkspaces, { workspaces: list }, list)
    await settle()
    const open = async () => {
      el.querySelector('[aria-label="ops actions"]').click()
      await settle()
      expect(menuButtons().map(text)).toEqual(['Fork workspace', 'Merge forks'])
      menuButtons()[1].click()
      await settle()
      return document.body.querySelector('[data-test=merge-forks-modal]')
    }
    const press = async (dialog, label) => {
      ;[...dialog.querySelectorAll('button')].find((b) => text(b) === label).click()
      await settle()
    }
    let dialog = await open()
    expect(text(dialog.querySelector('h3'))).toBe('Merge forks into ops')
    expect([...dialog.querySelectorAll('[data-test=merge-forks-list] li')].map(text)).toEqual(['idle', 'try'])
    dialog.querySelector('[data-test=merge-forks-delete-folders]').click()
    await settle()
    expect(text(dialog.querySelector('[data-test=merge-forks-message]'))).toMatch(/are deleted with any uncommitted changes/)
    await press(dialog, 'Cancel')
    expect(document.body.querySelector('[data-test=merge-forks-modal]')).toBe(null)

    dialog = await open()
    const box = dialog.querySelector('[data-test=merge-forks-delete-folders]')
    expect(box.checked).toBe(false)
    box.click()
    await settle()
    await press(dialog, 'Merge')
    expect(mergeFork.mock.calls).toEqual([['f2', { deleteFolder: true }], ['f1', { deleteFolder: true }]])
    expect(useToasts().toasts.value.at(-1).message).toBe('Merged 2 forks into ops: 4 tasks moved back')
    expect(push).toHaveBeenCalledWith('/workspaces/p1')
    expect(document.body.querySelector('[data-test=merge-forks-modal]')).toBe(null)
  })

  it('offers no checkbox for forks with no folder yet', async () => {
    const list = [PARENT, { ...FORK, workingDirectory: '' }]
    const { el } = mount(SidebarWorkspaces, { workspaces: list }, list)
    await settle()
    el.querySelector('[aria-label="ops actions"]').click()
    await settle()
    menuButtons()[1].click()
    await settle()
    expect(document.body.querySelector('[data-test=merge-forks-delete-folders]')).toBe(null)
  })

  it('offers no checkbox for a fork with no folder yet', async () => {
    const list = [PARENT, { ...FORK, workingDirectory: '' }, WEB, SUPERVISOR]
    const { el } = mount(SidebarWorkspaces, { workspaces: list }, list)
    await settle()
    el.querySelector('[data-test=sidebar-fork] a').dispatchEvent(new MouseEvent('contextmenu', { bubbles: true, cancelable: true }))
    await settle()
    menuButtons()[2].click()
    await settle()
    const dialog = document.body.querySelector('[data-test=merge-modal]')
    expect(dialog.querySelector('[data-test=merge-delete-folder]')).toBe(null)
    ;[...dialog.querySelectorAll('button')].find((b) => text(b) === 'Merge').click()
    await settle()
    expect(mergeFork).toHaveBeenLastCalledWith('f1', { deleteFolder: false })
  })

  it('shows a 409 from the merge as the server wrote it', async () => {
    mergeFork.mockImplementationOnce(() => Promise.reject(new Error('a task in this fork was reopened')))
    const { el } = sidebar()
    await settle()
    el.querySelector('[data-test=sidebar-fork] a').dispatchEvent(new MouseEvent('contextmenu', { bubbles: true, cancelable: true }))
    await settle()
    menuButtons()[2].click()
    await settle()
    ;[...document.body.querySelectorAll('[data-test=merge-modal] button')].find((b) => text(b) === 'Merge').click()
    await settle()
    expect(useToasts().toasts.value.at(-1).message).toBe('a task in this fork was reopened')
    expect(push).not.toHaveBeenCalled()
  })

  it('opens the menu from the row\'s button and from Shift+F10, with the focus in it', async () => {
    const { el } = sidebar()
    await settle()
    el.querySelector('[aria-label="web actions"]').click()
    await settle()
    expect(menuButtons().map(text)).toEqual(['Fork workspace'])
    expect(document.activeElement).toBe(menuButtons()[0])

    document.body.querySelector('[role=menu]').dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', bubbles: true }))
    await settle()
    expect(menuButtons()).toHaveLength(0)

    el.querySelectorAll('[data-test=sidebar-workspace] a')[2].dispatchEvent(new KeyboardEvent('keydown', { key: 'F10', shiftKey: true, bubbles: true }))
    await settle()
    expect(menuButtons().map(text)).toEqual(['Fork workspace'])
    menuButtons()[0].click()
    await settle()
    expect(document.body.querySelector('#fork-name').value).toBe('web-fork001')
  })

  it('prompts on the number after the parent\'s last fork', async () => {
    const LAST = { id: 'f4', name: 'ops-fork004', forkOfId: 'p1' }
    const { el } = mount(SidebarWorkspaces, { workspaces: [PARENT, FORK, LAST] }, [PARENT, FORK, LAST])
    await settle()
    el.querySelector('[data-test=sidebar-workspace] a').dispatchEvent(new MouseEvent('contextmenu', { bubbles: true, cancelable: true, clientX: 30, clientY: 40 }))
    await settle()
    menuButtons()[0].click()
    await settle()
    expect(document.body.querySelector('#fork-name').value).toBe('ops-fork005')
  })

  it('forks the supervisor workspace as any other', async () => {
    const { el } = sidebar()
    await settle()
    const rows = el.querySelectorAll('[data-test=sidebar-workspace] a')
    rows[rows.length - 1].dispatchEvent(new KeyboardEvent('keydown', { key: 'a', bubbles: true }))
    await settle()
    expect(menuButtons()).toHaveLength(0)

    el.querySelector('[aria-label="supervisor actions"]').click()
    await settle()
    expect(menuButtons().map(text)).toEqual(['Fork workspace'])
    menuButtons()[0].click()
    await settle()
    expect(document.body.querySelector('#fork-name').value).toBe('supervisor-fork001')
  })
})

describe('the context menu from the keyboard', () => {
  it('moves the focus with the arrows, wrapping, and skips a disabled item', async () => {
    const items = [{ key: 'a', label: 'A' }, { key: 'b', label: 'B', disabled: true, detail: 'why' }, { key: 'c', label: 'C' }]
    const onSelect = vi.fn()
    const open = ref(false)
    mount({ render: () => h(ContextMenu, { show: open.value, items, autofocus: true, onSelect }) })
    // Opened after mount, as a real menu is.
    open.value = true
    await settle()
    const [a, b, c] = menuButtons()
    expect(document.activeElement).toBe(a)
    expect(b.disabled).toBe(true)
    expect([...b.querySelectorAll('span')].map(text)).toEqual(['B', 'why'])
    const menu = document.body.querySelector('[role=menu]')
    const key = (k) => menu.dispatchEvent(new KeyboardEvent('keydown', { key: k, bubbles: true, cancelable: true }))
    key('ArrowDown')
    expect(document.activeElement).toBe(c)
    key('ArrowDown')
    expect(document.activeElement).toBe(a)
    key('ArrowUp')
    expect(document.activeElement).toBe(c)
    key('Tab')
    expect(document.activeElement).toBe(c)
    c.click()
    expect(onSelect).toHaveBeenCalledWith('c')
  })
})

describe('the Move dialog', () => {
  const open = async (current, workspaces = [PARENT, FORK, WEB, SUPERVISOR]) => {
    const onConfirm = vi.fn()
    const show = ref(false)
    const { el } = mount({ render: () => h(MoveTaskModal, { show: show.value, taskTitle: 'Fix login', currentWorkspaceId: current, onConfirm }) }, {}, workspaces)
    show.value = true
    await settle()
    return { el, onConfirm, dialog: () => document.body.querySelector('[role=dialog]') }
  }

  const rows = (dialog, section) => [...dialog().querySelectorAll(`[data-test=move-${section}] .divide-y > *`)].map(text)
  const showTab = async (dialog, name) => {
    dialog().querySelector(`[data-test=move-tab-${name}] input`).dispatchEvent(new Event('change'))
    await settle()
  }
  const search = async (dialog, q) => {
    if (!dialog().querySelector('[data-test=move-search]')) await showTab(dialog, 'others')
    const input = dialog().querySelector('[data-test=move-search]')
    input.value = q
    input.dispatchEvent(new Event('input'))
    await settle()
  }

  it('opens on the current workspace\'s forks, without its name, and switches to every other workspace', async () => {
    const { dialog } = await open('p1')
    expect([...dialog().querySelectorAll('[data-test=move-tabs] label')].map(text)).toEqual(['This workspace', 'Other workspaces'])
    expect(dialog().querySelector('[data-test=move-tab-family] input').checked).toBe(true)
    expect(rows(dialog, 'family')).toEqual(['ops (this workspace)', 'try', 'New fork of this workspace…'])
    expect(dialog().querySelector('[data-test=move-fork]').className).toMatch(/pl-7/)
    expect(dialog().querySelector('[data-test=move-others]')).toBe(null)
    await showTab(dialog, 'others')
    expect(dialog().querySelector('[data-test=move-family]')).toBe(null)
    expect(rows(dialog, 'others')).toEqual(['supervisor', 'web'])
    await showTab(dialog, 'family')
    expect(dialog().querySelector('[data-test=move-others]')).toBe(null)
  })

  it('offers a fork\'s parent and its other forks first, showing where it is', async () => {
    const SIBLING = { id: 'f2', name: 'ops b', forkOfId: 'p1' }
    const { dialog, onConfirm } = await open('f1', [PARENT, FORK, SIBLING, WEB])
    expect(rows(dialog, 'family')).toEqual(['ops', 'b', 'try (this workspace)'])
    dialog().querySelector('[data-test=move-family] [data-test=move-fork]').click()
    await settle()
    expect(dialog().querySelector('[data-test=move-family] [data-test=move-fork]').className).toMatch(/bg-black/)
    // The choice survives a look at the other tab.
    await showTab(dialog, 'others')
    expect(rows(dialog, 'others')).toEqual(['web'])
    ;[...dialog().querySelectorAll('button')].find((b) => text(b) === 'Move').click()
    expect(onConfirm).toHaveBeenCalledWith('f2')
  })

  it('searches the other workspaces by name, keeping a matching fork under its parent', async () => {
    const WEB_FORK = { id: 'w2', name: 'web beta', forkOfId: 'w1' }
    const { dialog, onConfirm } = await open('p1', [PARENT, FORK, WEB, WEB_FORK, SUPERVISOR])
    await showTab(dialog, 'others')
    expect(rows(dialog, 'others')).toEqual(['supervisor', 'web', 'beta'])
    await search(dialog, ' WEB ')
    expect(rows(dialog, 'others')).toEqual(['web', 'beta'])
    await search(dialog, 'beta')
    expect(rows(dialog, 'others')).toEqual(['web', 'beta'])
    await search(dialog, 'nothing like it')
    expect(rows(dialog, 'others')).toEqual([])
    expect(text(dialog().querySelector('[data-test=move-others]'))).toMatch(/No workspace matches “nothing like it”/)
    await search(dialog, 'sup')
    ;[...dialog().querySelectorAll('[data-test=move-others] button')][0].click()
    await settle()
    ;[...dialog().querySelectorAll('button')].find((b) => text(b) === 'Move').click()
    expect(onConfirm).toHaveBeenCalledWith('s1')
  })

  it('starts each opening on this workspace, with no search and nothing chosen', async () => {
    const onConfirm = vi.fn()
    const show = ref(false)
    mount({ render: () => h(MoveTaskModal, { show: show.value, taskTitle: 'Fix login', currentWorkspaceId: 'p1', onConfirm }) })
    show.value = true
    await settle()
    const dialog = () => document.body.querySelector('[role=dialog]')
    await search(dialog, 'web')
    dialog().querySelector('[data-test=move-others] button').click()
    show.value = false
    await settle()
    show.value = true
    await settle()
    expect(rows(dialog, 'family')).toEqual(['ops (this workspace)', 'try', 'New fork of this workspace…'])
    await showTab(dialog, 'others')
    expect(dialog().querySelector('[data-test=move-search]').value).toBe('')
    expect(rows(dialog, 'others')).toEqual(['supervisor', 'web'])
    expect([...dialog().querySelectorAll('button')].find((b) => text(b) === 'Move').disabled).toBe(true)
  })

  it('loads the workspaces when none are loaded yet, and closes on Cancel', async () => {
    const onClose = vi.fn()
    const show = ref(false)
    mount({ render: () => h(MoveTaskModal, { show: show.value, taskTitle: 'Fix login', currentWorkspaceId: 'p1', onClose }) }, {}, [])
    show.value = true
    await settle()
    expect(fetchWorkspaces).toHaveBeenCalled()
    ;[...document.body.querySelectorAll('[role=dialog] button')].find((b) => text(b) === 'Cancel').click()
    expect(onClose).toHaveBeenCalled()
  })

  it('opens on the other workspaces when this one offers only a new fork', async () => {
    const { dialog } = await open('w1')
    expect(dialog().querySelector('[data-test=move-tab-others] input').checked).toBe(true)
    expect(rows(dialog, 'others')).toEqual(['ops', 'try', 'supervisor'])
    await showTab(dialog, 'family')
    expect(rows(dialog, 'family')).toEqual(['web (this workspace)', 'New fork of this workspace…'])
  })

  it('lists everything with no switch when the workspace has no forks to offer', async () => {
    const { dialog } = await open('s1', [PARENT, FORK, WEB, ARCHIVED])
    expect(dialog().querySelector('[data-test=move-tabs]')).toBe(null)
    expect(dialog().querySelector('[data-test=move-family]')).toBe(null)
    expect(rows(dialog, 'others')).toEqual(['ops', 'try', 'web'])
  })

  it('forks, then moves into the new fork, named after the task', async () => {
    const { dialog, onConfirm } = await open('p1')
    dialog().querySelector('[data-test=move-new-fork]').click()
    await settle()
    const name = dialog().querySelector('#move-fork-name')
    expect(name.value).toBe('fix-login')
    const go = [...dialog().querySelectorAll('button')].find((b) => text(b) === 'Fork and move')
    go.click()
    await settle()
    expect(forkWorkspace).toHaveBeenCalledWith('p1', { name: 'fix-login' })
    expect(fetchWorkspaces).toHaveBeenCalled()
    expect(onConfirm).toHaveBeenCalledWith('f9')
  })

  it('says why a fork could not be made, and moves nothing', async () => {
    forkWorkspace.mockImplementationOnce(() => Promise.reject(new Error('rate limit exceeded')))
    const { dialog, onConfirm } = await open('p1')
    dialog().querySelector('[data-test=move-new-fork]').click()
    await settle()
    const name = dialog().querySelector('#move-fork-name')
    name.value = '  '
    name.dispatchEvent(new Event('input'))
    await settle()
    expect(name.value).toBe('-') // kebab-cased as typed, and still no name
    const go = [...dialog().querySelectorAll('button')].find((b) => text(b) === 'Fork and move')
    expect(go.disabled).toBe(true)
    name.value = 'x'
    name.dispatchEvent(new Event('input'))
    await settle()
    go.click()
    await settle()
    expect(text(dialog())).toMatch(/rate limit exceeded/)
    expect(onConfirm).not.toHaveBeenCalled()
  })

  it('moves to a fork\'s parent, and offers no new fork from a fork', async () => {
    const { dialog, onConfirm } = await open('f1')
    expect(dialog().querySelector('[data-test=move-new-fork]')).toBe(null)
    expect(rows(dialog, 'family')).toEqual(['ops', 'try (this workspace)'])
    dialog().querySelector('[data-test=move-family] button').click()
    await settle()
    await showTab(dialog, 'others')
    expect(rows(dialog, 'others')).toEqual(['supervisor', 'web'])
    ;[...dialog().querySelectorAll('button')].find((b) => text(b) === 'Move').click()
    expect(onConfirm).toHaveBeenCalledWith('p1')
  })

  it('has nothing to offer when there is nowhere else', async () => {
    const { dialog } = await open('s1', [ARCHIVED])
    expect(text(dialog())).toMatch(/No other workspaces available/)
  })
})
