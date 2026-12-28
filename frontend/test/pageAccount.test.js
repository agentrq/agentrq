// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

import { readdirSync, readFileSync, statSync } from 'node:fs'
import { join, relative } from 'node:path'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { createApp, nextTick } from 'vue'

import PageAccountBanner from '../src/components/PageAccountBanner.vue'
import { createAuthedFetch } from '../src/composables/useAuthedFetch'
import {
  accountShown, namePageAccount, notePageAccount, pageAccount, refusal, refusalOf, renewedForThisPage, withPageAccountParam,
} from '../src/utils/pageAccount'
import { accountCacheKey } from '../src/utils/pageAccountNames'
import { forgetPersonState, lastShown } from '../src/utils/personState'
import { cacheUser } from '../src/composables/useLocalCache'

afterEach(() => forgetPersonState())

const answer = (status, reason, body) => new Response(JSON.stringify(body ?? {}), {
  status, headers: reason ? { 'X-AgentRQ-Refusal': reason } : {},
})

describe('the page\'s account', () => {
  it('adds nothing on one\'s own account', async () => {
    notePageAccount({ id: 'p' })
    const fetch = vi.fn().mockResolvedValue('res')
    const init = { method: 'POST' }
    await namePageAccount(fetch, '/api/v1')('/api/v1/workspaces', init)
    expect(fetch.mock.calls[0]).toEqual(['/api/v1/workspaces', init])
    expect(fetch.mock.calls[0][1]).toBe(init)
    expect(withPageAccountParam('/api/v1/events/stream')).toBe('/api/v1/events/stream')
    expect(cacheUser({ id: 'p' })).toBe('p')
  })

  it('names another on every call to the API, and nowhere else', async () => {
    notePageAccount({ id: 'p', accountId: 'a' })
    const fetch = vi.fn().mockResolvedValue('res')
    const named = namePageAccount(fetch, '/api/v1')
    await named('/api/v1/workspaces', { headers: { 'Content-Type': 'x' } })
    expect(fetch.mock.calls[0][1].headers.get('X-AgentRQ-Page-Account')).toBe('a')
    expect(fetch.mock.calls[0][1].headers.get('Content-Type')).toBe('x')
    await named('https://elsewhere.example.com/x')
    expect(fetch.mock.calls[1]).toEqual(['https://elsewhere.example.com/x', undefined])
    expect(withPageAccountParam('/s')).toBe('/s?pageAccount=a')
    expect(withPageAccountParam('/s?x=1')).toBe('/s?x=1&pageAccount=a')
    expect(cacheUser({ id: 'p', accountId: 'a' })).toBe('p+a')
  })

  it('keeps the first account read, and says so when a later one differs', () => {
    notePageAccount({ id: 'p', accountId: 'a' })
    notePageAccount({ id: 'p', accountId: 'a' })
    expect(refusal.value).toBe('')
    notePageAccount({ id: 'p' })
    expect(pageAccount()).toBe('a')
    expect(refusal.value).toBe('another_account')
    forgetPersonState()
    expect([pageAccount(), refusal.value]).toEqual(['', ''])
  })

  it('tells the refusals about the account from other answers', () => {
    expect(refusalOf(answer(409, 'another_account'))).toBe('another_account')
    expect(refusalOf(answer(403, 'account_not_allowed'))).toBe('account_not_allowed')
    expect(refusalOf(answer(409))).toBe('')
    expect(refusalOf(answer(403, 'another_account'))).toBe('')
    expect(refusalOf(undefined)).toBe('')
  })

  it('takes a renewal for its own account alone', async () => {
    notePageAccount({ accountId: 'a' })
    expect(await renewedForThisPage(answer(200, '', { accountId: 'a' }))).toBe(true)
    expect(await renewedForThisPage(answer(200, '', { status: 'ok' }))).toBe(false)
    expect(await renewedForThisPage(new Response('x'))).toBe(false)
  })

  it('caches another account\'s reads apart', () => {
    const plain = new Request('https://app.example.com/api/v1/workspaces')
    expect(accountCacheKey(plain)).toBe(plain)
    const named = new Request(plain, { headers: { 'X-AgentRQ-Page-Account': 'a' } })
    expect(accountCacheKey(named)).toBe('https://app.example.com/api/v1/workspaces?pageAccount=a')
  })
})

// Opened with an access token that aged out, the page has read nothing yet.
describe('a page that has read nobody', () => {
  it('is for the account its session is renewed on', async () => {
    const fetchImpl = vi.fn()
      .mockResolvedValueOnce(answer(401))
      .mockResolvedValueOnce(answer(200, '', { accountId: 'a' }))
      .mockResolvedValueOnce(answer(200))
    const fetch = createAuthedFetch({ fetchImpl, refreshUrl: '/r' })
    expect((await fetch('/x')).status).toBe(200)
    expect([pageAccount(), refusal.value]).toEqual(['a', ''])
  })

  it('takes the last account read here for its own until then', async () => {
    const storage = { getItem: () => 'a' }
    expect(accountShown(storage)).toBe('a')
    expect(accountShown({ getItem: () => { throw new Error('blocked') } })).toBe('')
    notePageAccount({})
    expect(accountShown(storage)).toBe('')
  })
})

