// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * A question of the agent's waiting in its terminal turns the workspace's
 * terminal icon and its dot yellow, as the sidebar's does: from the workspace
 * as the server reads it, then as the event stream says.
 */

import { describe, it, expect, vi, afterEach } from 'vitest'
import { createApp, h, inject, nextTick } from 'vue'
import { createPinia, setActivePinia } from 'pinia'

const opened = vi.hoisted(() => ({ taskId: undefined, shows: false, showsNoAnswer: false }))
vi.mock('vue-router', () => ({
  useRoute: () => ({ params: { id: 'ws1', taskId: opened.taskId }, path: '/workspaces/ws1', query: {} }),
  useRouter: () => ({ push: vi.fn(), replace: vi.fn() }),
  RouterView: { render: () => null },
}))
vi.mock('../src/useEventBus', async () => {
  const { ref } = await import('vue')
  return { useEventBus: () => ({ connect() {}, disconnect() {}, onEvent: () => () => {}, events: ref([]), isConnected: ref(true) }) }
})
const session = vi.hoisted(() => ({ current: null }))
// The workspace as the server reads it: agentAsking only while a question waits.
const served = vi.hoisted(() => ({ asking: false }))
const ops = () => ({ id: 'ws1', name: 'Ops', agentConnected: true, ...(served.asking ? { agentAsking: true } : {}), ...(served.noAnswerSince ? { noAnswerSince: served.noAnswerSince } : {}) })
vi.mock('../src/api', async (importOriginal) => ({
  ...await importOriginal(),
  getWorkspace: () => Promise.resolve({ workspace: ops() }),
  fetchWorkspaces: () => Promise.resolve({ workspaces: [ops()] }),
  fetchTasks: () => Promise.resolve({ tasks: [] }),
  fetchWorkspaceSession: () => Promise.resolve(session.current),
  fetchWorkspaceSessions: () => Promise.resolve(session.current ? [session.current] : []),
  getTerminalText: () => Promise.resolve({ question: 'Do you want to proceed?' }),
}))
const stub = { render: () => null }
vi.mock('../src/components/TaskFeed.vue', () => ({ default: stub }))
vi.mock('../src/components/StartAgentPanel.vue', () => ({ default: stub }))

const { default: WorkspaceDetailView } = await import('../src/views/WorkspaceDetailView.vue')
const { useWorkspaceStore } = await import('../src/stores/workspaceStore')
const { workspaceDot } = await import('../src/composables/useWorkspaceOverview')

let app
let el
afterEach(() => {
  app?.unmount()
  el?.remove()
  app = null
})

const mountWithout = () => mount(false, null)
async function mount(asking, running = { id: 's1', machineId: 'm1', workspaceId: 'ws1', kind: 'claude-code', status: 'running', asking }) {
  served.asking = asking
  session.current = running
  el = document.createElement('div')
  document.body.appendChild(el)
  const pinia = createPinia()
  setActivePinia(pinia)
  app = createApp({ render: () => h(WorkspaceDetailView) })
  app.use(pinia)
  // The open task, which says whether it shows the question itself.
  app.component('RouterView', {
    emits: ['shows-question', 'shows-no-answer'],
    setup: (_, { emit }) => {
      opened.terminal = inject('chatTerminal', null)
      if (opened.shows) emit('shows-question', true)
      if (opened.showsNoAnswer) emit('shows-no-answer', true)
      return () => null
    },
  })
  app.component('RouterLink', stub)
  app.directive('click-outside', {})
  app.mount(el)
  await new Promise((r) => setTimeout(r, 30))
}
const terminal = () => el.querySelector('[data-test="workspace-terminal"]')
const dot = () => el.querySelector('[data-test="workspace-status-dot"]')

