// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * An event's Triggers tab: how its triggers are grouped by where they make
 * their work, what a row says, and the list's search, keys and states.
 */

import { describe, it, expect, vi, afterEach } from 'vitest'
import { createApp, h, nextTick } from 'vue'

import TriggerRows from '../src/components/TriggerRows.vue'
import { triggerDeleteMessage, triggerGroups, triggerPlace, triggerRow } from '../src/utils/triggerRows'
import { board, boardGroups } from './addOnFixture.js'

const q = (el, test) => el.querySelector(`[data-test="${test}"]`)
const qa = (el, test) => [...el.querySelectorAll(`[data-test="${test}"]`)]
const keydown = (target, key) => target.dispatchEvent(new KeyboardEvent('keydown', { key, bubbles: true, cancelable: true }))
function type(input, value) {
  input.value = value
  input.dispatchEvent(new Event('input'))
}

let apps = []
afterEach(() => {
  apps.forEach((a) => a.unmount())
  apps = []
  document.body.innerHTML = ''
  vi.useRealTimers()
})

function mount(props, slots = {}) {
  const el = document.createElement('div')
  document.body.appendChild(el)
  const app = createApp({ render: () => h(TriggerRows, props, slots) })
  app.mount(el)
  apps.push(app)
  return el
}

const at = (minutesAgo) => new Date(Date.now() - minutesAgo * 60_000).toISOString()
const trigger = (over = {}) => ({ id: 't1', workspaceId: 'w1', title: 'Triage it', body: '', assignee: 'agent', allowAllCommands: false, createdAt: at(60), ...over })
const workspacesById = { w1: { id: 'w1', name: 'backend' }, w2: { id: 'w2', name: 'notes' } }
const sources = [{ ...board, groups: boardGroups }]
const ctx = { workspacesById, sources, kinds: [board], eventsById: { ev2: { id: 'ev2', name: 'deploy_done' } } }

