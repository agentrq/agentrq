// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * What the composer does with a message written while the agent is working.
 *
 * The rules of the queue itself are tested in `queuedMessages.test.js`, and
 * when a turn is running in `agentTurn.test.js`. This is the join between
 * them, and it is the whole point of the feature: the promise made to someone
 * typing mid-turn is that **nothing is sent yet**. A wiring mistake that posts
 * the message anyway keeps every unit test green while breaking the only thing
 * the feature claims — the gateway would chain it behind the running turn,
 * where it can no longer be read back or changed.
 *
 * Mounted with plain `createApp` into the jsdom the suite already runs in, the
 * same way `machineDetailView.test.js` does, so it costs no new dependency.
 */

import { describe, it, expect, vi, beforeEach } from 'vitest'
import { createApp, h, ref } from 'vue'
import { createPinia } from 'pinia'

vi.mock('vue-router', () => ({
  useRoute: () => ({ params: { id: 'ws1', taskId: 't1' } }),
  useRouter: () => ({ push: vi.fn() }),
}))

// The page opens a live stream on mount. The events are pushed by hand below,
// and a real EventSource in jsdom is a connection that never resolves.
const events = ref([])
vi.mock('../src/useEventBus', () => ({
  useEventBus: () => ({ connect() {}, disconnect() {}, onEvent: () => () => {}, events, isConnected: ref(false) }),
}))

// Transformers.js behind the mic is a model download, and nothing here is
// about speech.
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

// IndexedDB is absent in jsdom, and the local copy is not what is being read.
vi.mock('../src/composables/useCachedTasks', () => ({
  cacheTask: vi.fn(),
  cacheTaskUpdate: (_cache, current, payload) => ({ ...current, ...payload }),
  sharedCache: () => null,
}))

const WORKSPACE = { id: 'ws1', name: 'Ops', agentConnected: true, agentSupportsStop: true }
let workspace = WORKSPACE

const fromHuman = (id) => ({ id, sender: 'human', text: 'do the thing', createdAt: '2026-09-22T07:00:00Z' })
const usageFooter = (id) => ({
  id,
  sender: 'agent',
  text: '',
  metadata: { type: 'agent_usage' },
  createdAt: '2026-09-22T07:01:00Z',
})

let toolCalls = []
// What the task says before anybody types, when not the usual one message.
let opening = null
// A read of the task that the server has not answered yet.
let reading = null

/** A task whose agent is mid-turn: somebody spoke, and no footer has landed. */
const workingTask = () => ({
  id: 't1',
  title: 'Ship it',
  status: 'ongoing',
  assignee: 'agent',
  body: '',
  messages: opening ?? [fromHuman('h1')],
  toolCalls,
})

const respondToTask = vi.fn(() => Promise.resolve({ task: workingTask() }))
const stopTask = vi.fn(() => Promise.resolve({ stopped: true }))

const recordTelemetry = vi.fn(() => Promise.resolve())
vi.mock('../src/api', () => ({
  getWorkspace: () => Promise.resolve({ workspace }),
  getTask: () => reading ?? Promise.resolve({ task: workingTask() }),
  fetchUser: () => Promise.resolve({ id: 'u1', name: 'Dev' }),
  fetchTasks: () => Promise.resolve({ tasks: [] }),
  respondToTask: (...args) => respondToTask(...args),
  getAttachmentUrl: () => '',
  getWorkspaceToken: vi.fn(),
  archiveWorkspace: vi.fn(),
  unarchiveWorkspace: vi.fn(),
  updateWorkspace: vi.fn(),
  updateTaskStatus: vi.fn(),
  updateTaskAssignee: vi.fn(),
  sendPermissionVerdict: vi.fn(),
  respondToElicitation: vi.fn(),
  stopTask: (...args) => stopTask(...args),
  updateTaskAllowAllCommands: vi.fn(),
  TELEMETRY_UI_COPY_MARKDOWN: 'ui.copy_markdown',
  TELEMETRY_UI_SHORTCUT_USE: 'ui.shortcut_use',
  TELEMETRY_UI_TRAJECTORY_VIEW: 'ui.trajectory_view',
  TELEMETRY_UI_TOOL_ACTIVITY_VISIBILITY: 'ui.tool_activity_visibility',
  TELEMETRY_UI_TOOL_ACTIVITY_INSPECT: 'ui.tool_activity_inspect',
  recordTelemetry: (...args) => recordTelemetry(...args),
  API_BASE_URL: '/api/v1',
}))

const { default: TaskDetailView } = await import('../src/views/TaskDetailView.vue')
const { useToasts } = await import('../src/composables/useToasts')
const { lastShown } = await import('../src/utils/personState')

/** Let the page's own load() and any delivery resolve. */
const settle = () => new Promise((resolve) => setTimeout(resolve, 30))

/**
 * Every page mounted in this file, so each test starts with one.
 *
 * Left mounted, an earlier page is still listening to `events` and still
 * holding its own queue, so ending the turn once would deliver once per test
 * that had run so far.
 */
const mounted = []

async function mount() {
  const el = document.createElement('div')
  document.body.appendChild(el)
  const app = createApp({ render: () => h(TaskDetailView) })
  mounted.push(app)
  app.use(createPinia())
  app.component('RouterLink', {
    props: ['to'],
    setup: (p, { slots }) => () => h('a', {}, slots.default?.()),
  })
  // Registered by `app.js` in the real application, which this mount bypasses.
  app.directive('click-outside', {})
  app.mount(el)
  await settle()

  const composer = () => el.querySelector('textarea')
  const buttonsSaying = (label) =>
    [...el.querySelectorAll('button')].filter((b) => (b.textContent.trim() || b.getAttribute('aria-label')) === label)

  /** Type into the composer and submit, the way the send button does. */
  const send = async (text) => {
    const box = composer()
    box.value = text
    box.dispatchEvent(new Event('input'))
    await settle()
    el.querySelector('form').dispatchEvent(new Event('submit'))
    await settle()
  }

  const click = async (label, index = 0) => {
    buttonsSaying(label)[index].click()
    await settle()
  }

  /** One per queued message, found by the label only a queued bubble wears. */
  const queuedBubbles = () =>
    [...el.querySelectorAll('span')].filter((s) => s.textContent.trim().startsWith('Queued ·'))

  /** What the turn ending looks like from the server. */
  const endTheTurn = async () => {
    events.value = [
      ...events.value,
      {
        type: 'task.updated',
        payload: { ...workingTask(), messages: [fromHuman('h1'), usageFooter('u1')] },
      },
    ]
    await settle()
  }

  /**
   * A turn stopped before the agent reported any usage: no footer, only the
   * gateway's note on why it ended, after earlier turns that were footed.
   */
  const stopTheTurnEarly = async () => {
    const note = {
      id: 'n1',
      sender: 'agent',
      text: '⚠️ The turn was cancelled before the agent finished.',
      createdAt: '2026-09-22T07:03:00Z',
    }
    const earlier = { ...usageFooter('u0'), createdAt: '2026-09-22T06:59:00Z' }
    events.value = [
      ...events.value,
      { type: 'task.updated', payload: { ...workingTask(), messages: [earlier, fromHuman('h1'), note] } },
    ]
    await settle()
  }

  return { el, composer, send, click, queuedBubbles, endTheTurn, stopTheTurnEarly, buttonsSaying,
    text: () => el.textContent.replace(/\s+/g, ' ').trim() }
}

