// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * The Workflows list, its New workflow dialog, and the parts every list page
 * shares: the search, the groups, the row keys, the count chips and the rule
 * for a name.
 */
import { describe, it, expect, vi, afterEach } from 'vitest'
import { createApp, h, nextTick, ref } from 'vue'

const push = vi.fn()
vi.mock('vue-router', () => ({
  useRouter: () => ({ push, replace: vi.fn() }),
  useRoute: () => ({ path: '/workflows', params: {}, query: {} }),
}))

import { useToasts } from '../src/composables/useToasts'
import { notifyWebMCPChange } from '../src/composables/useWebMCPChanges'
import { focusFirstRow, onListKeydown } from '../src/composables/useListKeys'
import { MAX_NAME, eventNameProblem, identifierName } from '../src/utils/eventNames'
import WorkflowsView from '../src/views/WorkflowsView.vue'
import WorkflowModal from '../src/components/WorkflowModal.vue'
import ListSearch from '../src/components/ListSearch.vue'
import ListGroup from '../src/components/ListGroup.vue'
import CountChip from '../src/components/CountChip.vue'
import HookIcon from '../src/components/HookIcon.vue'
import DetailActions from '../src/components/DetailActions.vue'

const API = '/api/v1'
const now = new Date().toISOString()
const wf = (over = {}) => ({ id: 'wf1', name: 'release', description: '', startEventId: '', stepCount: 0, workspaceCount: 0, createdAt: now, updatedAt: now, ...over })
const listed = [
  wf({ id: 'wf1', name: 'release_pipeline', description: 'Build and ship\nthen announce', startEventId: 'ev1', stepCount: 4, workspaceCount: 3 }),
  wf({ id: 'wf2', name: 'issue_triage', startEventId: 'ev2', stepCount: 1, workspaceCount: 1 }),
  wf({ id: 'wf3', name: 'nightly_cleanup' }),
  wf({ id: 'wf4', name: 'deploy_followups', startEventId: 'ev9' }),
]
const events = [{ id: 'ev1', name: 'release_published' }, { id: 'ev2', name: 'issue_opened' }]

// Answers each call with the next reply for its method and path; a path
// whose replies ran out keeps its last one.
function serve(replies) {
  const seen = []
  vi.stubGlobal('fetch', vi.fn((url, init = {}) => {
    seen.push({ url, init })
    const queue = replies[`${init.method || 'GET'} ${url}`]
    const [body, status] = (queue?.length > 1 ? queue.shift() : queue?.[0]) ?? [{ error: { message: 'not found' } }, 404]
    return Promise.resolve(new Response(body === undefined ? null : JSON.stringify(body), { status }))
  }))
  return seen
}
const list = (over = {}) => ({
  [`GET ${API}/workflows`]: [[{ workflows: listed }, 200]],
  [`GET ${API}/events`]: [[{ events }, 200]],
  ...over,
})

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
  app.component('RouterLink', RouterLink)
  app.mount(el)
  apps.push(app)
  await flush()
  return el
}

const q = (el, test) => el.querySelector(`[data-test="${test}"]`)
const qa = (el, test) => [...el.querySelectorAll(`[data-test="${test}"]`)]
const toastMessages = () => useToasts().toasts.value.map((t) => t.message)
const modalButton = (label) => [...document.body.querySelectorAll('[role="dialog"] button')].find((b) => b.textContent.trim() === label)
const keydown = (target, key, mods = {}) => target.dispatchEvent(new KeyboardEvent('keydown', { key, bubbles: true, cancelable: true, ...mods }))
const bodyOf = (seen, method) => JSON.parse(seen.filter((s) => s.init.method === method).at(-1).init.body)
function errorFor(control) {
  const ids = (control.getAttribute('aria-describedby') || '').split(' ')
  return ids.map((id) => document.getElementById(id)).find((n) => n?.dataset.test === 'field-error') ?? null
}
function type(input, value) {
  input.value = value
  input.dispatchEvent(new Event('input'))
  input.dispatchEvent(new Event('change'))
}
const names = (el) => qa(el, 'workflow-link').map((a) => a.textContent.trim())

