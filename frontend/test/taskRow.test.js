// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * The rows a person's lists and sidebar share with a team's: a task's own row,
 * what it says of its age and whose it is, and the sidebar's two, with the
 * parts only one of the two gives them.
 */

import { describe, it, expect, vi, afterEach } from 'vitest'
import { createApp, h } from 'vue'
import { createPinia } from 'pinia'
import AnswerIcons from '../src/components/AnswerIcons.vue'
import ItemPicker from '../src/components/ItemPicker.vue'
import SidebarTaskRow from '../src/components/SidebarTaskRow.vue'
import SidebarWorkspaceRow from '../src/components/SidebarWorkspaceRow.vue'
import ListGroup from '../src/components/ListGroup.vue'
import PermissionAnswer from '../src/components/PermissionAnswer.vue'
import SidebarTaskMark from '../src/components/SidebarTaskMark.vue'
import WorkspaceTaskRow from '../src/components/WorkspaceTaskRow.vue'
import { useTooltipStore } from '../src/stores/tooltipStore'
import { fetchTaskCounts, fetchTasks } from '../src/api'

let app
function mount(component, props = {}, slots = {}) {
  app?.unmount()
  document.body.innerHTML = ''
  const el = document.body.appendChild(document.createElement('div'))
  app = createApp({ render: () => h(component, props, slots) })
  app.use(createPinia())
  app.component('RouterLink', { props: ['to'], setup: (p, { slots: s, attrs }) => () => h('a', { ...attrs, href: String(p.to) }, s.default?.()) })
  app.directive('click-outside', {})
  app.mount(el)
  return el
}
afterEach(() => { app?.unmount(); app = null; document.body.innerHTML = ''; vi.useRealTimers(); vi.unstubAllGlobals() })
// Vue drops a click that lands in the millisecond its row was mounted in.
const mounted = () => new Promise((resolve) => setTimeout(resolve, 2))
const text = (n) => n.textContent.replace(/\s+/g, ' ').trim()

