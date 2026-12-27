// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * A trigger, a workflow step, a workflow's text and a scheduled task, each left
 * open while the same thing changes somewhere else: a save writes only what was
 * changed here.
 */

import { describe, it, expect, vi, afterEach, beforeEach } from 'vitest'
import { createApp, h, nextTick } from 'vue'
import { createPinia, setActivePinia } from 'pinia'
import { useWorkspaceStore } from '../src/stores/workspaceStore'

const route = { path: '/', params: {}, query: {} }
vi.mock('vue-router', () => ({
  useRouter: () => ({ push: vi.fn(), replace: vi.fn() }),
  useRoute: () => route,
}))

const { useToasts } = await import('../src/composables/useToasts')
const { default: EventDetailView } = await import('../src/views/EventDetailView.vue')
const { default: WorkflowDetailView } = await import('../src/views/WorkflowDetailView.vue')
const { apiFetch } = await import('../src/api')
const { default: EventTriggerForm } = await import('../src/components/EventTriggerForm.vue')
const { default: TaskFormView } = await import('../src/views/TaskFormView.vue')

const API = '/api/v1'
const workspaces = [{ id: 'w1', name: 'backend' }, { id: 'w2', name: 'notes' }]
const events = [
  { id: 'ev1', name: 'issue_opened' },
  { id: 'ev2', name: 'deploy_done' },
  { id: 'ev3', name: 'docs_done' },
]

// The server as it stands. `keeps` is a server that keeps what an update
// leaves out; without it, an older one.
let server
let sent

const trigger = () => ({
  id: 't1', eventId: 'ev1', workspaceId: 'w1', title: 'Triage it', body: 'Look', assignee: 'agent',
  allowAllCommands: false, cronSchedule: '0 9 * * *', emitEventId: '', createdAt: '2026-11-20T10:00:00Z',
})
const scheduled = () => ({
  id: 'k1', workspaceId: 'w1', title: 'Report', body: 'Write it', assignee: 'agent', status: 'cron',
  cronSchedule: '0 9 * * *', allowAllCommands: false, clearContext: false,
})
const step = () => ({
  id: 's1', workflowId: 'wf1', eventId: 'ev1', workspaceId: 'w1', title: 'Write the guide', body: 'do it',
  assignee: 'agent', allowAllCommands: false, emitEventId: 'ev2',
})

function answer(method, path, body) {
  const kept = server.keeps ? { updatesKeepOmitted: true } : {}
  const { keepOmitted, ...fields } = body ?? {}
  if (path === '/workspaces/w1') return [{ workspace: server.ws ?? { id: 'w1', name: 'backend' } }]
  if (path === '/workflows') return [{ workflows: [] }]
  if (path === '/workspaces/w1/tasks/k1') {
    if (!server.task) return [{ error: { message: 'not found' } }, 404]
    return [{ task: { ...server.task }, ...kept }]
  }
  if (path === '/workspaces/w1/tasks/k1/scheduled') {
    Object.assign(server.task, fields.task)
    return [{ task: { ...server.task } }]
  }
  if (path === '/events') return [{ events }]
  if (path === '/events/ev1') return [{ event: events[0] }]
  if (path === '/events/ev1/triggers') {
    if (server.readFails) return [{ error: { message: 'down' } }, 500]
    // A server with none may leave the list out.
    return [{ ...(server.trigger && { eventTriggers: [{ ...server.trigger }] }), ...kept }]
  }
  if (path === '/events/ev1/triggers/t1') {
    Object.assign(server.trigger, fields)
    return [{ eventTrigger: { ...server.trigger } }]
  }
  if (path.endsWith('/triggers')) return [{ eventTriggers: [] }]
  if (path.endsWith('/tasks')) return [{ tasks: [] }]
  if (path === '/workflows/wf1') return [{ workflow: { ...server.workflow } }]
  if (path === '/workflows/wf1/steps') {
    if (method === 'POST') {
      server.steps.push({ ...fields, id: 's2' })
      return [{ workflowStep: { ...fields, id: 's2' } }, 201]
    }
    if (server.readFails) return [{ error: { message: 'down' } }, 500]
    return [{ workflowSteps: server.steps.map((s) => ({ ...s })), ...kept }]
  }
  if (path.startsWith('/workflows/wf1/steps/')) {
    const id = path.split('/').at(-1)
    if (method === 'DELETE') {
      server.steps = server.steps.filter((s) => s.id !== id)
      return [undefined, 204]
    }
    const stored = server.steps.find((s) => s.id === id)
    Object.assign(stored, fields)
    return [{ workflowStep: { ...stored } }]
  }
  if (path === '/workflows/wf1/text') {
    if (method === 'PUT') {
      if (server.keeps && fields.version !== server.version) {
        return [{ error: { message: 'the workflow was changed after this text was opened' }, text: server.text, version: server.version }, 409]
      }
      server.text = fields.text
      server.version = `${server.version}+`
      return [{ workflow: { ...server.workflow }, stepCount: 1 }]
    }
    return [{ text: server.text, ...(server.keeps ? { version: server.version } : {}) }]
  }
  return [{ error: { message: 'not found' } }, 404]
}

