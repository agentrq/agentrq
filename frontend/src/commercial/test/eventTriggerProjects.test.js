// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: LicenseRef-AgentRQ-Commercial

/**
 * An event's trigger into a team's project: the one picker that offers
 * workspaces and projects, the projects it reads, the form's issue mode, and
 * the event page's project triggers and issues.
 */

import { describe, it, expect, vi, afterEach, beforeEach } from 'vitest'
import { createApp, h, nextTick, ref } from 'vue'
import { createPinia } from 'pinia'

const route = { path: '/events/ev1', params: { id: 'ev1' }, query: {} }
vi.mock('vue-router', () => ({
  useRouter: () => ({ push: vi.fn(), replace: vi.fn() }),
  useRoute: () => route,
}))

import { useToasts } from '../../composables/useToasts'
import { createEventTrigger, searchProjects, updateEventTrigger } from '../api'
import { findTriggerProject, loadTriggerTeams } from '../composables/useTriggerProjects'
import TriggerTargetPicker from '../../components/TriggerTargetPicker.vue'
import EventTriggerForm from '../../components/EventTriggerForm.vue'
import EventDetailView from '../../views/EventDetailView.vue'

const API = '/api/v1'
const workspaces = [{ id: 'w1', name: 'backend' }, { id: 'w2', name: 'notes' }]
const project = (over = {}) => ({ id: 'p1', name: 'Checkout', icon: 'bolt', color: 'blue', status: 'ongoing', ...over })
const teams = [
  { id: 't1', name: 'Payments', projects: [project(), project({ id: 'p2', name: 'Old flow', status: 'archived' })] },
  { id: 't2', name: 'Growth', projects: [project({ id: 'p3', name: 'Onboarding', icon: 'globe', color: 'pink', status: 'backlog' })] },
]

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
    const Host = { setup: () => () => h(TriggerTargetPicker, { modelValue: value.value, 'onUpdate:modelValue': (v) => { value.value = v }, workspaces, teams, ...props }) }
    const el = await mount(Host)
    return { el, value, button: q(el, 'trigger-target') }
  }

  it('offers workspaces, then each team\'s projects, archived ones left out', async () => {
    const { el, button, value } = await picker()
    expect(q(el, 'trigger-target-label').textContent).toBe('Select a workspace or a project…')
    expect(button.getAttribute('aria-invalid')).toBeNull()
    button.click()
    await flush()
    expect(button.getAttribute('aria-expanded')).toBe('true')
    expect(qa(el, 'trigger-target-group').map((g) => g.firstElementChild.textContent.trim())).toEqual(['Workspaces', 'Payments', 'Growth'])
    expect(values(el)).toEqual(['w:w1', 'w:w2', 'p:p1', 'p:p3'])
    // Five choices: no search box.
    expect(q(el, 'trigger-target-search')).toBeNull()
    const group = qa(el, 'trigger-target-group')[1]
    expect(document.getElementById(group.getAttribute('aria-labelledby')).textContent.trim()).toBe('Payments')
    expect(q(group, 'project-icon')).not.toBeNull()
    qa(el, 'trigger-target-option')[2].dispatchEvent(new MouseEvent('mousemove'))
    await nextTick()
    expect(activeValue(el)).toBe('p:p1')
    qa(el, 'trigger-target-option')[2].click()
    await flush()
    expect(value.value).toBe('p:p1')
    expect(q(el, 'trigger-target-menu')).toBeNull()
    expect(document.activeElement).toBe(button)
    // The chosen project shows its icon, its name and its team.
    expect(button.textContent.trim()).toBe('CheckoutPayments')
    expect(q(button, 'project-icon')).not.toBeNull()
  })

  it('shows a workspace with its glyph, and an archived project only when it is the one chosen', async () => {
    const { el, button } = await picker({}, 'p:p2')
    expect(button.textContent).toContain('Old flow')
    button.click()
    await flush()
    expect(values(el)).toContain('p:p2')
    expect(el.textContent).toContain('Archived')
    expect(el.querySelector('[aria-selected="true"]').dataset.value).toBe('p:p2')
    expect(activeValue(el)).toBe('p:p2')
    button.click()
    await flush()
    expect(q(el, 'trigger-target-menu')).toBeNull()

    const ws = await picker({ invalid: true, describedBy: 'help' }, 'w:w2')
    expect(q(ws.el, 'trigger-target-label').textContent).toBe('notes')
    expect(ws.button.getAttribute('aria-invalid')).toBe('true')
    expect(ws.button.getAttribute('aria-describedby')).toBe('help')
    expect(q(ws.button, 'project-icon')).toBeNull()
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
    expect(activeValue(el)).toBe('p:p3')
    expect(announced()).toBe('p:p3')
    keydown(button, 'Home')
    await flush()
    expect(activeValue(el)).toBe('w:w1')
    keydown(button, 'End')
    await flush()
    expect(activeValue(el)).toBe('p:p3')
    // A letter lands on a name; a word typed out stays on it.
    let now = 1000
    const clock = vi.spyOn(Date, 'now').mockImplementation(() => now)
    keydown(button, 'c')
    await flush()
    expect(activeValue(el)).toBe('p:p1')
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

  it('searches names and team names once the list is long, and closes on a click outside', async () => {
    const many = [{ id: 't3', name: 'Platform', projects: Array.from({ length: 6 }, (_, i) => project({ id: `x${i}`, name: `Infra ${i}` })) }]
    const { el, button, value } = await picker({ teams: [...teams, ...many] })
    button.click()
    await flush()
    const search = q(el, 'trigger-target-search')
    expect(document.activeElement).toBe(search)
    type(search, 'platform')
    await flush()
    expect(values(el)).toEqual(['p:x0', 'p:x1', 'p:x2', 'p:x3', 'p:x4', 'p:x5'])
    expect(activeValue(el)).toBe('p:x0')
    // Focus is in the search box: it names the active row, the button does not.
    expect(document.getElementById(search.getAttribute('aria-activedescendant')).dataset.value).toBe('p:x0')
    expect(button.getAttribute('aria-activedescendant')).toBeNull()
    // In the search box, Home and End move the caret, and letters type.
    keydown(search, 'End')
    keydown(search, 'a')
    await flush()
    expect(activeValue(el)).toBe('p:x0')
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
    const { el, button } = await picker({ workspaces: [], teams: [{ id: 't9', name: 'Empty' }] })
    button.click()
    await flush()
    expect(q(el, 'trigger-target-empty').textContent.trim()).toBe('No workspaces or projects yet')
    keydown(button, 'ArrowDown')
    keydown(button, 'Enter')
    await flush()
    expect(q(el, 'trigger-target-menu')).not.toBeNull()
    keydown(button, 'Escape')
    await flush()
    expect(q(el, 'trigger-target-menu')).toBeNull()
  })
})

