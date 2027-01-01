// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * A task an agent creates shows up on the workspace's task list, and says so
 * nowhere else: the app-wide stream toast in App.vue already announces it, so a
 * toast from the list as well was the same news twice.
 */

import { describe, it, expect, vi, afterEach } from 'vitest'
import { createApp, h, reactive } from 'vue'
import { createPinia } from 'pinia'

vi.mock('vue-router', () => ({
  useRouter: () => ({ push: vi.fn(), currentRoute: { value: { query: {} } } }),
  useRoute: () => ({ params: {}, query: {} }),
}))

const server = vi.hoisted(() => ({ tasks: [] }))
vi.mock('../src/api', async (importOriginal) => ({
  ...(await importOriginal()),
  fetchTasks: () => Promise.resolve({ tasks: server.tasks }),
  fetchWorkspaces: () => Promise.resolve({ workspaces: [] }),
  recordTelemetry: () => {},
}))

const { default: TaskFeed } = await import('../src/components/TaskFeed.vue')
const { useWorkspaceStore } = await import('../src/stores/workspaceStore')
const { useToasts } = await import('../src/composables/useToasts')
const { forgetPersonState } = await import('../src/utils/personState')

const settle = () => new Promise((r) => setTimeout(r, 30))
let app

afterEach(() => {
  app?.unmount()
  server.tasks = []
  useToasts().toasts.value = []
  forgetPersonState()
  vi.useRealTimers()
})

async function mountFeed(extra = {}) {
  const el = document.createElement('div')
  document.body.appendChild(el)
  const props = reactive({ workspaceId: 'p1', liveEvents: [], ...extra })
  const pinia = createPinia()
  app = createApp({ render: () => h(TaskFeed, props) })
  app.use(pinia)
  useWorkspaceStore(pinia).workspaces = [{ id: 'p1', name: 'ops' }]
  app.component('RouterLink', { props: ['to'], setup: (p, { slots }) => () => h('a', {}, slots.default?.()) })
  app.directive('click-outside', {})
  app.mount(el)
  await settle()
  const titles = () => [...el.querySelectorAll('h3')].map((n) => n.textContent.trim())
  return { props, titles }
}

const asking = (status, expiresAt) => ({
  id: 't1', workspaceId: 'p1', title: 'Which region?', status: 'ongoing', assignee: 'agent', createdBy: 'human',
  updatedAt: '2026-10-04T20:00:00Z', createdAt: '2026-10-04T19:00:00Z',
  messages: [{ id: 'm1', sender: 'agent', text: 'Which region?', createdAt: '2026-10-04T19:30:00Z', metadata: { type: 'elicitation_request', status, expiresAt } }],
})

describe('A task that waits on others, on the task list', () => {
  it('keeps the number when an event does not say it, and takes the one it says', async () => {
    const held = { id: 't2', workspaceId: 'p1', title: 'Announce', status: 'notstarted', assignee: 'agent', waitingOn: 2, updatedAt: '2026-10-04T20:00:00Z', createdAt: '2026-10-04T19:00:00Z' }
    const { props } = await mountFeed()
    const label = () => document.body.querySelector('[data-test="task-waiting-on"]')?.textContent.trim()
    const send = async (payload) => { props.liveEvents.push({ type: 'task.updated', payload }); await settle() }
    await send(held)
    expect(label()).toBe('Waiting on 2')
    const { waitingOn, ...unsaid } = held
    await send({ ...unsaid, title: `Announce ${waitingOn}` })
    expect(label()).toBe('Waiting on 2')
    await send({ ...held, waitingOn: 0 })
    expect(label()).toBeUndefined()
  })
})