describe('a question waiting in the agent\'s terminal', () => {
  it('is shown as the page loads, from the workspace the server read', async () => {
    await mount(true)
    expect(terminal().className).toContain('text-yellow-500')
    expect(terminal().getAttribute('title')).toBe('Claude Code is waiting for you in its terminal')
    expect(dot().className).toContain('bg-yellow-400')
  })

  it('follows the event stream once it speaks, and goes when answered', async () => {
    await mount(false)
    expect(terminal().className).toContain('text-emerald-600')
    expect(terminal().getAttribute('title')).toBe('Agent terminal')
    const store = useWorkspaceStore()
    store.workspaces = [{ id: 'ws1', name: 'Ops', agentConnected: true }]
    store.updateAgentAsking('ws1', true)
    await nextTick()
    expect(terminal().className).toContain('text-yellow-500')
    store.updateAgentAsking('ws1', false)
    await nextTick()
    expect(terminal().className).toContain('text-emerald-600')
    // A workspace the store does not hold is left alone.
    store.updateAgentAsking('ws9', true)
    expect(store.workspaces.find((w) => w.id === 'ws9')).toBeUndefined()
  })

  // The issue (#1669): the list is read again on every reconnect, and once it
  // said nothing of questions; the page then fell back to what the session
  // said when it loaded, long after.
  it('stays shown when the list is read again, as on a reconnect', async () => {
    await mount(true)
    const store = useWorkspaceStore()
    await store.fetchWorkspaces()
    await nextTick()
    expect(terminal().className).toContain('text-yellow-500')
    expect(dot().className).toContain('bg-yellow-400')
  })

  it('stays gone once answered when the list is read again, whatever the page loaded with', async () => {
    await mount(true)
    const store = useWorkspaceStore()
    await store.fetchWorkspaces()
    served.asking = false
    store.updateAgentAsking('ws1', false)
    await store.fetchWorkspaces()
    await nextTick()
    expect(terminal().className).toContain('text-emerald-600')
    expect(dot().className).not.toContain('bg-yellow-400')
  })
})

describe('an open task, with no header above it', () => {
  afterEach(() => { opened.taskId = undefined })

  it('is told where its agent\'s terminal is, and that a question waits there', async () => {
    opened.taskId = 't1'
    await mount(true)
    expect(opened.terminal.value).toEqual({ to: '/sessions/s1', label: 'Claude Code is waiting for you in its terminal', waiting: true })
    session.current = null
    app.unmount()
    served.asking = false
    await mountWithout()
    expect(opened.terminal.value).toBe(null)
  })
})

describe('the line that says a question waits', () => {
  afterEach(() => { opened.taskId = undefined; opened.shows = false })

  it('is at the workspace, without the question\'s text', async () => {
    await mount(true)
    expect(el.querySelector('[data-testid="terminal-question"]').textContent).toContain('is waiting for you in its terminal')
    expect(el.textContent).not.toContain('Do you want to proceed?')
  })

  it('is left to an open task that says it itself', async () => {
    Object.assign(opened, { taskId: 't1', shows: true })
    await mount(true)
    expect(el.querySelector('[data-testid="terminal-question"]')).toBeNull()
  })
})

describe('the question beside an open task that does not show it', () => {
  afterEach(() => { opened.taskId = undefined })

  it('stays at the workspace', async () => {
    opened.taskId = 't1'
    await mount(true)
    expect(el.querySelector('[data-testid="terminal-question"]').textContent).toContain('is waiting for you in its terminal')
  })
})

describe('workspaceDot', () => {
  it('puts a waiting question before everything else', () => {
    expect(workspaceDot({ ongoing: 2, pending: 1 }, true, true)).toEqual({
      dot: expect.stringContaining('bg-yellow-400'),
      label: 'Waiting for you in its terminal',
    })
    expect(workspaceDot({}, true).label).toBe('Agent Online')
  })
})

describe('an agent that does not answer', () => {
  const banner = () => el.querySelector('[data-testid="no-answer"]')
  const since = () => new Date(Date.now() - 12 * 60_000).toISOString()
  afterEach(() => { opened.taskId = undefined; opened.showsNoAnswer = false })

  async function quiet() {
    await mount(false)
    useWorkspaceStore().workspaces = [{ id: 'ws1', name: 'Ops', agentConnected: true, noAnswerSince: since(), noAnswerSessionId: 's1' }]
    await nextTick()
  }

  it('is said at the workspace, and not once the agent is gone', async () => {
    await quiet()
    expect(banner().textContent).toContain('No answer for 12 minutes')
    const store = useWorkspaceStore()
    store.workspaces = [{ ...store.workspaces[0], agentConnected: false }]
    await nextTick()
    expect(banner()).toBeNull()
  })

  it('is left to an open task that says it itself', async () => {
    Object.assign(opened, { taskId: 't1', showsNoAnswer: true })
    await quiet()
    expect(banner()).toBeNull()
  })

  // Nothing would drop it from the copy read for this page once it is well again.
  it('is not said from a copy of a workspace the list has not got', async () => {
    served.noAnswerSince = since()
    await mount(false)
    useWorkspaceStore().workspaces = []
    await nextTick()
    expect(banner()).toBeNull()
    served.noAnswerSince = undefined
  })
})