beforeEach(() => {
  server = {
    keeps: true,
    trigger: trigger(),
    task: scheduled(),
    steps: [step()],
    workflow: { id: 'wf1', name: 'release', startEventId: 'ev1' },
    text: 'workflow: release\nevent: issue_opened\n- agent:backend\n',
    version: 'v1',
  }
  sent = []
  vi.stubGlobal('fetch', vi.fn(async (url, init = {}) => {
    const method = init.method || 'GET'
    const body = init.body ? JSON.parse(init.body) : undefined
    const path = String(url).replace(API, '')
    if (method !== 'GET') sent.push([method, path, body])
    else if (server.hold?.path === path) await server.hold.until
    const [reply, status = 200] = answer(method, path, body)
    return new Response(reply === undefined ? null : JSON.stringify(reply), { status })
  }))
})

const apps = []
afterEach(() => {
  apps.splice(0).forEach((app) => app.unmount())
  document.body.innerHTML = ''
  vi.unstubAllGlobals()
  useToasts().toasts.value = []
})

const settle = () => new Promise((r) => setTimeout(r, 0))
// Holds the next reads of `path` until the returned function is called.
function hold(path) {
  let release
  server.hold = { path, until: new Promise((r) => { release = r }) }
  return async () => {
    server.hold = null
    release()
    await flush()
  }
}
async function flush() {
  for (let i = 0; i < 12; i++) await settle()
  await nextTick()
}

async function mount(view, params) {
  route.params = params
  const el = document.createElement('div')
  document.body.append(el)
  const pinia = createPinia()
  setActivePinia(pinia)
  useWorkspaceStore().workspaces = server.ws ? [server.ws] : workspaces
  const app = createApp({ render: () => h(view) })
  app.use(pinia)
  app.component('RouterLink', { props: ['to'], setup: (p, { slots }) => () => h('a', { href: p.to }, slots.default?.()) })
  app.directive('click-outside', {})
  app.mount(el)
  apps.push(app)
  await flush()
  return el
}

const q = (test) => document.body.querySelector(`[data-test="${test}"]`)
const click = async (node) => { node.click(); await flush() }
const set = async (node, value) => {
  node.value = value
  node.dispatchEvent(new Event(node.tagName === 'SELECT' ? 'change' : 'input', { bubbles: true }))
  await flush()
}
const button = (root, label) => [...root.querySelectorAll('button')].find((b) => b.textContent.trim() === label)
const toasts = () => useToasts().toasts.value.map((t) => t.message)
const writes = () => sent.map(([method, path]) => `${method} ${path}`)

async function editTrigger() {
  await mount(EventDetailView, { id: 'ev1' })
  await click(q('event-tab-triggers').querySelector('input'))
  await click(q('trigger-row'))
}
const saveTrigger = () => click(q('trigger-submit'))
// The rows name their titles the same way.
const triggerTitle = () => q('trigger-form').querySelector('[data-test="trigger-title"]')

