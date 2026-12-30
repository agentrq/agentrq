// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * The status menu on a task's page is a real menu: it says so to a screen
 * reader, takes the focus on the current status, moves with the arrows and
 * Home/End, and Escape closes it and hands the focus back to its button.
 */

import { describe, it, expect, vi, beforeEach } from 'vitest'
import { createApp, h, ref, nextTick } from 'vue'
import { createPinia } from 'pinia'

const push = vi.fn()
vi.mock('vue-router', () => ({
  useRoute: () => ({ path: '/workspaces/ws1/tasks/t1', params: { id: 'ws1', taskId: 't1' }, query: {} }),
  useRouter: () => ({ push, back: vi.fn() }),
}))

vi.mock('../src/useEventBus', () => ({
  useEventBus: () => ({ connect() {}, disconnect() {}, onEvent: () => () => {}, events: ref([]), isConnected: ref(false) }),
}))

vi.mock('../src/composables/useSpeechToText', () => ({
  useSpeechToText: () => ({
    isRecording: ref(false),
    isTranscribing: ref(false),
    isModelLoading: ref(false),
    modelProgress: ref(0),
    error: ref(null),
    isSupported: ref(false),
    toggleRecording: vi.fn(),
  }),
}))

vi.mock('../src/composables/useCachedTasks', () => ({
  cacheTask: vi.fn(),
  cacheTaskUpdate: (_cache, current, payload) => ({ ...current, ...payload }),
  sharedCache: () => null,
}))

let createdAt = new Date().toISOString()
let status = 'ongoing'
const task = () => ({
  id: 't1',
  title: 'Untitled',
  status,
  assignee: 'agent',
  body: 'Fix the login page redirect',
  createdAt,
  messages: [],
  toolCalls: [],
})

const updateTaskStatus = vi.fn()

vi.mock('../src/api', () => ({
  getWorkspace: () => Promise.resolve({ workspace: { id: 'ws1', name: 'Ops', agentConnected: true } }),
  getTask: () => Promise.resolve({ task: task() }),
  fetchUser: () => Promise.resolve({ id: 'u1', name: 'Dev' }),
  fetchTasks: () => Promise.resolve({ tasks: [] }),
  forkTask: vi.fn(),
  respondToTask: vi.fn(),
  getAttachmentUrl: () => '',
  getWorkspaceToken: vi.fn(),
  archiveWorkspace: vi.fn(),
  unarchiveWorkspace: vi.fn(),
  updateWorkspace: vi.fn(),
  updateTaskStatus: (...args) => updateTaskStatus(...args),
  updateTaskAssignee: vi.fn(),
  updateTaskTitle: vi.fn(),
  sendPermissionVerdict: vi.fn(),
  respondToElicitation: vi.fn(),
  stopTask: vi.fn(),
  updateTaskAllowAllCommands: vi.fn(),
  TELEMETRY_UI_COPY_MARKDOWN: 'ui.copy_markdown',
  TELEMETRY_UI_SHORTCUT_USE: 'ui.shortcut_use',
  TELEMETRY_UI_TRAJECTORY_VIEW: 'ui.trajectory_view',
  API_BASE_URL: '/api/v1',
}))

const { default: TaskDetailView } = await import('../src/views/TaskDetailView.vue')

const settle = () => new Promise((resolve) => setTimeout(resolve, 30))
const mounted = []

async function mount() {
  const el = document.createElement('div')
  document.body.appendChild(el)
  const app = createApp({ render: () => h(TaskDetailView) })
  mounted.push(app)
  app.use(createPinia())
  app.component('RouterLink', { props: ['to'], setup: (p, { slots }) => () => h('a', {}, slots.default?.()) })
  app.directive('click-outside', {})
  app.mount(el)
  await settle()
  return el
}

const $ = (sel) => document.querySelector(sel)
const options = () => [...document.querySelectorAll('[data-test=status-option]')]
const key = (target, k) => {
  const e = new KeyboardEvent('keydown', { key: k, bubbles: true, cancelable: true })
  target.dispatchEvent(e)
  return e
}
async function open() {
  $('[data-test=status-trigger]').click()
  await nextTick()
  await nextTick()
}

beforeEach(() => {
  while (mounted.length) mounted.pop().unmount()
  document.body.innerHTML = ''
  localStorage.clear()
  createdAt = new Date().toISOString()
  updateTaskStatus.mockReset()
})

