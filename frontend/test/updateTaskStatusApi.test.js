// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

import { describe, it, expect, vi, afterEach } from 'vitest'
import { respondToTask, updateTaskStatus } from '../src/api.js'
import { ongoingTaskLink } from '../src/utils/ongoingTask.js'

describe('updateTaskStatus', () => {
  afterEach(() => vi.unstubAllGlobals())

  it('throws the reason the server refused the move with', async () => {
    const reason = 'another task is already ongoing in this workspace'
    vi.stubGlobal('fetch', vi.fn().mockResolvedValue({ ok: false, status: 409, json: async () => ({ error: { message: reason, code: 409 } }) }))
    await expect(updateTaskStatus('w1', 't1', 'ongoing')).rejects.toThrow(reason)
  })

  it('carries the task in the way, for the toast to link to', async () => {
    const ongoingTask = { id: 't2', workspaceId: 'w1', title: 'Fix the login', more: 0 }
    vi.stubGlobal('fetch', vi.fn().mockResolvedValue({ ok: false, status: 409, json: async () => ({ error: { message: '«Fix the login» is still ongoing', code: 409, ongoingTask } }) }))
    const error = await updateTaskStatus('w1', 't1', 'ongoing').catch((e) => e)
    expect(ongoingTaskLink(error)).toEqual({ taskId: 't2', workspaceId: 'w1', label: 'View the ongoing task' })
  })

  it('links nowhere for any other error', async () => {
    vi.stubGlobal('fetch', vi.fn().mockResolvedValue({ ok: false, status: 409, json: async () => ({ error: { message: 'no', code: 409 } }) }))
    const error = await updateTaskStatus('w1', 't1', 'ongoing').catch((e) => e)
    expect(ongoingTaskLink(error)).toBeNull()
  })

  it('says which task refused an approval, and nothing new for another refusal', async () => {
    const ongoingTask = { id: 't2', workspaceId: 'w1', title: 'Fix the login', more: 0 }
    const answer = (error) => vi.fn().mockResolvedValue({ ok: false, status: 409, json: async () => ({ error }) })
    vi.stubGlobal('fetch', answer({ message: '«Fix the login» is still ongoing', code: 409, ongoingTask }))
    await expect(respondToTask('w1', 't1', 'allow')).rejects.toMatchObject({ message: '«Fix the login» is still ongoing', status: 409, ongoingTask })
    vi.stubGlobal('fetch', answer({ message: 'closed', code: 409 }))
    await expect(respondToTask('w1', 't1', 'allow')).rejects.toMatchObject({ message: 'Failed to respond to task', status: 409 })
  })

  it('never waits for the body of a refused message', async () => {
    vi.stubGlobal('fetch', vi.fn().mockResolvedValue({ ok: false, status: 409, json: () => new Promise(() => {}) }))
    await expect(respondToTask('w1', 't1', 'text', 'hi')).rejects.toMatchObject({ message: 'Failed to respond to task', status: 409 })
  })

  it('says of files the server refused for their size that they were too large', async () => {
    vi.stubGlobal('fetch', vi.fn(async () => new Response('{}', { status: 413 })))
    await expect(respondToTask('w1', 't1', 'text', 'hi')).rejects.toMatchObject({ message: 'its files are larger than this server takes', status: 413 })
  })

  it('falls back to its own words when the server gave none', async () => {
    vi.stubGlobal('fetch', vi.fn().mockResolvedValue({ ok: false, status: 502, json: async () => { throw new Error('not json') } }))
    await expect(updateTaskStatus('w1', 't1', 'ongoing')).rejects.toThrow('Failed to update task status')
  })
})
