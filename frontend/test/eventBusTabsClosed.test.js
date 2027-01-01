// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

// An account closed while tabs share their streams.

import { describe, it, expect, beforeEach, afterEach, vi } from 'vitest'

import { FakeEventSource, flush, tabHarness, ws } from './fakeTabs'

const tabs = tabHarness(vi)
const openTab = tabs.openTab

beforeEach(tabs.setup)
afterEach(tabs.teardown)

const closed = { message: 'This account is closed.', pages: ['/billing'] }
const user = (account) => ({ ok: true, status: 200, headers: new Headers(), json: () => Promise.resolve({ id: 'u', closed: account }) })

async function twoTabs() {
  const a = await openTab()
  a.bus('w')
  await flush()
  const b = await openTab()
  b.bus('w')
  await flush()
  return [a, b]
}

describe('an account closed behind a shared stream', () => {
  it('is heard by every tab, not only the one that holds the stream', async () => {
    const [a, b] = await twoTabs()
    tabs.fetchMock.mockResolvedValue(user(closed))

    FakeEventSource.live(ws('w'))[0].fail()
    await vi.waitFor(() => expect(b.closed.closedAccount.value).toEqual(closed))
    expect(a.closed.closedAccount.value).toEqual(closed)
  })

  it('has every tab told that the person has no account', async () => {
    await twoTabs()
    const told = vi.fn()
    window.addEventListener('agentrq:no-account', told)
    tabs.fetchMock.mockResolvedValue({ ...user(), json: () => Promise.resolve({ id: 'u', noAccount: { pages: ['/nowhere'] } }) })

    FakeEventSource.live(ws('w'))[0].fail()
    await vi.waitFor(() => expect(told).toHaveBeenCalledTimes(2))
    window.removeEventListener('agentrq:no-account', told)
  })

  it('is not noted for whoever is signed in after the check began', async () => {
    const [a, b] = await twoTabs()
    let answer
    tabs.fetchMock.mockReturnValue(new Promise((resolve) => { answer = resolve }))
    FakeEventSource.live(ws('w'))[0].fail()
    await flush()

    a.state.forgetPersonState()
    b.state.forgetPersonState()
    answer(user(closed))
    for (let i = 0; i < 5; i++) await flush()

    expect(a.closed.closedAccount.value).toBeNull()
    expect(b.closed.closedAccount.value).toBeNull()
  })
})
