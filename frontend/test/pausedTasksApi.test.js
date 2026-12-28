// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

import { describe, it, expect, vi, afterEach } from 'vitest'
import { fetchPausedTasks, startPausedTasks } from '../src/api'

function serve(status, body) {
  const fetch = vi.fn(() => Promise.resolve(new Response(JSON.stringify(body), { status })))
  vi.stubGlobal('fetch', fetch)
  return fetch
}

describe('the paused work API', () => {
  afterEach(() => vi.unstubAllGlobals())

  it('reads the list and starts by id or all, at relative URLs', async () => {
    const fetch = serve(200, { tasks: [], total: 0 })
    expect(await fetchPausedTasks()).toEqual({ tasks: [], total: 0 })
    await startPausedTasks({ taskIds: ['a'] }).catch(() => {})
    await startPausedTasks({ all: true }).catch(() => {})
    await startPausedTasks().catch(() => {})
    expect(fetch.mock.calls.map(([url, o]) => [url, o?.body])).toEqual([
      ['/api/v1/account/paused-tasks', undefined],
      ['/api/v1/account/paused-tasks/start', '{"taskIds":["a"]}'],
      ['/api/v1/account/paused-tasks/start', '{"all":true}'],
      ['/api/v1/account/paused-tasks/start', '{}'],
    ])
  })

  it('refuses with what the server said, and its status', async () => {
    serve(403, { error: { message: 'only an admin of this account can do this' } })
    for (const call of [fetchPausedTasks, startPausedTasks]) {
      const err = await call().catch((e) => e)
      expect([err.message, err.status]).toEqual(['only an admin of this account can do this', 403])
    }
  })
})
