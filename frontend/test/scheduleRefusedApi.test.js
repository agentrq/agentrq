// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/** What a person is told when a task or a trigger is refused, as for its schedule. */

import { describe, it, expect, vi, afterEach } from 'vitest'
import { createEventTrigger, createTask, updateEventTrigger, updateScheduledTask } from '../src/api'

const WHY = 'invalid cron schedule: a time zone must be followed by 5 fields (minute hour dom month dow)'

describe('a refused schedule', () => {
  afterEach(() => vi.unstubAllGlobals())

  const answer = (status, message) => vi.stubGlobal('fetch', vi.fn(async () =>
    new Response(JSON.stringify({ error: { code: status, message } }), { status })))

  it.each([
    ['a new task', () => createTask('w1', 'T', 'b', 'agent', [], 'cron', 'TZ='), 'Failed to create task'],
    ['a scheduled task', () => updateScheduledTask('w1', 't1', 'T', 'b', 'agent', 'TZ=', false), 'Failed to update scheduled task'],
    ['a new trigger', () => createEventTrigger('e1', { title: 'T', cronSchedule: 'TZ=' }), 'Failed to create event trigger'],
    ['a trigger', () => updateEventTrigger('e1', 'g1', { title: 'T', cronSchedule: 'TZ=' }), 'Failed to update event trigger'],
  ])('is told in the server\'s words for %s, and a broken server in the page\'s', async (_, send, fallback) => {
    answer(400, WHY)
    await expect(send()).rejects.toThrow(WHY)
    answer(500, 'internal server error')
    await expect(send()).rejects.toThrow(fallback)
  })
})
