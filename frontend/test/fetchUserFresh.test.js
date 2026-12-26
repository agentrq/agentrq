// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

import { afterEach, describe, expect, it, vi } from 'vitest'
import { fetchUser } from '../src/api'

afterEach(() => vi.unstubAllGlobals())

describe('fetchUser', () => {
  it('answers the user it read, until it is asked for the one signed in now', async () => {
    const ids = ['ada', 'root']
    const fetch = vi.fn(async () => new Response(JSON.stringify({ id: ids.shift() }), { status: 200 }))
    vi.stubGlobal('fetch', fetch)

    expect((await fetchUser()).id).toBe('ada')
    expect((await fetchUser()).id).toBe('ada')
    expect((await fetchUser({ fresh: true })).id).toBe('root')
    expect((await fetchUser()).id).toBe('root')
    expect(fetch).toHaveBeenCalledTimes(2)
  })
})
