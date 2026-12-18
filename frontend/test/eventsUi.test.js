// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * The Events pages: the list with its New Event form, an event's page, and
 * the trigger form it opens.
 */

import { describe, it, expect, vi, afterEach, beforeEach } from 'vitest'
import { createApp, h, nextTick } from 'vue'
import { createPinia } from 'pinia'
import { useWorkspaceStore } from '../src/stores/workspaceStore'

const push = vi.fn()
const route = { path: '/events', params: {}, query: {} }
vi.mock('vue-router', () => ({
  useRouter: () => ({ push, replace: vi.fn() }),
  useRoute: () => route,
}))

import { useToasts } from '../src/composables/useToasts'
import { notifyWebMCPChange } from '../src/composables/useWebMCPChanges'
import EventsView from '../src/views/EventsView.vue'
import EventDetailView from '../src/views/EventDetailView.vue'
import EventTriggerForm from '../src/components/EventTriggerForm.vue'

const API = '/api/v1'
const workspaces = [{ id: 'w1', name: 'backend' }, { id: 'w2', name: 'notes' }, { id: 'w3', name: 'backend-fork001', forkOfId: 'w1' }]
const events = [
  { id: 'ev1', name: 'issue_opened', payloadGuidelines: 'The issue', createdAt: '2026-11-20T10:00:00Z' },
  { id: 'ev2', name: 'deploy_done', payloadGuidelines: '', createdAt: '' },
]
const trigger = (over = {}) => ({
  id: 't1', eventId: 'ev1', workspaceId: 'w1', title: 'Triage it', body: 'Look: {{EVENT_PAYLOAD}}', assignee: 'agent',
  allowAllCommands: false, cronSchedule: '', emitEventId: '', createdAt: '2026-11-20T10:00:00Z', ...over,
})
const task = (over = {}) => ({ id: 'k1', workspaceId: 'w1', title: 'Triage it', status: 'completed', assignee: 'agent', createdAt: '2026-11-23T09:00:00Z', ...over })

// Answers each call with the next reply for its method and path; a path
// whose replies ran out keeps its last one.
function serve(replies) {
  const seen = []
  vi.stubGlobal('fetch', vi.fn((url, init = {}) => {
    seen.push({ url, init })
    const key = `${init.method || 'GET'} ${url}`
    const queue = replies[key]
    const [body, status] = (queue?.length > 1 ? queue.shift() : queue?.[0]) ?? [{ error: { message: 'not found' } }, 404]
    return Promise.resolve(new Response(body === undefined ? null : JSON.stringify(body), { status }))
  }))
  return seen
}

const settle = () => new Promise((r) => setTimeout(r, 0))
async function flush() {
  for (let i = 0; i < 8; i++) await settle()
  await nextTick()
}

const RouterLink = { props: ['to'], setup: (props, { slots, attrs }) => () => h('a', { ...attrs, href: props.to }, slots.default?.()) }
const apps = []

async function mount(component, props = {}, pinia = createPinia()) {
  const el = document.createElement('div')
  document.body.append(el)
  const app = createApp({ render: () => h(component, props) })
  app.use(pinia)
  app.component('RouterLink', RouterLink)
  app.mount(el)
  apps.push(app)
  await flush()
  return el
}

const q = (el, test) => el.querySelector(`[data-test="${test}"]`)
const qa = (el, test) => [...el.querySelectorAll(`[data-test="${test}"]`)]
const toastMessages = () => useToasts().toasts.value.map((t) => t.message)
const calls = (seen) => seen.map((s) => `${s.init.method || 'GET'} ${s.url}`)
const bodyOf = (seen, method) => JSON.parse(seen.filter((s) => s.init.method === method).at(-1).init.body)
const modalButton = (label) => [...document.body.querySelectorAll('[role="dialog"] button')].find((b) => b.textContent.trim() === label)
const showTab = async (el, test) => { q(el, test).querySelector('input').click(); await flush() }
const keydown = (target, key, mods = {}) => target.dispatchEvent(new KeyboardEvent('keydown', { key, bubbles: true, cancelable: true, ...mods }))
function errorFor(control) {
  const ids = (control.getAttribute('aria-describedby') || '').split(' ')
  return ids.map((id) => document.getElementById(id)).find((n) => n?.dataset.test === 'field-error') ?? null
}
// Picks a workspace (w:<id>) or an add-on's target (t:<kind>:<id>) in the trigger's one picker.
async function pickTarget(el, value) {
  q(el, 'trigger-target').click()
  await flush()
  el.querySelector(`[data-test="trigger-target-option"][data-value="${value}"]`).click()
  await flush()
}
function type(input, value) {
  input.value = value
  input.dispatchEvent(new Event('input'))
  input.dispatchEvent(new Event('change'))
}

beforeEach(() => {
  route.params = {}
})

afterEach(() => {
  apps.splice(0).forEach((app) => app.unmount())
  document.body.innerHTML = ''
  vi.unstubAllGlobals()
  push.mockClear()
  useToasts().toasts.value = []
})

