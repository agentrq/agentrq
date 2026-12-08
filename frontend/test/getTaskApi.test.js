// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

import { describe, it, expect, vi, afterEach } from 'vitest'

import { getTask } from '../src/api'

function serve(body, status = 200) {
  vi.stubGlobal('fetch', vi.fn(() => Promise.resolve(new Response(typeof body === 'string' ? body : JSON.stringify(body), { status }))))
}

afterEach(() => vi.unstubAllGlobals())

describe('getTask', () => {
  it('reads the task', async () => {
    serve({ task: { id: 't1' } })
    expect(await getTask('ws1', 't1')).toEqual({ task: { id: 't1' } })
  })

  it('says where a task that moved since the link was made is now', async () => {
    serve({ error: { message: 'the task moved to another workspace', code: 404, workspaceId: 'ws2' } }, 404)
    await expect(getTask('ws1', 't1')).rejects.toMatchObject({ message: 'Failed to fetch task', movedTo: 'ws2' })
  })

  it('names no workspace for a task that is not found anywhere', async () => {
    serve({ error: { message: 'not found', code: 404 } }, 404)
    const err = await getTask('ws1', 't1').catch((e) => e)
    expect(err.message).toBe('Failed to fetch task')
    expect(err.movedTo).toBeUndefined()
  })

  it('names no workspace when a not found has no JSON body', async () => {
    serve('gone', 404)
    expect((await getTask('ws1', 't1').catch((e) => e)).movedTo).toBeUndefined()
  })

  it('does not read the body of any other refusal', async () => {
    serve({ error: { message: 'internal server error', code: 500, workspaceId: 'ws2' } }, 500)
    expect((await getTask('ws1', 't1').catch((e) => e)).movedTo).toBeUndefined()
  })
})