describe('loadTriggerTeams', () => {
  it('reads every project of each team with projects, page by page, archived ones too', async () => {
    const searchProjects = vi.fn(async (teamId, { cursor }) => (teamId === 'a'
      ? (cursor ? { projects: [project({ id: 'p2' })], nextCursor: '' } : { projects: [project()], nextCursor: 'c1' })
      : {}))
    const listTeams = vi.fn(async () => ({ teams: [{ id: 'a', name: 'A', projectsEnabled: true }, { id: 'b', name: 'B', projectsEnabled: true }, { id: 'c', name: 'C' }] }))
    const got = await loadTriggerTeams({ listTeams, searchProjects })
    expect(got).toEqual([{ id: 'a', name: 'A', projects: [project(), project({ id: 'p2' })] }, { id: 'b', name: 'B', projects: [] }])
    expect(searchProjects).toHaveBeenCalledWith('a', { status: 'backlog,notstarted,ongoing,blocked,completed,rejected,archived', limit: 50, cursor: '' })
    expect(searchProjects).toHaveBeenCalledWith('a', expect.objectContaining({ cursor: 'c1' }))
    expect(findTriggerProject(got, 'p2')).toEqual({ project: project({ id: 'p2' }), team: got[0] })
    expect(findTriggerProject(got, 'nope')).toBeNull()
  })

  it('stops at a bound on pages, and gives no teams when they cannot be read', async () => {
    const searchProjects = vi.fn(async () => ({ projects: [], nextCursor: 'again' }))
    await loadTriggerTeams({ listTeams: async () => ({ teams: [{ id: 'a', name: 'A', projectsEnabled: true }] }), searchProjects })
    expect(searchProjects).toHaveBeenCalledTimes(20)
    expect(await loadTriggerTeams({ listTeams: async () => ({}), searchProjects })).toEqual([])
    expect(await loadTriggerTeams({ listTeams: async () => { throw new Error('down') }, searchProjects })).toEqual([])
  })

  it('reads through the API by default', async () => {
    const seen = serve({
      [`GET ${API}/teams`]: [[{ teams: [{ id: 'a', name: 'A', projectsEnabled: true }] }, 200]],
      [`GET ${API}/teams/a/projects?status=backlog%2Cnotstarted%2Congoing%2Cblocked%2Ccompleted%2Crejected%2Carchived&limit=50`]: [[{ projects: [project()], nextCursor: '' }, 200]],
    })
    expect(await loadTriggerTeams()).toEqual([{ id: 'a', name: 'A', projects: [project()] }])
    expect(seen).toHaveLength(2)
  })
})

