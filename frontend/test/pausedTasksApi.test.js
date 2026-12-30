// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

import { describe, it, expect, vi, afterEach } from 'vitest'
import { fetchPausedTasks, fetchPausedWork, startPausedTasks, startPausedWork } from '../src/api'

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

describe('the paused triggers and steps API', () => {
  afterEach(() => vi.unstubAllGlobals())

  it('reads them and starts by id or all, at relative URLs', async () => {
    const fetch = serve(200, { paused: [] })
    // An older server names nobody who left.
    expect(await fetchPausedWork()).toEqual({ paused: [], leftUserIds: [] })
    await startPausedWork({ triggerIds: ['a'] }).catch(() => {})
    await startPausedWork({ stepIds: ['b'] }).catch(() => {})
    await startPausedWork({ all: true }).catch(() => {})
    await startPausedWork().catch(() => {})
    expect(fetch.mock.calls.map(([url, o]) => [url, o?.body])).toEqual([
      ['/api/v1/account/paused-work', undefined],
      ['/api/v1/account/paused-work/start', '{"triggerIds":["a"]}'],
      ['/api/v1/account/paused-work/start', '{"stepIds":["b"]}'],
      ['/api/v1/account/paused-work/start', '{"all":true}'],
      ['/api/v1/account/paused-work/start', '{}'],
    ])
  })

  it('has none on a server without the route', async () => {
    serve(404, {})
    expect(await fetchPausedWork()).toEqual({ paused: [], total: 0, agentMade: [], hooks: [], slackChannels: [], leftUserIds: [] })
  })

  it('refuses with what the server said, and its status', async () => {
    serve(403, { error: { message: 'only an admin of this account can do this' } })
    for (const call of [fetchPausedWork, startPausedWork]) {
      const err = await call().catch((e) => e)
      expect([err.message, err.status]).toEqual(['only an admin of this account can do this', 403])
    }
  })
})