describe('EventsView', () => {
  const now = new Date().toISOString()
  const ev = (over = {}) => ({ id: 'ev1', name: 'issue_opened', payloadGuidelines: '', triggerCount: 0, workflowCount: 0, createdAt: now, updatedAt: now, ...over })
  const listed = [
    ev({ id: 'ev1', name: 'issue_opened', payloadGuidelines: 'The issue\nand its labels', triggerCount: 2, workflowCount: 1 }),
    ev({ id: 'ev2', name: 'deploy_done', workflowCount: 2 }),
    ev({ id: 'ev3', name: 'ci_failed', triggerCount: 1 }),
    ev({ id: 'ev4', name: 'docs_done' }),
    ev({ id: 'ev5', name: 'pushed' }),
  ]
  const regs = [
    { id: 'r1', name: 'agentrq', hookId: 'gh1', hookName: 'github', routes: { 'push': 'ev5', 'ci.failed': 'ev3', 'ci.retried': 'ev3' } },
    { id: 'r2', name: 'CI', hookId: 'gen1', hookName: 'generic', routes: { 'request.received': 'ev3' } },
    { id: 'r3', name: 'more', hookId: 'gen1', hookName: 'generic', routes: { 'request.received': 'ev3' } },
    { id: 'r4', name: 'still more', hookId: 'gone', hookName: 'jira', routes: { 'issue.created': 'ev3' } },
  ]
  const list = (over = {}) => ({
    [`GET ${API}/events`]: [[{ events: listed }, 200]],
    [`GET ${API}/hooks/registrations`]: [[{ registrations: regs }, 200]],
    [`GET ${API}/hooks`]: [[{ hooks: [{ id: 'gh1', name: 'github', icon: 'data:image/svg+xml;base64,PHN2Zy8+' }, { id: 'gen1', name: 'generic' }] }, 200]],
    ...over,
  })
  const names = (el) => qa(el, 'event-link').map((a) => a.textContent.trim())
  const group = (el, key) => q(el, `events-group-${key}`)

  it('groups the events by whether anything uses them, each by name, with what uses it', async () => {
    serve(list())
    const el = await mount(EventsView)
    // A hook routing to an event uses it, though nothing else does.
    expect(qa(group(el, 'used'), 'event-link').map((a) => a.textContent.trim())).toEqual(['ci_failed', 'deploy_done', 'issue_opened', 'pushed'])
    expect(qa(group(el, 'unused'), 'event-link').map((a) => a.getAttribute('href'))).toEqual(['/events/ev4'])
    expect(q(group(el, 'used'), 'list-group-count').textContent).toBe('4')
    expect(q(group(el, 'unused'), 'list-group-hint').textContent).toBe('No trigger, workflow or hook uses it')
    const [ci, deploy, issue, pushed] = qa(el, 'event-row')

    expect(q(issue, 'event-triggers').textContent).toBe('2')
    expect(q(issue, 'event-triggers').title).toBe('2 triggers')
    expect(q(issue, 'event-workflows').textContent).toBe('1')
    expect(q(issue, 'event-workflows').title).toBe('In 1 workflow')
    expect(q(issue, 'event-guidelines').textContent).toBe('The issue')
    expect(qa(issue, 'count-chip').map((c) => c.title)).toEqual(['2 triggers', '1 workflow'])
    expect(q(deploy, 'event-triggers').textContent).toBe('')
    expect(q(deploy, 'event-triggers').title).toBe('No triggers')
    expect(q(deploy, 'event-guidelines')).toBeNull()
    expect(qa(deploy, 'count-chip').map((c) => c.dataset.kind)).toEqual(['workflow'])
    expect(q(ci, 'event-workflows').title).toBe('In no workflow')

    // The hooks that fire it: each registration once, three icons, then +N.
    expect(q(ci, 'event-hooks').title).toBe('Fired by agentrq (github), CI (generic), more (generic), still more (jira)')
    expect(q(ci, 'event-hooks').querySelectorAll('img')).toHaveLength(1)
    expect(q(ci, 'event-hooks').textContent).toContain('+1')
    expect(q(pushed, 'event-hooks').textContent).not.toContain('+')
    expect(q(deploy, 'event-hooks').title).toBe('No hook fires it')
    expect(q(issue, 'event-updated').textContent).toBe('now')
    expect(q(issue, 'event-updated').title).toMatch(/^Updated /)
  })

  it('reads answers with no lists as empty, and offers a first event', async () => {
    serve({ [`GET ${API}/events`]: [[{}, 200]], [`GET ${API}/hooks/registrations`]: [[{}, 200]], [`GET ${API}/hooks`]: [[{}, 200]] })
    const el = await mount(EventsView)
    expect(q(el, 'events-empty')).not.toBeNull()
    expect(q(el, 'events-list')).toBeNull()
    q(el, 'events-empty-new').click()
    await flush()
    expect(document.activeElement).toBe(q(document.body, 'event-name-input'))
  })

  it('searches the names and the guidelines, and says when nothing matches', async () => {
    serve(list())
    const el = await mount(EventsView)
    const search = q(el, 'list-search')
    type(search, ' LABELS ')
    await flush()
    expect(names(el)).toEqual(['issue_opened'])
    expect(group(el, 'unused')).toBeNull()
    type(search, 'done')
    await flush()
    expect(names(el)).toEqual(['deploy_done', 'docs_done'])
    type(search, 'stripe')
    await flush()
    expect(names(el)).toEqual([])
    expect(q(el, 'events-no-match').textContent).toBe('No event matches “stripe”.')
    // ↓ from the search with no row to go to stays put.
    search.focus()
    keydown(search, 'ArrowDown')
    expect(document.activeElement).toBe(search)
  })

  it('folds a group by its header, each group on its own', async () => {
    serve(list())
    const el = await mount(EventsView)
    const toggle = q(group(el, 'unused'), 'list-group-toggle')
    toggle.click()
    await flush()
    expect(toggle.getAttribute('aria-expanded')).toBe('false')
    expect(names(el)).toEqual(['ci_failed', 'deploy_done', 'issue_opened', 'pushed'])
    expect(q(group(el, 'used'), 'list-group-toggle').getAttribute('aria-expanded')).toBe('true')
    toggle.click()
    await flush()
    expect(names(el)).toHaveLength(5)
  })

  it('goes to the search on /, into the rows on ↓, and opens a new event on C', async () => {
    serve(list())
    const el = await mount(EventsView)
    keydown(document.body, '/')
    await flush()
    const search = q(el, 'list-search')
    expect(document.activeElement).toBe(search)
    keydown(search, 'ArrowDown')
    expect(document.activeElement).toBe(qa(el, 'event-link')[0])
    keydown(document.activeElement, 'j')
    expect(document.activeElement).toBe(qa(el, 'event-link')[1])
    keydown(document.activeElement, 'Escape')
    expect(document.activeElement).toBe(document.body)
    keydown(document.body, 'c')
    await flush()
    expect(document.activeElement).toBe(q(document.body, 'event-name-input'))
  })

  it('creates an event and opens it; a name taken is said under the field', async () => {
    const seen = serve(list({
      [`POST ${API}/events`]: [[{ error: { message: 'An event named deploy_done already exists.' } }, 409], [{ event: { id: 'ev9', name: 'deploy_done' } }, 201]],
    }))
    const el = await mount(EventsView)
    q(el, 'event-new').click()
    await flush()
    const name = q(document.body, 'event-name-input')
    type(name, 'Deploy Done')
    type(q(document.body, 'event-guidelines-new'), '  The SHA  ')
    keydown(q(document.body, 'event-guidelines-new'), 'Enter', { metaKey: true })
    await flush()
    expect(bodyOf(seen, 'POST')).toEqual({ name: 'deploy_done', payloadGuidelines: 'The SHA' })
    expect(errorFor(name).textContent.trim()).toBe('An event named deploy_done already exists.')
    expect(document.activeElement).toBe(name)
    expect(name.value).toBe('deploy_done')

    q(document.body, 'event-submit').click()
    await flush()
    expect(toastMessages()).toEqual(['Created deploy_done'])
    expect(push).toHaveBeenCalledWith('/events/ev9')
  })

  it('says why a name is refused, under the field, and keeps the cursor there', async () => {
    const seen = serve(list())
    const el = await mount(EventsView)
    q(el, 'event-new').click()
    await flush()
    const name = q(document.body, 'event-name-input')
    q(document.body, 'event-submit').click()
    await flush()
    expect(errorFor(name).textContent.trim()).toBe('Give the event a name.')
    expect(name.getAttribute('aria-invalid')).toBe('true')
    expect(document.activeElement).toBe(name)

    type(name, '1 Deploy')
    await flush()
    expect(name.value).toBe('1_deploy')
    expect(errorFor(name)).toBeNull()
    keydown(name, 'Enter')
    q(document.body, 'event-submit').click()
    await flush()
    expect(errorFor(name).textContent.trim()).toBe('Start with a letter; then only letters, digits and underscores.')
    expect(calls(seen).some((c) => c.startsWith('POST'))).toBe(false)
    // Esc closes it.
    keydown(name, 'Escape')
    await flush()
    expect(q(el, 'event-new')).not.toBeNull()
  })

  it('sends one create at a time', async () => {
    let answer
    const seen = serve(list())
    const plain = globalThis.fetch
    vi.stubGlobal('fetch', vi.fn((url, init = {}) => {
      if (init.method === 'POST') { seen.push({ url, init }); return new Promise((r) => { answer = r }) }
      return plain(url, init)
    }))
    const el = await mount(EventsView)
    q(el, 'event-new').click()
    await flush()
    type(q(document.body, 'event-name-input'), 'deploy')
    q(document.body, 'event-submit').click()
    await flush()
    expect(q(document.body, 'event-submit').textContent.trim()).toBe('Creating…')
    keydown(q(document.body, 'event-guidelines-new'), 'Enter', { ctrlKey: true })
    await flush()
    expect(calls(seen).filter((c) => c.startsWith('POST'))).toHaveLength(1)
    answer(new Response(JSON.stringify({ event: { id: 'ev9', name: 'deploy' } }), { status: 201 }))
    await flush()
    expect(push).toHaveBeenCalledWith('/events/ev9')
  })

  it('cancels a new event, and opens it empty again', async () => {
    serve(list())
    const el = await mount(EventsView)
    q(el, 'event-new').click()
    await flush()
    type(q(document.body, 'event-name-input'), 'half')
    q(document.body, 'event-cancel').click()
    await flush()
    q(el, 'event-new').click()
    await flush()
    expect(q(document.body, 'event-name-input').value).toBe('')
  })

  it('deletes an event once confirmed, saying what goes with it, and shows a refused delete', async () => {
    serve(list({ [`DELETE ${API}/events/ev2`]: [[{ error: { message: 'busy' } }, 500], [undefined, 204]] }))
    const el = await mount(EventsView)
    const del = (n) => qa(el, 'event-row-delete').find((b) => b.getAttribute('aria-label') === `Delete event ${n}`)
    del('issue_opened').click()
    await flush()
    expect(document.body.textContent).toContain('Delete the event issue_opened? Its 2 triggers go with it. It is taken out of 1 workflow.')
    modalButton('Cancel').click()
    await flush()
    del('ci_failed').click()
    await flush()
    expect(document.body.textContent).toContain('Delete the event ci_failed? Its trigger goes with it.')
    modalButton('Cancel').click()
    await flush()
    del('docs_done').click()
    await flush()
    expect(document.body.textContent).toContain('Delete the event docs_done?')
    modalButton('Cancel').click()
    await flush()

    del('deploy_done').click()
    await flush()
    expect(document.body.textContent).toContain('Delete the event deploy_done? It is taken out of 2 workflows.')
    modalButton('Delete').click()
    await flush()
    expect(toastMessages()).toEqual(['Failed to delete event'])
    expect(names(el)).toContain('deploy_done')
    del('deploy_done').click()
    await flush()
    modalButton('Delete').click()
    await flush()
    expect(names(el)).not.toContain('deploy_done')
    expect(toastMessages()).toContain('Deleted deploy_done')
  })

  it('shows a failed read with Try again, then a failed quiet reload as a toast', async () => {
    const seen = serve(list({ [`GET ${API}/events`]: [[null, 500], [{ events: listed }, 200], [null, 500]] }))
    const el = await mount(EventsView)
    expect(q(el, 'events-failed').textContent).toContain('Failed to fetch events')
    expect(toastMessages()).toEqual([])
    q(el, 'events-retry').click()
    await flush()
    expect(names(el)).toHaveLength(5)
    // A list on screen stays when a reload fails.
    notifyWebMCPChange()
    await flush()
    expect(toastMessages()).toEqual(['Failed to fetch events'])
    expect(names(el)).toHaveLength(5)
    expect(calls(seen).filter((c) => c === `GET ${API}/events`)).toHaveLength(3)
  })

  it('keeps a failed read on screen when a quiet reload fails too', async () => {
    serve(list({ [`GET ${API}/events`]: [[null, 500]] }))
    const el = await mount(EventsView)
    notifyWebMCPChange()
    await flush()
    expect(q(el, 'events-failed')).not.toBeNull()
    expect(toastMessages()).toEqual([])
  })
})

