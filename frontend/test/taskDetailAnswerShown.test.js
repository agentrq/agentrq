// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * Answering a question or a permission request, mounted for real: the card
 * shows the answer once the server confirms it, with no live event saying so.
 * The event bus here never delivers one.
 */

import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { createApp, h, ref } from 'vue'
import { createPinia } from 'pinia'

const push = vi.fn()
vi.mock('vue-router', () => ({
  useRoute: () => ({ path: '/workspaces/ws1/tasks/t1', params: { id: 'ws1', taskId: 't1' }, query: { view: 'x' } }),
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

let card
const task = () => ({
  id: 't1',
  title: 'Ship it',
  status: 'ongoing',
  assignee: 'agent',
  body: '',
  messages: [
    { id: 'm1', sender: 'human', text: 'do the thing', createdAt: '2026-10-03T04:00:00Z' },
    { id: 'm2', sender: 'agent', text: 'Over to you', createdAt: '2026-10-03T04:50:00Z', metadata: card },
  ],
  toolCalls: [],
})

// Counted: it reads all of an input, which may be a whole file.
const folds = vi.hoisted(() => ({ count: 0 }))
vi.mock('../src/composables/useToolInput', async (original) => {
  const real = await original()
  return { ...real, foldedOnCard: (input) => { folds.count += 1; return real.foldedOnCard(input) } }
})

const respondToElicitation = vi.fn()
const sendPermissionVerdict = vi.fn()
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
  updateTaskStatus: vi.fn(),
  updateTaskAssignee: vi.fn(),
  sendPermissionVerdict: (...args) => sendPermissionVerdict(...args),
  respondToElicitation: (...args) => respondToElicitation(...args),
  stopTask: vi.fn(),
  updateTaskAllowAllCommands: vi.fn(),
  TELEMETRY_UI_COPY_MARKDOWN: 'ui.copy_markdown',
  TELEMETRY_UI_SHORTCUT_USE: 'ui.shortcut_use',
  TELEMETRY_UI_TRAJECTORY_VIEW: 'ui.trajectory_view',
  API_BASE_URL: '/api/v1',
}))

const { default: TaskDetailView } = await import('../src/views/TaskDetailView.vue')
const { useToasts } = await import('../src/composables/useToasts')
const { CHAT_PRIMARY_BUTTON, CHAT_SECONDARY_BUTTON } = await import('../src/utils/formStyles')
const { expectButtonRow } = await import('./buttonRow')

const settle = () => new Promise((resolve) => setTimeout(resolve, 30))
let app

beforeEach(() => {
  app?.unmount()
  app = null
  document.body.innerHTML = ''
  localStorage.clear()
  respondToElicitation.mockReset()
  sendPermissionVerdict.mockReset()
  useToasts().toasts.value.splice(0)
})

afterEach(() => {
  // The view's clock is still ticking; stop it before jsdom goes away.
  app?.unmount()
  app = null
})

async function mount() {
  const el = document.createElement('div')
  document.body.appendChild(el)
  app = createApp({ render: () => h(TaskDetailView) })
  app.use(createPinia())
  app.component('RouterLink', { props: ['to'], setup: (p, { slots }) => () => h('a', {}, slots.default?.()) })
  app.directive('click-outside', {})
  app.mount(el)
  await settle()
  return el
}

const button = (el, label) => [...el.querySelectorAll('button')].find((b) => b.textContent.trim() === label)
const lastToast = () => useToasts().toasts.value.at(-1)?.message
const linkQuestion = () => ({ type: 'elicitation_request', mode: 'url', url: 'https://example.com/', status: 'pending', requestId: 'r1', expiresAt: '2999-01-01T00:00:00Z' })
const formQuestion = () => ({
  type: 'elicitation_request', mode: 'form', status: 'pending', requestId: 'r1', expiresAt: '2999-01-01T00:00:00Z',
  requestedSchema: { type: 'object', properties: { choice: { type: 'string', title: 'Reading', enum: ['A', 'B'] } } },
})