describe('a trigger left open', () => {
  it('lets either side of the instructions be taken', async () => {
    await editTrigger()
    const body = () => q('trigger-form').querySelector('textarea')
    server.trigger.body = 'Theirs'
    await set(body(), 'Mine')
    await saveTrigger()
    await click(button(q('conflict-body'), 'Use the saved one'))
    expect(body().value).toBe('Theirs')

    server.trigger.body = 'Theirs again'
    await set(body(), 'Mine again')
    await saveTrigger()
    await click(button(q('conflict-body'), 'Keep mine'))
    await saveTrigger()
    expect(sent).toEqual([['PATCH', '/events/ev1/triggers/t1', { keepOmitted: true, body: 'Mine again' }]])
  })

  it('sends only what was changed, so a change made elsewhere stays', async () => {
    await editTrigger()
    server.trigger.body = 'Written elsewhere'
    await set(triggerTitle(), 'Triage it now')
    await saveTrigger()
    expect(sent).toEqual([['PATCH', '/events/ev1/triggers/t1', { keepOmitted: true, title: 'Triage it now' }]])
    expect(server.trigger.body).toBe('Written elsewhere')
    expect(q('trigger-form')).toBeNull()
    expect(toasts()).toContain('Trigger saved')
  })

  it('writes nothing when nothing was changed', async () => {
    await editTrigger()
    server.trigger.title = 'Renamed elsewhere'
    await saveTrigger()
    expect(sent).toEqual([])
    expect(q('trigger-form')).toBeNull()
    expect(toasts()).toContain('No changes to save')
  })

  it('shows both of a text changed in both places, and saves the one chosen', async () => {
    await editTrigger()
    server.trigger.title = 'Theirs'
    await set(triggerTitle(), 'Mine')
    await saveTrigger()
    expect(sent).toEqual([])
    expect(q('conflict-title').textContent).toContain('Theirs')
    expect(q('conflict-title').textContent).toContain('Mine')

    await click(button(q('conflict-title'), 'Keep mine'))
    expect(q('conflict-title')).toBeNull()
    await saveTrigger()
    expect(sent).toEqual([['PATCH', '/events/ev1/triggers/t1', { keepOmitted: true, title: 'Mine' }]])
  })

  it('takes the saved one, with nothing left to send', async () => {
    await editTrigger()
    server.trigger.body = 'Theirs'
    await set(q('trigger-body'), 'Mine')
    await saveTrigger()
    await click(button(q('conflict-body'), 'Use the saved one'))
    expect(q('trigger-body').value).toBe('Theirs')
    await saveTrigger()
    expect(sent).toEqual([])
  })

  it('asks before YOLO goes to a workspace it was moved to elsewhere', async () => {
    await editTrigger()
    server.trigger.workspaceId = 'w2'
    await click(q('trigger-yolo-on').querySelector('input'))
    await saveTrigger()
    expect(sent).toEqual([])
    expect(q('conflict-target').textContent).toContain('notes')
    expect(q('conflict-target').textContent).toContain('backend')
    await click(button(q('conflict-target'), 'Use the saved one'))
    await saveTrigger()
    expect(sent).toEqual([['PATCH', '/events/ev1/triggers/t1', { keepOmitted: true, workspaceId: 'w2', allowAllCommands: true }]])
    expect(server.trigger.workspaceId).toBe('w2')
  })

  it('sends how it runs with a move', async () => {
    await editTrigger()
    await click(q('trigger-target'))
    await click(q('trigger-target-option') && document.querySelector('[data-test="trigger-target-option"][data-value="w:w2"]'))
    await saveTrigger()
    expect(sent).toEqual([['PATCH', '/events/ev1/triggers/t1', { keepOmitted: true, workspaceId: 'w2', assignee: 'agent', allowAllCommands: false }]])
  })

  it('sends an older server the whole trigger, as it was just read', async () => {
    server.keeps = false
    await editTrigger()
    server.trigger.body = 'Written elsewhere'
    server.trigger.cronSchedule = '0 10 * * *'
    await set(triggerTitle(), 'Mine')
    await saveTrigger()
    expect(sent).toEqual([['PATCH', '/events/ev1/triggers/t1', {
      workspaceId: 'w1', title: 'Mine', body: 'Written elsewhere', assignee: 'agent', cronSchedule: '0 10 * * *', allowAllCommands: false,
    }]])
  })

  it('does nothing with a save cancelled while the trigger was being read', async () => {
    await editTrigger()
    server.trigger.title = 'Theirs'
    await set(triggerTitle(), 'Mine')
    const release = hold('/events/ev1/triggers')
    await saveTrigger()
    await click(q('trigger-cancel'))
    await release()
    expect(sent).toEqual([])
    expect(toasts()).toEqual([])
  })

  it('says a trigger deleted elsewhere is gone, and writes nothing', async () => {
    await editTrigger()
    server.trigger = null
    await set(triggerTitle(), 'Mine')
    await saveTrigger()
    expect(sent).toEqual([])
    expect(q('trigger-form')).toBeNull()
    expect(toasts()).toContain('This trigger was deleted somewhere else')
  })

  it('stays open with what was typed when the read before the save fails', async () => {
    await editTrigger()
    server.readFails = true
    await set(triggerTitle(), 'Mine')
    await saveTrigger()
    expect(sent).toEqual([])
    expect(triggerTitle().value).toBe('Mine')
    expect(toasts()).toContain('Failed to fetch event triggers')
  })
})

async function editStep() {
  await mount(WorkflowDetailView, { id: 'wf1' })
  await click(q('step-edit'))
}
const titleInput = () => q('step-form').querySelector('input')
const saveStep = () => click(q('step-save'))

