// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

import { describe, it, expect } from 'vitest'

import { mergeTaskUpdate, upsertToolCall } from '../src/composables/useTaskEvents'

const task = (overrides = {}) => ({
  id: 'task-1',
  status: 'ongoing',
  messages: [{ id: 'm1', text: 'hello' }],
  toolCalls: [{ id: 't1', toolName: 'Read' }],
  ...overrides,
})

describe('mergeTaskUpdate', () => {
  // A footer is revised at a turn's start (turnStartedAt) as well as at its
  // end (reportedAt): whichever is later is the newer revision.
  it('orders a footer\'s revisions by its turn start as well as its report', () => {
    const footer = (reportedAt, turnStartedAt) => ({ id: 'u1', sender: 'agent', text: '', metadata: { type: 'agent_usage', reportedAt, turnStartedAt } })
    const ended = { id: 't1', messages: [footer('2026-12-19T17:01:00Z', null)] }
    const started = { id: 't1', messages: [footer('2026-12-19T17:01:00Z', '2026-12-19T17:02:00Z')] }
    const endedAgain = { id: 't1', messages: [footer('2026-12-19T17:03:00Z', null)] }

    expect(mergeTaskUpdate(ended, started).messages).toBe(started.messages)
    expect(mergeTaskUpdate(started, ended).messages[0].metadata.turnStartedAt).toBe('2026-12-19T17:02:00Z')
    expect(mergeTaskUpdate(started, endedAgain).messages).toBe(endedAgain.messages)
    const firstStart = { id: 't1', messages: [footer(undefined, '2026-12-19T17:02:00Z')] }
    expect(mergeTaskUpdate(firstStart, { id: 't1', messages: [footer(undefined, undefined)] }).messages[0].metadata.turnStartedAt).toBe('2026-12-19T17:02:00Z')
  })

  // #1350: the answer to a send was built before the turn's footer was
  // revised and arrived after it; taken as given, the banner stayed on.
  it('keeps the later revision of a usage footer over a stale snapshot', () => {
    const footer = (at) => ({ id: 'u1', sender: 'agent', text: '', metadata: { type: 'agent_usage', reportedAt: at } })
    const human = { id: 'h1', sender: 'human', text: 'hi' }
    const current = { id: 't1', messages: [footer('2026-11-24T18:18:28.780Z'), human] }
    const stale = { id: 't1', messages: [footer('2026-11-24T18:18:17.085Z'), human] }
    expect(mergeTaskUpdate(current, stale).messages[0].metadata.reportedAt).toBe('2026-11-24T18:18:28.780Z')

    const newer = { id: 't1', messages: [footer('2026-11-24T18:19:00.000Z'), human] }
    expect(mergeTaskUpdate(current, newer).messages).toBe(newer.messages)
    // The reply that event brought, newer than everything the snapshot has,
    // stays; an older message the snapshot lacks is a page it did not carry.
    const reply = { id: 'a2', sender: 'agent', text: 'ok', createdAt: '2026-11-24T18:18:28.790Z' }
    const old = { id: 'a0', sender: 'agent', text: 'earlier', createdAt: '2026-11-24T18:00:00.000Z' }
    const withHuman = { ...human, createdAt: '2026-11-24T18:18:28.761Z' }
    const held = { id: 't1', messages: [old, withHuman, reply] }
    expect(mergeTaskUpdate(held, { id: 't1', messages: [withHuman] }).messages.map((m) => m.id)).toEqual(['h1', 'a2'])
    const pending = { id: 'p1', sender: 'human', _pending: true, createdAt: '2026-11-24T18:19:00.000Z' }
    expect(mergeTaskUpdate({ id: 't1', messages: [withHuman, pending] }, { id: 't1', messages: [withHuman] }).messages.map((m) => m.id)).toEqual(['h1'])

    // A footer whose time cannot be read is no later than any; an incoming
    // one without a time does not undo a held revision; a message with no
    // time is never newer than the snapshot.
    const blind = { id: 'u1', sender: 'agent', metadata: { type: 'agent_usage' } }
    expect(mergeTaskUpdate({ id: 't1', messages: [blind] }, stale).messages).toBe(stale.messages)
    expect(mergeTaskUpdate(current, { id: 't1', messages: [blind, human] }).messages[0]).toBe(current.messages[0])
    const untimed = { id: 'x1', sender: 'agent', text: 'when?' }
    const snap = { id: 't1', messages: [{ id: 'h2', sender: 'human' }] }
    expect(mergeTaskUpdate({ id: 't1', messages: [untimed] }, snap).messages).toBe(snap.messages)
    expect(mergeTaskUpdate({ id: 't1', messages: 'oops' }, snap).messages).toBe(snap.messages)

    const plain = { id: 't1', messages: [human] }
    expect(mergeTaskUpdate({ id: 't1', messages: [human] }, plain).messages).toBe(plain.messages)
  })

  // Only some payloads name a reply's writer; it never changes, so a copy
  // that names none keeps the one on screen.
  it("keeps each reply's writer when the event names none", () => {
    const named = { id: 'a1', sender: 'agent', text: 'old', agent: 'codex', agentModel: 'GPT-5', agentEffort: 'High' }
    const human = { id: 'h1', sender: 'human', text: 'hi' }
    const merged = mergeTaskUpdate({ id: 't1', messages: [named, human] }, { id: 't1', messages: [{ id: 'a1', sender: 'agent', text: 'new' }, human] })
    expect(merged.messages[0]).toEqual({ ...named, text: 'new' })
    expect(merged.messages[1]).toBe(human)

    const renamed = { id: 't1', messages: [{ id: 'a1', sender: 'agent', agent: 'gemini' }] }
    expect(mergeTaskUpdate({ id: 't1', messages: [named] }, renamed).messages).toBe(renamed.messages)
    const fresh = { id: 't1', messages: [human] }
    expect(mergeTaskUpdate({ id: 't1' }, fresh).messages).toBe(fresh.messages)
    expect(mergeTaskUpdate({ id: 't1', messages: [] }, { id: 't1', messages: 'oops' }).messages).toBe('oops')
  })

  it('takes the scalar fields from the event', () => {
    const merged = mergeTaskUpdate(task(), task({ status: 'completed', title: 'Renamed' }))
    expect(merged.status).toBe('completed')
    expect(merged.title).toBe('Renamed')
  })

  // The bug this exists for: the SSE forwarder published a task loaded without
  // its tool calls, and the trajectory's tool lane emptied on every new
  // message.
  it('keeps a relation the event did not carry', () => {
    const current = task()
    const incoming = task({ toolCalls: [], messages: [{ id: 'm1' }, { id: 'm2' }] })

    const merged = mergeTaskUpdate(current, incoming)

    expect(merged.toolCalls).toEqual(current.toolCalls)
    expect(merged.messages).toHaveLength(2)
  })

  it('keeps a relation the event omitted entirely', () => {
    const { toolCalls, ...withoutToolCalls } = task({ status: 'completed' })
    expect(toolCalls).toHaveLength(1)

    const merged = mergeTaskUpdate(task(), withoutToolCalls)

    expect(merged.toolCalls).toHaveLength(1)
    expect(merged.status).toBe('completed')
  })

  it('takes the relation from the event whenever it carries one', () => {
    const incoming = task({ toolCalls: [{ id: 't1' }, { id: 't2' }] })

    expect(mergeTaskUpdate(task(), incoming).toolCalls).toHaveLength(2)
  })

  it('leaves an empty relation empty when there is nothing to keep', () => {
    const merged = mergeTaskUpdate(task({ toolCalls: [] }), task({ toolCalls: [] }))

    expect(merged.toolCalls).toEqual([])
  })

  it('keeps the note the agent was sent, which only the single-task read carries', () => {
    expect(mergeTaskUpdate(task({ agentNote: 'Sent.' }), task({ status: 'completed' })).agentNote).toBe('Sent.')
    expect(mergeTaskUpdate(task({ agentNote: 'Sent.' }), task({ agentNote: 'Newer.' })).agentNote).toBe('Newer.')
    expect('agentNote' in mergeTaskUpdate(task(), task({ status: 'completed' }))).toBe(false)
  })

  it('keeps how many tasks it waits on when the payload did not look it up', () => {
    expect(mergeTaskUpdate(task({ waitingOn: 2 }), task({ title: 'New' })).waitingOn).toBe(2)
    expect(mergeTaskUpdate(task({ waitingOn: 2 }), task({ waitingOn: 0 })).waitingOn).toBe(0)
    expect('waitingOn' in mergeTaskUpdate(task(), task())).toBe(false)
  })

  it('does not mutate the task on screen', () => {
    const current = task()

    mergeTaskUpdate(current, task({ toolCalls: [] }))

    expect(current.toolCalls).toHaveLength(1)
  })

  it('takes the event whole when there is no task yet', () => {
    const incoming = task()

    expect(mergeTaskUpdate(null, incoming)).toBe(incoming)
  })

  // Merging across tasks would splice one task's history onto another.
  it('takes the event whole when it describes a different task', () => {
    const incoming = task({ id: 'task-2', toolCalls: [] })

    expect(mergeTaskUpdate(task(), incoming)).toBe(incoming)
  })

  it('holds on to the current task when the event carried no payload', () => {
    const current = task()

    expect(mergeTaskUpdate(current, null)).toBe(current)
    expect(mergeTaskUpdate(undefined, undefined)).toBeNull()
  })
})