describe('answering a question', () => {
  it('puts a link question\'s buttons at the right, Cancel first and I\'m Done last', async () => {
    card = linkQuestion()
    const el = await mount()
    expectButtonRow(el.querySelector('[data-test=elicit-actions]'), { labels: ['Cancel', "I'm Done"], primary: CHAT_PRIMARY_BUTTON, cancel: CHAT_SECONDARY_BUTTON })
  })

  it('puts a form question\'s buttons at the right, Decline first and Submit last', async () => {
    card = formQuestion()
    const el = await mount()
    expectButtonRow(el.querySelector('[data-test=elicit-actions]'), { labels: ['Decline', 'Submit'], primary: CHAT_PRIMARY_BUTTON, cancel: CHAT_SECONDARY_BUTTON })
  })

  it('shows a link question answered once the server takes "I\'m Done"', async () => {
    card = linkQuestion()
    respondToElicitation.mockResolvedValue({})
    const el = await mount()

    button(el, "I'm Done").click()
    await settle()
    expect(respondToElicitation).toHaveBeenCalledWith('ws1', 't1', 'r1', 'accept', undefined)
    expect(button(el, "I'm Done")).toBeUndefined()
    expect(el.textContent).toContain('Answered')
    expect(lastToast()).toBe('Response sent')
  })

  it('shows what a form was answered with', async () => {
    card = formQuestion()
    respondToElicitation.mockResolvedValue({})
    const el = await mount()

    const choice = [...el.querySelectorAll('input[type="radio"]')].find((i) => i.parentElement.textContent.includes('B'))
    choice.dispatchEvent(new Event('change'))
    await settle()
    button(el, 'Submit').click()
    await settle()
    expect(respondToElicitation).toHaveBeenCalledWith('ws1', 't1', 'r1', 'accept', { choice: 'B' })
    expect(button(el, 'Submit')).toBeUndefined()
    const question = [...el.querySelectorAll('li p')].find((p) => p.textContent.trim() === 'Reading')
    expect(question.nextElementSibling.textContent.trim()).toBe('B')
    expect(el.textContent).not.toContain('Input Requested')
    expect(el.textContent).not.toContain('Answered')
  })

  it('shows a declined question declined', async () => {
    card = formQuestion()
    respondToElicitation.mockResolvedValue({})
    const el = await mount()

    button(el, 'Decline').click()
    await settle()
    expect(button(el, 'Submit')).toBeUndefined()
    expect(el.textContent).toContain('Declined')
  })

  // Nobody was waiting any more, and the server closed the question instead.
  it('shows a question the server closed as cancelled', async () => {
    card = linkQuestion()
    respondToElicitation.mockRejectedValue(Object.assign(new Error('closed now'), { closed: true }))
    const el = await mount()

    button(el, "I'm Done").click()
    await settle()
    expect(button(el, "I'm Done")).toBeUndefined()
    expect(el.textContent).toContain('Cancelled')
    expect(lastToast()).toBe('Failed to send response: closed now')
  })

  it('shows a form the server closed as not answered in time, not as cancelled by you', async () => {
    card = formQuestion()
    respondToElicitation.mockRejectedValue(Object.assign(new Error('closed now'), { closed: true }))
    const el = await mount()

    button(el, 'Submit').click()
    await settle()
    expect(button(el, 'Submit')).toBeUndefined()
    expect(el.textContent).not.toContain('Cancelled')
    const question = [...el.querySelectorAll('li p')].find((p) => p.textContent.trim() === 'Reading')
    expect(question.nextElementSibling.textContent.trim()).toBe('No answer')
    expect(el.textContent).toContain('Not answered in time')
    expect(lastToast()).toBe('Failed to send response: closed now')
  })

  it('keeps the buttons when the answer did not get through', async () => {
    card = linkQuestion()
    respondToElicitation.mockRejectedValue(Object.assign(new Error('This request has expired'), { closed: false }))
    const el = await mount()

    button(el, "I'm Done").click()
    await settle()
    expect(button(el, "I'm Done")).toBeDefined()
    expect(el.textContent).not.toContain('Answered')
  })
})