describe('a workflow step left open', () => {
  it('is changed in place, with only what was changed', async () => {
    await editStep()
    server.steps[0].body = 'Written elsewhere'
    await set(titleInput(), 'Write it well')
    await saveStep()
    expect(sent).toEqual([['PATCH', '/workflows/wf1/steps/s1', { title: 'Write it well' }]])
    expect(server.steps[0].body).toBe('Written elsewhere')
    expect(q('step-form')).toBeNull()
  })

  it('shows both of instructions changed in both places', async () => {
    await editStep()
    server.steps[0].body = 'Theirs'
    await set(q('step-form').querySelector('textarea'), 'Mine')
    await saveStep()
    expect(sent).toEqual([])
    expect(q('conflict-body').textContent).toContain('Theirs')
    await click(button(q('conflict-body'), 'Keep mine'))
    await saveStep()
    expect(sent).toEqual([['PATCH', '/workflows/wf1/steps/s1', { body: 'Mine' }]])
  })

  it('writes nothing when nothing was changed', async () => {
    await editStep()
    await saveStep()
    expect(sent).toEqual([])
    expect(q('step-form')).toBeNull()
    expect(toasts()).toContain('No changes to save')
  })

  it('says a step deleted elsewhere is gone, and does not put it back', async () => {
    await editStep()
    server.steps = []
    await set(titleInput(), 'Mine')
    await saveStep()
    expect(sent).toEqual([])
    expect(q('step-form')).toBeNull()
    expect(toasts()).toContain('This step was deleted somewhere else')
  })

  it('is replaced on an older server, from what was just read', async () => {
    server.keeps = false
    await editStep()
    server.steps[0].body = 'Written elsewhere'
    await set(titleInput(), 'Mine')
    await saveStep()
    expect(writes()).toEqual(['DELETE /workflows/wf1/steps/s1', 'POST /workflows/wf1/steps'])
    expect(sent[1][2]).toMatchObject({ title: 'Mine', body: 'Written elsewhere', emitEventId: 'ev2' })
  })

  const editStep = async () => {
    await mount(WorkflowDetailView, { id: 'wf1' })
    await click(q('step-edit'))
  }
  const stepTitle = () => q('step-form').querySelector('input[placeholder="Update the changelog"]')
  const saveStep = () => click(q('step-save'))

  it('sends the workspace with YOLO turned on for it', async () => {
    await editStep()
    await click(q('step-yolo-on').querySelector('input'))
    await saveStep()
    expect(sent).toEqual([['PATCH', '/workflows/wf1/steps/s1', { allowAllCommands: true, workspaceId: 'w1' }]])
  })

  it('asks before YOLO is turned on for a step handed to a person elsewhere', async () => {
    await editStep()
    await click(q('step-yolo-on').querySelector('input'))
    server.steps[0].assignee = 'human'
    await saveStep()
    expect(sent).toEqual([])
    expect(q('conflict-assignee').textContent).toContain('Human')
    await click(button(q('conflict-assignee'), 'Keep mine'))
    await saveStep()
    expect(sent).toEqual([['PATCH', '/workflows/wf1/steps/s1', { assignee: 'agent', allowAllCommands: true, workspaceId: 'w1' }]])
  })

  it('takes the saved assignee when asked to', async () => {
    await editStep()
    await click(q('step-yolo-on').querySelector('input'))
    server.steps[0].assignee = 'human'
    await saveStep()
    await click(button(q('conflict-assignee'), 'Use the saved one'))
    expect(q('conflict-assignee')).toBeNull()
  })

  it('asks before an agent is given a step that was given YOLO elsewhere', async () => {
    server.steps[0].assignee = 'human'
    await editStep()
    await click(q('step-assignee-agent').querySelector('input'))
    server.steps[0].allowAllCommands = true
    await saveStep()
    expect(sent).toEqual([])
    expect(q('conflict-allowAllCommands')).not.toBeNull()
  })

  it('leaves a dialog opened since alone when a cancelled save is answered', async () => {
    await editStep()
    await set(stepTitle(), 'Cancelled')
    const release = hold('/workflows/wf1/steps')
    await saveStep()
    await click(button(q('step-form'), 'Cancel'))
    await click(q('step-edit'))
    await set(stepTitle(), 'Being typed')
    await release()
    expect(sent).toEqual([])
    expect(stepTitle().value).toBe('Being typed')
    expect(toasts()).toEqual([])
  })

  it('stops firing its event by that alone', async () => {
    await mount(WorkflowDetailView, { id: 'wf1' })
    server.steps[0].body = 'Written elsewhere'
    await click(q('step-clear'))
    expect(sent).toEqual([['PATCH', '/workflows/wf1/steps/s1', { emitEventId: '' }]])
  })

  it('stops firing its event on an older server, with the step as it now is', async () => {
    server.keeps = false
    await mount(WorkflowDetailView, { id: 'wf1' })
    server.steps[0].body = 'Written elsewhere'
    await click(q('step-clear'))
    expect(sent[1][2]).toMatchObject({ body: 'Written elsewhere' })
    expect(sent[1][2].emitEventId).toBeUndefined()
  })
})

async function openText() {
  await mount(WorkflowDetailView, { id: 'wf1' })
  await click(q('workflow-mode-text').querySelector('input'))
}
const editor = () => q('workflow-text')
const saveText = () => click(q('workflow-text-save'))
const mine = 'workflow: release\nevent: issue_opened\n- agent:notes\n'
const theirs = 'workflow: shipping\nevent: issue_opened\n- agent:backend\n'