beforeEach(() => {
  toolCalls = []
  opening = null
  reading = null
  workspace = WORKSPACE
  while (mounted.length) mounted.pop().unmount()
  document.body.innerHTML = ''
  // The queue is kept on disk on purpose, so it outlives a test as readily as
  // it outlives a reload.
  localStorage.clear()
  events.value = []
  respondToTask.mockClear()
  stopTask.mockClear()
})

describe('the composer while the agent is working', () => {
  it('takes the message instead of refusing it', async () => {
    const { composer } = await mount()
    expect(composer().disabled).toBe(false)
  })

  // The promise the whole feature makes. Posted now, the gateway chains it
  // behind the running turn, unseen and no longer editable.
  it('sends nothing to the server', async () => {
    const { send } = await mount()
    await send('actually, do it the other way')
    expect(respondToTask).not.toHaveBeenCalled()
  })

  it('shows the message in the thread, marked as queued', async () => {
    const { send, text } = await mount()
    await send('actually, do it the other way')
    expect(text()).toContain('actually, do it the other way')
    expect(text()).toMatch(/Queued/)
  })

  it('empties the composer, so the message is in one place only', async () => {
    const { send, composer } = await mount()
    await send('actually, do it the other way')
    expect(composer().value).toBe('')
  })

  it('offers the stop as well as the send', async () => {
    const { el } = await mount()
    expect(el.querySelector('button[title^="Stop the agent"]')).not.toBeNull()
    expect(el.querySelector('button[type="submit"]')).not.toBeNull()
  })

  it('queues a second message rather than replacing the first', async () => {
    const { send, queuedBubbles } = await mount()
    await send('first thought')
    await send('second thought')
    expect(queuedBubbles()).toHaveLength(2)
  })

  it('offers every queued message its own edit', async () => {
    const { send, buttonsSaying } = await mount()
    await send('first thought')
    await send('second thought')
    expect(buttonsSaying('Edit')).toHaveLength(2)
  })
})

// The bug: on a task's first turn no footer has landed yet, and the agent's
// first progress reply was taken for the end of the turn. The message went to
// the server, waited there behind the running turn, and a Stop dropped it.
describe('a first turn, where every agent ends its turns with a footer', () => {
  it('queues a message sent after the agent\'s first progress reply', async () => {
    workspace = { ...WORKSPACE, agentEndsTurns: true }
    opening = [{ id: 'a1', sender: 'agent', text: 'Started on it.', createdAt: '2026-09-22T07:00:30Z' }]
    const { send, queuedBubbles } = await mount()

    await send('also do the other thing')

    expect(respondToTask).not.toHaveBeenCalled()
    expect(queuedBubbles()).toHaveLength(1)
  })
})

// The bug: a turn nobody sent a message for (the task handed over twice, a
// status check, a cut turn carried on) left the composer idle. A message sent
// then was posted, waited on the server behind that turn out of the agent's
// sight, and only went once the turn ended. The engine marks the turn's
// start on the footer.
describe('a turn the footer marks as started, with no message to start it', () => {
  const footer = (reportedAt, turnStartedAt) => ({
    id: 'u1', sender: 'agent', text: '', createdAt: '2026-09-22T07:01:00Z',
    metadata: { type: 'agent_usage', reportedAt, turnStartedAt },
  })
  const idle = () => [fromHuman('h1'), footer('2026-09-22T07:02:00Z', null)]
  const marked = () => [fromHuman('h1'), footer('2026-09-22T07:02:00Z', '2026-09-22T07:03:00Z')]
  const push = async (messages) => {
    events.value = [...events.value, { type: 'task.updated', payload: { ...workingTask(), messages } }]
    await settle()
  }

  it('queues a message instead of posting it into the turn', async () => {
    workspace = { ...WORKSPACE, agentEndsTurns: true }
    opening = marked()
    const { send, queuedBubbles } = await mount()

    await send('also do the other thing')

    expect(respondToTask).not.toHaveBeenCalled()
    expect(queuedBubbles()).toHaveLength(1)
  })

  // A mark whose turn's end never came, with the agent attached: Stop finds
  // nothing running and releases the composer, as for any turn left open.
  it('lets Stop release a mark nothing is running for', async () => {
    workspace = { ...WORKSPACE, agentEndsTurns: true }
    opening = marked()
    stopTask.mockImplementationOnce(() => Promise.reject(new Error('the agent has nothing running for this task')))
    const { el, send, queuedBubbles } = await mount()

    el.querySelector('button[title^="Stop the agent"]').click()
    await settle()
    await send('go on')

    expect(queuedBubbles()).toHaveLength(0)
    expect(respondToTask).toHaveBeenCalledTimes(1)
  })

  // Held for the send delay when the turn starts: the countdown would post
  // it into that turn, so it goes into the queue, and out at the turn's end.
  it('takes a message held for the send delay into the queue, and sends it when the turn ends', async () => {
    workspace = { ...WORKSPACE, agentEndsTurns: true, inputSendDelaySeconds: 5 }
    opening = idle()
    const { send, queuedBubbles, text } = await mount()

    await send('one more thing')
    expect(text()).toMatch(/Sending in/)

    await push(marked())
    expect(text()).not.toMatch(/Sending in/)
    expect(queuedBubbles()).toHaveLength(1)
    expect(respondToTask).not.toHaveBeenCalled()

    await push([fromHuman('h1'), footer('2026-09-22T07:04:00Z', null)])
    expect(respondToTask).toHaveBeenCalledTimes(1)
    expect(respondToTask.mock.calls[0][3]).toBe('one more thing')
    expect(queuedBubbles()).toHaveLength(0)
  })
})