describe('a task\'s row', () => {
  const NOW = new Date('2026-12-30T12:00:00Z')
  const ago = (minutes) => new Date(NOW - minutes * 60000).toISOString()
  const made = (more = {}) => ({ id: 't1', title: 'Ship it', status: 'ongoing', assignee: 'agent', body: 'Do **it**', createdAt: ago(90), updatedAt: ago(30), ...more })
  const row = (more, props, slots) => mount(WorkspaceTaskRow, { task: made(more), ...props }, slots)
  const said = (more, props, slots) => { const n = row(more, props, slots).querySelector('[data-test=task-said]'); return n ? text(n) : '' }
  const when = (more, props) => text(row(more, props).querySelector('[data-test=task-when]'))
  const card = { sender: 'agent', createdAt: ago(1), metadata: { type: 'permission_request', status: 'pending', toolName: 'Bash', inputPreview: JSON.stringify({ command: 'rm  *' }) } }

  it('says what the task needs of the person, and none of what was written', () => {
    for (const props of [{}, { narrow: true }, { column: true }]) {
      const says = (more) => said(more, props)
      expect(says({ lastMessage: { by: 'human', text: 'Go on', at: ago(2) } })).toBe('')
      expect(says({ lastMessage: { by: 'agent', text: 'Which one?', at: ago(2), asks: true } })).toBe('Asks you')
      expect(says({ status: 'notstarted', assignee: 'human' })).toBe('For you')
      expect(says({ status: 'rejected' })).toBe('Rejected')
      const asked = { by: 'agent', text: 'Anything else?', at: ago(2), asks: true }
      expect([says({ status: 'completed', lastMessage: asked }), says({ status: 'rejected', lastMessage: asked })]).toEqual(['', 'Rejected'])
      expect(says({ messages: [card] })).toBe('Asks to use Bash')
      expect(says({ messages: [{ ...card, metadata: { type: 'permission_request', status: 'pending' } }] })).toBe('Asks to use a tool')
    }
    const asking = { sender: 'agent', text: 'Pick a name', createdAt: new Date().toISOString(), metadata: { type: 'elicitation_request', status: 'pending', expiresAt: '2999-01-01T00:00:00Z' } }
    expect(said({ messages: [asking] })).toBe('Asks you')
  })

  it('shows its own agent, in a place kept for it, and a phone has one line for what needs nobody', () => {
    const agent = (more, props) => row(more, props).querySelector('[data-test=task-agent]')
    expect(agent({ agent: 'claude-code' }).getAttribute('aria-label')).toBe('claude-code')
    expect(agent({ agent: 'claude-code' }, { narrow: true }).querySelector('[data-test=agent-logo]')).not.toBe(null)
    expect(agent().childElementCount).toBe(0)
    expect(row({}, { narrow: true, fork: 'one' }).querySelector('[data-test=task-fork], [data-test=task-said]')).toBe(null)
  })

  it('tells on hover who works on it, and hides that with the row', () => {
    const over = (el, type, pointerType = 'mouse') => el.dispatchEvent(Object.assign(new Event(type), { pointerType }))
    const icon = () => row({ agent: 'claude-code', agentModel: 'Opus 5.6', agentEffort: 'High' }).querySelector('[data-test=agent-logo]')
    const tapped = icon()
    const tip = useTooltipStore()
    over(tapped, 'pointerenter', 'touch')
    over(tapped, 'pointerleave', 'touch')
    expect(tip.visible).toBe(false)
    const pointed = icon()
    const shown = useTooltipStore()
    over(pointed, 'pointerenter')
    expect([shown.visible, shown.text]).toEqual([true, 'Claude Code is working\nOpus 5.6 · High'])
    over(pointed, 'pointerleave')
    expect(shown.visible).toBe(false)
    over(pointed, 'pointerenter')
    app.unmount()
    app = null
    expect(shown.visible).toBe(false)
  })

  it('tells when the last word was, else when it changed or was made', () => {
    vi.useFakeTimers({ now: NOW })
    expect(when({ lastMessage: { by: 'agent', text: 'x', at: ago(5) } })).toBe('5m')
    expect([when(), when({ status: 'notstarted' })]).toEqual(['30m', '1h'])
  })

  it('says how often a schedule runs and when next, and marks a paused task', () => {
    vi.useFakeTimers({ now: NOW })
    const nightly = { status: 'cron', cronSchedule: '0 0 * * *' }
    expect(said(nightly)).not.toContain('Do it')
    expect(row(nightly).querySelector('[data-test=task-when]').title).toContain('Runs next')
    expect(said({ status: 'cron', cronSchedule: '0 9 31 12 *' })).toMatch(/^Once, /)
    const paused = row({ ...nightly, status: 'paused' })
    expect(text(paused.querySelector('[data-test=task-paused]'))).toBe('Paused')
    const next = paused.querySelector('[data-test=task-when]')
    expect([text(next), next.title]).toEqual(['', ''])
  })

  it('keeps room for its buttons before the pointer is on it, and hides them on a phone', () => {
    const actions = [{ key: 'up' }, { key: 'delete' }]
    for (const props of [{ actions }, { actions, column: true }]) {
      const buttons = row({}, props).querySelector('[title="Delete Task"]').parentElement
      expect(buttons.className).toContain('opacity-0')
      expect(buttons.className).not.toMatch(/\bhidden\b/)
      // Where nothing hovers they never show, and take no tap meant for the row.
      expect(buttons.className.split(' ')).toContain('pointer-coarse:pointer-events-none')
    }
    expect(row({}, { actions, narrow: true }).querySelector('[title="Delete Task"]')).toBe(null)
  })

  it('names a teammate where there is room, and shows their face where there is not', () => {
    const owner = { userId: 'U1', name: 'Sam' }
    expect(text(row({}, { owner }).querySelector('[data-test=task-owner]'))).toContain('Sam')
    expect(text(row({}, { owner, narrow: true }).querySelector('[data-test=task-owner]'))).toBe('S')
    expect(row().querySelector('[data-test=task-owner]')).toBe(null)
  })

  it('names its fork in a column kept for it, and under the title in two lines', () => {
    const fork = (props) => row({}, props).querySelector('[data-test=task-fork]')
    expect([fork(), text(fork({ forks: true }))]).toEqual([null, ''])
    for (const props of [{ forks: true, fork: 'one' }, { fork: 'one', column: true }]) {
      expect([text(fork(props)), !!fork(props).querySelector('svg')]).toEqual(['one', true])
    }
  })

  it('opens, and opens its menu', async () => {
    const onOpen = vi.fn(), onMenu = vi.fn()
    const el = row({}, { onOpen, onMenu }).querySelector('[data-test=workspace-task]')
    vi.useRealTimers()
    await mounted()
    el.click()
    el.dispatchEvent(new MouseEvent('contextmenu', { bubbles: true, cancelable: true }))
    expect([onOpen.mock.calls.length, onMenu.mock.calls.length]).toEqual([1, 1])
  })
})