describe.each([['a server that checks the version', true], ['an older server', false]])('a workflow\'s text left open, on %s', (_, keeps) => {
  beforeEach(() => { server.keeps = keeps })
  const changeElsewhere = () => { server.text = theirs; server.version = 'v2' }

  it('is saved when the workflow is as it was opened', async () => {
    await openText()
    await set(editor(), mine)
    await saveText()
    expect(server.text).toBe(mine)
    expect(toasts()).toContain('Workflow saved')
  })

  it('is refused when the workflow changed, and shows both', async () => {
    await openText()
    await set(editor(), mine)
    changeElsewhere()
    await saveText()
    expect(server.text).toBe(theirs)
    expect(q('conflict-text').textContent).toContain('agent:backend')
    expect(q('conflict-text').textContent).toContain('agent:notes')
    expect(editor().value).toBe(mine)

    await click(button(q('conflict-text'), 'Keep mine'))
    sent = []
    await saveText()
    expect(writes()).toEqual(['PUT /workflows/wf1/text'])
    expect(server.text).toBe(mine)
  })

  it('takes the saved text when asked to', async () => {
    await openText()
    await set(editor(), mine)
    changeElsewhere()
    await saveText()
    await click(button(q('conflict-text'), 'Use the saved one'))
    expect(editor().value).toBe(theirs)
    expect(q('conflict-text')).toBeNull()
    sent = []
    await saveText()
    expect(sent).toEqual([])
    expect(toasts()).toContain('No changes to save')
  })

  it('writes nothing when nothing was typed', async () => {
    await openText()
    changeElsewhere()
    await saveText()
    expect(sent).toEqual([])
    expect(server.text).toBe(theirs)
    // And shows what the workflow reads now.
    expect(editor().value).toBe(theirs)
  })
})