describe('upsertToolCall', () => {
  const call = (overrides = {}) => ({ id: 't2', taskId: 'task-1', toolName: 'Bash', status: 'pending', ...overrides })

  it('appends a tool call the task does not list yet', () => {
    const current = task()
    const updated = upsertToolCall(current, call())

    expect(updated.toolCalls.map((c) => c.id)).toEqual(['t1', 't2'])
    expect(updated).not.toBe(current)
    expect(current.toolCalls).toHaveLength(1)
  })

  it('replaces a tool call the task already lists, where it stands', () => {
    const current = task({ toolCalls: [call({ id: 't1' }), call(), call({ id: 't3' })] })
    const updated = upsertToolCall(current, call({ status: 'allowed' }))

    expect(updated.toolCalls.map((c) => c.id)).toEqual(['t1', 't2', 't3'])
    expect(updated.toolCalls[1].status).toBe('allowed')
  })

  it('starts the list for a task that has none', () => {
    expect(upsertToolCall(task({ toolCalls: undefined }), call()).toolCalls).toEqual([call()])
  })

  it('leaves the task alone for a call that is not its own', () => {
    const current = task()

    expect(upsertToolCall(current, call({ taskId: 'task-2' }))).toBe(current)
    expect(upsertToolCall(current, call({ id: '' }))).toBe(current)
    expect(upsertToolCall(current, null)).toBe(current)
    expect(upsertToolCall(null, call())).toBeNull()
    expect(upsertToolCall(undefined, call())).toBeNull()
  })
})