describe('changing a queued message', () => {
  it('rewrites it in place', async () => {
    const { el, send, click, text } = await mount()
    await send('first thought')
    await click('Edit')

    const box = [...el.querySelectorAll('textarea')].find((t) => t.value === 'first thought')
    box.value = 'better thought'
    box.dispatchEvent(new Event('input'))
    await click('Save')

    expect(text()).toContain('better thought')
    expect(text()).not.toContain('first thought')
  })

  it('leaves it alone when the edit is abandoned', async () => {
    const { el, send, click, text } = await mount()
    await send('first thought')
    await click('Edit')

    const box = [...el.querySelectorAll('textarea')].find((t) => t.value === 'first thought')
    box.value = 'never mind'
    box.dispatchEvent(new Event('input'))
    await click('Cancel')

    expect(text()).toContain('first thought')
  })

  it('edits the one asked for, not the first in the queue', async () => {
    const { el, send, click, text } = await mount()
    await send('first thought')
    await send('second thought')
    await click('Edit', 1)

    const box = [...el.querySelectorAll('textarea')].find((t) => t.value === 'second thought')
    box.value = 'revised second'
    box.dispatchEvent(new Event('input'))
    await click('Save')

    expect(text()).toContain('first thought')
    expect(text()).toContain('revised second')
  })

  it('drops the one deleted with its icon chip, and keeps the rest', async () => {
    const { el, send, click, text } = await mount()
    await send('first thought')
    await send('second thought')
    // Edit and Delete are icon chips, named for a screen reader.
    for (const chip of ['queued-delete', 'queued-edit']) {
      expect([...el.querySelectorAll(`[data-test="${chip}"]`)].map((b) => b.textContent.trim())).toEqual(['', ''])
    }
    await click('Delete', 0)

    expect(text()).not.toContain('first thought')
    expect(text()).toContain('second thought')
  })
})