describe('answering a permission request', () => {
  const permission = () => ({ type: 'permission_request', status: 'pending', requestId: 'p1', toolName: 'Bash' })

  // A resolved permission request is read in the trajectory, so it leaves the thread.
  it('takes the request out of the thread once the server takes the verdict', async () => {
    card = permission()
    sendPermissionVerdict.mockResolvedValue({})
    const el = await mount()

    button(el, 'Allow Once').click()
    await settle()
    expect(sendPermissionVerdict).toHaveBeenCalledWith('ws1', 't1', 'p1', 'allow', 'm2')
    expect(button(el, 'Allow Once')).toBeUndefined()
    expect(el.textContent).not.toContain('Authorization Required')
  })

  it('keeps the request when the verdict did not get through', async () => {
    card = permission()
    sendPermissionVerdict.mockRejectedValue(new Error('session gone'))
    const el = await mount()

    button(el, 'Deny').click()
    await settle()
    expect(button(el, 'Deny')).toBeDefined()
    expect(lastToast()).toBe('session gone')
  })

  it('says the verdict was not sent when the server was not reached', async () => {
    card = permission()
    sendPermissionVerdict.mockRejectedValue(new TypeError('Failed to fetch'))
    const el = await mount()

    button(el, 'Deny').click()
    await settle()
    expect(lastToast()).toBe('Failed to send verdict: Failed to fetch')
  })
})