// A task is read with only its latest tool calls (#921), and older pages load
// on demand: a merge must keep every page either side holds.
describe('mergeTaskUpdate and paged tool calls', () => {
  const at = (minute) => `2026-10-15T10:${String(minute).padStart(2, '0')}:00Z`
  const tc = (id, minute, overrides = {}) => ({ id, createdAt: at(minute), status: 'auto_allowed', ...overrides })

  it('keeps the older pages on screen when the latest page arrives', () => {
    const current = task({ toolCalls: [tc('a', 1), tc('b', 2), tc('c', 3)], toolCallCount: 3 })
    const incoming = task({ toolCalls: [tc('c', 3, { status: 'allowed' }), tc('d', 4)], toolCallCount: 4 })

    const merged = mergeTaskUpdate(current, incoming)

    expect(merged.toolCalls.map((c) => c.id)).toEqual(['a', 'b', 'c', 'd'])
    expect(merged.toolCalls[2].status).toBe('allowed')
    expect(merged.toolCallCount).toBe(4)
  })

  it('puts an older page before the calls on screen', () => {
    const merged = mergeTaskUpdate(task({ toolCalls: [tc('c', 3)], toolCallCount: 3 }), task({ toolCalls: [tc('a', 1), tc('b', 2)] }))

    expect(merged.toolCalls.map((c) => c.id)).toEqual(['a', 'b', 'c'])
    expect(merged.toolCallCount).toBe(3)
  })

  it('keeps the count an event without tool calls does not carry', () => {
    const { toolCalls, toolCallCount, ...row } = task({ status: 'blocked' })
    expect(toolCalls).toHaveLength(1)
    expect(toolCallCount).toBeUndefined()

    const merged = mergeTaskUpdate(task({ toolCallCount: 900 }), row)

    expect(merged.toolCallCount).toBe(900)
    expect(merged.toolCalls).toHaveLength(1)
  })

  it('counts no tool calls when neither side has any', () => {
    const merged = mergeTaskUpdate(task({ toolCalls: undefined }), task({ toolCalls: undefined }))

    expect(merged.toolCalls).toBeUndefined()
    expect(merged).not.toHaveProperty('toolCallCount')
  })
})

describe('upsertToolCall and the count', () => {
  const call = (overrides = {}) => ({ id: 't9', taskId: 'task-1', toolName: 'Bash', createdAt: '2026-10-15T10:09:00Z', ...overrides })

  it('counts a new call', () => {
    expect(upsertToolCall(task({ toolCallCount: 300 }), call()).toolCallCount).toBe(301)
    expect(upsertToolCall(task(), call()).toolCallCount).toBe(2)
  })

  it('does not count a call it replaces', () => {
    const current = task({ toolCalls: [call()], toolCallCount: 300 })

    expect(upsertToolCall(current, call({ status: 'allowed' })).toolCallCount).toBe(300)
  })

  // Its page is not loaded: appended, it would sit out of order and be taken
  // for the oldest loaded call, skipping the page before it.
  it('leaves an update to a call on a page not loaded yet for that page', () => {
    const current = task({ toolCalls: [call({ id: 't5', createdAt: '2026-10-15T10:05:00Z' })], toolCallCount: 300 })

    expect(upsertToolCall(current, call({ id: 't1', createdAt: '2026-10-15T10:01:00Z' }))).toBe(current)
    expect(upsertToolCall(current, call()).toolCallCount).toBe(301)
  })
})