describe('a call refused for its account', () => {
  const setup = (...answers) => {
    const fetchImpl = vi.fn()
    for (const a of answers) fetchImpl.mockResolvedValueOnce(a)
    lastShown.person = null
    return { fetchImpl, fetch: createAuthedFetch({ fetchImpl, refreshUrl: '/r' }) }
  }

  it('renews once and replays where that was for the page\'s account', async () => {
    notePageAccount({ accountId: 'a' })
    const { fetch, fetchImpl } = setup(answer(409, 'another_account'), answer(200, '', { accountId: 'a' }), answer(200))
    expect((await fetch('/x')).status).toBe(200)
    expect(fetchImpl).toHaveBeenCalledTimes(3)
    expect(refusal.value).toBe('')
  })

  it.each([
    ['the renewal is for another', [answer(409, 'another_account'), answer(200, '', { accountId: 'b' })], 'another_account', 409],
    ['the renewal fails', [answer(409, 'another_account'), answer(503)], 'another_account', 409],
    ['a session that aged out renews on another', [answer(401), answer(200, '', { accountId: 'b' })], 'another_account', 401],
    ['the account is no longer theirs', [answer(403, 'account_not_allowed')], 'account_not_allowed', 403],
    ['the renewal says so', [answer(401), answer(403, 'account_not_allowed')], 'account_not_allowed', 401],
    ['the replay is refused too', [answer(401), answer(200, '', { accountId: 'a' }), answer(409, 'another_account')], 'another_account', 409],
  ])('is not replayed where %s', async (_, answers, reason, status) => {
    notePageAccount({ accountId: 'a' })
    const { fetch, fetchImpl } = setup(...answers)
    expect((await fetch('/x', { method: 'POST' })).status).toBe(status)
    expect(fetchImpl).toHaveBeenCalledTimes(answers.length)
    expect(refusal.value).toBe(reason)
  })
})

describe('the notice', () => {
  it('shows nothing until refused, and reloads past the worker\'s copies', async () => {
    const env = { caches: { delete: vi.fn().mockResolvedValue(true) }, location: { reload: vi.fn() } }
    const el = document.createElement('div')
    const app = createApp(PageAccountBanner, { env })
    app.mount(el)
    expect(el.querySelector('[data-test="page-account-refused"]')).toBeNull()

    refusal.value = 'another_account'
    await nextTick()
    expect(el.textContent).toContain('This tab still shows another account.')
    refusal.value = 'account_not_allowed'
    await nextTick()
    expect(el.textContent).toContain('You can no longer work in this account.')

    el.querySelector('button').click()
    await vi.waitFor(() => expect(env.location.reload).toHaveBeenCalled())
    expect(env.caches.delete).toHaveBeenCalled()
    app.unmount()
  })

  // A reload alone would be refused again.
  it.each([
    ['the server switches', () => new Response('{"status":"ok"}')],
    ['it cannot', () => new Response('{}', { status: 503 })],
  ])('goes back to one\'s own account where %s', async (_, answered) => {
    const fetch = vi.fn().mockImplementation(async () => answered())
    vi.stubGlobal('fetch', fetch)
    const env = { caches: { delete: vi.fn().mockResolvedValue(true) }, location: { reload: vi.fn(), assign: vi.fn() } }
    const el = document.createElement('div')
    const app = createApp(PageAccountBanner, { env })
    app.mount(el)
    refusal.value = 'account_not_allowed'
    await nextTick()

    ;[...el.querySelectorAll('button')].find((b) => b.textContent.includes('your own account')).click()

    // Switched, the app starts again at its start; not switched, the page does.
    await vi.waitFor(() => expect(env.location.assign.mock.calls.length + env.location.reload.mock.calls.length).toBe(1))
    expect(env.location.assign.mock.calls).toEqual(answered().ok ? [['/']] : [])
    expect(fetch).toHaveBeenCalledWith('/api/v1/auth/refresh/account', expect.objectContaining({ method: 'POST', body: '{"accountId":""}' }))
    app.unmount()
    vi.unstubAllGlobals()
  })
})

// A call that goes around apiFetch carries no account and is not renewed: a new
// one goes through it, or says here why not.
describe('calls beside the one fetch', () => {
  const ALLOWED = {
    'api.js': 'the admin pages, their own session, and the switch of account',
    'views/LoginView.vue': 'before anybody is signed in',
    'App.vue': 'sign-out, which is public',
    'components/HtmlPageFrame.vue': 'a file by its address',
    'composables/usePano.js': 'a file by its address',
    'composables/useAttachmentDownload.js': 'a file by its address',
  }
  const src = join(__dirname, '../src')
  const files = (dir) => readdirSync(dir).flatMap((name) => {
    const path = join(dir, name)
    if (statSync(path).isDirectory()) return files(path)
    return /\.(js|vue)$/.test(name) ? [path] : []
  })

  it('are only the listed ones', () => {
    // `fetch(` called by itself: not a method, a longer name or a wrapper's own.
    const bare = /(?<![\w.])fetch\((?!\))/
    const found = files(src)
      .filter((path) => readFileSync(path, 'utf8').split('\n')
        .some((line) => bare.test(line) && !/^\s*(\/\/|\*)/.test(line) && !/read\(fetch\)|\(input, init\)/.test(line)))
      .map((path) => relative(src, path))
    expect(found.filter((path) => !(path in ALLOWED))).toEqual([])
  })
})
