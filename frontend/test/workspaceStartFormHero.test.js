// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * An offline workspace folds its "Start your first agent" introduction away
 * while the start form is open, so the form has the room. A machine is the one
 * way to run its agent: with one online the panel starts it, and with none the
 * page offers to set one up.
 */

import { describe, it, expect, vi, afterEach } from 'vitest'
import { createApp, h, nextTick } from 'vue'
import { createPinia } from 'pinia'

vi.mock('vue-router', () => ({
  useRoute: () => ({ params: { id: 'ws1' }, path: '/workspaces/ws1', query: {} }),
  useRouter: () => ({ push: vi.fn() }),
  RouterView: { render: () => null },
}))

vi.mock('../src/useEventBus', async () => {
  const { ref } = await import('vue')
  return { useEventBus: () => ({ connect() {}, disconnect() {}, onEvent: () => () => {}, events: ref([]), isConnected: ref(true) }) }
})

vi.mock('../src/api', async (importOriginal) => ({
  ...(await importOriginal()),
  getWorkspace: () => Promise.resolve({ workspace: { id: 'ws1', name: 'Ops', agentConnected: false } }),
  fetchTasks: () => Promise.resolve({ tasks: [] }),
}))

const stub = { render: () => null }
vi.mock('../src/components/TaskFeed.vue', () => ({ default: stub }))

// The panel's only part here is to say when its form opens, and what machines
// there are.
let emitOpen
let emitPanel
vi.mock('../src/components/StartAgentPanel.vue', () => ({
  default: {
    emits: ['open', 'availability', 'no-machine'],
    setup(_, { emit }) {
      emitOpen = (v) => emit('open', v)
      emitPanel = emit
      return () => null
    },
  },
}))

const { default: WorkspaceDetailView } = await import('../src/views/WorkspaceDetailView.vue')

let app
let el

afterEach(() => {
  app?.unmount()
  el?.remove()
})

async function mount() {
  el = document.createElement('div')
  document.body.appendChild(el)
  app = createApp({ render: () => h(WorkspaceDetailView) })
  app.use(createPinia())
  app.component('RouterLink', { props: ['to'], render() { return h('a', { href: String(this.to) }, this.$slots.default?.()) } })
  app.component('RouterView', stub)
  app.directive('click-outside', {})
  app.mount(el)
  await new Promise((r) => setTimeout(r, 30))
}

const text = () => el.textContent.replace(/\s+/g, ' ')
const setUpMachine = () => el.querySelector('[data-test="set-up-machine"]')

describe('the offline workspace introduction', () => {
  it('folds away while the start form is open, and comes back when it closes', async () => {
    await mount()
    expect(el.textContent).toContain('Start your first agent')
    emitOpen(true)
    await nextTick()
    expect(el.textContent).not.toContain('Start your first agent')
    emitOpen(false)
    await nextTick()
    expect(el.textContent).toContain('Start your first agent')
  })

  it('offers to set up a machine when there is none, and nothing about MCP', async () => {
    await mount()
    emitPanel('no-machine', true)
    await nextTick()
    expect(text()).toContain('This workspace is offline. Set up a machine to run its agent.')
    expect(setUpMachine().getAttribute('href')).toBe('/machines')
    expect(text()).not.toMatch(/MCP|Setup Guide/)
  })

  it('leaves starting the agent to the panel when a machine is online', async () => {
    await mount()
    emitPanel('no-machine', false)
    emitPanel('availability', true)
    await nextTick()
    expect(text()).toContain('No agent is running here. Start one on your machine.')
    expect(setUpMachine()).toBeNull()
    expect(text()).not.toMatch(/MCP|Setup Guide/)
  })
})
