// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * With no agent connected, a phone's header offers the terminal icon in the
 * offline grey. It opens the start panel, which a phone otherwise keeps hidden behind
 * the task list, and the URL carries it so the back button returns.
 */

import { describe, it, expect, vi, afterEach } from 'vitest'
import { createApp, h, nextTick, reactive } from 'vue'
import { createPinia } from 'pinia'

const state = vi.hoisted(() => ({ route: null, push: null, ws: null, mobile: false }))

vi.mock('vue-router', () => ({
  useRoute: () => state.route,
  useRouter: () => ({ push: state.push, replace: vi.fn() }),
  RouterView: { render: () => null },
}))

vi.mock('../src/useEventBus', async () => {
  const { ref } = await import('vue')
  return { useEventBus: () => ({ connect() {}, disconnect() {}, onEvent: () => () => {}, events: ref([]), isConnected: ref(true) }) }
})

vi.mock('../src/composables/useViewport', async () => {
  const { ref } = await import('vue')
  return { useViewport: () => ({ isMobile: ref(state.mobile) }) }
})

vi.mock('../src/api', async (importOriginal) => ({
  ...(await importOriginal()),
  getWorkspace: () => Promise.resolve({ workspace: state.ws }),
  fetchTasks: () => Promise.resolve({ tasks: [] }),
  fetchWorkspaceSession: () => Promise.resolve(null),
}))

const stub = { render: () => null }
vi.mock('../src/components/TaskFeed.vue', () => ({ default: { render: () => h('div', { 'data-test': 'feed' }) } }))
vi.mock('../src/components/StartAgentPanel.vue', () => ({
  default: { props: ['bare'], render() { return h('div', { 'data-test': 'start-panel', 'data-bare': String(this.bare) }) } },
}))

const { default: WorkspaceDetailView } = await import('../src/views/WorkspaceDetailView.vue')

let app
let el

afterEach(() => {
  app?.unmount()
  el?.remove()
  app = null
})

async function mount({ connected = false, archived = false, query = {}, mobile = false } = {}) {
  state.ws = { id: 'ws1', name: 'Ops', agentConnected: connected, ...(archived ? { archivedAt: '2026-01-01T00:00:00Z' } : {}) }
  state.route = reactive({ params: { id: 'ws1' }, path: '/workspaces/ws1', query })
  state.push = vi.fn()
  state.mobile = mobile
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

const q = (t) => el.querySelector(`[data-test="${t}"]`)
// v-show hides by inline style on the pane that holds it.
const shown = (t) => {
  for (let n = q(t); n; n = n.parentElement) if (n.style?.display === 'none') return false
  return true
}

describe('the header start-agent button', () => {
  it('shows in the offline grey while no agent is connected, and adds start=agent to the URL', async () => {
    await mount({ mobile: true, query: { filter: 'ongoing' } })
    const button = q('workspace-start-agent')
    expect(button).not.toBeNull()
    expect(button.className).toContain('text-gray-400')
    expect(button.getAttribute('aria-label')).toBe('Start an agent')
    button.click()
    expect(state.push).toHaveBeenCalledWith({ path: '/workspaces/ws1', query: { filter: 'ongoing', start: 'agent' } })
  })

  it('is not offered once an agent is connected, nor on an archived workspace', async () => {
    await mount({ mobile: true, connected: true })
    expect(q('workspace-start-agent')).toBeNull()
    app.unmount(); el.remove()
    await mount({ mobile: true, archived: true })
    expect(q('workspace-start-agent')).toBeNull()
  })

  it('on a phone keeps the list until asked, then swaps it for the start panel', async () => {
    await mount({ mobile: true })
    expect(shown('feed')).toBe(true)
    expect(shown('start-panel')).toBe(false)
    expect(q('start-agent-back')).toBeNull()

    state.route.query = { filter: 'active', start: 'agent' }
    await nextTick()
    expect(shown('feed')).toBe(false)
    expect(shown('start-panel')).toBe(true)
    // A page of its own, as the new-task screen is: no dashed box, no card.
    expect(q('workspace-empty-pane').className).not.toContain('border-dashed')
    expect(q('start-panel').dataset.bare).toBe('true')

    q('start-agent-back').click()
    expect(state.push).toHaveBeenCalledWith({ path: '/workspaces/ws1', query: { filter: 'active' } })
  })

  it('on a wide screen is not offered: both panes show already, with no way back to draw', async () => {
    await mount({ query: { start: 'agent' } })
    expect(q('workspace-start-agent')).toBeNull()
    expect(shown('feed')).toBe(true)
    expect(shown('start-panel')).toBe(true)
    expect(q('start-agent-back')).toBeNull()
    expect(q('workspace-empty-pane').className).toContain('border-dashed')
    expect(q('start-panel').dataset.bare).toBe('false')
  })
})