describe('the working indicator', () => {
  it('shows while the agent is mid-turn, and goes when the turn ends', async () => {
    const { el, endTheTurn } = await mount()
    const indicator = () => el.querySelector('[data-testid="agent-working"]')
    expect(indicator()?.textContent).toMatch(/Agent is working · \d+/)

    await endTheTurn()
    expect(indicator()).toBeNull()
  })

  // The session being taken up again, by a restore or a restart onto a new
  // model, says so in its place, and between turns too.
  it('says the session is resuming while it is, mid-turn or not', async () => {
    const { el, endTheTurn } = await mount()
    const indicator = () => el.querySelector('[data-testid="agent-working"]')
    const store = (await import('../src/stores/workspaceStore')).useWorkspaceStore()
    store.updateAgentSession('t1', 'resuming')
    await settle()
    expect(indicator()?.textContent.trim()).toBe('Resuming session…')

    await endTheTurn()
    expect(indicator()?.textContent.trim()).toBe('Resuming session…')

    store.updateAgentSession('t1', 'ready')
    await settle()
    expect(indicator()).toBeNull()
  })

  it('stays while the agent sends a message mid-turn', async () => {
    const { el } = await mount()
    const progress = { id: 'p1', sender: 'agent', text: 'still on it', createdAt: '2026-09-22T07:02:00Z' }
    events.value = [
      ...events.value,
      { type: 'task.updated', payload: { ...workingTask(), messages: [fromHuman('h1'), progress] } },
    ]
    await settle()

    expect(el.querySelector('[data-testid="agent-working"]')).not.toBeNull()
  })

  // The work still running is listed under the working line, not drawn in
  // the chat as well; with tool calls shown, a row opens its details.
  it('lists the running turn\'s calls under the working line, each opening its details', async () => {
    toolCalls = Array.from({ length: 6 }, (_, i) => ({
      id: `c${i}`, toolName: 'Bash', inputPreview: `{"command":"step ${i}"}`, createdAt: `2026-09-22T07:0${i}:00Z`,
      status: i === 5 ? 'running' : 'completed',
    }))
    const { el } = await mount()
    expect(el.querySelector('[data-test="tool-activity-group"]')).toBeNull()
    const rows = () => [...el.querySelectorAll('[data-testid="agent-working-tools"] li > button')]
    expect(rows().map((b) => b.textContent.trim())).toEqual(['Ran step 3', 'Ran step 4', 'Ran step 5'])

    rows()[2].click()
    await settle()
    expect(rows()[2].getAttribute('aria-expanded')).toBe('true')
    expect(el.querySelector('[data-testid="agent-working-tools"] [data-test="tool-command"]').textContent).toBe("$ step 5")

    rows()[2].click()
    await settle()
    expect(el.querySelector('[data-test="tool-inspector"]')).toBeNull()
  })

  // Folded, the working line keeps a count of what the agent did since it last spoke.
  it('folds the calls under the working line to a count, and opens them again', async () => {
    toolCalls = [
      { id: 'early', toolName: 'Bash', inputPreview: '{"command":"ls"}', createdAt: '2026-09-22T06:59:00Z', status: 'completed' },
      { id: 'c0', toolName: 'Bash', inputPreview: '{"command":"make"}', createdAt: '2026-09-22T07:01:00Z', status: 'completed' },
      { id: 'c1', toolName: 'Read', inputPreview: '{"file_path":"a.go"}', createdAt: '2026-09-22T07:02:00Z', status: 'completed' },
    ]
    const { el } = await mount()
    // What came before anybody spoke is finished, so it stays in the chat.
    expect(el.querySelectorAll('[data-test="tool-activity-group"]')).toHaveLength(1)
    const fold = () => el.querySelector('[data-testid="agent-working-fold"]')
    expect(fold().getAttribute('aria-expanded')).toBe('true')
    expect(el.querySelector('[data-testid="agent-working-summary"]')).toBeNull()

    fold().click()
    await settle()
    expect(fold().getAttribute('aria-expanded')).toBe('false')
    expect(el.querySelector('[data-testid="agent-working-tools"]')).toBeNull()
    expect(el.querySelector('[data-testid="agent-working-summary"]').textContent).toBe('· Read 1 file, ran 1 command')

    fold().click()
    await settle()
    expect(el.querySelectorAll('[data-testid="agent-working-tools"] li')).toHaveLength(2)
  })

  // A reply is the agent reporting what it did: the work before it stops
  // counting there, and what it does next is counted from the reply.
  it('ends the group at the agent\'s reply, and counts what comes after from there', async () => {
    vi.useFakeTimers({ toFake: ['Date'] })
    vi.setSystemTime(new Date('2026-09-22T07:05:00Z'))
    try {
      toolCalls = [
        { id: 'c0', toolName: 'Bash', inputPreview: '{"command":"make"}', createdAt: '2026-09-22T07:00:30Z', status: 'completed' },
        { id: 'c1', toolName: 'Bash', inputPreview: '{"command":"make test"}', createdAt: '2026-09-22T07:03:00Z', status: 'running' },
      ]
      const { el } = await mount()
      const progress = { id: 'p1', sender: 'agent', agent: 'claude-code', text: 'built it', createdAt: '2026-09-22T07:02:00Z' }
      events.value = [
        ...events.value,
        { type: 'task.updated', payload: { ...workingTask(), messages: [fromHuman('h1'), progress] } },
      ]
      await settle()

      const titles = [...el.querySelectorAll('[data-test="tool-activity-title"]')].map((t) => t.textContent)
      expect(titles).toEqual(['Worked for 2m 00s · Ran 1 command'])
      // Named as the reply's header names its writer.
      expect(el.querySelector('[data-testid="agent-working"]').textContent).toContain('Claude Code is working · 3m 00s')
      const rows = [...el.querySelectorAll('[data-testid="agent-working-tools"] li')].map((li) => li.textContent.trim())
      expect(rows).toEqual(['Ran make test'])
    } finally {
      vi.useRealTimers()
    }
  })

  it('draws each listed call with its kind\'s icon', async () => {
    toolCalls = [
      { id: 's', toolName: 'Grep', inputPreview: '{"pattern":"x"}', createdAt: '2026-09-22T07:01:00Z', status: 'completed' },
      { id: 'e', toolName: 'Edit', inputPreview: '{"file_path":"a.go"}', createdAt: '2026-09-22T07:02:00Z', status: 'completed' },
      { id: 't', toolName: 'mcp__x__y', inputPreview: '{}', createdAt: '2026-09-22T07:03:00Z', status: 'completed' },
    ]
    const { el } = await mount()
    const icons = [...el.querySelectorAll('[data-testid="agent-working-tools"] li svg')].map((svg) => svg.innerHTML)
    expect(icons).toHaveLength(3)
    expect(icons[0]).toContain('circle')
    expect(icons[1]).toContain('M12 20h9')
    expect(icons[2]).toContain('M14.7 6.3')
  })

  it('lists the last three tool calls in words while the agent works, when tool calls are off in the chat', async () => {
    localStorage.setItem('agentrq.toolActivity.shown', 'off')
    toolCalls = Array.from({ length: 6 }, (_, i) => ({
      id: `c${i}`, toolName: 'Bash', inputPreview: `{"command":"step ${i}"}`, createdAt: `2026-09-22T07:0${i}:00Z`,
    }))
    try {
      const { el } = await mount()
      const rows = [...el.querySelectorAll('[data-testid="agent-working-tools"] li')].map((li) => li.textContent.trim())
      expect(rows).toEqual(['Ran step 3', 'Ran step 4', 'Ran step 5'])
      expect(el.querySelector('[data-testid="agent-working-tools"] button')).toBeNull()
      expect(el.querySelector('[data-test="tool-activity-group"]')).toBeNull()

      el.querySelector('[data-test="task-view-tools"]').click()
      await settle()
      expect(el.querySelectorAll('[data-testid="agent-working-tools"] li > button')).toHaveLength(3)
      expect(el.querySelector('[data-test="tool-activity-group"]')).toBeNull()
    } finally {
      localStorage.removeItem('agentrq.toolActivity.shown')
    }
  })

  it('picks chat with or without its tool calls in the view switch, kept in this browser', async () => {
    toolCalls = [{ id: 'c0', toolName: 'Bash', inputPreview: '{"command":"ls"}', createdAt: '2026-09-22T07:00:00Z', status: 'running' }]
    const { el } = await mount()
    const picked = () => el.querySelector('[role="radiogroup"] input:checked').value
    expect([...el.querySelectorAll('[role="radiogroup"] span.sr-only')].map((s) => s.textContent)).toEqual(['Chat with tool calls', 'Chat', 'Trajectory'])
    expect(picked()).toBe('tools')
    expect(el.querySelector('[data-testid="agent-working-tools"] li > button')).not.toBeNull()

    el.querySelector('[data-test="task-view-chat"]').click()
    await settle()
    expect(picked()).toBe('chat')
    expect(el.querySelector('[data-testid="agent-working-tools"] li > button')).toBeNull()
    expect(localStorage.getItem('agentrq.toolActivity.shown')).toBe('off')

    el.querySelector('[data-test="task-view-trajectory"]').click()
    await settle()
    expect(picked()).toBe('trajectory')

    el.querySelector('[data-test="task-view-tools"]').click()
    await settle()
    expect(picked()).toBe('tools')
    expect(el.querySelector('[data-testid="agent-working-tools"] li > button')).not.toBeNull()
    localStorage.removeItem('agentrq.toolActivity.shown')
  })

  it('offers no chat with tool calls before there are any, and keeps the browser\'s choice', async () => {
    toolCalls = []
    const { el } = await mount()
    expect(el.querySelector('[data-test="task-view-tools"]')).toBeNull()
    expect(el.querySelector('[role="radiogroup"] input:checked').value).toBe('chat')

    el.querySelector('[data-test="task-view-trajectory"]').click()
    await settle()
    el.querySelector('[data-test="task-view-chat"]').click()
    await settle()
    expect(localStorage.getItem('agentrq.toolActivity.shown')).toBeNull()
  })
})