afterEach(() => {
  apps.splice(0).forEach((app) => app.unmount())
  document.body.innerHTML = ''
  vi.unstubAllGlobals()
  push.mockClear()
  useToasts().toasts.value = []
})

describe('WorkflowsView', () => {
  it('groups the workflows by whether they are set up, each with its start event, steps and workspaces', async () => {
    serve(list())
    const el = await mount(WorkflowsView)
    expect(qa(q(el, 'workflows-group-set-up'), 'workflow-link').map((a) => a.getAttribute('href'))).toEqual(['/workflows/wf2', '/workflows/wf1'])
    expect(qa(q(el, 'workflows-group-not-set-up'), 'workflow-link').map((a) => a.textContent.trim())).toEqual(['deploy_followups', 'nightly_cleanup'])
    expect(q(q(el, 'workflows-group-not-set-up'), 'list-group-hint').textContent).toBe('Needs a start event and a step')
    const [triage, release, deploy, nightly] = qa(el, 'workflow-row')

    expect(q(release, 'workflow-description').textContent).toBe('Build and ship')
    expect(q(triage, 'workflow-description')).toBeNull()
    expect(q(release, 'workflow-start').textContent.trim()).toBe('release_published')
    expect(q(release, 'workflow-start').title).toBe('Starts on release_published')
    expect(q(release, 'workflow-steps').textContent).toBe('4')
    expect(q(release, 'workflow-steps').title).toBe('4 steps')
    expect(q(release, 'workflow-workspaces').textContent).toBe('3')
    expect(q(release, 'workflow-workspaces').title).toBe('Makes tasks in 3 workspaces')
    expect(qa(release, 'count-chip').map((c) => c.title)).toEqual(['4 steps', '3 workspaces'])
    expect(q(triage, 'workflow-steps').title).toBe('1 step')
    // A start event the list of events does not hold.
    expect(q(deploy, 'workflow-start').textContent.trim()).toBe('—')
    expect(q(deploy, 'workflow-start').title).toBe('Starts on an event you cannot see')
    expect(q(nightly, 'workflow-start').textContent.trim()).toBe('No start event')
    expect(q(nightly, 'workflow-start').title).toBe('No start event yet')
    expect(q(nightly, 'workflow-steps').textContent).toBe('')
    expect(q(nightly, 'workflow-steps').title).toBe('No steps yet')
    expect(q(nightly, 'workflow-workspaces').title).toBe('Makes no task yet')
    expect(qa(nightly, 'count-chip')).toHaveLength(0)
    expect(q(release, 'workflow-updated').textContent).toBe('now')
    expect(q(release, 'workflow-updated').title).toMatch(/^Updated /)
  })

  it('searches the names and the descriptions, and says when nothing matches', async () => {
    serve(list())
    const el = await mount(WorkflowsView)
    const search = q(el, 'list-search')
    type(search, ' ANNOUNCE ')
    await flush()
    expect(names(el)).toEqual(['release_pipeline'])
    type(search, 'cleanup')
    await flush()
    expect(names(el)).toEqual(['nightly_cleanup'])
    type(search, 'stripe')
    await flush()
    expect(q(el, 'workflows-no-match').textContent).toBe('No workflow matches “stripe”.')
  })

  it('goes to the search on /, into the rows on ↓, and opens a new workflow on C', async () => {
    serve(list())
    const el = await mount(WorkflowsView)
    keydown(document.body, '/')
    const search = q(el, 'list-search')
    expect(document.activeElement).toBe(search)
    keydown(search, 'ArrowDown')
    expect(document.activeElement).toBe(qa(el, 'workflow-link')[0])
    keydown(document.activeElement, 'ArrowDown')
    expect(document.activeElement).toBe(qa(el, 'workflow-link')[1])
    // A group folds by its header.
    q(q(el, 'workflows-group-set-up'), 'list-group-toggle').click()
    await flush()
    expect(names(el)).toEqual(['deploy_followups', 'nightly_cleanup'])
    keydown(document.body, 'c')
    await flush()
    expect(document.activeElement).toBe(q(document.body, 'workflow-name-input'))
    q(document.body, 'workflow-cancel').click()
    await flush()
    q(el, 'workflow-new').click()
    await flush()
    expect(q(document.body, 'workflow-name-input').value).toBe('')
  })

  it('reads answers with no lists as empty, with no search, and offers a first workflow', async () => {
    serve({ [`GET ${API}/workflows`]: [[{}, 200]], [`GET ${API}/events`]: [[{}, 200]] })
    const el = await mount(WorkflowsView)
    expect(q(el, 'workflows-empty')).not.toBeNull()
    expect(q(el, 'list-search')).toBeNull()
    // / with no search on the page does nothing.
    keydown(document.body, '/')
    q(el, 'workflows-empty-new').click()
    await flush()
    expect(document.activeElement).toBe(q(document.body, 'workflow-name-input'))
    expect(q(document.body, 'workflow-start-input').options).toHaveLength(1)
  })

  it('creates a workflow and opens it', async () => {
    const seen = serve(list({ [`POST ${API}/workflows`]: [[{ workflow: { id: 'wf9', name: 'weekly_report' } }, 201]] }))
    const el = await mount(WorkflowsView)
    q(el, 'workflow-new').click()
    await flush()
    type(q(document.body, 'workflow-name-input'), 'Weekly Report')
    type(q(document.body, 'workflow-description-input'), '  Sums up the week  ')
    const start = q(document.body, 'workflow-start-input')
    expect([...start.options].map((o) => o.textContent)).toEqual(['Choose later', 'release_published', 'issue_opened'])
    start.value = 'ev1'
    start.dispatchEvent(new Event('change'))
    keydown(q(document.body, 'workflow-description-input'), 'Enter', { ctrlKey: true })
    await flush()
    expect(bodyOf(seen, 'POST')).toEqual({ name: 'weekly_report', description: 'Sums up the week', startEventId: 'ev1' })
    expect(toastMessages()).toEqual(['Created weekly_report'])
    expect(push).toHaveBeenCalledWith('/workflows/wf9')
  })

  it('deletes a workflow once confirmed, saying what goes with it, and shows a refused delete', async () => {
    serve(list({ [`DELETE ${API}/workflows/wf3`]: [[{ error: { message: 'busy' } }, 500], [undefined, 204]] }))
    const el = await mount(WorkflowsView)
    const del = (n) => qa(el, 'workflow-row-delete').find((b) => b.getAttribute('aria-label') === `Delete workflow ${n}`)
    del('release_pipeline').click()
    await flush()
    expect(document.body.textContent).toContain('Delete the workflow release_pipeline? Its 4 steps go with it. The tasks its runs made stay.')
    modalButton('Cancel').click()
    await flush()
    del('issue_triage').click()
    await flush()
    expect(document.body.textContent).toContain('Delete the workflow issue_triage? Its step goes with it. The tasks its runs made stay.')
    modalButton('Cancel').click()
    await flush()

    del('nightly_cleanup').click()
    await flush()
    expect(document.body.textContent).toContain('Delete the workflow nightly_cleanup? The tasks its runs made stay.')
    modalButton('Delete').click()
    await flush()
    expect(toastMessages()).toEqual(['Failed to delete workflow'])
    del('nightly_cleanup').click()
    await flush()
    modalButton('Delete').click()
    await flush()
    expect(names(el)).not.toContain('nightly_cleanup')
    expect(toastMessages()).toContain('Deleted nightly_cleanup')
  })

  it('shows a failed read with Try again, then a failed quiet reload as a toast', async () => {
    serve(list({ [`GET ${API}/workflows`]: [[null, 500], [{ workflows: listed }, 200], [null, 500]] }))
    const el = await mount(WorkflowsView)
    expect(q(el, 'workflows-failed').textContent).toContain('Failed to fetch workflows')
    q(el, 'workflows-retry').click()
    await flush()
    expect(names(el)).toHaveLength(4)
    notifyWebMCPChange()
    await flush()
    expect(toastMessages()).toEqual(['Failed to fetch workflows'])
    expect(names(el)).toHaveLength(4)
  })

  it('keeps a failed read on screen when a quiet reload fails too', async () => {
    serve(list({ [`GET ${API}/workflows`]: [[null, 500]] }))
    const el = await mount(WorkflowsView)
    notifyWebMCPChange()
    await flush()
    expect(q(el, 'workflows-failed')).not.toBeNull()
    expect(toastMessages()).toEqual([])
  })
})

