// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/** A restart is one call, and one refused says why. */

import { it, expect, vi, afterEach } from 'vitest'
import { restartSession } from '../src/api.js'

afterEach(() => vi.unstubAllGlobals())

const answers = (ok, body) => {
  const fetch = vi.fn(async () => ({
    ok,
    status: ok ? 202 : 409,
    json: async () => {
      if (body === undefined) throw new Error('not JSON')
      return body
    },
  }))
  vi.stubGlobal('fetch', fetch)
  return fetch
}

it('posts the new terminal size and answers the new session', async () => {
  const fetch = answers(true, { session: { id: 's2' } })
  expect(await restartSession('s1', { cols: 100, rows: 30 })).toEqual({ session: { id: 's2' } })
  const [url, init] = fetch.mock.calls[0]
  expect(url).toContain('/sessions/s1/restart')
  expect(init.method).toBe('POST')
  expect(JSON.parse(init.body)).toEqual({ cols: 100, rows: 30 })

  await restartSession('s1')
  expect(JSON.parse(fetch.mock.calls[1][1].body)).toEqual({})
})

it('throws the reason the server gave, or that it failed', async () => {
  answers(false, { error: { code: 409, message: 'that machine is not connected' } })
  await expect(restartSession('s1')).rejects.toThrow('that machine is not connected')
  answers(false, { error: 'agents are off' })
  await expect(restartSession('s1')).rejects.toThrow('agents are off')
  answers(false)
  await expect(restartSession('s1')).rejects.toThrow('Failed to restart the session')
})