describe('the status menu on a task page', () => {
  it('is a menu of menu items that opens on the current status', async () => {
    await mount()
    const trigger = $('[data-test=status-trigger]')
    expect(trigger.getAttribute('aria-haspopup')).toBe('menu')
    expect(trigger.getAttribute('aria-expanded')).toBe('false')
    expect($('[data-test=status-menu]')).toBeNull()

    await open()
    expect(trigger.getAttribute('aria-expanded')).toBe('true')
    expect($('[data-test=status-menu]').getAttribute('role')).toBe('menu')
    expect(options().map(o => o.getAttribute('role'))).toEqual(['menuitem', 'menuitem', 'menuitem', 'menuitem'])
    expect(options().map(o => o.tabIndex)).toEqual([-1, 0, -1, -1])
    expect(document.activeElement).toBe(options()[1])
  })

  it('moves with the arrows, wrapping, and Home/End; other keys pass', async () => {
    await mount()
    await open()
    const menu = $('[data-test=status-menu]')
    key(menu, 'ArrowDown'); expect(document.activeElement).toBe(options()[2])
    key(menu, 'ArrowDown'); key(menu, 'ArrowDown'); expect(document.activeElement).toBe(options()[0])
    key(menu, 'ArrowUp'); expect(document.activeElement).toBe(options()[3])
    key(menu, 'Home'); expect(document.activeElement).toBe(options()[0])
    key(menu, 'End'); expect(document.activeElement).toBe(options()[3])
    expect(key(menu, 'a').defaultPrevented).toBe(false)
    expect(document.activeElement).toBe(options()[3])
  })

  it('closes on Escape and gives the focus back; Escape with it shut passes', async () => {
    await mount()
    await open()
    expect(key(window, 'Escape').defaultPrevented).toBe(true)
    await nextTick()
    expect($('[data-test=status-menu]')).toBeNull()
    expect(document.activeElement).toBe($('[data-test=status-trigger]'))
    expect(key(window, 'Escape').defaultPrevented).toBe(false)
  })

  it('closes on Tab and Shift+Tab, leaving the browser to move the focus on from its button', async () => {
    for (const shiftKey of [false, true]) {
      await mount()
      await open()
      const e = new KeyboardEvent('keydown', { key: 'Tab', shiftKey, bubbles: true, cancelable: true })
      $('[data-test=status-menu]').dispatchEvent(e)
      expect(e.defaultPrevented).toBe(false)
      expect(document.activeElement).toBe($('[data-test=status-trigger]'))
      await nextTick()
      expect($('[data-test=status-menu]')).toBeNull()
      mounted.pop().unmount()
      document.body.innerHTML = ''
    }
  })

  it('a second click on its button closes it, and picking a status sets it and closes', async () => {
    await mount()
    await open()
    await open()
    expect($('[data-test=status-menu]')).toBeNull()

    updateTaskStatus.mockResolvedValue({ task: { status: 'completed' } })
    await open()
    options()[2].click()
    await settle()
    expect(updateTaskStatus).toHaveBeenCalledWith('ws1', 't1', 'completed')
    expect($('[data-test=status-menu]')).toBeNull()
  })

  it('is the last item of its row, stretched to the height of the row', async () => {
    await mount()
    const holder = $('[data-test=status-trigger]').parentElement
    expect(holder.parentElement.lastElementChild).toBe(holder)
    expect(holder.className).toContain('self-stretch')
  })
})

describe('a status the server refuses', () => {
  it('says why, and links the task in the way', async () => {
    const { useToasts } = await import('../src/composables/useToasts')
    updateTaskStatus.mockRejectedValue(Object.assign(new Error('«Fix the login» is still ongoing'), { ongoingTask: { id: 't9', workspaceId: 'w1' } }))
    await mount()
    await open()
    options()[0].click()
    await settle()

    expect(useToasts().toasts.value.at(-1)).toMatchObject({
      message: 'Failed to update status: «Fix the login» is still ongoing',
      link: { taskId: 't9', workspaceId: 'w1' },
    })
  })
})

describe('a paused task', () => {
  it('says who can start it again, and offers no other status', async () => {
    status = 'paused'
    await mount()
    status = 'ongoing'
    const notices = [...document.querySelectorAll('[data-test=paused-notice]')]
    expect(notices.at(-1).textContent).toContain('An admin of the account can start it again.')
    const trigger = [...document.querySelectorAll('[data-test=status-trigger]')].at(-1)
    expect(trigger.disabled).toBe(true)
    expect(trigger.textContent).toContain('paused')
  })
})