describe('when the turn ends', () => {
  // One per turn, not all at once. Sending the rest now would chain them
  // behind the turn this one starts — the thing the queue exists to prevent —
  // and take away the chance to change them.
  it('sends only the first, and leaves the rest queued', async () => {
    const { send, endTheTurn, queuedBubbles } = await mount()
    await send('first thought')
    await send('second thought')
    await endTheTurn()

    expect(respondToTask).toHaveBeenCalledTimes(1)
    expect(respondToTask.mock.calls[0][3]).toBe('first thought')
    expect(queuedBubbles()).toHaveLength(1)
  })

  it('sends the next one when the next turn ends', async () => {
    const { send, endTheTurn } = await mount()
    await send('first thought')
    await send('second thought')
    await endTheTurn()
    await endTheTurn()

    expect(respondToTask.mock.calls.map((c) => c[3])).toEqual(['first thought', 'second thought'])
  })

  // The whole reason for one at a time: what is still queued is still yours.
  it('sends a message rewritten after the one before it had gone', async () => {
    const { el, send, click, endTheTurn } = await mount()
    await send('first thought')
    await send('second thought')
    await endTheTurn()

    await click('Edit')
    const box = [...el.querySelectorAll('textarea')].find((t) => t.value === 'second thought')
    box.value = 'on reflection, this instead'
    box.dispatchEvent(new Event('input'))
    await click('Save')
    await endTheTurn()

    expect(respondToTask.mock.calls[1][3]).toBe('on reflection, this instead')
  })

  it('sends it to the task it was written in', async () => {
    const { send, endTheTurn } = await mount()
    await send('first thought')
    await endTheTurn()

    expect(respondToTask.mock.calls[0].slice(0, 3)).toEqual(['ws1', 't1', 'text'])
  })

  it('closes the box of the one that leaves, and offers it again if its send fails', async () => {
    respondToTask.mockRejectedValueOnce(new Error('no answer from the server in time'))
    const { send, click, endTheTurn, buttonsSaying } = await mount()
    await send('first thought')
    await click('Edit')
    await endTheTurn()

    expect(buttonsSaying('Save')).toHaveLength(0)
    expect(buttonsSaying('Edit')).toHaveLength(1)
  })

  it('sends the edited text rather than what was first typed', async () => {
    const { el, send, click, endTheTurn } = await mount()
    await send('first thought')
    await click('Edit')

    const box = [...el.querySelectorAll('textarea')].find((t) => t.value === 'first thought')
    box.value = 'better thought'
    box.dispatchEvent(new Event('input'))
    await click('Save')
    await endTheTurn()

    expect(respondToTask.mock.calls[0][3]).toBe('better thought')
  })

  it('leaves nothing queued behind', async () => {
    const { send, endTheTurn, queuedBubbles } = await mount()
    await send('first thought')
    await endTheTurn()

    expect(queuedBubbles()).toHaveLength(0)
  })

  // The bug: a stop pressed before the agent reported any usage ends the turn
  // with no footer, and the queue sat there unsent with the composer locked.
  it('sends the first when a stop ends the turn before any usage came', async () => {
    const { send, stopTheTurnEarly, queuedBubbles } = await mount()
    await send('first thought')
    await stopTheTurnEarly()

    expect(respondToTask.mock.calls.map((c) => c[3])).toEqual(['first thought'])
    expect(queuedBubbles()).toHaveLength(0)
  })

  // A send the browser never got out, on a plain-HTTP server whose six
  // connections were all held, used to take the message off the queue and
  // lose it without a word.
  it('keeps the message queued, and says so, when its send fails', async () => {
    respondToTask.mockRejectedValueOnce(new Error('no answer from the server in time'))
    const { send, endTheTurn, composer, text } = await mount()
    await send('first thought')
    await endTheTurn()

    expect(text()).toContain('Not sent yet · Send Now tries again')
    expect(composer().value).toBe('')
    expect(useToasts().toasts.value.at(-1).message)
      .toBe('Failed to deliver message: no answer from the server in time. It is kept in its task\'s queue.')
  })

  it('sends it again on Send Now, under the same key', async () => {
    respondToTask.mockRejectedValueOnce(new Error('no answer from the server in time'))
    const { send, click, endTheTurn, text } = await mount()
    await send('first thought')
    await endTheTurn()
    opening = [fromHuman('h1'), usageFooter('u1')]
    await click('Send Now')

    const [one, two] = respondToTask.mock.calls
    expect(two).toEqual(one)
    expect(one[5]).toBeTruthy()
    expect(text()).not.toContain('Not sent yet')
  })

  it('offers nothing to press while it is on its way, and leaves a new draft alone', async () => {
    let fail
    respondToTask.mockImplementationOnce(() => new Promise((_, reject) => { fail = reject }))
    const { send, endTheTurn, composer, buttonsSaying, text } = await mount()
    await send('first thought')
    await endTheTurn()
    expect(text()).toContain('Sending…')
    expect(buttonsSaying('Edit')).toHaveLength(0)

    composer().value = 'a new draft'
    composer().dispatchEvent(new Event('input'))
    fail(new Error('no answer from the server in time'))
    await settle()

    expect(composer().value).toBe('a new draft')
    expect(buttonsSaying('Edit')).toHaveLength(1)
  })

  it('leaves it queued when its second look finds the agent at work again', async () => {
    respondToTask.mockRejectedValueOnce(new Error('no answer from the server in time'))
    const { send, click, endTheTurn, text } = await mount()
    await send('first thought')
    await endTheTurn()
    opening = [fromHuman('h1'), usageFooter('u1'), { ...fromHuman('h2'), createdAt: '2026-09-22T07:02:00Z' }]
    await click('Send Now')

    expect(respondToTask).toHaveBeenCalledTimes(1)
    expect(text()).toContain('Queued · sends when the agent finishes')
  })

  // The server took it and only its answer was lost: the next one's turn.
  it('drops one that turns out to have arrived, and sends the one after it', async () => {
    respondToTask.mockRejectedValueOnce(new Error('no answer from the server in time'))
    const { send, click, endTheTurn, queuedBubbles } = await mount()
    await send('first thought')
    await send('second thought')
    await endTheTurn()
    const key = respondToTask.mock.calls[0][5]
    opening = [{ ...fromHuman('h1'), clientKey: key }, usageFooter('u1')]
    await click('Send Now')

    expect(respondToTask.mock.calls.map((c) => c[3])).toEqual(['first thought', 'second thought'])
    expect(queuedBubbles()).toHaveLength(0)
  })

  it('says so of one the server refused, and sends the one after it', async () => {
    respondToTask.mockRejectedValueOnce(Object.assign(new Error('Failed to respond to task'), { status: 413 }))
    const { send, endTheTurn, text } = await mount()
    await send('first thought')
    await send('second thought')
    await endTheTurn()

    expect(respondToTask.mock.calls.map((c) => c[3])).toEqual(['first thought', 'second thought'])
    expect(text()).toContain('Not accepted · Edit it, or Send Now tries again')
  })

  // Another tab was sending it, and crashed: this one's to send.
  describe('what another tab never finished sending', () => {
    const overdue = async () => {
      const overdueAt = Date.now() + 1000
      localStorage.setItem('agentrq:queued:ws1:t1', JSON.stringify([{ id: 1, key: 'k1', text: 'left', atts: [], overdueAt }]))
      await mount()
      expect(respondToTask).not.toHaveBeenCalled()
      await new Promise((resolve) => { setTimeout(resolve, overdueAt - Date.now() + 50) })
      await settle()
    }

    it('goes from here where the agent is free', async () => {
      opening = [fromHuman('h1'), usageFooter('u1')]
      await overdue()
      expect(respondToTask.mock.calls.map((c) => c[3])).toEqual(['left'])
    })

    it('waits for the turn that is running', async () => {
      await overdue()
      expect(respondToTask).not.toHaveBeenCalled()
    })

    it('waits while the task is still being read, which says nothing of its agent', async () => {
      reading = new Promise(() => {})
      await overdue()
      expect(respondToTask).not.toHaveBeenCalled()
    })
  })

  it('closes the box of one deleted in another tab', async () => {
    const { send, click, buttonsSaying } = await mount()
    await send('first thought')
    await click('Edit')
    const key = Object.keys(localStorage).find((k) => k.startsWith('agentrq:queued:ws1:t1:'))
    localStorage.removeItem(key)
    window.dispatchEvent(new StorageEvent('storage', { key }))
    await settle()
    await send('second thought')

    expect(buttonsSaying('Save')).toHaveLength(0)
    expect(buttonsSaying('Edit')).toHaveLength(1)
  })

  it('drops one as soon as the thread shows it, answered or not', async () => {
    respondToTask.mockImplementationOnce(() => new Promise(() => {}))
    const { send, endTheTurn, text } = await mount()
    await send('first thought')
    await endTheTurn()
    const key = respondToTask.mock.calls[0][5]
    events.value = [...events.value, { type: 'respond.ack', payload: { ...workingTask(), messages: [fromHuman('h1'), usageFooter('u1'), { ...fromHuman('h2'), clientKey: key }] } }]
    await settle()

    expect(text()).not.toContain('Sending…')
  })

  // Written with no turn running, it goes at once, and is as safe as the rest.
  it('keeps a message sent at once until the server has it, and queues it when that fails', async () => {
    opening = [fromHuman('h1'), usageFooter('u1')]
    let fail
    respondToTask.mockImplementationOnce(() => new Promise((_, reject) => { fail = reject }))
    const { send, text } = await mount()
    await send('right away')
    expect(Object.entries(localStorage).filter(([k]) => k.startsWith('agentrq:queued:ws1:t1:')).join()).toContain('right away')
    expect(text()).not.toContain('right away')

    fail(new Error('no answer from the server in time'))
    await settle()
    expect(text()).toContain('right away')
    expect(text()).toContain('Not sent yet')
  })

  // "wait, don't" must not reach the agent before what it takes back.
  it('sends two that could not be sent in the order they were written', async () => {
    opening = [fromHuman('h1'), usageFooter('u1')]
    respondToTask.mockRejectedValueOnce(new Error('away')).mockRejectedValueOnce(new Error('away'))
    const { send, text } = await mount()
    await send('delete the branch')
    await send("wait, don't")

    expect(respondToTask.mock.calls.map((c) => c[3])).toEqual(['delete the branch', 'delete the branch'])
    expect(text().indexOf('delete the branch')).toBeLessThan(text().indexOf("wait, don't"))
  })

  it('sends the one just written after an older one, where no turn holds it', async () => {
    opening = [fromHuman('h1'), usageFooter('u1')]
    respondToTask.mockRejectedValueOnce(new Error('away'))
    const { send, queuedBubbles } = await mount()
    await send('first')
    respondToTask.mockResolvedValue({ task: { ...workingTask(), messages: opening } })
    await send('second')

    expect(respondToTask.mock.calls.map((c) => c[3])).toEqual(['first', 'first', 'second'])
    expect(queuedBubbles()).toHaveLength(0)
    respondToTask.mockReset().mockImplementation(() => Promise.resolve({ task: workingTask() }))
  })

  it('gives back to the composer what the browser would not queue', async () => {
    opening = [fromHuman('h1'), usageFooter('u1')]
    Object.assign(lastShown, { person: 'u1', ownerKept: true })
    localStorage.setItem('agentrq:owner', 'u1')
    const { send, composer } = await mount()
    // Cleared by hand in this tab, which tells it nothing.
    localStorage.removeItem('agentrq:owner')
    await send('typed after')
    Object.assign(lastShown, { person: null, ownerKept: false })

    expect(respondToTask).not.toHaveBeenCalled()
    expect(composer().value).toBe('typed after')
    expect(useToasts().toasts.value.at(-1).message).toContain('reload the page')
  })

  it('sends nothing when nothing was queued', async () => {
    const { endTheTurn } = await mount()
    await endTheTurn()

    expect(respondToTask).not.toHaveBeenCalled()
  })
})

