// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * An event's trigger into an add-on's target (addOnFixture.js: a board, which
 * gets a card): the one picker that offers workspaces and targets, the
 * form's target mode, and the event page's target triggers and what they made.
 */

import { describe, it, expect, vi, afterEach, beforeEach } from 'vitest'
import { createApp, h, nextTick, ref } from 'vue'
import { createPinia } from 'pinia'

const route = { path: '/events/ev1', params: { id: 'ev1' }, query: {} }
vi.mock('vue-router', () => ({
  useRouter: () => ({ push: vi.fn(), replace: vi.fn() }),
  useRoute: () => route,
}))
vi.mock('../addons/index.js', async () => ({ default: [(await import('./addOnFixture.js')).boards] }))

import { useToasts } from '../src/composables/useToasts'
import { createEventTrigger, updateEventTrigger } from '../src/api'
import { board, boardGroups } from './addOnFixture.js'
import TriggerTargetPicker from '../src/components/TriggerTargetPicker.vue'
import EventTriggerForm from '../src/components/EventTriggerForm.vue'
import EventDetailView from '../src/views/EventDetailView.vue'

const API = '/api/v1'
const workspaces = [{ id: 'w1', name: 'backend' }, { id: 'w2', name: 'notes' }]
const sources = [{ ...board, groups: boardGroups }]
const USER = { [`GET ${API}/auth/user`]: [[{ id: 'u1', addons: ['boards'] }, 200]] }

