// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { createApp, h, reactive } from 'vue'
import { createPinia, setActivePinia } from 'pinia'

const push = vi.fn()
vi.mock('vue-router', () => ({ useRouter: () => ({ push }), useRoute: () => ({ params: {} }) }))

const getTask = vi.fn()
vi.mock('../src/api', () => ({
  fetchGlobalTasks: vi.fn(async () => ({ tasks: [] })),
  getTask: (...args) => getTask(...args),
  fetchWorkspaces: vi.fn(),
  getWorkspace: vi.fn(),
  TELEMETRY_UI_SEARCH: 'search',
  TELEMETRY_UI_SEARCH_OPEN: 'search-open',
}))
vi.mock('../src/composables/useUiTelemetry', () => ({
  recordUiAction: vi.fn(),
  createOncePerEpisode: () => ({ fire: () => {}, reset: () => {} }),
}))

const searchCachedTasks = vi.fn()
vi.mock('../src/composables/useCachedReads', () => ({ searchCachedTasks: (...a) => searchCachedTasks(...a) }))
const db = {}
vi.mock('../src/composables/useCachedTasks', () => ({ sharedCache: () => db }))
const forgetCachedCopy = vi.fn()
vi.mock('../src/composables/useCacheStorage', () => ({ forgetCachedCopy: (...a) => forgetCachedCopy(...a) }))

import CommandPalette from '../src/components/CommandPalette.vue'
import { useWorkspaceStore } from '../src/stores/workspaceStore'

const flush = () => new Promise((r) => setTimeout(r, 0))

let app, el, props, emitted
beforeEach(() => {
  const pinia = createPinia()
  setActivePinia(pinia)
  useWorkspaceStore().workspaces = [{ id: 'parent', name: 'parent' }]
  push.mockReset()
  getTask.mockReset()
  forgetCachedCopy.mockReset()
  emitted = 0
  props = reactive({ show: false })
  el = document.createElement('div')
  document.body.appendChild(el)
  app = createApp({ render: () => h(CommandPalette, { show: props.show, onClose: () => { emitted += 1 } }) })
  app.use(pinia)
  app.mount(el)
})
afterEach(() => {
  app.unmount()
  el.remove()
})

async function search(rows) {
  searchCachedTasks.mockResolvedValue(rows)
  props.show = true
  await flush()
  const input = el.querySelector('input')
  input.value = 'billing'
  input.dispatchEvent(new Event('input'))
  await flush()
}

describe('CommandPalette and a merged fork', () => {
  it('lists a task saved under the fork and the parent once, from the parent', async () => {
    await search([
      { id: 't1', title: 'Billing fix', workspaceId: 'fork' },
      { id: 't1', title: 'Billing fix', workspaceId: 'parent' },
    ])
    expect(el.querySelectorAll('li')).toHaveLength(1)

    el.querySelector('li button').click()
    await flush()
    expect(getTask).not.toHaveBeenCalled()
    expect(push).toHaveBeenCalledWith('/workspaces/parent/tasks/t1')
  })

  it('opens a task saved only under the fork where it lives now, and forgets that copy', async () => {
    const stale = { id: 't1', title: 'Billing fix', workspaceId: 'fork' }
    getTask.mockResolvedValue({ task: { id: 't1', workspaceId: 'parent' } })
    await search([stale])

    el.querySelector('input').dispatchEvent(new KeyboardEvent('keydown', { key: 'Enter' }))
    await flush()
    expect(getTask).toHaveBeenCalledWith('parent', 't1')
    expect(forgetCachedCopy).toHaveBeenCalledWith(db, stale)
    expect(push).toHaveBeenCalledWith('/workspaces/parent/tasks/t1')
    expect(emitted).toBe(1)
  })
})