describe('EventTriggerForm', () => {
  async function form(props = {}) {
    const onSubmit = vi.fn()
    const onCancel = vi.fn()
    const el = await mount(EventTriggerForm, { workspaces, events, onSubmit, onCancel, ...props })
    return { el, onSubmit, onCancel }
  }

  it('starts at the workspace, and says what is missing under each field', async () => {
    const { el, onSubmit } = await form()
    expect(document.activeElement).toBe(q(el, 'trigger-target'))
    q(el, 'trigger-submit').click()
    await flush()
    expect(errorFor(q(el, 'trigger-target')).textContent.trim()).toBe('Pick the workspace that gets it.')
    expect(errorFor(q(el, 'trigger-title')).textContent.trim()).toBe('Give the task a title.')
    expect(document.activeElement).toBe(q(el, 'trigger-target'))
    await pickTarget(el, 'w:w2')
    expect(errorFor(q(el, 'trigger-target'))).toBeNull()
    q(el, 'trigger-submit').click()
    await flush()
    expect(document.activeElement).toBe(q(el, 'trigger-title'))
    type(q(el, 'trigger-title'), 'x')
    await flush()
    expect(errorFor(q(el, 'trigger-title'))).toBeNull()
    expect(onSubmit).not.toHaveBeenCalled()
  })

  it('inserts the variables at the cursor, and offers the payload until it is used', async () => {
    const { el } = await form()
    const body = q(el, 'trigger-body')
    expect(q(el, 'insert-payload').textContent.trim()).toBe('Event payload')
    expect(q(el, 'trigger-payload-hint')).not.toBeNull()
    type(body, 'Fix this now')
    body.setSelectionRange(8, 8)
    q(el, 'insert-faq').click()
    await flush()
    expect(body.value).toBe('Fix this {{EVENT_FAQ}} now')
    expect(document.activeElement).toBe(body)
    expect(body.selectionStart).toBe('Fix this {{EVENT_FAQ}}'.length)
    q(el, 'trigger-payload-insert').click()
    await flush()
    expect(body.value).toBe('Fix this {{EVENT_FAQ}} {{EVENT_PAYLOAD}} now')
    expect(q(el, 'trigger-payload-hint')).toBeNull()
  })

  it('inserts the event subject into the title at the cursor', async () => {
    const { el } = await form()
    const title = q(el, 'trigger-title')
    q(el, 'trigger-submit').click()
    await flush()
    expect(errorFor(title)).not.toBeNull()
    q(el, 'insert-subject').click()
    await flush()
    expect(title.value).toBe('{{EVENT_SUBJECT}}')
    expect(errorFor(title)).toBeNull()
    type(title, 'Fix  now')
    title.setSelectionRange(4, 4)
    q(el, 'insert-subject').click()
    await flush()
    expect(title.value).toBe('Fix {{EVENT_SUBJECT}} now')
    expect(document.activeElement).toBe(title)
    expect(title.selectionStart).toBe('Fix {{EVENT_SUBJECT}}'.length)
  })

  it('warns of YOLO, and never sends it for a human', async () => {
    const { el, onSubmit } = await form()
    await pickTarget(el, 'w:w1')
    type(q(el, 'trigger-title'), '  Triage it  ')
    expect(q(el, 'trigger-yolo-warning')).toBeNull()
    const on = q(el, 'trigger-yolo-on').querySelector('input')
    on.checked = true
    on.dispatchEvent(new Event('change'))
    await flush()
    expect(q(el, 'trigger-yolo-warning')).not.toBeNull()
    expect(el.textContent).toContain("The workspace's agent picks the task up")
    const emit = q(el, 'trigger-emit')
    emit.value = 'ev2'
    emit.dispatchEvent(new Event('change'))
    keydown(q(el, 'trigger-title'), 'Enter', { metaKey: true })
    await flush()
    expect(onSubmit).toHaveBeenLastCalledWith({
      workspaceId: 'w1', title: 'Triage it', body: '', assignee: 'agent', allowAllCommands: true, cronSchedule: '', emitEventId: 'ev2',
    })
    const human = q(el, 'trigger-assignee-human').querySelector('input')
    human.checked = true
    human.dispatchEvent(new Event('change'))
    await flush()
    expect(q(el, 'trigger-yolo-on')).toBeNull()
    expect(q(el, 'trigger-yolo-warning')).toBeNull()
    expect(el.textContent).toContain('The task waits for you.')
    q(el, 'trigger-submit').click()
    await flush()
    expect(onSubmit.mock.lastCall[0]).toMatchObject({ assignee: 'human', allowAllCommands: false })
  })

  it('edits a trigger: starts at its title, keeps its schedule, cancels on Esc', async () => {
    const { el, onSubmit, onCancel } = await form({ trigger: trigger({ cronSchedule: '0 9 * * *', emitEventId: 'ev2' }), events: [] })
    expect(document.activeElement).toBe(q(el, 'trigger-title'))
    expect(q(el, 'trigger-emit')).toBeNull()
    expect(q(el, 'trigger-payload-hint')).toBeNull()
    expect(q(el, 'trigger-submit').textContent.trim()).toBe('Save trigger')
    keydown(q(el, 'trigger-title'), 'x')
    q(el, 'trigger-submit').click()
    await flush()
    expect(onSubmit.mock.lastCall[0]).toMatchObject({ cronSchedule: '0 9 * * *', emitEventId: 'ev2', body: 'Look: {{EVENT_PAYLOAD}}' })
    keydown(q(el, 'trigger-title'), 'Escape')
    expect(onCancel).toHaveBeenCalledTimes(1)
    q(el, 'trigger-cancel').click()
    expect(onCancel).toHaveBeenCalledTimes(2)
  })

  it('reads a stored trigger with no body or assignee', async () => {
    const { el } = await form({ trigger: { id: 't9', workspaceId: 'w1', title: 'T' } })
    expect(q(el, 'trigger-body').value).toBe('')
    expect(q(el, 'trigger-assignee-agent').querySelector('input').checked).toBe(true)
  })

  it('sends nothing while busy', async () => {
    const { el, onSubmit } = await form({ trigger: trigger(), busy: true })
    expect(q(el, 'trigger-submit').textContent.trim()).toBe('Saving…')
    keydown(q(el, 'trigger-title'), 'Enter', { ctrlKey: true })
    await flush()
    expect(onSubmit).not.toHaveBeenCalled()
    const { el: el2 } = await form({ busy: true })
    expect(q(el2, 'trigger-submit').textContent.trim()).toBe('Creating…')
  })
})