describe('WorkflowModal', () => {
  it('says why a name is refused, under the field, and keeps what was typed', async () => {
    const seen = serve({ [`POST ${API}/workflows`]: [[{ error: { message: 'A workflow named release already exists.' } }, 409]] })
    const close = vi.fn()
    await mount(WorkflowModal, { show: true, onClose: close })
    const name = q(document.body, 'workflow-name-input')
    expect(document.activeElement).toBe(name)
    // No events given: only Choose later.
    expect(q(document.body, 'workflow-start-input').options).toHaveLength(1)
    q(document.body, 'workflow-submit').click()
    await flush()
    expect(errorFor(name).textContent.trim()).toBe('Give the workflow a name.')
    expect(seen).toHaveLength(0)

    type(name, 'release')
    await flush()
    expect(errorFor(name)).toBeNull()
    keydown(q(document.body, 'workflow-description-input'), 'Enter', { metaKey: true })
    await flush()
    expect(bodyOf(seen, 'POST')).toEqual({ name: 'release', description: '' })
    expect(errorFor(name).textContent.trim()).toBe('A workflow named release already exists.')
    expect(document.activeElement).toBe(name)
    q(document.body, 'workflow-cancel').click()
    expect(close).toHaveBeenCalledOnce()
    keydown(name, 'Escape')
    expect(close).toHaveBeenCalledTimes(2)
  })

  it('sends one create at a time', async () => {
    let answer
    const seen = []
    vi.stubGlobal('fetch', vi.fn((url, init = {}) => {
      seen.push(url)
      return new Promise((r) => { answer = r })
    }))
    await mount(WorkflowModal, { show: true, events })
    type(q(document.body, 'workflow-name-input'), 'release')
    q(document.body, 'workflow-submit').click()
    await flush()
    expect(q(document.body, 'workflow-submit').textContent.trim()).toBe('Creating…')
    keydown(q(document.body, 'workflow-description-input'), 'Enter', { metaKey: true })
    await flush()
    expect(seen).toHaveLength(1)
    answer(new Response(JSON.stringify({ workflow: { id: 'wf9', name: 'release' } }), { status: 201 }))
    await flush()
    expect(q(document.body, 'workflow-submit').textContent.trim()).toBe('Create workflow')
  })
})