describe('trigger API', () => {
  it('sends a project trigger with only its project, title and body', async () => {
    const seen = serve({
      [`POST ${API}/events/ev1/triggers`]: [[{ eventTrigger: {} }, 201]],
      [`PATCH ${API}/events/ev1/triggers/t1`]: [[{ eventTrigger: {} }, 200], [null, 500]],
    })
    await createEventTrigger('ev1', { projectId: 'p1', title: 'T', body: 'B', assignee: 'human', emitEventId: 'ev2' })
    await updateEventTrigger('ev1', 't1', { workspaceId: 'w1', title: 'T', body: 'B', emitEventId: 'ev2' })
    expect(JSON.parse(seen[0].init.body)).toEqual({ projectId: 'p1', title: 'T', body: 'B' })
    expect(JSON.parse(seen[1].init.body)).toEqual({ workspaceId: 'w1', title: 'T', body: 'B', assignee: 'agent', cronSchedule: '', allowAllCommands: false, emitEventId: 'ev2' })
    await expect(updateEventTrigger('ev1', 't1', { projectId: 'p1', title: 'T' })).rejects.toThrow('Failed to update event trigger')
  })

  it('searches a team\'s projects by name, a page after another', async () => {
    const seen = serve({ [`GET ${API}/teams/a/projects?q=chk&cursor=c1`]: [[{ projects: [] }, 200]] })
    expect(await searchProjects('a', { q: 'chk', cursor: 'c1' })).toEqual({ projects: [] })
    expect(seen).toHaveLength(1)
    serve({})
    await expect(searchProjects('a')).rejects.toThrow()
  })
})

describe('EventTriggerForm into a project', () => {
  async function form(props = {}) {
    const onSubmit = vi.fn()
    const el = await mount(EventTriggerForm, { workspaces, teams, events: [{ id: 'ev2', name: 'deploy_done' }], onSubmit, onCancel: vi.fn(), ...props })
    return { el, onSubmit }
  }
  const labels = (el) => [...el.querySelectorAll('label, legend')].map((l) => l.textContent.replace(/\s+/g, ' ').trim())

  it('asks for an issue: no assignee, YOLO or event to fire', async () => {
    const { el, onSubmit } = await form()
    expect(labels(el)).toContain('Who works on it')
    q(el, 'trigger-target').click()
    await flush()
    el.querySelector('[data-value="p:p3"]').click()
    await flush()
    expect(labels(el)).not.toContain('Who works on it')
    expect(q(el, 'trigger-emit')).toBeNull()
    expect(el.textContent).toContain('Issue title')
    expect(el.textContent).toContain('Description')
    expect(el.textContent).toContain("A team's project: each time, an issue in it, not started.")
    q(el, 'trigger-submit').click()
    await flush()
    expect(el.textContent).toContain('Give the issue a title.')
    type(q(el, 'trigger-body'), 'Nothing carried')
    expect(q(el, 'trigger-payload-hint').textContent).toContain("This issue won't include what the event carried.")
    type(q(el, 'trigger-title'), ' Look at {{EVENT_SUBJECT}} ')
    q(el, 'trigger-submit').click()
    await flush()
    expect(onSubmit).toHaveBeenCalledWith({ projectId: 'p3', title: 'Look at {{EVENT_SUBJECT}}', body: 'Nothing carried' })
  })

  it('opens a project trigger on its project, and a workspace one on its workspace', async () => {
    const { el, onSubmit } = await form({ trigger: { id: 'x', projectId: 'p1', title: 'Fix', body: '' } })
    expect(document.activeElement).toBe(q(el, 'trigger-title'))
    expect(q(el, 'trigger-target').textContent).toContain('Checkout')
    q(el, 'trigger-submit').click()
    await flush()
    expect(onSubmit).toHaveBeenCalledWith({ projectId: 'p1', title: 'Fix', body: '' })

    const ws = await form({ trigger: { id: 'y', workspaceId: 'w2', title: 'Run', body: '', assignee: 'human' } })
    expect(q(ws.el, 'trigger-target').textContent).toContain('notes')
    q(ws.el, 'trigger-submit').click()
    await flush()
    expect(ws.onSubmit).toHaveBeenCalledWith(expect.objectContaining({ workspaceId: 'w2', assignee: 'human' }))
  })

  // The server stores no assignee on a project's trigger: moved to a
  // workspace, it is an agent's, and the form keeps working.
  it('moves a project trigger, stored with no assignee, to a workspace', async () => {
    const { el, onSubmit } = await form({ trigger: { id: 'x', projectId: 'p1', title: 'Fix', body: '', assignee: '' } })
    q(el, 'trigger-target').click()
    await flush()
    el.querySelector('[data-value="w:w1"]').click()
    await flush()
    expect(labels(el)).toContain('Who works on it')
    q(el, 'trigger-submit').click()
    await flush()
    expect(onSubmit).toHaveBeenCalledWith(expect.objectContaining({ workspaceId: 'w1', assignee: 'agent' }))
  })
})