// #1347: the agent ended its turn without a word, so nothing told the
// composer, and Stop found nothing to stop. That refusal is the sign the
// composer was out of step: it is released, and the queue goes.
describe('a Stop that finds nothing running', () => {
  it('releases the composer and sends the first queued message', async () => {
    stopTask.mockRejectedValueOnce(new Error('the agent has nothing running for this task'))
    const { send, click, queuedBubbles, buttonsSaying } = await mount()
    await send('first thought')
    await send('second thought')
    await click('Send Now', 1)

    expect(respondToTask.mock.calls.map((c) => c[3])).toEqual(['second thought'])
    expect(queuedBubbles()).toHaveLength(1)
    expect(buttonsSaying('Send Now')).toHaveLength(1)
  })

  // The server said nothing is running: the working line goes too, not only
  // the composer's lock.
  it('clears the working line as well', async () => {
    stopTask.mockRejectedValueOnce(new Error('the agent has nothing running for this task'))
    const { el, send, click } = await mount()
    await send('first thought')
    expect(el.querySelector('[data-testid="agent-working"]')).not.toBeNull()
    await click('Send Now', 0)
    await new Promise((r) => setTimeout(r, 0))
    expect(el.querySelector('[data-testid="agent-working"]')).toBeNull()
  })

  it('keeps the composer when the Stop failed for another reason', async () => {
    stopTask.mockRejectedValueOnce(new Error('the connected agent does not support being stopped'))
    const { send, click, queuedBubbles } = await mount()
    await send('first thought')
    await click('Send Now', 0)

    expect(respondToTask).not.toHaveBeenCalled()
    expect(queuedBubbles()).toHaveLength(1)
  })
})

