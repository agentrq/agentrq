// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

import { describe, it, expect } from 'vitest'
import { withCardAnswered, withRequestAnswered } from '../src/composables/useRequestAnswer'

const task = () => ({
  id: 't1',
  messages: [
    { id: 'm1', sender: 'human', text: 'go' },
    { id: 'm2', sender: 'agent', metadata: { type: 'elicitation_request', mode: 'url', status: 'pending', requestId: 'r1' } },
    { id: 'm3', sender: 'agent', metadata: { type: 'permission_request', status: 'pending', request_id: 'r2' } },
  ],
})

describe('withRequestAnswered', () => {
  it('resolves the card the request names, and leaves the rest alone', () => {
    const before = task()
    const after = withRequestAnswered(before, 'r1', { status: 'accept', content: { choice: 'B' } })
    expect(after.messages[1].metadata).toEqual({ type: 'elicitation_request', mode: 'url', status: 'accept', requestId: 'r1', content: { choice: 'B' } })
    expect(after.messages[0]).toBe(before.messages[0])
    expect(after.messages[2]).toBe(before.messages[2])
  })

  it('returns a new task rather than changing the one it was given', () => {
    const before = task()
    withRequestAnswered(before, 'r1', { status: 'accept' })
    expect(before.messages[1].metadata.status).toBe('pending')
  })

  // Permission requests written before the API went camelCase.
  it('finds a request by its snake_case id', () => {
    expect(withRequestAnswered(task(), 'r2', { status: 'deny' }).messages[2].metadata.status).toBe('deny')
  })

  it('resolves only the card it is given, when an agent used the id again', () => {
    const twice = { id: 't1', messages: [
      { id: 'm1', metadata: { type: 'permission_request', status: 'cancelled', requestId: 'r' } },
      { id: 'm2', metadata: { type: 'permission_request', status: 'pending', requestId: 'r' } },
    ] }
    expect(withRequestAnswered(twice, 'r', { status: 'allow' }, 'm2').messages.map((m) => m.metadata.status)).toEqual(['cancelled', 'allow'])
    expect(withRequestAnswered(twice, 'r', { status: 'allow' }, 'm9')).toBe(twice)
  })

  it('returns the task as it was when nothing matches', () => {
    const before = task()
    expect(withRequestAnswered(before, 'r9', { status: 'accept' })).toBe(before)
    expect(withRequestAnswered(before, '', { status: 'accept' })).toBe(before)
    expect(withRequestAnswered(null, 'r1', { status: 'accept' })).toBe(null)
    expect(withRequestAnswered({ id: 't1' }, 'r1', { status: 'accept' })).toEqual({ id: 't1' })
  })
})

describe('withCardAnswered', () => {
  const cards = () => ({
    id: 't1',
    messages: [
      { id: 'm1', sender: 'agent', metadata: { type: 'a2ui', surfaceId: 's1' } },
      { id: 'm2', sender: 'agent', metadata: { type: 'a2ui', surfaceId: 's2', answered: { name: 'old' } } },
      { id: 'm3', sender: 'agent', text: 'no card' },
    ],
  })

  it("marks the message's card answered, and leaves the rest alone", () => {
    const before = cards()
    const after = withCardAnswered(before, 'm1', { name: 'approve' })
    expect(after.messages[0].metadata).toEqual({ type: 'a2ui', surfaceId: 's1', answered: { name: 'approve' } })
    expect(after.messages[1]).toBe(before.messages[1])
    expect(before.messages[0].metadata.answered).toBeUndefined()
  })

  it('keeps an answer the card already has, and the task when nothing matches', () => {
    const before = cards()
    expect(withCardAnswered(before, 'm2', { name: 'new' })).toBe(before)
    expect(withCardAnswered(before, 'nope', { name: 'x' })).toBe(before)
    expect(withCardAnswered(null, 'm1', {})).toBeNull()
  })
})
