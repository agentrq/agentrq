// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * Moving the open task from the list beside it leaves the person in the
 * workspace they are in: its page must not follow it, as it follows a task that
 * something else moved.
 */

import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { createApp, h, reactive } from 'vue'
import { createPinia } from 'pinia'

const push = vi.fn()
vi.mock('vue-router', () => ({
  useRouter: () => ({ push, currentRoute: { value: { query: {} } } }),
  useRoute: () => ({ params: {}, query: {} }),
}))

const task = { id: 't1', workspaceId: 'ws1', title: 'Run it', status: 'notstarted', assignee: 'agent', createdAt: new Date().toISOString() }
const moveTask = vi.fn()
vi.mock('../src/api', async (importOriginal) => ({
  ...(await importOriginal()),
  fetchTasks: () => Promise.resolve({ tasks: [task] }),
  fetchWorkspaces: () => Promise.resolve({ workspaces: [] }),
  moveTask: (...args) => moveTask(...args),
  recordTelemetry: () => {},
}))
vi.mock('../src/components/MoveTaskModal.vue', () => ({
  default: { props: ['show'], emits: ['confirm'], setup: (p, { emit }) => () => (p.show ? h('button', { id: 'move', onClick: () => emit('confirm', 'ws2') }) : null) },
}))

const { default: TaskFeed } = await import('../src/components/TaskFeed.vue')
const { default: WorkspaceTaskRow } = await import('../src/components/WorkspaceTaskRow.vue')
const { useWorkspaceStore } = await import('../src/stores/workspaceStore')
const { movedByHand } = await import('../src/movedByHand')

const settle = () => new Promise((r) => setTimeout(r, 30))
let app

beforeEach(() => { push.mockReset(); moveTask.mockReset() })
afterEach(() => { app?.unmount(); document.body.innerHTML = '' })

async function moveOpenTask() {
  const el = document.createElement('div')
  document.body.appendChild(el)
  const props = reactive({ workspaceId: 'ws1', liveEvents: [], selectedTaskId: 't1' })
  const pinia = createPinia()
  app = createApp({ render: () => h(TaskFeed, props) })
  app.use(pinia)
  useWorkspaceStore(pinia).workspaces = [{ id: 'ws1', name: 'ops' }]
  app.component('RouterLink', { props: ['to'], setup: (p, { slots }) => () => h('a', {}, slots.default?.()) })
  app.directive('click-outside', {})
  app.mount(el)
  await settle()
  const find = (node) => {
    if (!node) return null
    if (node.type === WorkspaceTaskRow) return node
    for (const child of [node.component?.subTree, node.suspense?.activeBranch, ...(Array.isArray(node.children) ? node.children : [])]) {
      const found = child && typeof child === 'object' ? find(child) : null
      if (found) return found
    }
    return null
  }
  const row = find(app._instance?.subTree ?? app._container._vnode)
  row.props.onMenu(new MouseEvent('contextmenu'))
  await settle()
  const entry = [...document.querySelectorAll('button, [role="menuitem"]')].find((b) => /move/i.test(b.textContent))
  entry.click()
  await settle()
  document.getElementById('move').click()
  await settle()
}

describe('moving the open task from the list', () => {
  it('has its page stay until the list has left it', async () => {
    let during
    moveTask.mockImplementation(async () => { during = [...movedByHand]; return { task } })
    push.mockImplementation(async () => { during.push(...movedByHand) })
    await moveOpenTask()
    expect(moveTask).toHaveBeenCalledWith('ws1', 't1', 'ws2')
    expect(push).toHaveBeenCalledWith('/workspaces/ws1')
    expect(during).toEqual(['t1', 't1'])
    expect(movedByHand.size).toBe(0)
  })

  it('has it follow again after a move that failed', async () => {
    moveTask.mockRejectedValue(new Error('no'))
    await moveOpenTask()
    expect(push).not.toHaveBeenCalled()
    expect(movedByHand.size).toBe(0)
  })
})
