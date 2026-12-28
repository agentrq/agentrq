// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/** Which read of the accounts is kept. */
import { describe, it, expect, vi, beforeEach } from 'vitest'

import { useAccountList } from '../src/composables/useAccountList'
import { forgetPersonState } from '../src/utils/personState'

const { accounts, failed, read } = useAccountList()

// An add-on whose reads are answered by the test, one at a time.
function slow() {
  const answers = []
  return { answers, on: [{ name: 'a', accounts: () => new Promise((resolve, reject) => answers.push({ resolve, reject })) }] }
}

beforeEach(() => forgetPersonState({ gone: true }))

describe('the accounts read', () => {
  it('keeps the latest read, whichever answers last', async () => {
    const { answers, on } = slow()
    const first = read(on)
    const second = read(on)
    answers[1].resolve(['new'])
    answers[0].resolve(['old'])
    await Promise.all([first, second])
    expect(accounts.value).toEqual(['new'])
  })

  it('keeps nothing of a read begun for a forgotten person', async () => {
    vi.spyOn(console, 'error').mockImplementation(() => {})
    const { answers, on } = slow()
    const reads = [read(on)]
    forgetPersonState({ gone: true })
    answers[0].resolve(['theirs'])
    await reads[0]
    expect(accounts.value).toEqual([])

    reads[1] = read(on)
    forgetPersonState({ gone: true })
    answers[1].reject(new Error('late'))
    await reads[1]
    expect(failed.value).toBe(false)
  })

  it('lists nothing once no add-on gives a list, whatever answers later', async () => {
    const { answers, on } = slow()
    await read([{ name: 'a', accounts: async () => ['theirs'] }])
    const late = read(on)
    await read([])
    expect(accounts.value).toEqual([])
    answers[0].resolve(['late'])
    await late
    expect(accounts.value).toEqual([])
  })

  it('keeps what it had when a later read fails', async () => {
    vi.spyOn(console, 'error').mockImplementation(() => {})
    await read([{ name: 'a', accounts: async () => ['kept'] }])
    await read([{ name: 'a', accounts: async () => { throw new Error('away') } }])
    expect(accounts.value).toEqual(['kept'])
    expect(failed.value).toBe(true)
  })
})