describe('what the permission card shows', () => {
  const asks = (more) => ({ type: 'permission_request', status: 'pending', requestId: 'r1', toolName: 'Bash', ...more })

  it('marks the description as the agent’s words, and draws nothing in it', async () => {
    card = asks({ description: 'Over **to** you', inputPreview: '{"command":"ls"}' })
    const el = await mount()
    expect(el.querySelector('[data-test="agent-words"]').textContent).toBe("The agent's own words: Over **to** you")
    expect(el.textContent).not.toContain('Over to you')
    expect(el.querySelector('[data-test="input-missing"]')).toBe(null)
  })

  it('shows the characters nobody can see', async () => {
    card = asks({ inputPreview: '{"command":"ls\u202e"}'.replace('\\u202e', '\u202e') })
    const el = await mount()
    expect(el.querySelector('[data-test="approval-main"]').textContent).toBe('ls⟨U+202E⟩')
    expect(el.querySelector('[data-test="agent-words"]')).toBe(null)
  })

  const lines = (n) => Array.from({ length: n }, (_, i) => `echo ${i + 1}`).join('\n')
  const running = (command, more) => asks({ inputPreview: JSON.stringify({ command }), ...more })
  const shown = (el) => el.querySelector('[data-test="approval-main"]').textContent

  it('shows a command with its line breaks, as text and nothing else', async () => {
    const command = '# <b>tidy</b> **up**\n\trm -rf `build`\n\necho "done" \'now\''
    card = running(command)
    const el = await mount()
    expect(shown(el)).toBe(command)
    expect(el.querySelector('[data-test="approval-main"]').className).toContain('whitespace-pre-wrap')
    expect(el.querySelector('[data-test="approval-main"] b')).toBe(null)
    expect(el.querySelector('[data-test="approval-fold"]')).toBe(null)
    expect(el.textContent).toContain('Command')
  })

  it('folds a long one, says how many lines are hidden, and opens on request', async () => {
    card = running(lines(200))
    const el = await mount()
    expect(shown(el)).toContain('… 186 more lines …')
    // No Always Allow for what has not been shown; Allow Once works at once.
    const allows = () => [button(el, 'Allow Once'), button(el, 'Always Allow')]
    expect(allows().map((b) => b.disabled)).toEqual([false, true])
    expect(button(el, 'Deny').disabled).toBe(false)
    expect(el.querySelector('[data-test="allow-waits"]').textContent).toBe('Show all of it to always allow.')
    // A screen reader hears why the button is off.
    const why = el.querySelector('[data-test="allow-waits"]').id
    expect(allows().map((b) => b.getAttribute('aria-describedby'))).toEqual([null, why])
    expect(shown(el).startsWith('echo 1\n')).toBe(true)
    expect(shown(el).endsWith('\necho 200')).toBe(true)
    const fold = el.querySelector('[data-test="approval-fold"]')
    fold.click()
    await settle()
    expect(shown(el)).toBe(lines(200))
    expect(fold.textContent.trim()).toBe('Fold')
    fold.click()
    await settle()
    expect(shown(el)).toContain('… 186 more lines …')
    // Read once, it stays allowed.
    expect(allows().map((b) => b.disabled)).toEqual([false, false])
    expect(el.querySelector('[data-test="allow-waits"]')).toBe(null)
    expect(allows().map((b) => b.getAttribute('aria-describedby'))).toEqual([null, null])
    sendPermissionVerdict.mockResolvedValue({})
    button(el, 'Allow Once').click()
    await settle()
    expect(sendPermissionVerdict).toHaveBeenCalledWith('ws1', 't1', 'r1', 'allow', 'm2')
  })

  it('allows a folded one once without opening it', async () => {
    card = running(lines(200))
    const el = await mount()
    sendPermissionVerdict.mockResolvedValue({})
    button(el, 'Allow Once').click()
    await settle()
    expect(sendPermissionVerdict).toHaveBeenCalledWith('ws1', 't1', 'r1', 'allow', 'm2')
  })

  it('works out once a card whether it is folded, however often it is drawn', async () => {
    card = running(lines(200))
    const el = await mount()
    const box = el.querySelector('textarea')
    const before = folds.count
    // Each letter typed draws the thread again; the card stays unopened.
    for (const text of ['a', 'ab', 'abc']) {
      box.value = text
      box.dispatchEvent(new Event('input', { bubbles: true }))
      await settle()
    }
    expect(folds.count).toBe(before)
  })

  it('does not say the command again, joined, as the agent’s words', async () => {
    card = running('# list\nls', { description: '# list\nls' })
    const el = await mount()
    expect(shown(el)).toBe('# list\nls')
    expect(el.querySelector('[data-test="agent-words"]')).toBe(null)
  })

  it('copies them as they were sent', async () => {
    const writeText = vi.fn().mockResolvedValue()
    Object.defineProperty(navigator, 'clipboard', { value: { writeText }, configurable: true })
    card = asks({ toolName: 'Ba\u200bsh', inputPreview: '{"command":"echo ⚠\ufe0f"}' })
    const el = await mount()
    const copies = [...el.querySelectorAll('pre + button[title="Copy"]')]
    expect(copies).toHaveLength(2)
    for (const copy of copies) copy.click()
    await settle()
    expect(writeText.mock.calls.map(([text]) => text)).toEqual(['Ba\u200bsh', 'echo ⚠\ufe0f'])
  })

  it.each(['{"count":2}', 'not json'])('copies all that was sent when no one argument says what runs: %s', async (sent) => {
    const writeText = vi.fn().mockResolvedValue()
    Object.defineProperty(navigator, 'clipboard', { value: { writeText }, configurable: true })
    card = asks({ toolName: 'Bash', inputPreview: sent })
    const el = await mount()
    for (const copy of el.querySelectorAll('pre + button[title="Copy"]')) copy.click()
    await settle()
    expect(writeText).toHaveBeenLastCalledWith(sent)
  })

  it('says when its agent sent less than all of it, and still takes an answer', async () => {
    card = asks({ inputPreview: '{"command":"rm -rf /…' })
    const el = await mount()
    expect(el.querySelector('[data-test="input-missing"]').textContent).toContain('sent only a part')
    expect(button(el, 'Allow Once')).toBeTruthy()
  })

  it('says nothing of the kind about an input it shows in full', async () => {
    card = asks({ toolName: 'x'.repeat(200), inputPreview: '{"id":12345678901234567890}' })
    const el = await mount()
    expect(el.querySelector('[data-test="approval-args"]').textContent).toBe('id: 12345678901234567890')
    expect(el.querySelector('[data-test="input-missing"]')).toBe(null)
  })

  it('says when its agent sent nothing', async () => {
    card = asks({ inputPreview: '{}' })
    const el = await mount()
    expect(el.querySelector('[data-test="input-missing"]').textContent).toContain('did not send what it will do')
  })
})