describe('WorkflowModal, editing', () => {
  it('starts from the workflow, saves one change at a time, and says a refusal under the name', async () => {
    let answer
    const seen = []
    vi.stubGlobal('fetch', vi.fn((url, init = {}) => {
      seen.push({ url, init })
      return new Promise((r) => { answer = r })
    }))
    const saved = vi.fn()
    await mount(WorkflowModal, { show: true, events, workflow: { id: 'wf1', name: 'release', description: 'Ship it' }, onSaved: saved })
    const dialog = q(document.body, 'workflow-modal')
    expect(dialog.textContent).toContain('Edit workflow')
    expect(dialog.textContent).not.toContain('A task set to run it')
    const name = q(dialog, 'workflow-name-input')
    expect(name.value).toBe('release')
    expect(q(dialog, 'workflow-description-input').value).toBe('Ship it')
    // A workflow without a start event has none to show.
    const start = q(dialog, 'workflow-start-input')
    expect(start.value).toBe('')
    expect(start.options[0].textContent).toBe('None: nothing can run it')
    expect(q(dialog, 'workflow-submit').textContent.trim()).toBe('Save changes')

    const description = q(dialog, 'workflow-description-input')
    description.value = 'Ship it twice'
    description.dispatchEvent(new Event('input'))
    q(dialog, 'workflow-submit').click()
    await flush()
    expect(q(dialog, 'workflow-submit').textContent.trim()).toBe('Saving…')
    keydown(q(dialog, 'workflow-description-input'), 'Enter', { metaKey: true })
    await flush()
    expect(seen).toHaveLength(1)
    expect(seen[0].url).toBe(`${API}/workflows/wf1`)
    expect(seen[0].init.method).toBe('PATCH')
    // Only what was changed: the name and start event may have moved on.
    expect(JSON.parse(seen[0].init.body)).toEqual({ description: 'Ship it twice' })
    answer(new Response(JSON.stringify({ error: { message: 'name already exists: "release"' } }), { status: 409 }))
    await flush()
    expect(errorFor(name).textContent.trim()).toBe('name already exists: "release"')
    expect(saved).not.toHaveBeenCalled()

    // A reply that is not JSON still says what failed.
    q(dialog, 'workflow-submit').click()
    await flush()
    answer(new Response('bad gateway', { status: 502 }))
    await flush()
    expect(errorFor(name).textContent.trim()).toBe('Failed to update workflow (502)')

    q(dialog, 'workflow-submit').click()
    await flush()
    answer(new Response(JSON.stringify({ workflow: { id: 'wf1', name: 'release', description: 'Ship it' } }), { status: 200 }))
    await flush()
    expect(saved).toHaveBeenCalledWith({ id: 'wf1', name: 'release', description: 'Ship it' })
  })

  it('writes nothing, and closes, when nothing was changed', async () => {
    const fetch = vi.fn()
    vi.stubGlobal('fetch', fetch)
    const close = vi.fn()
    await mount(WorkflowModal, { show: true, events, workflow: { id: 'wf1', name: 'release', description: 'Ship it ' }, onClose: close })
    q(document.body, 'workflow-submit').click()
    await flush()
    expect(fetch).not.toHaveBeenCalled()
    expect(close).toHaveBeenCalled()
  })

  it('shows the start event it has', async () => {
    await mount(WorkflowModal, { show: true, events, workflow: { id: 'wf1', name: 'release', description: '', startEventId: events[0].id } })
    expect(q(document.body, 'workflow-start-input').value).toBe(events[0].id)
  })
})