describe('where a trigger makes its work', () => {
  it('names a workspace, a target, one not read yet, and one out of sight', () => {
    expect(triggerPlace(trigger(), ctx)).toEqual({ key: 'w:w1', label: 'backend', hint: '', kind: 'workspace' })
    expect(triggerPlace(trigger({ workspaceId: 'gone' }), ctx)).toMatchObject({ key: 'u:', label: 'A workspace you can no longer see', kind: 'unseen' })
    expect(triggerPlace(trigger({ targetKind: 'board', targetId: 'b1' }), ctx)).toMatchObject({ key: 't:board:b1', label: 'Checkout', hint: 'Payments', kind: 'target', source: sources[0] })
    expect(triggerPlace(trigger({ targetKind: 'board', targetId: 'b2' }), ctx).hint).toBe('Payments · archived, so its triggers are paused')
    expect(triggerPlace(trigger({ targetKind: 'board', targetId: 'x' }), ctx)).toMatchObject({ key: 'u:board', label: 'A board you can no longer see', kind: 'unseen' })
    expect(triggerPlace(trigger({ targetKind: 'board', targetId: 'b1' }), { ...ctx, sources: [] })).toMatchObject({ key: 'p:board', label: 'Boards', hint: 'Loading…', kind: 'pending', source: board })
  })

  it('reads a row: who works on it, its marks, its first line and what it fires', () => {
    const place = triggerPlace(trigger(), ctx)
    expect(triggerRow(trigger({ body: '  First\nsecond', allowAllCommands: true, cronSchedule: '0 9 * * *', emitEventId: 'ev2' }), place, ctx.eventsById)).toMatchObject({
      key: 't1', who: 'agent', yolo: true, detail: 'First', paused: false, fires: { name: 'deploy_done' },
    })
    // The server ignores a trigger's schedule when the event fires: the row leaves it out.
    expect(triggerRow(trigger({ cronSchedule: '0 9 * * *' }), place, {})).not.toHaveProperty('cron')
    // Until the events are read, what it fires is not taken for deleted.
    expect(triggerRow(trigger({ emitEventId: 'ev2' }), place, null).fires).toEqual({ loading: true })
    expect(triggerRow(trigger(), place, null).fires).toBeNull()
    // A person's task never runs in YOLO mode; a stored trigger may lack a body.
    expect(triggerRow(trigger({ assignee: 'human', allowAllCommands: true, body: undefined, emitEventId: 'gone' }), place, {})).toMatchObject({ who: 'human', yolo: false, detail: '', fires: { deleted: true } })
    const archived = triggerPlace(trigger({ targetKind: 'board', targetId: 'b2' }), ctx)
    expect(triggerRow(trigger({ targetKind: 'board', targetId: 'b2', assignee: '', allowAllCommands: true }), archived, {})).toMatchObject({ who: 'target', yolo: false, paused: true, fires: null })
    // A workspace out of sight still has an assignee.
    expect(triggerRow(trigger(), triggerPlace(trigger({ workspaceId: 'gone' }), ctx), {}).who).toBe('agent')
  })

  it('groups the workspaces by name, then the targets, then what is not read or out of sight, newest first in each', () => {
    const groups = triggerGroups([
      trigger({ id: 'a', workspaceId: 'w2', createdAt: at(5) }),
      trigger({ id: 'b', targetKind: 'board', targetId: 'x' }),
      trigger({ id: 'c', targetKind: 'board', targetId: 'b3' }),
      trigger({ id: 'd', workspaceId: 'w1', createdAt: at(50) }),
      trigger({ id: 'e', workspaceId: 'w1', createdAt: at(5) }),
      trigger({ id: 'f', workspaceId: 'gone', createdAt: undefined }),
      trigger({ id: 'g', workspaceId: 'gone2', createdAt: at(1) }),
      trigger({ id: 'h', targetKind: 'board', targetId: 'b1' }),
    ], ctx)
    expect(groups.map((g) => [g.label, g.rows.map((r) => r.key)])).toEqual([
      ['backend', ['e', 'd']],
      ['notes', ['a']],
      ['Checkout', ['h']],
      ['Onboarding', ['c']],
      // Every trigger out of sight in one group, not one each.
      ['A board you can no longer see', ['b']],
      ['A workspace you can no longer see', ['g', 'f']],
    ])
    const pending = triggerGroups([trigger({ targetKind: 'board', targetId: 'b1' }), trigger({ id: 'x', workspaceId: 'gone' })], { ...ctx, sources: [] })
    expect(pending.map((g) => g.kind)).toEqual(['pending', 'unseen'])
  })

  it('says what a delete stops, and where', () => {
    const row = { title: 'Triage it' }
    expect(triggerDeleteMessage(row, triggerPlace(trigger(), ctx), 'ci_failed')).toBe('Delete the trigger “Triage it”? Firing ci_failed no longer makes a task in backend.')
    expect(triggerDeleteMessage(row, triggerPlace(trigger({ targetKind: 'board', targetId: 'b3' }), ctx), 'ci_failed')).toBe('Delete the trigger “Triage it”? Firing ci_failed no longer makes a card in Onboarding.')
    expect(triggerDeleteMessage(row, triggerPlace(trigger({ workspaceId: 'gone' }), ctx), 'ci_failed')).toBe('Delete the trigger “Triage it”? Firing ci_failed no longer makes a task.')
    expect(triggerDeleteMessage({ title: 'Old' }, triggerPlace(trigger({ targetKind: 'board', targetId: 'b1' }), { ...ctx, sources: [] }), 'ci_failed')).toBe('Delete the trigger “Old”? Firing ci_failed no longer makes a card.')
  })
})