describe('the trigger form on its own, read again at each save', () => {
  const boards = {
    kind: 'board', label: 'board', makes: 'card', help: 'It gets a card.', Icon: { render: () => null },
    groups: [{ id: 'g1', name: 'Team', targets: [{ id: 'b1', name: 'Roadmap' }, { id: 'b2', name: 'Bugs' }] }],
  }
  const carded = (over = {}) => ({ id: 't1', targetKind: 'board', targetId: 'b1', title: 'Card it', body: 'Look', ...over })

  async function form(opened, { keeps = true } = {}) {
    const saved = { trigger: { ...opened } }
    const onSubmit = vi.fn()
    const el = document.createElement('div')
    document.body.append(el)
    const app = createApp({ render: () => h(EventTriggerForm, {
      trigger: opened, workspaces, sources: [boards], events: events.slice(1), onSubmit,
      read: async () => ({ trigger: { ...saved.trigger }, keeps }),
    }) })
    app.mount(el)
    apps.push(app)
    await flush()
    return { saved, onSubmit, sends: () => onSubmit.mock.lastCall?.[0] }
  }
  const pickTarget = async (value) => {
    await click(q('trigger-target'))
    await click(document.querySelector(`[data-test="trigger-target-option"][data-value="${value}"]`))
  }
  const body = () => q('trigger-body')
  const choose = (test) => click(q(test).querySelector('input'))
  const clash = (field) => q(`conflict-${field}`)
  const pressIn = (field, label) => click(button(clash(field), label))

  it('sends a target\'s trigger what a target takes, and nothing of a task\'s', async () => {
    const { saved, sends } = await form(carded())
    saved.trigger.title = 'Renamed elsewhere'
    await set(body(), 'Mine')
    await saveTrigger()
    expect(sends()).toEqual({ keepOmitted: true, body: 'Mine' })
    await pickTarget('t:board:b2')
    await saveTrigger()
    expect(sends()).toEqual({ keepOmitted: true, body: 'Mine', targetKind: 'board', targetId: 'b2' })
  })

  it('sends how it runs with a move from a target to a workspace', async () => {
    const { sends } = await form(carded())
    await pickTarget('w:w1')
    await saveTrigger()
    expect(sends()).toEqual({ keepOmitted: true, workspaceId: 'w1', assignee: 'agent', allowAllCommands: false })
  })

  it('sends who works on it with allow-all, which only an agent has', async () => {
    const { sends } = await form(trigger())
    await choose('trigger-assignee-human')
    await set(q('trigger-emit'), 'ev2')
    await saveTrigger()
    expect(sends()).toEqual({ keepOmitted: true, assignee: 'human', allowAllCommands: false, emitEventId: 'ev2' })
  })

  it('names both places of a move made here and elsewhere', async () => {
    const { saved, sends } = await form(carded())
    await pickTarget('t:board:b2')
    saved.trigger = carded({ targetId: 'gone' })
    await saveTrigger()
    expect(clash('target').textContent).toContain('Saved nowboard')
    expect(clash('target').textContent).toContain('Bugs')
    saved.trigger = carded({ targetKind: 'crate' })
    await saveTrigger()
    expect(clash('target').textContent).toContain('crate')
    saved.trigger = carded({ targetKind: '', targetId: '', workspaceId: 'w9' })
    await saveTrigger()
    expect(clash('target').textContent).toContain('Another workspace')
    expect(sends()).toBeUndefined()
    await pressIn('target', 'Keep mine')
    await saveTrigger()
    expect(sends()).toEqual({ keepOmitted: true, targetKind: 'board', targetId: 'b2' })
  })

  it('takes the saved title and place when asked to', async () => {
    const { saved, sends } = await form(carded())
    await set(triggerTitle(), 'Mine')
    await pickTarget('t:board:b2')
    saved.trigger = carded({ title: 'Theirs', targetId: 'gone' })
    await saveTrigger()
    await pressIn('title', 'Use the saved one')
    await pressIn('target', 'Use the saved one')
    expect(triggerTitle().value).toBe('Theirs')
    await saveTrigger()
    expect(sends()).toBeUndefined()
  })

  it('asks before a move carries YOLO turned on elsewhere', async () => {
    const { saved, sends } = await form(trigger())
    await pickTarget('w:w2')
    saved.trigger.allowAllCommands = true
    await saveTrigger()
    expect(sends()).toBeUndefined()
    expect(clash('allowAllCommands').textContent).toMatch(/Saved now\s*On.*Yours, not saved\s*Off/)
    await pressIn('allowAllCommands', 'Keep mine')
    await saveTrigger()
    expect(sends()).toEqual({ keepOmitted: true, workspaceId: 'w2', assignee: 'agent', allowAllCommands: false })
  })

  it('takes YOLO as saved when asked to, on the way to the new workspace', async () => {
    const { saved, sends } = await form(trigger())
    await pickTarget('w:w2')
    saved.trigger.allowAllCommands = true
    await saveTrigger()
    await pressIn('allowAllCommands', 'Use the saved one')
    await saveTrigger()
    expect(sends()).toEqual({ keepOmitted: true, workspaceId: 'w2', assignee: 'agent', allowAllCommands: true })
  })

  it('asks again about YOLO for a place picked back after one taken from elsewhere', async () => {
    const { saved, sends } = await form(trigger())
    await set(triggerTitle(), 'Mine')
    Object.assign(saved.trigger, { title: 'Theirs', workspaceId: 'w2' })
    await saveTrigger()
    await pressIn('title', 'Keep mine')
    await pickTarget('w:w1')
    saved.trigger.allowAllCommands = true
    await saveTrigger()
    expect(sends()).toBeUndefined()
    expect(clash('allowAllCommands')).not.toBeNull()
  })

  it.each([
    ['a person', async () => { await pickTarget('w:w2'); await choose('trigger-assignee-human') }],
    ['a board', () => pickTarget('t:board:b1')],
  ])('shows a YOLO clash for a trigger moved to %s, which has no switch for it', async (_, move) => {
    const { saved } = await form(trigger())
    await move()
    saved.trigger.allowAllCommands = true
    await saveTrigger()
    expect(clash('allowAllCommands')).not.toBeNull()
    expect(document.activeElement.textContent).toContain('also changed somewhere else')
    expect(toasts()).toEqual([])
  })

  it('asks before YOLO is turned on for a trigger handed to a person elsewhere', async () => {
    const { saved, sends } = await form(trigger())
    await choose('trigger-yolo-on')
    saved.trigger.assignee = 'human'
    await saveTrigger()
    expect(sends()).toBeUndefined()
    expect(clash('assignee').textContent).toMatch(/Saved now\s*Human.*Yours, not saved\s*Agent/)
    await pressIn('assignee', 'Keep mine')
    await saveTrigger()
    expect(sends()).toEqual({ keepOmitted: true, workspaceId: 'w1', assignee: 'agent', allowAllCommands: true })
  })

  it('asks before an agent is given a trigger that was given YOLO elsewhere, and takes the saved one', async () => {
    const { saved, sends } = await form({ ...trigger(), assignee: 'human' })
    await choose('trigger-assignee-agent')
    saved.trigger.allowAllCommands = true
    await saveTrigger()
    expect(sends()).toBeUndefined()
    await pressIn('allowAllCommands', 'Use the saved one')
    await saveTrigger()
    expect(sends()).toEqual({ keepOmitted: true, assignee: 'agent', allowAllCommands: true, workspaceId: 'w1' })
  })

  it('turns no YOLO on for a person, once their assignee is taken', async () => {
    const { saved, sends } = await form(trigger())
    await choose('trigger-yolo-on')
    saved.trigger.assignee = 'human'
    await saveTrigger()
    await pressIn('assignee', 'Use the saved one')
    await saveTrigger()
    expect(sends()).toEqual({ keepOmitted: true, allowAllCommands: false })
  })

  it('names both events of an event to fire chosen in both places', async () => {
    const { saved, sends } = await form(trigger())
    await set(q('trigger-emit'), 'ev2')
    saved.trigger.emitEventId = 'ev9'
    await saveTrigger()
    expect(clash('emitEventId').textContent).toContain('Another event')
    await pressIn('emitEventId', 'Use the saved one')
    await set(q('trigger-emit'), '')
    saved.trigger.emitEventId = 'ev3'
    await saveTrigger()
    expect(clash('emitEventId').textContent).toContain('No event')
    await pressIn('emitEventId', 'Keep mine')
    await saveTrigger()
    expect(sends()).toEqual({ keepOmitted: true, emitEventId: '' })
  })

  it.each([
    ['who works on it', () => choose('trigger-assignee-human')],
    ['the event it fires', () => set(q('trigger-emit'), 'ev2')],
  ])('asks before dropping %s, changed here while the trigger moved to a target elsewhere', async (_, change) => {
    const { saved, sends } = await form(trigger())
    await change()
    saved.trigger = carded()
    await saveTrigger()
    expect(clash('target').textContent).toContain('Roadmap')
    expect(sends()).toBeUndefined()
    await pressIn('target', 'Keep mine')
    await saveTrigger()
    expect(sends()).toMatchObject({ workspaceId: 'w1' })
  })

  it('sends an older server a target\'s trigger whole', async () => {
    const { sends } = await form(carded(), { keeps: false })
    await set(body(), 'Mine')
    await saveTrigger()
    expect(sends()).toEqual({ targetKind: 'board', targetId: 'b1', title: 'Card it', body: 'Mine' })
  })
})