describe('DetailActions', () => {
  it('draws Edit only when it has a label, then Delete, and says which was pressed', async () => {
    const edit = vi.fn()
    const remove = vi.fn()
    const el = await mount(DetailActions, { editLabel: 'Edit thing', editTest: 'x-edit', deleteLabel: 'Delete thing', deleteTest: 'x-delete', onEdit: edit, onDelete: remove })
    const buttons = [...el.querySelectorAll('button')]
    expect(buttons.map((b) => [b.dataset.test, b.getAttribute('aria-label'), b.title])).toEqual([
      ['x-edit', 'Edit thing', 'Edit thing'],
      ['x-delete', 'Delete thing', 'Delete thing'],
    ])
    buttons[0].click()
    buttons[1].click()
    expect(edit).toHaveBeenCalledOnce()
    expect(remove).toHaveBeenCalledOnce()

    const bare = await mount(DetailActions, { deleteLabel: 'Delete thing', disabled: true })
    expect([...bare.querySelectorAll('button')].map((b) => [b.getAttribute('aria-label'), b.disabled])).toEqual([['Delete thing', true]])
  })
})

describe('ListSearch', () => {
  async function mountSearch() {
    const query = ref('')
    const down = vi.fn()
    const box = ref(null)
    const el = document.createElement('div')
    document.body.append(el)
    const app = createApp({ render: () => h(ListSearch, { ref: box, label: 'Search things', modelValue: query.value, 'onUpdate:modelValue': (v) => { query.value = v }, onDown: down }) })
    app.mount(el)
    apps.push(app)
    await flush()
    return { el, query, down, box }
  }

  it('is named for what it searches, shows its key while empty, and is focused from outside', async () => {
    const { el, query, box } = await mountSearch()
    const input = q(el, 'list-search')
    expect(input.getAttribute('aria-label')).toBe('Search things')
    expect(el.querySelector('kbd').textContent).toBe('/')
    box.value.focus()
    expect(document.activeElement).toBe(input)
    type(input, 'ci')
    await flush()
    expect(query.value).toBe('ci')
    expect(el.querySelector('kbd')).toBeNull()
  })

  it('asks for the first row on ↓; Esc clears, then leaves', async () => {
    const { el, query, down } = await mountSearch()
    const input = q(el, 'list-search')
    input.focus()
    type(input, 'ci')
    await flush()
    keydown(input, 'ArrowDown')
    expect(down).toHaveBeenCalledOnce()
    keydown(input, 'a')
    keydown(input, 'Escape')
    await flush()
    expect(query.value).toBe('')
    expect(document.activeElement).toBe(input)
    keydown(input, 'Escape')
    expect(document.activeElement).toBe(document.body)
  })
})

