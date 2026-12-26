// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/** Who the page takes to be signed in, when that changes without a reload. */

import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { fetchUser, forgetUser } from '../src/api'
import { createAuthGuard } from '../src/app'

const answer = (id) => new Response(JSON.stringify({ id }), { status: 200 })
const page = { meta: {} }
const login = { meta: { public: true } }

beforeEach(forgetUser)
afterEach(() => vi.unstubAllGlobals())

describe('the signed-in user', () => {
  it('is read again on the way in from a sign-in, once, and kept between pages', async () => {
    const fetch = vi.fn().mockResolvedValueOnce(answer('ada')).mockResolvedValueOnce(answer('root'))
    vi.stubGlobal('fetch', fetch)
    const guard = createAuthGuard()

    await guard(page, page)
    await guard(page, page)
    expect((await fetchUser()).id).toBe('ada')

    await guard(login, page)
    await guard(page, login)
    expect((await fetchUser()).id).toBe('root')
    expect(fetch).toHaveBeenCalledTimes(2)
  })

  it('is not the last person, whose read answers late', async () => {
    let late
    vi.stubGlobal('fetch', vi.fn().mockReturnValueOnce(new Promise((resolve) => { late = resolve })).mockResolvedValueOnce(answer('root')))
    const before = fetchUser()
    forgetUser()
    const now = fetchUser()
    late(answer('ada'))
    await before

    expect((await now).id).toBe('root')
    expect((await fetchUser()).id).toBe('root')
  })
})