describe('closing the tab while a save is on its way', () => {
  const asked = () => {
    const event = new Event('beforeunload', { cancelable: true })
    window.dispatchEvent(event)
    return event.defaultPrevented
  }

  it('asks first, and not once the save is answered', async () => {
    await editTrigger()
    await set(triggerTitle(), 'Mine')
    let release
    const real = globalThis.fetch
    const held = new Promise((r) => { release = r })
    vi.stubGlobal('fetch', async (url, init) => {
      if (init?.method === 'PATCH') await held
      return real(url, init)
    })
    expect(asked()).toBe(false)
    await saveTrigger()
    expect(asked()).toBe(true)
    release()
    await flush()
    expect(asked()).toBe(false)
  })

  it('asks for any PUT or PATCH until the last is answered, a failed one too, and for no read', async () => {
    const answers = {}
    vi.stubGlobal('fetch', (url) => new Promise((resolve, reject) => {
      answers[url] = { done: () => resolve(new Response('{}')), cut: () => reject(new TypeError('cut')) }
    }))
    const read = apiFetch('/read')
    expect(asked()).toBe(false)
    const first = apiFetch('/first', { method: 'PATCH' })
    const second = apiFetch('/second', { method: 'PUT' })
    await flush()
    answers['/first'].done()
    await first
    expect(asked()).toBe(true)
    answers['/second'].cut()
    await expect(second).rejects.toThrow('cut')
    expect(asked()).toBe(false)
    answers['/read'].done()
    await read
  })
})

const taskTitle = () => document.querySelector('#taskForm input')
const taskBody = () => document.querySelector('#taskForm textarea')
const editTask = () => mount(TaskFormView, { id: 'w1', taskId: 'k1' })
async function saveTask() {
  document.querySelector('#taskForm').dispatchEvent(new Event('submit', { cancelable: true }))
  await flush()
}
const segment = (test) => click(q(test).querySelector('input'))
async function repeat(preset) {
  await click(q('task-schedule'))
  await set(q('task-repeat-preset'), preset)
  await click(q('task-schedule'))
}
const put = (task, keepOmitted = true) => ['PUT', '/workspaces/w1/tasks/k1/scheduled', keepOmitted ? { keepOmitted, task } : { task }]
const chosenAgent = (model) => ({ chosenAgent: 'codex-acp', chosenModel: model, chosenEffort: '', chosenMode: '' })