describe('A reply that arrives while the list is open', () => {
  it('that says nothing leaves the question the list came with', async () => {
    const at = '2026-10-04T20:00:00Z'
    const asked = { id: 't4', workspaceId: 'p1', title: 'Branch', status: 'ongoing', assignee: 'agent', createdAt: at, updatedAt: at }
    server.tasks = [{ ...asked, messages: [{ id: 'm1', sender: 'agent', text: 'Which branch?', createdAt: at }] }]
    try {
      const { props } = await mountFeed({ isAgentConnected: true })
      const said = () => document.body.querySelector('[data-test=task-said]')?.textContent
      expect(said()).toBe('Asks you')
      props.liveEvents.push({ type: 'task.updated', payload: asked })
      await settle()
      expect(said()).toBe('Asks you')
    } finally {
      server.tasks = []
    }
  })

  it('that asks is what the row says, and stays when a later event carries only telemetry', async () => {
    const at = '2026-10-04T20:00:00Z'
    const live = (messages) => ({ type: 'task.updated', payload: { id: 't3', workspaceId: 'p1', title: 'Ship', status: 'ongoing', assignee: 'agent', createdAt: at, updatedAt: at, messages } })
    const { props } = await mountFeed({ isAgentConnected: true })
    const said = () => [...document.body.querySelectorAll('[data-test=workspace-task]')].map((n) => n.textContent.replace(/\s+/g, ' ')).join()
    props.liveEvents.push(live([{ sender: 'agent', text: 'Which **branch**?', createdAt: at }, { sender: 'agent', text: '900 tokens', createdAt: at, metadata: { type: 'usage' } }]))
    await settle()
    expect(said()).toContain('Asks you')
    expect(document.body.querySelector('[data-test=list-group-name]').textContent).toBe('Needs you')
    props.liveEvents.push(live([{ sender: 'agent', text: '950 tokens', createdAt: at, metadata: { type: 'usage' } }]))
    await settle()
    expect(said()).toContain('Asks you')
  })
})

describe('Pending on Me of a workspace', () => {
  // Answering a card changes the message and not the task, so the event of it
  // carries the time the one before did.
  it('drops a question answered elsewhere', async () => {
    const { props, titles } = await mountFeed({ filter: 'pending' })
    const later = new Date(Date.now() + 60_000).toISOString()
    props.liveEvents.push({ type: 'task.updated', payload: asking('pending', later) })
    await settle()
    expect(titles()).toContain('Which region?')

    props.liveEvents.push({ type: 'task.updated', payload: asking('accept', later) })
    await settle()
    expect(titles()).not.toContain('Which region?')
  })

  it('drops a question whose deadline passes', async () => {
    vi.useFakeTimers()
    server.tasks = [asking('pending', new Date(Date.now() + 60_000).toISOString())]
    const mounting = mountFeed({ filter: 'pending' })
    await vi.advanceTimersByTimeAsync(100)
    const { titles } = await mounting
    expect(titles()).toContain('Which region?')

    await vi.advanceTimersByTimeAsync(62_000)
    expect(titles()).not.toContain('Which region?')
  })
})

describe('An agent creating a task, on the task list', () => {
  it('adds the row without a toast of its own', async () => {
    const el = document.createElement('div')
    document.body.appendChild(el)
    const props = reactive({ workspaceId: 'p1', liveEvents: [] })
    const pinia = createPinia()
    app = createApp({ render: () => h(TaskFeed, props) })
    app.use(pinia)
    useWorkspaceStore(pinia).workspaces = [{ id: 'p1', name: 'ops' }]
    app.component('RouterLink', { props: ['to'], setup: (p, { slots }) => () => h('a', {}, slots.default?.()) })
    app.directive('click-outside', {})
    app.mount(el)
    await settle()

    props.liveEvents.push({
      type: 'task.created',
      payload: { id: 't9', workspaceId: 'p1', title: 'Rotate the API keys', status: 'notstarted', assignee: 'agent', createdBy: 'agent', updatedAt: '2026-10-04T20:00:00Z' },
    })
    await settle()

    expect([...el.querySelectorAll('h3')].map((n) => n.textContent.trim())).toContain('Rotate the API keys')
    expect(useToasts().toasts.value).toEqual([])
  })
})

describe('a task paused while the list is open', () => {
  it('stays, a schedule among the scheduled and another among the not started', async () => {
    const paused = (id, extra) => ({ type: 'task.updated', payload: {
      id, workspaceId: 'p1', title: `Paused ${id}`, status: 'paused', assignee: 'agent', createdBy: 'human', messages: [],
      createdAt: '2026-10-04T19:00:00Z', updatedAt: '2026-10-04T20:00:00Z', ...extra,
    } })
    for (const [filter, shown] of [['scheduled', 'Paused s'], ['notstarted', 'Paused n']]) {
      const { props, titles } = await mountFeed({ filter })
      props.liveEvents.push(paused('s', { cronSchedule: '0 9 * * *' }), paused('n'))
      await settle()
      expect(titles().filter((t) => t.startsWith('Paused '))).toEqual([shown])
      app.unmount()
    }
  })
})