describe('ListGroup', () => {
  it('folds by its header, says its count and hint, and holds a button of its own', async () => {
    const folded = ref(false)
    const el = document.createElement('div')
    document.body.append(el)
    const app = createApp({
      render: () => h(ListGroup, { label: 'On', count: 2, hint: 'Both of them', folded: folded.value, 'onUpdate:folded': (v) => { folded.value = v } }, {
        default: () => h('p', { 'data-test': 'row' }, 'a row'),
        end: () => h('button', { 'data-test': 'own' }, 'Upload'),
      }),
    })
    app.mount(el)
    apps.push(app)
    await flush()
    expect(q(el, 'list-group-name').textContent).toBe('On')
    expect(q(el, 'list-group-count').textContent).toBe('2')
    expect(q(el, 'list-group-hint').title).toBe('Both of them')
    expect(q(el, 'own')).not.toBeNull()
    expect(el.querySelector('section').getAttribute('aria-labelledby')).toBe(q(el, 'list-group-toggle').id)
    q(el, 'list-group-toggle').click()
    await flush()
    expect(folded.value).toBe(true)
    expect(q(el, 'row')).toBeNull()
    expect(q(el, 'list-group-toggle').getAttribute('aria-expanded')).toBe('false')
  })

  it('has no hint or button unless given', async () => {
    const el = await mount(ListGroup, { label: 'Off', count: 0 })
    expect(q(el, 'list-group-hint')).toBeNull()
    expect(el.querySelector('.ml-auto')).toBeNull()
  })
})