describe('a scheduled task left open', () => {
  it('sends only what was changed, so a change made elsewhere stays', async () => {
    await editTask()
    Object.assign(server.task, { body: 'Written elsewhere', cronSchedule: '0 10 * * *', allowAllCommands: true, ...chosenAgent('gpt-5') })
    await set(taskTitle(), 'Weekly report')
    await saveTask()
    expect(sent).toEqual([put({ title: 'Weekly report' })])
    expect(toasts()).toContain('Task Updated')
  })

  it('writes nothing when nothing was changed', async () => {
    await editTask()
    server.task.title = 'Renamed elsewhere'
    await saveTask()
    expect(sent).toEqual([])
    expect(toasts()).toContain('No changes to save')
  })

  it('shows both of a text changed in both places, and saves the one chosen', async () => {
    await editTask()
    Object.assign(server.task, { title: 'Their title', body: 'Their words' })
    await set(taskTitle(), 'My title')
    await set(taskBody(), 'My words')
    await saveTask()
    expect(sent).toEqual([])
    expect(q('conflict-title').textContent).toContain('Their title')
    expect(q('conflict-body').textContent).toContain('My words')
    expect(document.activeElement.textContent).toContain('Also changed somewhere else')

    await click(button(q('conflict-title'), 'Keep mine'))
    await click(button(q('conflict-body'), 'Use the saved one'))
    expect(taskBody().value).toBe('Their words')
    await saveTask()
    expect(sent).toEqual([put({ title: 'My title' })])
  })

  it('names the schedule and switches changed in both places', async () => {
    server.task.cronSchedule = '0 9 * * *'
    await editTask()
    Object.assign(server.task, { cronSchedule: '0 * * * *', assignee: 'human', ...chosenAgent('gpt-5') })
    await repeat('15min')
    await click(q('task-yolo'))
    await saveTask()
    expect(sent).toEqual([])
    expect(q('conflict-cronSchedule').textContent).toContain('Schedule also changed somewhere else')
    expect(q('conflict-cronSchedule').textContent).toContain('Hourly')
    expect(q('conflict-cronSchedule').textContent).toContain('Every 15m')
    // Allow-all was turned on for an agent's task.
    expect(q('conflict-assignee').textContent).toContain('Human')
    await click(button(q('conflict-assignee'), 'Keep mine'))
    await click(button(q('conflict-cronSchedule'), 'Keep mine'))
    await saveTask()
    // The agent chosen elsewhere was taken into the form, and goes back.
    expect(sent).toEqual([put({ assignee: 'agent', cronSchedule: '*/15 * * * *', allowAllCommands: true, ...chosenAgent('gpt-5') })])
  })

  it('asks before repeating a task that was given allow-all elsewhere', async () => {
    server.task.cronSchedule = '30 7 1 2 *'
    await editTask()
    server.task.allowAllCommands = true
    await click(q('task-schedule'))
    await segment('task-schedule-repeated')
    await click(q('task-schedule'))
    await saveTask()
    expect(sent).toEqual([])
    expect(q('conflict-allowAllCommands').textContent).toContain('YOLO mode also changed somewhere else')
    await click(button(q('conflict-allowAllCommands'), 'Use the saved one'))
    await saveTask()
    expect(Object.keys(sent[0][2].task)).toEqual(['cronSchedule'])
  })

  it('takes no allow-all or agent along to a person', async () => {
    Object.assign(server.task, { allowAllCommands: true, ...chosenAgent('gpt-5') })
    await editTask()
    await segment('task-assignee-human')
    await saveTask()
    expect(sent).toEqual([put({ assignee: 'human', allowAllCommands: false, chosenAgent: '', chosenModel: '', chosenEffort: '', chosenMode: '' })])
  })

  it('asks before dropping a model picked for a task handed to a person elsewhere', async () => {
    server.ws = {
      id: 'w1', name: 'backend', agentConnected: true, agentClient: { name: 'codex-acp', title: 'Codex' },
      agentModels: { configId: 'model', currentModel: 'gpt-5', canSet: true, models: [{ id: 'gpt-5', name: 'GPT-5' }, { id: 'gpt-5-mini', name: 'GPT-5 mini' }] },
    }
    await editTask()
    await click(q('agent-picker-chip'))
    await click(document.querySelector('[data-model="gpt-5-mini"]'))
    await click(q('agent-picker-chip'))
    server.task.assignee = 'human'
    await saveTask()
    expect(sent).toEqual([])
    expect(toasts()).toEqual([])
    expect(q('conflict-assignee').textContent).toContain('Assignee also changed somewhere else')
    await click(button(q('conflict-assignee'), 'Keep mine'))
    await saveTask()
    expect(sent).toEqual([put({ assignee: 'agent', allowAllCommands: false, ...chosenAgent('gpt-5-mini') })])
  })

  it('takes away a schedule that was removed elsewhere, and says what each was', async () => {
    server.task.cronSchedule = '30 7 1 2 *'
    await editTask()
    server.task.cronSchedule = ''
    await set(taskTitle(), 'Now and then')
    await saveTask()
    expect(sent).toEqual([put({ title: 'Now and then' })])
  })

  it('shows a schedule run once against none', async () => {
    server.task.cronSchedule = '30 7 1 2 *'
    await editTask()
    server.task.cronSchedule = ''
    await click(q('task-schedule'))
    await segment('task-schedule-repeated')
    await set(q('task-repeat-preset'), '15min')
    await saveTask()
    expect(q('conflict-cronSchedule').textContent).toContain('Not scheduled')
  })

  it('sends a server that keeps nothing the whole task, with what was changed elsewhere', async () => {
    server.keeps = false
    await editTask()
    Object.assign(server.task, { body: 'Written elsewhere', clearContext: true })
    await set(taskTitle(), 'Weekly report')
    await saveTask()
    expect(sent).toEqual([put({
      title: 'Weekly report', body: 'Written elsewhere', assignee: 'agent', cronSchedule: '0 9 * * *',
      allowAllCommands: false, clearContext: true,
    }, false)])
  })

  it('does not save once the page was left while the task was being read', async () => {
    await editTask()
    await set(taskTitle(), 'Left behind')
    const release = hold('/workspaces/w1/tasks/k1')
    await saveTask()
    apps.pop().unmount()
    await release()
    expect(sent).toEqual([])
    expect(toasts()).toEqual([])
  })

  it('says so when the task was deleted meanwhile', async () => {
    await editTask()
    server.task = null
    await set(taskTitle(), 'Too late')
    await saveTask()
    expect(sent).toEqual([])
    expect(toasts()).toContain('This task was deleted somewhere else')
  })
})
