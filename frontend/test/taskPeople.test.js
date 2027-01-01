// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

import { describe, it, expect, vi, afterEach } from 'vitest'
import { getTaskPeople } from '../src/api'
import { buildTrajectory } from '../src/composables/useTrajectory'
import { summarizeReactions } from '../src/composables/useEmojiReactions'

afterEach(() => vi.unstubAllGlobals())

describe('getTaskPeople', () => {
  it('reads the people of one task', async () => {
    const people = { people: [{ id: 'u2', name: 'Ada' }] }
    const fetchMock = vi.fn().mockResolvedValue({ ok: true, json: () => Promise.resolve(people) })
    vi.stubGlobal('fetch', fetchMock)

    expect(await getTaskPeople('ws1', 't1')).toEqual(people)
    expect(fetchMock.mock.calls[0][0]).toBe('/api/v1/workspaces/ws1/tasks/t1/people')
  })

  it('throws when they cannot be read', async () => {
    vi.stubGlobal('fetch', vi.fn().mockResolvedValue({ ok: false, status: 500, headers: new Headers() }))

    await expect(getTaskPeople('ws1', 't1')).rejects.toThrow('Failed to fetch people')
  })
})

describe('who did it, in the trajectory and on reactions', () => {
  const request = (id, minute, personName, toolCallId) => ({
    id, sender: 'agent', createdAt: `2026-09-22T07:0${minute}:00Z`, personName,
    metadata: { type: 'permission_request', toolName: 'ls', inputPreview: '-l', status: 'allow', toolCallId },
  })
  const call = (id, minute, status = 'allowed') => ({ id, toolName: 'ls', inputPreview: '-l', status, createdAt: `2026-09-22T07:0${minute}:00Z` })

  it('gives a call who answered its own request, never one nobody asked about', () => {
    const entries = buildTrajectory([request('p1', 3, 'Ada', 'c2')], [call('c2', 2), call('c1', 1, 'auto_allowed')])

    expect(entries.map((e) => [e.raw.id, e.raw.personName])).toEqual([['c1', undefined], ['c2', 'Ada']])
  })

  it('names no call for a request that says which of none', () => {
    const entries = buildTrajectory([request('p1', 3, 'Ada')], [call('c1', 2)])

    expect(entries.map((e) => e.raw.personName)).toEqual([undefined])
  })

  it('names the writer of a person\'s message', () => {
    const [mine, hers] = buildTrajectory([
      { id: 'm1', sender: 'human', text: 'a', createdAt: '2026-09-22T07:00:00Z' },
      { id: 'm2', sender: 'human', text: 'b', createdAt: '2026-09-22T07:01:00Z', personName: 'Ada' },
    ], [])

    expect([mine.label, hers.label]).toEqual(['You', 'Ada'])
  })

  it('names who reacted', () => {
    const [badge] = summarizeReactions([{ text: '👍', sender: 'human' }, { text: '👍', sender: 'human', personName: 'Ada' }])

    expect(badge.label).toBe('You and Ada reacted 👍')
  })
})