describe('EventDetailView', () => {
  const E = `${API}/events/ev1`
  const page = (over = {}) => ({
    [`GET ${API}/workspaces`]: [[{ workspaces }, 200]],
    [`GET ${E}`]: [[{ event: events[0] }, 200]],
    [`GET ${E}/triggers`]: [[{ eventTriggers: [trigger(), trigger({ id: 't2', workspaceId: 'gone', assignee: 'human', title: 'Note it', body: '', allowAllCommands: true, emitEventId: 'evX' })] }, 200]],
    [`GET ${E}/tasks`]: [[{ tasks: [task(), task({ id: 'k2', status: 'weird', workspaceId: 'w2' })] }, 200]],
    [`GET ${API}/events`]: [[{ events }, 200]],
    ...over,
  })

  beforeEach(() => {
    route.params = { id: 'ev1' }
  })

  it('shows the guidelines, the triggers and the tasks', async () => {
    serve(page({ [`GET ${E}/triggers`]: [[{ eventTriggers: [trigger({ allowAllCommands: true, emitEventId: 'ev2', cronSchedule: '0 9 * * *' }), trigger({ id: 't3', title: 'Again', emitEventId: 'ev1', createdAt: '2026-11-19T10:00:00Z' }), trigger({ id: 't2', workspaceId: 'gone', assignee: 'human', allowAllCommands: true, emitEventId: 'evX' })] }, 200]] }))
    const el = await mount(EventDetailView)
    expect(q(el, 'event-name').textContent).toBe('issue_opened')
    expect(q(el, 'event-guidelines-text').textContent).toBe('The issue')
    expect(qa(el, 'trigger-row')).toHaveLength(0)
    // Edit and Delete sit side by side in the header.
    expect(q(el, 'event-guidelines-edit').nextElementSibling).toBe(q(el, 'event-delete'))
    await showTab(el, 'event-tab-triggers')
    expect(q(el, 'event-guidelines')).toBeNull()
    // A group per place the work is made, each trigger in fixed slots.
    expect(q(el, 'triggers').textContent).toContain('Each one creates a task in a workspace when this event fires.')
    expect(qa(el, 'list-group-name').map((n) => n.textContent)).toEqual(['backend', 'A workspace you can no longer see'])
    // A long name is cut short, whole in its tooltip.
    expect(q(el, 'list-group-name').title).toBe('backend')
    const rows = qa(el, 'trigger-row')
    expect(q(rows[0], 'trigger-who').dataset.who).toBe('agent')
    expect(q(rows[0], 'trigger-yolo')).not.toBeNull()
    // Its schedule is left out: the server ignores it when the event fires.
    expect(q(rows[0], 'trigger-cron')).toBeNull()
    expect(q(rows[0], 'trigger-fires').textContent).toBe('deploy_done')
    // A trigger may fire this event again: it is named, not taken for deleted.
    expect(q(rows[1], 'trigger-fires').textContent).toBe('issue_opened')
    expect(q(rows[2], 'trigger-who').dataset.who).toBe('human')
    expect(q(rows[2], 'trigger-yolo')).toBeNull()
    expect(q(rows[2], 'trigger-fires').textContent).toBe('Deleted event')
    expect(q(el, 'runs')).toBeNull()
    await showTab(el, 'event-tab-runs')
    // By status, as the issue list: Done starts folded, with its count, and a
    // status this build does not know comes last, under its own name.
    expect(qa(el, 'list-group-name').map((n) => n.textContent)).toEqual(['Done', 'weird'])
    expect(q(q(el, 'runs-group-completed'), 'list-group-count').textContent).toBe('1')
    expect(q(el, 'runs-group-completed').querySelectorAll('[data-test="run-row"]')).toHaveLength(0)
    const [odd] = qa(el, 'run-row')
    expect(q(odd, 'run-title').textContent).toBe('Triage it')
    expect(q(odd, 'run-place').textContent).toBe('notes')
    expect(q(odd, 'run-folded').textContent).toBe('notes')
    expect(q(odd, 'status-icon').getAttribute('aria-label')).toBe('weird')
    q(q(el, 'runs-group-completed'), 'list-group-toggle').click()
    await flush()
    const done = q(el, 'runs-group-completed').querySelector('[data-test="run-row"]')
    expect(q(done, 'run-title').getAttribute('href')).toBe('/workspaces/w1/tasks/k1')
    expect(q(done, 'run-title').hasAttribute('data-row')).toBe(true)
    expect(q(done, 'run-place').textContent).toBe('backend')
    expect(q(done, 'run-time').textContent).toMatch(/^\d+d ago$/)
    expect(q(done, 'run-time').title).toMatch(/2026/)
    expect(q(done, 'status-icon').getAttribute('aria-label')).toBe('Done')
  })

  it('edits the guidelines in place: Esc cancels, Cmd+Enter saves, a refusal keeps the form', async () => {
    const seen = serve(page({ [`PATCH ${E}`]: [[null, 500], [{ event: { ...events[0], payloadGuidelines: 'New' } }, 200]] }))
    const el = await mount(EventDetailView)
    q(el, 'event-guidelines-edit').click()
    await flush()
    const input = q(el, 'event-guidelines-input')
    expect(document.activeElement).toBe(input)
    expect(input.value).toBe('The issue')
    keydown(input, 'Escape')
    await flush()
    expect(q(el, 'event-guidelines-input')).toBeNull()
    q(el, 'event-guidelines-edit').click()
    await flush()
    ;[...el.querySelectorAll('form button')].find((b) => b.textContent.trim() === 'Cancel').click()
    await flush()
    expect(q(el, 'event-guidelines-input')).toBeNull()

    q(el, 'event-guidelines-edit').click()
    await flush()
    type(q(el, 'event-guidelines-input'), ' New ')
    keydown(q(el, 'event-guidelines-input'), 'n')
    q(el, 'event-guidelines-save').click()
    await flush()
    expect(toastMessages()).toEqual(['Failed to update event'])
    expect(q(el, 'event-guidelines-input')).not.toBeNull()
    keydown(q(el, 'event-guidelines-input'), 'Enter', { metaKey: true })
    await flush()
    expect(bodyOf(seen, 'PATCH')).toEqual({ payloadGuidelines: 'New' })
    expect(q(el, 'event-guidelines-text').textContent).toBe('New')
    expect(toastMessages()).toContain('Payload guidelines saved')

    // The pencil opens the form from another tab, and a second press keeps
    // what is typed.
    await showTab(el, 'event-tab-runs')
    q(el, 'event-guidelines-edit').click()
    await flush()
    expect(q(el, 'event-tab-configure').querySelector('input').checked).toBe(true)
    type(q(el, 'event-guidelines-input'), 'Half typed')
    q(el, 'event-guidelines-edit').click()
    await flush()
    expect(q(el, 'event-guidelines-input').value).toBe('Half typed')
  })

  it('offers guidelines when there are none, and saves once at a time', async () => {
    let answer
    serve(page({ [`GET ${E}`]: [[{ event: { id: 'ev1', name: 'issue_opened' } }, 200]] }))
    const plain = globalThis.fetch
    const patches = vi.fn(() => new Promise((r) => { answer = r }))
    vi.stubGlobal('fetch', vi.fn((url, init = {}) => (init.method === 'PATCH' ? patches() : plain(url, init))))
    const el = await mount(EventDetailView)
    expect(q(el, 'event-guidelines-empty')).not.toBeNull()
    q(el, 'event-guidelines-empty').querySelector('button').click()
    await flush()
    expect(q(el, 'event-guidelines-input').value).toBe('')
    q(el, 'event-guidelines-save').click()
    keydown(q(el, 'event-guidelines-input'), 'Enter', { metaKey: true })
    await flush()
    expect(patches).toHaveBeenCalledTimes(1)
    answer(new Response(JSON.stringify({ event: events[0] }), { status: 200 }))
    await flush()
  })

  it('adds a trigger from the empty list, and shows a refused one', async () => {
    const seen = serve(page({
      [`GET ${E}/triggers`]: [[{}, 200]],
      [`GET ${E}/tasks`]: [[{}, 200]],
      [`GET ${API}/events`]: [[{}, 200]],
      [`POST ${E}/triggers`]: [[null, 500], [{ eventTrigger: trigger({ id: 't9', title: 'New one' }) }, 201]],
    }))
    const el = await mount(EventDetailView)
    await showTab(el, 'event-tab-triggers')
    q(el, 'triggers-empty-add').click()
    await flush()
    // A dialog over the list.
    expect(q(el, 'trigger-form').getAttribute('role')).toBe('dialog')
    expect(q(el, 'trigger-form').textContent).toContain('New trigger')
    // A fork is never offered: a merge deletes it, and its triggers with it.
    q(el, 'trigger-target').click()
    await flush()
    expect(qa(el, 'trigger-target-option').map((o) => o.dataset.value)).toEqual(['w:w1', 'w:w2'])
    q(el, 'trigger-target').click()
    await flush()
    await pickTarget(el, 'w:w1')
    type(q(el, 'trigger-title'), 'New one')
    q(el, 'trigger-submit').click()
    await flush()
    expect(toastMessages()).toEqual(['Failed to create event trigger'])
    q(el, 'trigger-submit').click()
    await flush()
    expect(bodyOf(seen, 'POST')).toMatchObject({ workspaceId: 'w1', title: 'New one' })
    expect(q(el, 'trigger-form')).toBeNull()
    expect(qa(el, 'trigger-row').map((r) => r.textContent)).toEqual([expect.stringContaining('New one')])
    q(el, 'trigger-add').click()
    await flush()
    q(el, 'trigger-cancel').click()
    await flush()
    expect(q(el, 'trigger-form')).toBeNull()
    await showTab(el, 'event-tab-runs')
    // With a trigger now, the empty list only says what will be here.
    expect(q(el, 'runs-empty').textContent).toContain('No runs yet')
    expect(q(el, 'runs-add-trigger')).toBeNull()
    expect(q(el, 'runs').querySelector('input')).toBeNull()
  })

  it('offers the first trigger from an empty Runs tab', async () => {
    serve(page({ [`GET ${E}/triggers`]: [[{ eventTriggers: [] }, 200]], [`GET ${E}/tasks`]: [[{ tasks: [] }, 200]] }))
    const el = await mount(EventDetailView)
    await showTab(el, 'event-tab-runs')
    q(el, 'runs-add-trigger').click()
    await flush()
    expect(q(el, 'event-tab-triggers').querySelector('input').checked).toBe(true)
    expect(q(el, 'trigger-form').textContent).toContain('New trigger')
  })

  it('shows each tab loading while its list is on the way', async () => {
    serve(page())
    const plain = globalThis.fetch
    vi.stubGlobal('fetch', vi.fn((url, init = {}) => (/\/(triggers|tasks)$/.test(url) ? new Promise(() => {}) : plain(url, init))))
    const el = await mount(EventDetailView)
    await showTab(el, 'event-tab-triggers')
    expect(q(el, 'triggers').textContent).toContain('Loading…')
    expect(q(el, 'triggers').querySelector('input')).toBeNull()
    await showTab(el, 'event-tab-runs')
    expect(q(el, 'runs').textContent).toContain('Loading…')
    expect(q(el, 'runs').querySelector('input')).toBeNull()
  })

  it('edits a trigger in a dialog, the list staying as it is', async () => {
    const seen = serve(page({ [`PATCH ${E}/triggers/t2`]: [[{ eventTrigger: trigger({ id: 't2', title: 'Renamed' }) }, 200]] }))
    const el = await mount(EventDetailView)
    await showTab(el, 'event-tab-triggers')
    q(el, 'trigger-add').click()
    await flush()
    qa(el, 'trigger-title')[1].click()
    await flush()
    // One form at a time, the new one closed; every row still shown.
    expect(qa(el, 'trigger-form')).toHaveLength(1)
    expect(q(el, 'trigger-form').textContent).toContain('Edit trigger')
    expect(q(el, 'trigger-form').querySelector('[data-test="trigger-title"]').value).toBe('Note it')
    expect(qa(el, 'trigger-row').some((r) => q(r, 'trigger-form'))).toBe(false)
    const field = () => q(el, 'trigger-form').querySelector('[data-test="trigger-title"]')
    type(field(), 'Renamed')
    q(el, 'trigger-submit').click()
    await flush()
    expect(calls(seen)).toContain(`PATCH ${E}/triggers/t2`)
    // Saved into backend, it moves to that group.
    expect(qa(el, 'list-group-name').map((n) => n.textContent)).toEqual(['backend'])
    expect(qa(el, 'trigger-row')[1].textContent).toContain('Renamed')
    expect(toastMessages()).toContain('Trigger saved')
    qa(el, 'trigger-title')[0].click()
    await flush()
    q(el, 'trigger-add').click()
    await flush()
    expect(qa(el, 'trigger-form')).toHaveLength(1)
    expect(q(el, 'trigger-form').textContent).toContain('New trigger')
    // Esc closes it, as every dialog.
    keydown(field(), 'Escape')
    await flush()
    expect(q(el, 'trigger-form')).toBeNull()
  })

  it('deletes a trigger and the event once confirmed', async () => {
    serve(page({
      [`DELETE ${E}/triggers/t1`]: [[null, 500], [undefined, 204]],
      [`DELETE ${E}`]: [[null, 500], [undefined, 204]],
    }))
    const el = await mount(EventDetailView)
    await showTab(el, 'event-tab-triggers')
    q(el, 'trigger-delete').click()
    await flush()
    // It says what the delete stops.
    expect(document.body.textContent).toContain('Delete the trigger “Triage it”? Firing issue_opened no longer makes a task in backend.')
    modalButton('Delete').click()
    await flush()
    expect(toastMessages()).toEqual(['Failed to delete event trigger'])
    expect(qa(el, 'trigger-row')).toHaveLength(2)
    q(el, 'trigger-delete').click()
    await flush()
    modalButton('Cancel').click()
    await flush()
    q(el, 'trigger-delete').click()
    await flush()
    modalButton('Delete').click()
    await flush()
    expect(qa(el, 'trigger-row')).toHaveLength(1)
    expect(toastMessages()).toContain('Trigger deleted')

    q(el, 'event-delete').click()
    await flush()
    modalButton('Cancel').click()
    await flush()
    q(el, 'event-delete').click()
    await flush()
    modalButton('Delete').click()
    await flush()
    expect(toastMessages()).toContain('Failed to delete event')
    expect(push).not.toHaveBeenCalled()
    q(el, 'event-delete').click()
    await flush()
    modalButton('Delete').click()
    await flush()
    expect(push).toHaveBeenCalledWith('/events')
  })

  it('lists every task, using the workspaces already loaded, and searches them', async () => {
    const tasks = Array.from({ length: 12 }, (_, i) => task({ id: `k${i}`, title: `Run ${i}`, status: i % 2 ? 'ongoing' : 'blocked', workspaceId: i < 6 ? 'w1' : 'w2' }))
    const seen = serve(page({ [`GET ${E}/tasks`]: [[{ tasks }, 200]] }))
    const pinia = createPinia()
    useWorkspaceStore(pinia).workspaces = workspaces
    const el = await mount(EventDetailView, {}, pinia)
    expect(calls(seen)).not.toContain(`GET ${API}/workspaces`)
    await showTab(el, 'event-tab-runs')
    expect(qa(el, 'run-row')).toHaveLength(12)
    expect(qa(el, 'list-group-name').map((n) => n.textContent)).toEqual(['Ongoing', 'Blocked'])
    // `/` finds the search, even from the tab just picked; it matches a title,
    // a workspace or a status, and says when nothing does.
    const tab = q(el, 'event-tab-runs').querySelector('input')
    tab.focus()
    keydown(tab, '/')
    await flush()
    const search = q(el, 'runs').querySelector('input[type="search"]')
    expect(document.activeElement).toBe(search)
    type(search, 'notes')
    await flush()
    expect(qa(el, 'run-row')).toHaveLength(6)
    type(search, 'BLOCKED')
    await flush()
    expect(qa(el, 'list-group-name').map((n) => n.textContent)).toEqual(['Blocked'])
    type(search, 'Run 11')
    await flush()
    expect(qa(el, 'run-row').map((r) => q(r, 'run-title').textContent)).toEqual(['Run 11'])
    // ↓ from the search walks into the rows.
    keydown(search, 'ArrowDown')
    expect(document.activeElement).toBe(q(qa(el, 'run-row')[0], 'run-title'))
    // Esc there leaves the row.
    keydown(document.activeElement, 'Escape')
    expect(document.activeElement).not.toBe(q(qa(el, 'run-row')[0], 'run-title'))
    type(search, 'nothing like it')
    await flush()
    expect(q(el, 'runs-no-match').textContent).toBe('No run matches “nothing like it”.')
  })

  it('shows failed reads, and reloads quietly on a WebMCP change', async () => {
    const seen = serve(page({
      [`GET ${E}`]: [[null, 500], [{ event: events[0] }, 200]],
      [`GET ${E}/triggers`]: [[null, 500], [{ eventTriggers: [trigger()] }, 200]],
      [`GET ${E}/tasks`]: [[null, 500], [{ tasks: [] }, 200]],
      [`GET ${API}/events`]: [[null, 500], [{ events }, 200]],
    }))
    const el = await mount(EventDetailView)
    expect(toastMessages()).toEqual(['Failed to fetch event'])
    // The Triggers and Runs tabs say their own read failed, in place of a toast.
    await showTab(el, 'event-tab-triggers')
    expect(q(el, 'triggers-failed').textContent).toContain('Failed to fetch event triggers')
    expect(q(el, 'event-delete')).toBeNull()
    notifyWebMCPChange()
    await flush()
    expect(q(el, 'event-name').textContent).toBe('issue_opened')
    expect(qa(el, 'trigger-row')).toHaveLength(1)
    expect(calls(seen).filter((c) => c === `GET ${API}/workspaces`)).toHaveLength(1)
  })

  it('says the triggers did not load, with Try again; a quiet reload that fails keeps the list', async () => {
    serve(page({ [`GET ${E}/triggers`]: [[null, 500], [null, 500], [{ eventTriggers: [trigger()] }, 200], [null, 500]] }))
    const el = await mount(EventDetailView)
    await showTab(el, 'event-tab-triggers')
    expect(q(el, 'triggers-failed').textContent).toContain("The triggers didn't load")
    notifyWebMCPChange()
    await flush()
    expect(q(el, 'triggers-failed')).not.toBeNull()
    expect(toastMessages()).not.toContain('Failed to fetch event triggers')
    q(el, 'triggers-retry').click()
    await flush()
    expect(q(el, 'triggers-failed')).toBeNull()
    expect(qa(el, 'trigger-row')).toHaveLength(1)
    notifyWebMCPChange()
    await flush()
    expect(qa(el, 'trigger-row')).toHaveLength(1)
    expect(toastMessages()).toContain('Failed to fetch event triggers')
  })

  it('searches the triggers, adds one with C, and names the event a delete stops even before it loads', async () => {
    serve(page({ [`GET ${E}`]: [[null, 500]], [`GET ${API}/events`]: [[null, 500]] }))
    const el = await mount(EventDetailView)
    await showTab(el, 'event-tab-triggers')
    // The events unread, what a trigger fires is not taken for deleted.
    expect(qa(el, 'trigger-fires').map((f) => f.textContent)).toEqual(['', '…'])
    const tab = q(el, 'event-tab-triggers').querySelector('input')
    tab.focus()
    keydown(tab, '/')
    await flush()
    const search = q(el, 'triggers').querySelector('input[type="search"]')
    expect(document.activeElement).toBe(search)
    type(search, 'human')
    await flush()
    expect(qa(el, 'trigger-row').map((r) => q(r, 'trigger-title').textContent)).toEqual(['Note it'])
    search.blur()
    keydown(document.body, 'c')
    await flush()
    expect(q(el, 'trigger-form').textContent).toContain('New trigger')
    q(el, 'trigger-cancel').click()
    await flush()
    // In an open dialog, C and / are the dialog's: an edit is never swapped
    // for a blank form, nor focus sent to the search behind it.
    q(el, 'trigger-title').click()
    await flush()
    const human = q(el, 'trigger-assignee-human').querySelector('input')
    human.focus()
    keydown(human, 'c')
    keydown(human, '/')
    await flush()
    expect(q(el, 'trigger-form').textContent).toContain('Edit trigger')
    expect(document.activeElement).toBe(human)
    q(el, 'trigger-cancel').click()
    await flush()
    q(el, 'trigger-delete').click()
    await flush()
    expect(document.body.textContent).toContain('Delete the trigger “Note it”? Firing this event no longer makes a task.')
  })

  it('says the runs did not load, with Try again; a quiet reload that fails keeps the list', async () => {
    serve(page({ [`GET ${E}/tasks`]: [[null, 500], [null, 500], [{ tasks: [task()] }, 200], [null, 500]] }))
    const el = await mount(EventDetailView)
    await showTab(el, 'event-tab-runs')
    expect(q(el, 'runs-failed').textContent).toContain("The runs didn't load")
    expect(q(el, 'runs-failed').textContent).toContain('Failed to fetch event tasks')
    // A quiet reload that fails again keeps saying so, without a toast.
    notifyWebMCPChange()
    await flush()
    expect(q(el, 'runs-failed')).not.toBeNull()
    expect(toastMessages()).not.toContain('Failed to fetch event tasks')
    q(el, 'runs-retry').click()
    await flush()
    expect(q(el, 'runs-failed')).toBeNull()
    expect(q(el, 'runs-group-completed')).not.toBeNull()
    // Once the list is on screen, a failed quiet reload keeps it, and toasts.
    notifyWebMCPChange()
    await flush()
    expect(q(el, 'runs-group-completed')).not.toBeNull()
    expect(toastMessages()).toContain('Failed to fetch event tasks')
  })
})
