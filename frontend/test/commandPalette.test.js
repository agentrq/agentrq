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

async function search(rows, text = 'billing') {
  searchCachedTasks.mockResolvedValue(rows)
  props.show = true
  await flush()
  type(text)
  await flush()
}

function type(text) {
  const input = el.querySelector('input')
  input.value = text
  input.dispatchEvent(new Event('input'))
}

const enter = () => el.querySelector('input').dispatchEvent(new KeyboardEvent('keydown', { key: 'Enter' }))
const ID = '0nVqwjg6JyH'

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

describe('CommandPalette and a task ID', () => {
  beforeEach(() => {
    useWorkspaceStore().workspaces = [{ id: 'w1', name: 'one' }, { id: 'w2', name: 'two' }]
  })

  it('lists a saved task an ID matches, with no request', async () => {
    await search([{ id: ID, title: 'Saved', workspaceId: 'w2' }], ID)
    expect(searchCachedTasks).toHaveBeenLastCalledWith(db, ID, { limit: 8 })
    expect(getTask).not.toHaveBeenCalled()
    expect(el.querySelector('li').textContent).toContain('Saved')
  })

  it('shows a task no saved copy holds as soon as a full ID is typed, without Enter', async () => {
    getTask.mockImplementation(async (ws, id) => {
      if (ws !== 'w2') throw new Error('404')
      return { task: { id, title: 'Far away' } }
    })
    await search([], ` ${ID} `)
    await flush()

    expect(getTask.mock.calls).toEqual([['w1', ID], ['w2', ID]])
    expect(el.querySelector('li').textContent).toContain('Far away')
    expect(el.querySelector('li').textContent).toContain('two')

    enter()
    await flush()
    expect(push).toHaveBeenCalledWith(`/workspaces/w2/tasks/${ID}`)
    expect(emitted).toBe(1)
  })

  it('says so when no workspace has the ID, and asks only once for it', async () => {
    getTask.mockRejectedValue(new Error('404'))
    await search([], ID)
    await flush()
    expect(el.textContent).toContain('No task with that ID in any of your workspaces.')

    enter()
    await flush()
    type('elsewhere')
    await flush()
    type(ID)
    await flush()
    await flush()
    expect(getTask).toHaveBeenCalledTimes(2)
    expect(push).not.toHaveBeenCalled()
    expect(el.textContent).toContain('No task with that ID in any of your workspaces.')
  })

  it('never looks up a query that is not an ID', async () => {
    await search([], 'performance1')
    enter()
    await flush()
    expect(getTask).not.toHaveBeenCalled()
    expect(el.textContent).not.toContain('No task with that ID')
  })

  it('opens the task once it is found when Enter came first', async () => {
    let answer
    getTask.mockImplementation(() => new Promise((r) => { answer = r }))
    useWorkspaceStore().workspaces = [{ id: 'w1', name: 'one' }]
    await search([], ID)
    expect(el.textContent).toContain('Looking that ID up')

    enter()
    answer({ id: ID, workspaceId: 'w1', title: 'Slow' })
    await flush()
    await flush()
    expect(push).toHaveBeenCalledTimes(1)
    expect(push).toHaveBeenCalledWith(`/workspaces/w1/tasks/${ID}`)
  })

  it('drops a lookup answer for a query the user has moved on from', async () => {
    let answer
    getTask.mockImplementation(() => new Promise((r) => { answer = r }))
    useWorkspaceStore().workspaces = [{ id: 'w1', name: 'one' }]
    await search([], ID)
    type('billing')
    await flush()
    answer({ task: { id: ID, title: 'Late' } })
    await flush()
    expect(el.textContent).not.toContain('Late')
    expect(el.textContent).not.toContain('Looking that ID up')
  })
})