describe('EventDetailView with projects', () => {
  const E = `${API}/events/ev1`
  const trigger = (over = {}) => ({ id: 'r1', eventId: 'ev1', title: 'Triage it', body: '', assignee: '', ...over })
  const issue = (over = {}) => ({ id: 'i1', identifier: 'PAY-7', title: 'Card declined', status: 'notstarted', projectId: 'p1', projectName: 'Checkout', createdAt: '2026-11-23T09:00:00Z', ...over })
  const page = (over = {}) => ({
    [`GET ${API}/workspaces`]: [[{ workspaces }, 200]],
    [`GET ${E}`]: [[{ event: { id: 'ev1', name: 'card_declined', payloadGuidelines: '' } }, 200]],
    [`GET ${E}/triggers`]: [[{ eventTriggers: [
      trigger({ projectId: 'p1' }),
      trigger({ id: 'r2', projectId: 'p2', title: 'Old' }),
      trigger({ id: 'r3', projectId: 'gone', title: 'Lost' }),
      trigger({ id: 'r4', workspaceId: 'w1', title: 'Task', assignee: 'agent' }),
    ] }, 200]],
    [`GET ${E}/tasks`]: [[{ tasks: [], issues: [issue(), issue({ id: 'i2', identifier: 'PAY-8', status: 'completed' })] }, 200]],
    [`GET ${API}/events`]: [[{ events: [] }, 200]],
    [`GET ${API}/teams`]: [[{ teams: [{ id: 't1', name: 'Payments', projectsEnabled: true }] }, 200]],
    [`GET ${API}/teams/t1/projects?status=backlog%2Cnotstarted%2Congoing%2Cblocked%2Ccompleted%2Crejected%2Carchived&limit=50`]: [[{ projects: teams[0].projects }, 200]],
    ...over,
  })

  beforeEach(() => {
    route.params = { id: 'ev1' }
  })

  it('shows each project trigger\'s project and team, and the issues the event created', async () => {
    serve(page())
    const el = await mount(EventDetailView)
    await showTab(el, 'event-tab-triggers')
    expect(el.textContent).toContain('Each one creates a task in a workspace, or an issue in a project, when this event fires.')
    const rows = qa(el, 'trigger-row')
    expect(q(rows[0], 'trigger-project').textContent.trim()).toBe('CheckoutPayments')
    expect(q(rows[0], 'project-icon')).not.toBeNull()
    expect(q(rows[0], 'trigger-issue').textContent.trim()).toBe('Issue')
    expect(q(rows[0], 'trigger-assignee')).toBeNull()
    expect(q(rows[1], 'trigger-issue').textContent.replace(/\s+/g, ' ').trim()).toBe('Issue · project archived, paused')
    expect(q(rows[2], 'trigger-project').textContent.trim()).toBe('(project out of reach)')
    expect(q(rows[3], 'trigger-project')).toBeNull()
    expect(q(rows[3], 'trigger-assignee').textContent.trim()).toBe('Agent')
    for (const row of rows.slice(0, 3)) {
      q(row, 'trigger-project').dispatchEvent(new MouseEvent('mouseenter'))
      q(row, 'trigger-project').dispatchEvent(new MouseEvent('mouseleave'))
    }
    // The form offers the team's projects.
    q(el, 'trigger-add').click()
    await flush()
    q(el, 'trigger-target').click()
    await flush()
    expect(values(el)).toEqual(['w:w1', 'w:w2', 'p:p1'])

    await showTab(el, 'event-tab-runs')
    expect(el.textContent).toContain('Created from this event')
    const issues = qa(el, 'event-issue')
    expect(issues[0].textContent.replace(/\s+/g, ' ')).toContain('PAY-7Card declinedNot started · Checkout · Nov 23, 2026')
    expect(issues[1].textContent).toContain('Completed')
    expect(el.textContent).not.toContain('No tasks yet')
  })

  it('heads the issues and the tasks apart when the event made both', async () => {
    serve(page({ [`GET ${E}/tasks`]: [[{ tasks: [{ id: 'k1', workspaceId: 'w1', title: 'Run', status: 'ongoing', createdAt: '' }], issues: [issue()] }, 200]] }))
    const el = await mount(EventDetailView)
    await showTab(el, 'event-tab-runs')
    expect([...el.querySelectorAll('h3')].map((x) => x.textContent.trim())).toEqual(['Issues', 'Tasks'])
    expect(qa(el, 'event-issue')).toHaveLength(1)
    expect(qa(el, 'event-task')).toHaveLength(1)
  })
})
