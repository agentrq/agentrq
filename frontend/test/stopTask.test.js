// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

import { beforeEach, describe, expect, it, vi } from 'vitest'

import { sendHeldMessage, stopTask } from '../src/api'

describe('stopTask', () => {
  beforeEach(() => {
    vi.unstubAllGlobals()
  })

  it('asks the server to stop the task, and reports what happened', async () => {
    const fetchMock = vi.fn().mockResolvedValue({
      ok: true,
      status: 200,
      json: async () => ({ stopped: true, approvalsDenied: 0 }),
    })
    vi.stubGlobal('fetch', fetchMock)

    expect(await stopTask('ws1', 'task1')).toEqual({ stopped: true, approvalsDenied: 0 })
    expect(fetchMock).toHaveBeenCalledWith(
      '/api/v1/workspaces/ws1/tasks/task1/stop',
      { method: 'POST' },
    )
  })

  // An agent that could not be stopped had its pending command refused
  // instead — a different outcome, and the caller has to be able to tell.
  it('distinguishes a refused approval from an actual stop', async () => {
    vi.stubGlobal('fetch', vi.fn().mockResolvedValue({
      ok: true,
      status: 200,
      json: async () => ({ stopped: false, approvalsDenied: 1 }),
    }))

    expect(await stopTask('ws1', 'task1')).toEqual({ stopped: false, approvalsDenied: 1 })
  })

  // Being told the agent has no stop is the whole point of the refusal; a bare
  // "failed" would leave the human guessing at a task that is still running.
  it('reports the reason the server refused', async () => {
    vi.stubGlobal('fetch', vi.fn().mockResolvedValue({
      ok: false,
      status: 409,
      json: async () => ({ error: 'the connected agent does not support being stopped' }),
    }))

    await expect(stopTask('ws1', 'task1')).rejects.toMatchObject({
      message: 'the connected agent does not support being stopped',
      status: 409,
    })
  })

  it('still says something when the refusal carries no reason', async () => {
    vi.stubGlobal('fetch', vi.fn().mockResolvedValue({
      ok: false,
      status: 500,
      json: async () => { throw new Error('not json') },
    }))

    await expect(stopTask('ws1', 'task1')).rejects.toThrow('Failed to stop the task')
  })

  it('says to leave what waits, for Send Now', async () => {
    const fetchMock = vi.fn().mockResolvedValue({ ok: true, status: 200, json: async () => ({ stopped: true }) })
    vi.stubGlobal('fetch', fetchMock)

    await stopTask('ws1', 'task1', { keepWaiting: true })
    expect(fetchMock).toHaveBeenCalledWith('/api/v1/workspaces/ws1/tasks/task1/stop', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: '{"keepWaiting":true}',
    })
  })
})

describe('sendHeldMessage', () => {
  beforeEach(() => {
    vi.unstubAllGlobals()
  })

  const answering = (status, json) => {
    const fetchMock = vi.fn().mockResolvedValue({ ok: status === 200, status, json })
    vi.stubGlobal('fetch', fetchMock)
    return fetchMock
  }

  it('asks the server to send the message', async () => {
    const fetchMock = answering(200, async () => ({ task: { id: 'task1' } }))

    expect(await sendHeldMessage('ws1', 'task1', 'm1')).toEqual({ task: { id: 'task1' } })
    expect(fetchMock).toHaveBeenCalledWith('/api/v1/workspaces/ws1/tasks/task1/messages/m1/send', { method: 'POST' })
  })

  it.each([
    ['the reason given', async () => ({ error: { message: 'workspace is archived' } }), 'workspace is archived'],
    ['a plain reason', async () => ({ error: 'message not found' }), 'message not found'],
    ['no reason', async () => { throw new Error('not json') }, 'Failed to send the message'],
  ])('reports a refusal with %s', async (_, json, said) => {
    answering(409, json)
    await expect(sendHeldMessage('ws1', 'task1', 'm1')).rejects.toThrow(said)
  })
})