describe('sending a queued message now', () => {
  // Posting it mid-turn would only chain it behind the turn, so Send Now stops
  // the turn and lets the turn's end send it — ahead of anything queued before.
  it('stops the agent and sends nothing until the turn ends', async () => {
    const { send, click } = await mount()
    await send('first thought')
    await send('second thought')
    await click('Send Now', 1)

    // Only the running turn: what waits on the server goes next.
    expect(stopTask).toHaveBeenCalledWith('ws1', 't1', { keepWaiting: true })
    expect(respondToTask).not.toHaveBeenCalled()
  })

  it('sends it ahead of the ones queued before it when the turn ends', async () => {
    const { send, click, stopTheTurnEarly, queuedBubbles } = await mount()
    await send('first thought')
    await send('second thought')
    await click('Send Now', 1)
    await stopTheTurnEarly()

    expect(respondToTask.mock.calls.map((c) => c[3])).toEqual(['second thought'])
    expect(queuedBubbles()).toHaveLength(1)
  })

  // The turn may have ended between the queue being drawn and the click.
  // There is nothing to stop then, and waiting for a turn-end would wait
  // forever.
  it('sends it at once when the agent is no longer working', async () => {
    const { el, send, click, endTheTurn } = await mount()
    await send('first thought')
    await send('second thought')
    // The first goes, and the answer to it is a turn already over, so nothing
    // ends another turn to send the second.
    respondToTask.mockResolvedValueOnce({
      task: { ...workingTask(), messages: [fromHuman('h1'), usageFooter('u1')] },
    })
    await endTheTurn()
    respondToTask.mockClear()

    await click('Send Now')

    expect(stopTask).not.toHaveBeenCalled()
    expect(respondToTask.mock.calls.map((c) => c[3])).toEqual(['second thought'])
    expect(el.textContent).not.toContain('Queued')
  })
})

// A message waiting to go is read before it goes, so it reads the way it will
// once sent: rendered, with the raw text a click away and copyable. Forking
// is left out, as nothing is on the server yet to fork from.
describe('reading a queued message', () => {
  const bubbleOf = (el, text) =>
    [...el.querySelectorAll('.rounded-br-md')].find((b) => b.textContent.includes(text))

  it('renders its markdown', async () => {
    const { el, send } = await mount()
    await send('make it **bold**')
    expect(bubbleOf(el, 'make it').querySelector('strong')?.textContent).toBe('bold')
  })

  it('shows the raw text when MD is switched off, and renders it again when on', async () => {
    const { el, send } = await mount()
    await send('make it **bold**')
    const md = () => [...bubbleOf(el, 'make it').parentElement.querySelectorAll('button')].find((b) => b.textContent.trim() === 'MD')

    md().click()
    await settle()
    expect(bubbleOf(el, 'make it').querySelector('strong')).toBeNull()
    expect(bubbleOf(el, 'make it').textContent).toContain('make it **bold**')

    md().click()
    await settle()
    expect(bubbleOf(el, 'make it').querySelector('strong')).not.toBeNull()
  })

  it('copies the raw text', async () => {
    const writeText = vi.fn(() => Promise.resolve())
    Object.defineProperty(navigator, 'clipboard', { value: { writeText }, configurable: true })
    const { el, send } = await mount()
    await send('make it **bold**')

    bubbleOf(el, 'make it').parentElement.querySelector('button[title="Copy raw text"]').click()
    await settle()
    expect(writeText).toHaveBeenCalledWith('make it **bold**')
  })

  it('offers no fork', async () => {
    const { el, send } = await mount()
    await send('make it **bold**')
    expect(bubbleOf(el, 'make it').querySelector('button[title^="Fork"]')).toBeNull()
  })
})