describe('the Triggers list', () => {
  const groups = () => triggerGroups([
    trigger({ id: 't1', title: 'Triage it', body: 'Look: {{EVENT_PAYLOAD}}', allowAllCommands: true, emitEventId: 'ev2', cronSchedule: '0 9 * * *' }),
    trigger({ id: 't2', workspaceId: 'w2', title: 'Note it', assignee: 'human', emitEventId: 'evX' }),
    trigger({ id: 't3', workspaceId: 'w2', title: 'Plan it', createdAt: at(60 * 24 * 3) }),
    trigger({ id: 't4', targetKind: 'board', targetId: 'b1', title: 'Card it', assignee: '' }),
    trigger({ id: 't5', targetKind: 'board', targetId: 'b2', title: 'Old card' }),
    trigger({ id: 't6', targetKind: 'board', targetId: 'x', title: 'Lost card' }),
  ], ctx)

  it('lists each place with its icon, and each trigger in fixed slots', () => {
    const el = mount({ groups: groups(), help: 'Each one creates a task.' })
    expect(q(el, 'triggers').querySelector('h2').textContent).toBe('Triggers')
    expect(el.textContent).toContain('Each one creates a task.')
    expect(qa(el, 'list-group-name').map((n) => n.textContent)).toEqual(['backend', 'notes', 'Checkout', 'Old flow', 'A board you can no longer see'])
    expect(q(el, 'triggers-group-workspace').querySelector('[data-test="workspace-icon"]')).not.toBeNull()
    expect(q(q(el, 'triggers-group-target'), 'board-icon').dataset.color).toBe('blue')

    const [triage, note, plan, card, old, lost] = qa(el, 'trigger-row')
    // Who works on it: an agent, in YOLO mode, said in words.
    expect(q(triage, 'trigger-who').dataset.who).toBe('agent')
    expect(q(triage, 'trigger-who').querySelector('svg').getAttribute('aria-label')).toBe('An agent works on its task, running every command without asking (YOLO)')
    expect(q(triage, 'trigger-yolo').textContent).toBe('YOLO')
    expect(q(triage, 'trigger-cron')).toBeNull()
    expect(q(triage, 'trigger-detail').textContent).toBe('Look: {{EVENT_PAYLOAD}}')
    expect(q(triage, 'trigger-fires').textContent).toBe('deploy_done')
    expect(q(triage, 'trigger-fires').title).toBe('Fires deploy_done once its work is done')
    expect(q(triage, 'trigger-folded').textContent.replace(/\s+/g, ' ').trim()).toBe('Then fires deploy_done')
    expect(q(triage, 'trigger-time').textContent).toBe('1h ago')
    expect(q(triage, 'trigger-time').title).toMatch(/^Added /)
    expect(q(triage, 'trigger-title').title).toBe('Edit trigger: Triage it')
    expect(q(triage, 'trigger-delete').getAttribute('aria-label')).toBe('Delete trigger Triage it')

    expect(q(note, 'trigger-who').querySelector('title').textContent).toBe('Its task waits for a person')
    expect(q(note, 'trigger-yolo')).toBeNull()
    expect(q(note, 'trigger-detail')).toBeNull()
    expect(q(note, 'trigger-fires').textContent).toBe('Deleted event')
    expect(q(note, 'trigger-fires').title).toBe('The event it fired was deleted: edit the trigger to pick another')
    expect(q(note, 'trigger-folded').textContent.trim()).toBe('Then fires a deleted event')
    expect(q(plan, 'trigger-folded')).toBeNull()
    expect(q(plan, 'trigger-fires').title).toBe('Fires nothing once done')

    // An add-on's work has no assignee: the row draws its target, named.
    expect(q(card, 'trigger-who').dataset.who).toBe('target')
    expect(q(card, 'trigger-who').querySelector('[role="img"]').getAttribute('aria-label')).toBe('It makes a card in Checkout')
    expect(q(card, 'trigger-folded')).toBeNull()
    expect(q(old, 'trigger-paused').title).toBe('The board is archived: it makes nothing until the board is unarchived')
    expect(q(old, 'trigger-title').className).toContain('text-gray-500')
    expect(q(lost, 'trigger-who').querySelector('[role="img"]').title).toBe('It makes a card')
  })

  it('says a trigger waits since its person left', () => {
    const [group] = triggerGroups([trigger({ status: 'paused' })], { ...ctx, eventsById: ctx.eventsById })
    expect(group.rows[0]).toMatchObject({ paused: true, pausedSinceLeft: true })
    const el = mount({ groups: [group] })
    expect(q(el, 'trigger-paused').title).toContain('Paused since its person left the account')
  })

  it('names what a trigger fires as … until the events are read', () => {
    const el = mount({ groups: triggerGroups([trigger({ emitEventId: 'ev2' })], { ...ctx, eventsById: null }) })
    expect(q(el, 'trigger-fires').textContent).toBe('…')
    expect(q(el, 'trigger-fires').title).toBe("The event's name has not loaded yet")
    expect(q(el, 'trigger-fires').className).not.toContain('text-red')
    expect(q(el, 'trigger-folded').textContent.trim()).toBe('Then fires …')
  })

  it('folds a group, keeping its name and count', async () => {
    const el = mount({ groups: groups() })
    const notes = q(el, 'triggers-group-workspace').nextElementSibling
    q(notes, 'list-group-toggle').click()
    await nextTick()
    expect(qa(notes, 'trigger-row')).toHaveLength(0)
    expect(q(notes, 'list-group-count').textContent).toBe('2')
    expect(qa(el, 'trigger-row')).toHaveLength(4)
  })

  it('opens a trigger, deletes one, and adds one, by the mouse or C', async () => {
    const onEdit = vi.fn()
    const onDelete = vi.fn()
    const onAdd = vi.fn()
    const list = groups()
    const el = mount({ groups: list, onEdit, onDelete, onAdd })
    q(el, 'trigger-title').click()
    expect(onEdit).toHaveBeenCalledWith(list[0].rows[0].trigger)
    // Anywhere on the row opens it: the parts keep their own tooltips.
    q(qa(el, 'trigger-row')[1], 'trigger-time').click()
    expect(onEdit).toHaveBeenLastCalledWith(list[1].rows[0].trigger)
    expect(onEdit).toHaveBeenCalledTimes(2)
    // Delete asks, and opens nothing else.
    q(el, 'trigger-delete').click()
    expect(onDelete).toHaveBeenCalledWith(list[0].rows[0])
    expect(onEdit).toHaveBeenCalledTimes(2)
    q(el, 'trigger-add').click()
    keydown(document.body, 'c')
    expect(onAdd).toHaveBeenCalledTimes(2)
    expect(q(el, 'trigger-add').title).toBe('Add trigger (C)')
  })

  it('searches by title, body, place, what it fires or who; walks the rows; says when nothing matches', async () => {
    const el = mount({ groups: groups() })
    keydown(document.body, '/')
    const search = q(el, 'triggers').querySelector('input[type="search"]')
    expect(document.activeElement).toBe(search)
    const titles = () => qa(el, 'trigger-title').map((t) => t.textContent)
    for (const [needle, want] of [
      ['NOTES', ['Note it', 'Plan it']],
      ['payload', ['Triage it']],
      ['deploy', ['Triage it']],
      ['human', ['Note it']],
      ['yolo', ['Triage it']],
      ['agent', ['Triage it', 'Plan it']],
      ['person', ['Note it']],
      ['checkout', ['Card it']],
    ]) {
      type(search, needle)
      await nextTick()
      expect(titles(), needle).toEqual(want)
    }
    type(search, 'agent')
    await nextTick()
    keydown(search, 'ArrowDown')
    expect(document.activeElement).toBe(qa(el, 'trigger-title')[0])
    expect(qa(el, 'trigger-title')[0].textContent).toBe('Triage it')
    keydown(document.activeElement, 'ArrowDown')
    expect(document.activeElement).toBe(qa(el, 'trigger-title')[1])
    keydown(document.activeElement, 'Escape')
    expect(document.activeElement).not.toBe(qa(el, 'trigger-title')[1])
    type(search, '  nothing like it ')
    await nextTick()
    expect(q(el, 'triggers-no-match').textContent).toBe('No trigger matches “nothing like it”.')
  })

  it('shows loading, a failed read with Try again, and the empty slot, each without a search', () => {
    const loading = mount({ groups: [], loading: true })
    expect(q(loading, 'triggers').textContent).toContain('Loading…')
    const onRetry = vi.fn()
    const failed = mount({ groups: groups(), failed: 'Failed to fetch event triggers', onRetry })
    expect(q(failed, 'triggers-failed').textContent).toContain("The triggers didn't load")
    expect(q(failed, 'triggers-failed').textContent).toContain('Failed to fetch event triggers')
    q(failed, 'triggers-retry').click()
    expect(onRetry).toHaveBeenCalled()
    const empty = mount({ groups: [] }, { empty: () => h('p', 'Nothing here') })
    expect(q(empty, 'triggers-empty').textContent).toBe('Nothing here')
    for (const el of [loading, failed, empty]) expect(el.querySelector('input[type="search"]')).toBeNull()
    // `/` with no search on screen does nothing.
    keydown(document.body, '/')
    // Help is left out when there is none.
    expect(q(empty, 'triggers').querySelector('p.mt-0\\.5')).toBeNull()
  })

  it('counts the times on by the minute', async () => {
    vi.useFakeTimers({ toFake: ['setInterval', 'clearInterval', 'Date'] })
    const el = mount({ groups: groups() })
    expect(q(el, 'trigger-time').textContent).toBe('1h ago')
    vi.advanceTimersByTime(60 * 60_000)
    await nextTick()
    expect(q(el, 'trigger-time').textContent).toBe('2h ago')
  })
})