describe('what answers a task in a list', () => {
  const answer = (metadata) => mount(PermissionAnswer, { name: 'list', named: true, task: { id: 't1', messages: [{ id: 'm1', metadata: { type: 'permission_request', status: 'pending', toolName: 'Bash', ...metadata } }] } })
  const box = (el) => ['input', 'args'].map((n) => el.querySelector(`[data-test=list-${n}]`)?.textContent ?? null)
  const offers = (el) => [...el.querySelectorAll('button')].map((b) => b.title)

  it('shows all that will run on the line its icons answer', () => {
    const el = answer({ inputPreview: JSON.stringify({ command: 'npm test', timeout: 5 }) })
    expect(box(el)).toEqual(['npm test', 'timeout: 5'])
    expect(offers(el)).toEqual(['Allow', 'Deny', 'Review'])
    expect(box(answer({ inputPreview: '{"depth":3,"wide":true}' }))).toEqual([null, 'depth: 3\nwide: true'])
    expect(answer({ inputPreview: '{"command":"ls"}', description: 'To see the files' }).textContent).toContain("The agent's own words: To see the files")
  })

  it('never offers Allow beside a tool\'s name that is cut', () => {
    const long = 'mcp__production_database__delete_all_records'
    const named = (toolName) => answer({ toolName, inputPreview: '{"id":3}' }).querySelector('[data-test=list-tool]')?.textContent
    expect([named(long), named('NotebookEdit')]).toEqual([long, undefined])
    const classes = (toolName, props) => mount(WorkspaceTaskRow, { task: { id: 't1', title: 'Ship it', status: 'ongoing', messages: [{ id: 'm1', metadata: { type: 'permission_request', status: 'pending', toolName } }] }, ...props }).querySelector('[data-test=task-said]').className.split(' ')
    for (const props of [{}, { narrow: true }]) {
      expect(classes('NotebookEdit', props)).toContain('shrink-0')
      expect(classes(long, props)).not.toContain('shrink-0')
    }
  })

  it('has no Allow for what it cannot show whole, and says so', () => {
    const cut = answer({ inputPreview: '{"command":"npm …' })
    expect(offers(cut)).toEqual(['Deny', 'Review'])
    expect(cut.textContent).toContain('This is not all of it')
    const none = answer({ inputPreview: '' })
    expect([box(none), offers(none)]).toEqual([['Bash', null], ['Deny', 'Review']])
    expect(none.textContent).toContain('did not send what it will do')
  })

  it('only opens a question, on the task\'s line, and under its title in two lines', async () => {
    const onOpen = vi.fn()
    for (const props of [{}, { narrow: true }]) {
      const el = mount(WorkspaceTaskRow, { task: { id: 't1', title: 'Ship it', status: 'ongoing' }, ...props }, { quick: () => h(AnswerIcons, { name: 'list', onOpen }) })
      expect(offers(el)).toEqual(['Review'])
      await mounted()
      el.querySelector('[data-test=list-open]').click()
    }
    expect(onOpen).toHaveBeenCalledTimes(2)
  })
})

describe('a group\'s header', () => {
  const group = (props) => mount(ListGroup, { label: 'Working', count: 2, ...props }, { default: () => 'its rows' })

  it('is in small capitals with its count in a pill on a task list only', () => {
    const look = (props) => ['name', 'count'].map((n) => mount(ListGroup, { label: 'Working', count: 2, ...props }).querySelector(`[data-test=list-group-${n}]`).className)
    const [name, count] = look({ caps: true })
    expect([name.includes('uppercase'), count.includes('rounded-full')]).toEqual([true, true])
    expect(look({}).some((c) => /uppercase|rounded-full/.test(c))).toBe(false)
  })

  it('shows its arrow only while folded where it is quiet, and nothing but the rows where the page names it', () => {
    expect(group({ quietFold: true }).querySelector('[data-test=list-group-folded]')).toBe(null)
    const folded = group({ quietFold: true, folded: true })
    expect([!!folded.querySelector('[data-test=list-group-folded]'), folded.textContent.includes('its rows')]).toEqual([true, false])
    const bare = group({ bare: true, folded: true })
    expect([bare.querySelector('button'), bare.querySelector('section').getAttribute('aria-label'), bare.textContent.trim()]).toEqual([null, 'Working', 'its rows'])
    expect(group({ sticky: true }).querySelector('.sticky')).not.toBe(null)
  })

  it('draws a schedule\'s mark', () => {
    expect(mount(SidebarTaskMark, { tone: 'cron' }).querySelector('svg').getAttribute('aria-label')).toBe('Scheduled')
  })
})