// The turn a Stop ends would send the first of the queue at once: each stays,
// says it was not delivered, and goes only when somebody sends it.
describe('stopping with messages queued', () => {
  const stopButton = (el) => el.querySelector('button[title="Stop the agent working on this task"]')
  const stop = async (el) => {
    stopButton(el).click()
    await settle()
  }
  const held = (el) => [...el.querySelectorAll('span')]
    .filter((s) => s.textContent.trim() === 'Not delivered · Send Now sends it')

  it('keeps every one of them, unsent, when the turn ends', async () => {
    const { el, send, stopTheTurnEarly } = await mount()
    await send('first thought')
    await send('second thought')
    await stop(el)

    expect(stopTask).toHaveBeenCalledWith('ws1', 't1')
    await stopTheTurnEarly()

    expect(respondToTask).not.toHaveBeenCalled()
    expect(held(el)).toHaveLength(2)
  })

  it('holds them before the server has answered the stop', async () => {
    let answer
    stopTask.mockReturnValueOnce(new Promise((resolve) => { answer = resolve }))
    const { el, send, endTheTurn } = await mount()
    await send('first thought')
    await stop(el)
    await endTheTurn()
    answer({ stopped: true })
    await settle()

    expect(respondToTask).not.toHaveBeenCalled()
    expect(held(el)).toHaveLength(1)
  })

  it('sends the one chosen with Send Now, and leaves the others held', async () => {
    const { el, send, click, stopTheTurnEarly } = await mount()
    await send('first thought')
    await send('second thought')
    await stop(el)
    await stopTheTurnEarly()

    await click('Send Now', 1)

    expect(respondToTask.mock.calls.map((c) => c[3])).toEqual(['second thought'])
    expect(held(el)).toHaveLength(1)
  })

  const refusal = (message) => Object.assign(new Error(message), { status: 409 })

  it('sends the next when the turn ended while the refused stop was out', async () => {
    let fail
    stopTask.mockReturnValueOnce(new Promise((_, reject) => { fail = reject }))
    const { el, send, endTheTurn } = await mount()
    await send('first thought')
    await stop(el)
    await endTheTurn()
    expect(respondToTask).not.toHaveBeenCalled()

    fail(refusal('the connected agent does not support being stopped'))
    await settle()

    expect(respondToTask.mock.calls.map((c) => c[3])).toEqual(['first thought'])
  })

  // With no answer, or a server error, the turn may well have been stopped.
  for (const [what, error] of [
    ['the answer is lost', new Error('Failed to fetch')],
    ['the server fails', Object.assign(new Error('Failed to stop the task'), { status: 502 })],
    ['the request timed out', Object.assign(new Error('Failed to stop the task'), { status: 408 })],
  ]) {
    for (const turnEndsFirst of [true, false]) {
      it(`keeps the queue held when ${what}, the turn ending ${turnEndsFirst ? 'before' : 'after'}`, async () => {
        let fail
        stopTask.mockReturnValueOnce(new Promise((_, reject) => { fail = reject }))
        const { el, send, endTheTurn } = await mount()
        await send('first thought')
        await stop(el)
        if (turnEndsFirst) await endTheTurn()
        fail(error)
        await settle()
        if (!turnEndsFirst) await endTheTurn()

        expect(respondToTask).not.toHaveBeenCalled()
        expect(held(el)).toHaveLength(1)
      })
    }
  }

  // A second would hold nothing, and the first's refusal would send what waits.
  it('asks once however often it is pressed while under way', async () => {
    let fail
    stopTask.mockReturnValueOnce(new Promise((_, reject) => { fail = reject }))
    const { el, send } = await mount()
    await send('first thought')
    await stop(el)
    await stop(el)
    expect(stopTask).toHaveBeenCalledTimes(1)

    fail(refusal('the connected agent does not support being stopped'))
    await settle()
    await stop(el)
    expect(stopTask).toHaveBeenCalledTimes(2)
  })

  it('lets them go again when the stop is refused', async () => {
    stopTask.mockRejectedValueOnce(refusal('the connected agent does not support being stopped'))
    const { el, send, endTheTurn } = await mount()
    await send('first thought')
    await stop(el)
    expect(held(el)).toHaveLength(0)

    await endTheTurn()
    expect(respondToTask.mock.calls.map((c) => c[3])).toEqual(['first thought'])
  })
})

// Kept only in the page, a message still counting down went with its tab.
describe('a message held for the send delay', () => {
  const stored = () => Object.keys(localStorage).filter((k) => k.startsWith('agentrq:queued:')).map((k) => JSON.parse(localStorage.getItem(k)))
  const count = (page, words) => page.text().split(words).length - 1
  const sendDelayed = async () => {
    workspace = { ...WORKSPACE, agentEndsTurns: true, inputSendDelaySeconds: 5 }
    opening = [fromHuman('h1'), usageFooter('u1')]
    const page = await mount()
    await page.send('wait, no')
    return page
  }

  it('is stored at once, and shown once', async () => {
    const page = await sendDelayed()
    expect(stored()).toEqual([expect.objectContaining({ text: 'wait, no', held: 'counting' })])
    expect(count(page, 'wait, no')).toBe(1)
    expect(page.text()).toMatch(/Sending in 5s/)
  })

  it('is sent once by Send Now, and no longer stored', async () => {
    const page = await sendDelayed()
    const [{ key }] = stored()
    await page.click('Send Now')
    expect(respondToTask.mock.calls).toEqual([['ws1', 't1', 'text', 'wait, no', [], key]])
    expect(stored()).toEqual([])
  })

  it('goes back into the box on Cancel, and is no longer stored', async () => {
    const page = await sendDelayed()
    await page.click('Cancel')
    expect(page.composer().value).toBe('wait, no')
    expect(stored()).toEqual([])
    expect(respondToTask).not.toHaveBeenCalled()
  })

  it('is there when the task is opened again after its tab was closed, and goes by Send Now alone', async () => {
    const closed = await sendDelayed()
    window.dispatchEvent(new Event('pagehide'))
    await settle()
    // The page itself counts no further, should the browser bring it back.
    expect(closed.text()).not.toMatch(/Sending in/)
    expect(count(closed, 'wait, no')).toBe(1)
    mounted.pop().unmount()

    const page = await mount()
    expect(page.text()).toContain('wait, no')
    expect(page.text()).toContain('Not delivered · Send Now sends it')
    expect(respondToTask).not.toHaveBeenCalled()

    await page.click('Send Now')
    expect(respondToTask).toHaveBeenCalledTimes(1)
    expect(stored()).toEqual([])
  })

  it('is not given back on Cancel once another tab has sent it', async () => {
    const page = await sendDelayed()
    for (const key of Object.keys(localStorage)) if (key.startsWith('agentrq:queued:')) localStorage.removeItem(key)
    await page.click('Cancel')
    expect(page.composer().value).toBe('')
    expect(page.text()).not.toMatch(/Sending in/)
  })

  it('is not queued by a turn that starts once another tab has sent it', async () => {
    const page = await sendDelayed()
    for (const key of Object.keys(localStorage)) if (key.startsWith('agentrq:queued:')) localStorage.removeItem(key)
    events.value = [...events.value, { type: 'task.updated', payload: { ...workingTask(), messages: [fromHuman('h1')] } }]
    await settle()
    expect(page.text()).not.toMatch(/Sending in/)
    expect(stored()).toEqual([])
  })
})