function serve(replies) {
  const seen = []
  vi.stubGlobal('fetch', vi.fn((url, init = {}) => {
    seen.push({ url, init })
    const key = `${init.method || 'GET'} ${url}`
    const queue = replies[key] ?? USER[key]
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

async function mount(component, props = {}) {
  const el = document.createElement('div')
  document.body.append(el)
  const app = createApp({ render: () => h(component, props) })
  app.use(createPinia())
  app.component('RouterLink', RouterLink)
  app.mount(el)
  apps.push(app)
  await flush()
  return el
}

const q = (el, test) => el.querySelector(`[data-test="${test}"]`)
const qa = (el, test) => [...el.querySelectorAll(`[data-test="${test}"]`)]
const keydown = (target, key, mods = {}) => target.dispatchEvent(new KeyboardEvent('keydown', { key, bubbles: true, cancelable: true, ...mods }))
const values = (el) => qa(el, 'trigger-target-option').map((o) => o.dataset.value)
const activeValue = (el) => qa(el, 'trigger-target-option').find((o) => o.dataset.active === 'true')?.dataset.value
const showTab = async (el, test) => { q(el, test).querySelector('input').click(); await flush() }
function type(input, value) {
  input.value = value
  input.dispatchEvent(new Event('input'))
  input.dispatchEvent(new Event('change'))
}

beforeEach(() => serve({}))
afterEach(() => {
  apps.splice(0).forEach((app) => app.unmount())
  document.body.innerHTML = ''
  vi.unstubAllGlobals()
  useToasts().toasts.value = []
})

describe('TriggerTargetPicker', () => {
  // A picker bound to a value the test reads back.
  async function picker(props = {}, start = '') {
    const value = ref(start)
    const Host = { setup: () => () => h(TriggerTargetPicker, { modelValue: value.value, 'onUpdate:modelValue': (v) => { value.value = v }, workspaces, sources, ...props }) }
    const el = await mount(Host)
    return { el, value, button: q(el, 'trigger-target') }
  }

  it('offers workspaces, then each group\'s targets, archived ones left out', async () => {
    const { el, button, value } = await picker()
    expect(q(el, 'trigger-target-label').textContent).toBe('Select a workspace or a board…')
    expect(button.getAttribute('aria-invalid')).toBeNull()
    button.click()
    await flush()
    expect(button.getAttribute('aria-expanded')).toBe('true')
    expect(el.querySelector('[role=listbox]').getAttribute('aria-label')).toBe('Workspaces and boards')
    expect(qa(el, 'trigger-target-group').map((g) => g.firstElementChild.textContent.trim())).toEqual(['Workspaces', 'Payments', 'Growth'])
    expect(values(el)).toEqual(['w:w1', 'w:w2', 't:board:b1', 't:board:b3'])
    // Four choices: no search box.
    expect(q(el, 'trigger-target-search')).toBeNull()
    const group = qa(el, 'trigger-target-group')[1]
    expect(document.getElementById(group.getAttribute('aria-labelledby')).textContent.trim()).toBe('Payments')
    expect(q(group, 'board-icon').dataset.icon).toBe('bolt')
    qa(el, 'trigger-target-option')[2].dispatchEvent(new MouseEvent('mousemove'))
    await nextTick()
    expect(activeValue(el)).toBe('t:board:b1')
    qa(el, 'trigger-target-option')[2].click()
    await flush()
    expect(value.value).toBe('t:board:b1')
    expect(q(el, 'trigger-target-menu')).toBeNull()
    expect(document.activeElement).toBe(button)
    // The chosen target shows its icon, its name and its group.
    expect(button.textContent.trim()).toBe('CheckoutPayments')
    expect(q(button, 'board-icon').dataset.size).toBe('md')
  })

  it('shows a workspace with its glyph, and an archived target only when it is the one chosen', async () => {
    const { el, button } = await picker({}, 't:board:b2')
    expect(button.textContent).toContain('Old flow')
    button.click()
    await flush()
    expect(values(el)).toContain('t:board:b2')
    expect(el.textContent).toContain('Archived')
    expect(el.querySelector('[aria-selected="true"]').dataset.value).toBe('t:board:b2')
    expect(activeValue(el)).toBe('t:board:b2')
    button.click()
    await flush()
    expect(q(el, 'trigger-target-menu')).toBeNull()

    const ws = await picker({ invalid: true, describedBy: 'help' }, 'w:w2')
    expect(q(ws.el, 'trigger-target-label').textContent).toBe('notes')
    expect(ws.button.getAttribute('aria-invalid')).toBe('true')
    expect(ws.button.getAttribute('aria-describedby')).toBe('help')
    expect(q(ws.button, 'board-icon')).toBeNull()
  })

  it('offers only workspaces without an add-on\'s targets, and a kind with no groups read adds none', async () => {
    const { el, button } = await picker({ sources: [] })
    expect(q(el, 'trigger-target-label').textContent).toBe('Select a workspace…')
    button.click()
    await flush()
    expect(el.querySelector('[role=listbox]').getAttribute('aria-label')).toBe('Workspaces')
    expect(values(el)).toEqual(['w:w1', 'w:w2'])
    const bare = await picker({ sources: [{ ...board, groups: undefined }, { ...board, kind: 'pin', groups: [{ id: 'g', name: 'G' }] }] })
    bare.button.click()
    await flush()
    expect(values(bare.el)).toEqual(['w:w1', 'w:w2'])
  })

  it('works from the keyboard as a select does', async () => {
    const { el, button, value } = await picker()
    keydown(button, 'x')
    await flush()
    expect(q(el, 'trigger-target-menu')).toBeNull()
    expect(button.getAttribute('role')).toBe('combobox')
    expect(button.getAttribute('aria-expanded')).toBe('false')
    expect(button.getAttribute('aria-controls')).toBeNull()
    keydown(button, 'ArrowDown')
    await flush()
    expect(activeValue(el)).toBe('w:w1')
    // The row the arrows are on is the one a screen reader announces.
    const announced = () => document.getElementById(button.getAttribute('aria-activedescendant'))?.dataset.value
    expect(document.getElementById(button.getAttribute('aria-controls')).getAttribute('role')).toBe('listbox')
    expect(announced()).toBe('w:w1')
    keydown(button, 'ArrowUp')
    await flush()
    expect(activeValue(el)).toBe('t:board:b3')
    expect(announced()).toBe('t:board:b3')
    keydown(button, 'Home')
    await flush()
    expect(activeValue(el)).toBe('w:w1')
    keydown(button, 'End')
    await flush()
    expect(activeValue(el)).toBe('t:board:b3')
    // A letter lands on a name; a word typed out stays on it.
    let now = 1000
    const clock = vi.spyOn(Date, 'now').mockImplementation(() => now)
    keydown(button, 'c')
    await flush()
    expect(activeValue(el)).toBe('t:board:b1')
    now = 3000
    keydown(button, 'n')
    await flush()
    expect(activeValue(el)).toBe('w:w2')
    now = 3100
    keydown(button, 'o')
    await flush()
    expect(activeValue(el)).toBe('w:w2')
    now = 9000
    keydown(button, 'z')
    await flush()
    expect(activeValue(el)).toBe('w:w2')
    clock.mockRestore()
    keydown(button, 'Shift')
    // Ctrl Enter is the form's: it leaves the menu open.
    expect(keydown(button, 'Enter', { ctrlKey: true })).toBe(true)
    expect(q(el, 'trigger-target-menu')).not.toBeNull()
    keydown(button, 'Enter')
    await flush()
    expect(value.value).toBe('w:w2')
    expect(q(el, 'trigger-target-menu')).toBeNull()

    // Escape closes the menu and goes no further; Tab closes it without focus.
    const outer = vi.fn()
    keydown(button, 'Enter')
    await flush()
    el.addEventListener('keydown', outer)
    keydown(button, 'Escape')
    await flush()
    expect(q(el, 'trigger-target-menu')).toBeNull()
    expect(outer).not.toHaveBeenCalled()
    keydown(button, ' ')
    await flush()
    keydown(button, 'Tab')
    await flush()
    expect(q(el, 'trigger-target-menu')).toBeNull()
    keydown(button, 'Escape')
    expect(value.value).toBe('w:w2')
  })

  it('searches names and group names once the list is long, and closes on a click outside', async () => {
    const many = { id: 't3', name: 'Platform', targets: Array.from({ length: 6 }, (_, i) => ({ id: `x${i}`, name: `Infra ${i}` })) }
    const { el, button, value } = await picker({ sources: [{ ...board, groups: [...boardGroups, many] }] })
    button.click()
    await flush()
    const search = q(el, 'trigger-target-search')
    expect(document.activeElement).toBe(search)
    expect(search.getAttribute('placeholder')).toBe('Search workspaces and boards')
    type(search, 'platform')
    await flush()
    expect(values(el)).toEqual(['t:board:x0', 't:board:x1', 't:board:x2', 't:board:x3', 't:board:x4', 't:board:x5'])
    expect(activeValue(el)).toBe('t:board:x0')
    // Focus is in the search box: it names the active row, the button does not.
    expect(document.getElementById(search.getAttribute('aria-activedescendant')).dataset.value).toBe('t:board:x0')
    expect(button.getAttribute('aria-activedescendant')).toBeNull()
    // In the search box, Home and End move the caret, and letters type.
    keydown(search, 'End')
    keydown(search, 'a')
    await flush()
    expect(activeValue(el)).toBe('t:board:x0')
    type(search, 'zzz')
    await flush()
    expect(q(el, 'trigger-target-empty').textContent.trim()).toBe('No match')
    expect(search.getAttribute('aria-activedescendant')).toBeNull()
    keydown(search, 'Enter')
    await flush()
    expect(value.value).toBe('')
    document.body.dispatchEvent(new MouseEvent('mousedown', { bubbles: true }))
    await flush()
    expect(q(el, 'trigger-target-menu')).toBeNull()
    // A click inside keeps it open.
    button.click()
    await flush()
    q(el, 'trigger-target-search').dispatchEvent(new MouseEvent('mousedown', { bubbles: true }))
    await flush()
    expect(q(el, 'trigger-target-menu')).not.toBeNull()
  })

  it('floats over the page, and lets go once its button is scrolled out of sight', async () => {
    const { el, button } = await picker()
    button.click()
    await flush()
    expect(q(el, 'trigger-target-menu').style.position).toBe('fixed')
    button.getBoundingClientRect = () => ({ top: -80, bottom: -40, left: 10, right: 210, width: 200, height: 40 })
    document.dispatchEvent(new Event('scroll'))
    await flush()
    expect(q(el, 'trigger-target-menu')).toBeNull()
  })

  it('says when there is nothing to pick', async () => {
    const { el, button } = await picker({ workspaces: [], sources: [{ ...board, groups: [{ id: 't9', name: 'Empty' }] }] })
    button.click()
    await flush()
    expect(q(el, 'trigger-target-empty').textContent.trim()).toBe('No workspaces or boards yet')
    keydown(button, 'ArrowDown')
    keydown(button, 'Enter')
    await flush()
    expect(q(el, 'trigger-target-menu')).not.toBeNull()
    keydown(button, 'Escape')
    await flush()
    expect(q(el, 'trigger-target-menu')).toBeNull()
  })
})

describe('trigger API', () => {
  it('sends a target trigger with only its target, title and body', async () => {
    const seen = serve({
      [`POST ${API}/events/ev1/triggers`]: [[{ eventTrigger: {} }, 201]],
      [`PATCH ${API}/events/ev1/triggers/t1`]: [[{ eventTrigger: {} }, 200], [null, 500]],
    })
    await createEventTrigger('ev1', { targetKind: 'board', targetId: 'b1', title: 'T', body: 'B', assignee: 'human', emitEventId: 'ev2' })
    await updateEventTrigger('ev1', 't1', { workspaceId: 'w1', title: 'T', body: 'B', emitEventId: 'ev2' })
    expect(JSON.parse(seen[0].init.body)).toEqual({ targetKind: 'board', targetId: 'b1', title: 'T', body: 'B' })
    expect(JSON.parse(seen[1].init.body)).toEqual({ workspaceId: 'w1', title: 'T', body: 'B', assignee: 'agent', cronSchedule: '', allowAllCommands: false, emitEventId: 'ev2' })
    await expect(updateEventTrigger('ev1', 't1', { targetKind: 'board', targetId: 'b1', title: 'T' })).rejects.toThrow('Failed to update event trigger')
    await updateEventTrigger('ev1', 't1', { title: 'T' }).catch(() => {})
    expect(JSON.parse(seen.at(-1).init.body)).toEqual({ workspaceId: '', title: 'T', assignee: 'agent', cronSchedule: '', allowAllCommands: false })
  })
})

describe('EventTriggerForm into an add-on\'s target', () => {
  async function form(props = {}) {
    const onSubmit = vi.fn()
    const el = await mount(EventTriggerForm, { workspaces, sources, events: [{ id: 'ev2', name: 'deploy_done' }], onSubmit, onCancel: vi.fn(), ...props })
    return { el, onSubmit }
  }
  const labels = (el) => [...el.querySelectorAll('label, legend')].map((l) => l.textContent.replace(/\s+/g, ' ').trim())

  it('asks for the add-on\'s work: no assignee, YOLO or event to fire', async () => {
    const { el, onSubmit } = await form()
    expect(el.textContent).toContain('Each time this event fires, a task is created in the workspace you pick, or a card in the board.')
    expect(el.textContent).toContain('A workspace gets a task, a board a card.')
    q(el, 'trigger-submit').click()
    await flush()
    expect(el.textContent).toContain('Pick the workspace or the board that gets it.')
    expect(labels(el)).toContain('Who works on it')
    q(el, 'trigger-target').click()
    await flush()
    el.querySelector('[data-value="t:board:b3"]').click()
    await flush()
    expect(labels(el)).not.toContain('Who works on it')
    expect(q(el, 'trigger-emit')).toBeNull()
    expect(el.textContent).toContain('Card title')
    expect(el.textContent).toContain('Description')
    expect(el.textContent).toContain("A team's board: each time, a card on it.")
    q(el, 'trigger-submit').click()
    await flush()
    expect(el.textContent).toContain('Give the card a title.')
    type(q(el, 'trigger-body'), 'Nothing carried')
    expect(q(el, 'trigger-payload-hint').textContent).toContain("This card won't include what the event carried.")
    type(q(el, 'trigger-title'), ' Look at {{EVENT_SUBJECT}} ')
    q(el, 'trigger-submit').click()
    await flush()
    expect(onSubmit).toHaveBeenCalledWith({ targetKind: 'board', targetId: 'b3', title: 'Look at {{EVENT_SUBJECT}}', body: 'Nothing carried' })
  })

  it('opens a target trigger on its target, and a workspace one on its workspace', async () => {
    const { el, onSubmit } = await form({ trigger: { id: 'x', workspaceId: '', targetKind: 'board', targetId: 'b1', title: 'Fix', body: '' } })
    expect(document.activeElement).toBe(q(el, 'trigger-title'))
    expect(q(el, 'trigger-target').textContent).toContain('Checkout')
    q(el, 'trigger-submit').click()
    await flush()
    expect(onSubmit).toHaveBeenCalledWith({ targetKind: 'board', targetId: 'b1', title: 'Fix', body: '' })

    const ws = await form({ trigger: { id: 'y', workspaceId: 'w2', title: 'Run', body: '', assignee: 'human' } })
    expect(q(ws.el, 'trigger-target').textContent).toContain('notes')
    q(ws.el, 'trigger-submit').click()
    await flush()
    expect(ws.onSubmit).toHaveBeenCalledWith(expect.objectContaining({ workspaceId: 'w2', assignee: 'human' }))
  })

  // The server stores no assignee on a target's trigger: moved to a
  // workspace, it is an agent's, and the form keeps working.
  it('moves a target trigger, stored with no assignee, to a workspace', async () => {
    const { el, onSubmit } = await form({ trigger: { id: 'x', targetKind: 'board', targetId: 'b1', title: 'Fix', body: '', assignee: '' } })
    q(el, 'trigger-target').click()
    await flush()
    el.querySelector('[data-value="w:w1"]').click()
    await flush()
    expect(labels(el)).toContain('Who works on it')
    q(el, 'trigger-submit').click()
    await flush()
    expect(onSubmit).toHaveBeenCalledWith(expect.objectContaining({ workspaceId: 'w1', assignee: 'agent' }))
  })

  it('treats a kind no add-on that is on offers as no target', async () => {
    const { el } = await form({ sources: [], trigger: { id: 'x', targetKind: 'board', targetId: 'b1', title: 'Fix', body: '' } })
    expect(labels(el)).toContain('Who works on it')
    expect(el.textContent).toContain('It gets a task each time.')
  })
})

describe('EventDetailView with an add-on\'s targets', () => {
  const E = `${API}/events/ev1`
  const trigger = (over = {}) => ({ id: 'r1', eventId: 'ev1', workspaceId: '', title: 'Triage it', body: '', assignee: '', ...over })
  const card = (over = {}) => ({ id: 'c1', ref: 'PAY-7', title: 'Card declined', status: 'todo', boardName: 'Checkout', createdAt: '2026-11-23T09:00:00Z', ...over })
  const page = (over = {}) => ({
    [`GET ${API}/workspaces`]: [[{ workspaces }, 200]],
    [`GET ${E}`]: [[{ event: { id: 'ev1', name: 'card_declined', payloadGuidelines: '' } }, 200]],
    [`GET ${E}/triggers`]: [[{ eventTriggers: [
      trigger({ targetKind: 'board', targetId: 'b1' }),
      trigger({ id: 'r2', targetKind: 'board', targetId: 'b2', title: 'Old' }),
      trigger({ id: 'r3', targetKind: 'board', targetId: 'gone', title: 'Lost' }),
      trigger({ id: 'r4', workspaceId: 'w1', title: 'Task', assignee: 'agent' }),
      // A kind no add-on that is on offers: not listed.
      trigger({ id: 'r5', targetKind: 'pin', targetId: 'p1', title: 'Pinned' }),
    ] }, 200]],
    [`GET ${E}/tasks`]: [[{ tasks: [], made: { cards: [card(), card({ id: 'c2', ref: 'PAY-8', status: 'done' })], pins: [{ id: 'x' }] } }, 200]],
    [`GET ${API}/events`]: [[{ events: [] }, 200]],
    ...over,
  })

  beforeEach(() => {
    route.params = { id: 'ev1' }
  })

  it('shows each target trigger\'s target and group, and what the event made', async () => {
    serve(page())
    const el = await mount(EventDetailView)
    await showTab(el, 'event-tab-triggers')
    expect(el.textContent).toContain('Each one creates a task in a workspace, or a card in a board, when this event fires.')
    // The workspaces first, then each board with its team, drawn by the add-on.
    expect(qa(el, 'list-group-name').map((n) => n.textContent)).toEqual(['backend', 'Checkout', 'Old flow', 'A board you can no longer see'])
    expect(qa(el, 'list-group-hint').map((n) => n.textContent)).toEqual(['Payments', 'Payments · archived, so its triggers are paused'])
    const rows = qa(el, 'trigger-row')
    expect(rows).toHaveLength(4)
    expect(q(rows[0], 'trigger-who').dataset.who).toBe('agent')
    expect(q(rows[1], 'trigger-who').dataset.who).toBe('target')
    expect(q(rows[1], 'trigger-who').querySelector('[role="img"]').getAttribute('aria-label')).toBe('It makes a card in Checkout')
    expect(q(rows[1], 'board-icon').dataset.color).toBe('blue')
    expect(q(rows[2], 'trigger-paused')).not.toBeNull()
    expect(q(rows[3], 'trigger-who').querySelector('[role="img"]').getAttribute('aria-label')).toBe('It makes a card')
    // The form offers the person's boards.
    q(el, 'trigger-add').click()
    await flush()
    q(el, 'trigger-target').click()
    await flush()
    expect(values(el)).toEqual(['w:w1', 'w:w2', 't:board:b1', 't:board:b3'])

    await showTab(el, 'event-tab-runs')
    // What the boards got, by status, drawn and worded by the add-on.
    const made = q(el, 'event-made')
    expect(q(made, 'runs').querySelector('h2').textContent).toBe('Cards')
    expect(made.querySelector('input').getAttribute('aria-label')).toBe('Search cards')
    expect(qa(made, 'list-group-name').map((n) => n.textContent)).toEqual(['To do', 'Done'])
    const items = qa(made, 'run-row')
    expect(items).toHaveLength(2)
    expect(q(items[0], 'run-ref').textContent).toBe('PAY-7')
    expect(q(items[0], 'run-title').textContent).toBe('PAY-7Card declined')
    expect(q(items[0], 'run-title').tagName).toBe('SPAN')
    expect(q(items[0], 'run-place').textContent).toBe('Checkout')
    expect(q(items[0], 'card-status').dataset.status).toBe('todo')
    expect(q(q(made, 'runs-group-done'), 'card-status').dataset.status).toBe('done')
    // No tasks: their list is left out.
    expect(qa(el, 'runs')).toHaveLength(1)
    expect(el.textContent).not.toContain('No runs yet')
  })

  it('says a delete stops the cards made in a board', async () => {
    serve(page())
    const el = await mount(EventDetailView)
    await showTab(el, 'event-tab-triggers')
    q(qa(el, 'trigger-row')[1], 'trigger-delete').click()
    await flush()
    expect(document.body.textContent).toContain('Delete the trigger “Triage it”? Firing card_declined no longer makes a card in Checkout.')
  })

  it('names a target trigger by its kind until the targets are read, and reads an answer with nothing made', async () => {
    const load = board.load
    board.load = () => new Promise(() => {})
    try {
      serve(page({ [`GET ${E}/tasks`]: [[{ tasks: [] }, 200]] }))
      const el = await mount(EventDetailView)
      await showTab(el, 'event-tab-triggers')
      // Not read yet, the boards' triggers wait in one group, named by kind.
      expect(qa(el, 'list-group-name').map((n) => n.textContent)).toEqual(['backend', 'Boards'])
      expect(q(q(el, 'triggers-group-pending'), 'list-group-hint').textContent).toBe('Loading…')
      expect(qa(q(el, 'triggers-group-pending'), 'trigger-row')).toHaveLength(3)
      await showTab(el, 'event-tab-runs')
      expect(q(el, 'event-made')).toBeNull()
      expect(q(el, 'runs-empty').textContent).toContain('No runs yet')
    } finally {
      board.load = load
    }
  })

  it('heads what it made and the tasks apart when the event made both', async () => {
    serve(page({ [`GET ${E}/tasks`]: [[{ tasks: [{ id: 'k1', workspaceId: 'w1', title: 'Run', status: 'ongoing', createdAt: '' }], made: { cards: [card()] } }, 200]] }))
    const el = await mount(EventDetailView)
    await showTab(el, 'event-tab-runs')
    expect(qa(el, 'runs').map((r) => r.querySelector('h2').textContent)).toEqual(['Cards', 'Tasks'])
    expect(qa(q(el, 'event-made'), 'run-row')).toHaveLength(1)
    expect(qa(el, 'run-row')).toHaveLength(2)
  })

  it('lists no target triggers and nothing made while the add-on is off', async () => {
    serve({ ...page({ [`GET ${E}/tasks`]: [[{ tasks: [], made: { cards: [card()] } }, 200]] }) })
    const { addOnsOn } = await import('../src/addons')
    expect(addOnsOn({ addons: [] })).toEqual([])
    // The user is read once a session: a fresh module graph is a fresh session.
    vi.resetModules()
    serve({ ...page(), [`GET ${API}/auth/user`]: [[{ id: 'u1', addons: [] }, 200]] })
    const { default: View } = await import('../src/views/EventDetailView.vue')
    const el = await mount(View)
    await showTab(el, 'event-tab-triggers')
    expect(qa(el, 'trigger-row')).toHaveLength(1)
    expect(el.textContent).toContain('Each one creates a task in a workspace when this event fires.')
    await showTab(el, 'event-tab-runs')
    expect(q(el, 'event-made')).toBeNull()
    expect(q(el, 'runs-empty').textContent).toContain('No runs yet')
  })
})