describe('the list keys', () => {
  function rowsOf(n) {
    const root = document.createElement('div')
    for (let i = 0; i < n; i++) {
      const a = document.createElement('a')
      a.href = `#${i}`
      a.dataset.row = ''
      root.append(a)
    }
    root.addEventListener('keydown', onListKeydown)
    document.body.append(root)
    return [root, [...root.querySelectorAll('a')]]
  }

  it('walk the rows with ↑ ↓ and j k, jump with Home and End, and leave on Esc', () => {
    const [root, rows] = rowsOf(3)
    keydown(root, 'ArrowDown')
    expect(document.activeElement).toBe(rows[0])
    keydown(rows[0], 'j')
    keydown(rows[1], 'ArrowDown')
    keydown(rows[2], 'ArrowDown')
    expect(document.activeElement).toBe(rows[2])
    keydown(rows[2], 'k')
    expect(document.activeElement).toBe(rows[1])
    keydown(rows[1], 'Home')
    expect(document.activeElement).toBe(rows[0])
    keydown(rows[0], 'ArrowUp')
    expect(document.activeElement).toBe(rows[0])
    keydown(rows[0], 'End')
    expect(document.activeElement).toBe(rows[2])
    keydown(rows[2], 'Escape')
    expect(document.activeElement).toBe(document.body)
  })

  it('leave a key with a modifier, or one that is not theirs, alone', () => {
    const [root, rows] = rowsOf(2)
    rows[0].focus()
    for (const mods of [{ altKey: true }, { ctrlKey: true }, { metaKey: true }]) {
      expect(keydown(rows[0], 'ArrowDown', mods)).toBe(true)
    }
    expect(keydown(rows[0], 'x')).toBe(true)
    expect(document.activeElement).toBe(rows[0])
    // Home, End and Esc do nothing from outside the rows.
    root.focus()
    rows[0].blur()
    expect(keydown(root, 'Home')).toBe(true)
    expect(keydown(root, 'End')).toBe(true)
    expect(keydown(root, 'Escape')).toBe(true)
    expect(document.activeElement).toBe(document.body)
  })

  it('do nothing in a list with no row, and focus the first row when there is one', () => {
    const [root] = rowsOf(0)
    expect(keydown(root, 'ArrowDown')).toBe(true)
    focusFirstRow(root)
    focusFirstRow(null)
    expect(document.activeElement).toBe(document.body)
    const [, rows] = rowsOf(2)
    focusFirstRow(document.body)
    expect(document.activeElement).toBe(rows[0])
  })
})

describe('a name', () => {
  it('is cleaned as typed: lowercase, spaces to underscores, the rest dropped', () => {
    expect(identifierName('Deploy Done!')).toBe('deploy_done')
    expect(identifierName('ci:failed\tnow')).toBe('cifailed_now')
  })

  it('is refused empty, not starting with a letter, or too long', () => {
    expect(eventNameProblem('', 'event')).toBe('Give the event a name.')
    expect(eventNameProblem('', 'workflow')).toBe('Give the workflow a name.')
    expect(eventNameProblem('1_deploy', 'event')).toBe('Start with a letter; then only letters, digits and underscores.')
    expect(eventNameProblem('a'.repeat(MAX_NAME + 1), 'event')).toBe('Use at most 129 characters.')
    expect(eventNameProblem('a'.repeat(MAX_NAME), 'event')).toBe('')
  })
})

describe('CountChip', () => {
  it('shows the count and its icon, and says it in words', async () => {
    for (const [kind, count, words] of [['trigger', 1, '1 trigger'], ['workflow', 2, '2 workflows'], ['step', 3, '3 steps'], ['workspace', 1, '1 workspace'], ['route', 4, '4 routes']]) {
      const el = await mount(CountChip, { count, kind })
      const chip = q(el, 'count-chip')
      expect(chip.title).toBe(words)
      expect(chip.querySelector('.sr-only').textContent).toBe(words)
      expect(chip.querySelector('path').getAttribute('d')).toMatch(/^M/)
    }
  })
})

describe('HookIcon', () => {
  it('draws small: one letter, or the icon on a white tile', async () => {
    let el = await mount(HookIcon, { name: 'jira', small: true })
    expect(el.textContent.trim()).toBe('j')
    expect(el.firstElementChild.className).toContain('w-4 h-4')
    el = await mount(HookIcon, { name: 'github', icon: 'data:image/svg+xml;base64,PHN2Zy8+', small: true })
    expect(el.firstElementChild.className).toContain('p-px')
  })
})