describe('the sidebar\'s rows', () => {
  it('a workspace\'s has room for what a team puts at its end, with a menu or without', () => {
    const end = () => h('i', 'S A K')
    expect(mount(SidebarWorkspaceRow, { to: '/a', name: 'ops' }, { end }).querySelector('i').parentElement.className).not.toContain('max-md:mr-5')
    expect(mount(SidebarWorkspaceRow, { to: '/a', name: 'ops' }, { end, menu: () => h('b') }).querySelector('i').parentElement.className).toContain('max-md:mr-5')
  })

  it('a task\'s counts what is queued, and is lit while open', () => {
    const el = mount(SidebarTaskRow, { to: '/a', task: 'Ship it', name: 'one', queued: 3, open: true })
    expect(text(el.querySelector('[data-test=sidebar-queued]'))).toBe('3')
    expect(el.querySelector('a').parentElement.className).toContain('font-medium')
    expect(mount(SidebarTaskRow, { to: '/a', label: 'one' }, { menu: () => h('b') }).querySelector('a').parentElement.className).toContain('pr-12')
  })
})

describe('a picker', () => {
  const items = [{ value: 'a', label: 'ops', detail: 'Ship it' }, { value: 'b', label: 'web' }]
  const open = async (props) => {
    const el = mount(ItemPicker, { items, modelValue: 'a', dataTest: 'pick', ...props }, { default: () => h('svg', { 'data-test': 'icon' }) })
    el.querySelector('[data-test=pick]').click()
    await new Promise((r) => setTimeout(r, 10))
    return el
  }

  it('says what goes with an item, the whole of it when it is cut', async () => {
    await open()
    const [label, detail] = ['label', 'detail'].map((part) => document.querySelector(`[data-test=picker-option-${part}]`))
    for (const [n, cut] of [[label, true], [detail, true]]) {
      Object.defineProperty(n, 'scrollWidth', { value: cut ? 90 : 10 })
      n.dispatchEvent(new MouseEvent('mouseenter'))
    }
    expect([label.title, detail.title]).toEqual(['ops', 'Ship it'])
    expect(document.querySelectorAll('[data-test=picker-option-detail]')).toHaveLength(1)
  })

  it('opens below its button, and above it among a composer\'s tools, as the menus beside it do', async () => {
    const edges = async (props) => {
      const el = mount(ItemPicker, { items, modelValue: 'a', dataTest: 'pick', ...props }, { default: () => h('svg') })
      const button = el.querySelector('[data-test=pick]')
      button.getBoundingClientRect = () => ({ left: 20, right: 48, top: 400, bottom: 428, width: 28, height: 28 })
      button.click()
      await new Promise((r) => setTimeout(r, 10))
      const { top, bottom } = document.querySelector('[data-test=pick-menu]').style
      return [top === 'auto', bottom === 'auto']
    }
    expect(await edges({})).toEqual([false, true])
    expect(await edges({ tool: true })).toEqual([true, false])
  })

  it('is a field, or only an icon among a composer\'s tools', async () => {
    let button = (await open({ block: true, icon: 'M0 0' })).querySelector('[data-test=pick]')
    expect([text(button), button.className.includes('h-9'), button.querySelector('[data-test=icon]')]).toEqual(['ops', true, null])
    button = (await open({ tool: true })).querySelector('[data-test=pick]')
    expect([text(button), !!button.querySelector('[data-test=icon]'), button.className.includes('bg-gray-100')]).toEqual(['', true, true])
    button = (await open({ tool: true, chosen: true })).querySelector('[data-test=pick]')
    expect(button.className).toContain('bg-gray-900')
  })
})

describe('the task list API', () => {
  it('asks for the forks\' tasks only when told to', async () => {
    const fetch = vi.fn(async () => new Response('{}'))
    vi.stubGlobal('fetch', fetch)
    await fetchTasks('p1')
    await fetchTasks('p1', { withForks: true })
    await fetchTaskCounts('p1')
    await fetchTaskCounts('p1', { withForks: true })
    expect(fetch.mock.calls.map(([url]) => url)).toEqual([
      '/api/v1/workspaces/p1/tasks?limit=10', '/api/v1/workspaces/p1/tasks?limit=10&withForks=true',
      '/api/v1/workspaces/p1/tasks/counts', '/api/v1/workspaces/p1/tasks/counts?withForks=true',
    ])
  })
})
