// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * The login page an MCP client's authorize step sends a signed-out person to:
 * every sign-in it offers returns them to the consent page, and nothing but
 * this origin is ever a return address.
 */

import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { createPinia, setActivePinia } from 'pinia'
import { createApp, h } from 'vue'
import { loginRedirect, providerLoginUrl, loginErrorMessage } from '../src/utils/loginRedirect'

const origin = 'https://app.agentrq.com'
const authorize = `${origin}/mcp/oauth2/authorize?client_id=a&state=b`

describe('loginRedirect', () => {
  it('keeps an address on this origin', () => {
    expect(loginRedirect(authorize, origin)).toBe(authorize)
    expect(loginRedirect('/workspaces/a', origin)).toBe(`${origin}/workspaces/a`)
  })

  it.each([
    ['another site', 'https://evil.example/steal'],
    ['a protocol-relative address', '//evil.example/steal'],
    ['a backslash trick', '/\\evil.example/steal'],
    ['another scheme', 'javascript:alert(1)'],
    ['the same host over http', 'http://app.agentrq.com/x'],
  ])('refuses %s', (_, raw) => {
    expect(loginRedirect(raw, origin)).toBeNull()
  })

  it('keeps an http(s) address whose host is an allowed domain', () => {
    const domains = ['App.Example.com', 'localhost:8080']
    expect(loginRedirect('https://app.example.com/after?x=1', origin, domains)).toBe('https://app.example.com/after?x=1')
    expect(loginRedirect('http://localhost:8080/cb', origin, domains)).toBe('http://localhost:8080/cb')
  })

  it.each([
    ['a longer host that starts with it', 'https://app.example.com.evil.example/'],
    ['the domain only in the query', 'https://evil.example/?https://app.example.com'],
    ['another port', 'https://app.example.com:444/'],
    ['another scheme', 'javascript://app.example.com/%0aalert(1)'],
  ])('refuses %s, though a domain is allowed', (_, raw) => {
    expect(loginRedirect(raw, origin, ['app.example.com'])).toBeNull()
  })

  it.each([
    ['nothing', undefined],
    ['an empty value', ''],
    ['a repeated parameter', ['/a', '/b']],
    ['an address that does not parse', 'http://[bad'],
  ])('is null for %s', (_, raw) => {
    expect(loginRedirect(raw, origin)).toBeNull()
  })
})

describe('providerLoginUrl', () => {
  it('carries the return address, encoded', () => {
    expect(providerLoginUrl('/api/v1/auth/github/login', authorize))
      .toBe(`/api/v1/auth/github/login?redirect_url=${encodeURIComponent(authorize)}`)
  })

  it('carries the region to sign up in', () => {
    expect(providerLoginUrl('/api/v1/auth/github/login', null, 'us')).toBe('/api/v1/auth/github/login?region=us')
    expect(providerLoginUrl('/api/v1/auth/github/login', authorize, 'us'))
      .toBe(`/api/v1/auth/github/login?redirect_url=${encodeURIComponent(authorize)}&region=us`)
  })

  it('is the bare route without one', () => {
    expect(providerLoginUrl('/api/v1/auth/github/login', null)).toBe('/api/v1/auth/github/login')
  })
})

describe('loginErrorMessage', () => {
  it('names what to do for each refusal the server sends back', () => {
    expect(loginErrorMessage('githubEmailUnverified')).toBe('Verify an email address on GitHub, then sign in again.')
    expect(loginErrorMessage('googleEmailUnverified')).toBe('Verify your email address with Google, then sign in again.')
    expect(loginErrorMessage('oauth2EmailUnverified')).toBe('Verify your email address with the sign-in provider, then sign in again.')
    expect(loginErrorMessage('signInExpired')).toBe("This sign-in can't be finished: it took too long, or wasn't started on this page. Start again.")
    expect(loginErrorMessage('signInFailed')).toBe('Sign-in failed. Try again.')
  })

  it.each([
    ['nothing', undefined],
    ['an unknown code', 'Your account is locked, call +1 555'],
    ['an inherited property', 'toString'],
    ['a repeated parameter', ['githubEmailUnverified']],
  ])('is empty for %s', (_, code) => {
    expect(loginErrorMessage(code)).toBe('')
  })
})

const route = { query: {} }
const push = vi.fn()
vi.mock('vue-router', () => ({ useRoute: () => route, useRouter: () => ({ push }) }))

const { default: LoginView } = await import('../src/views/LoginView.vue')

// LoginView reads the platform store.
setActivePinia(createPinia())

const settle = () => new Promise((r) => setTimeout(r, 0))
let app

async function mount({ query = {}, config = {}, answer, rootLogin = { ok: true } } = {}) {
  route.query = query
  vi.stubGlobal('fetch', vi.fn((url) => Promise.resolve(
    url.endsWith('/auth/config')
      ? answer ?? { ok: true, json: () => Promise.resolve(config) }
      : { headers: new Headers(), json: () => Promise.resolve({}), ...rootLogin },
  )))
  const el = document.createElement('div')
  document.body.appendChild(el)
  app = createApp({ render: () => h(LoginView) })
  app.mount(el)
  await settle()
  return el
}

const links = (el) => [...el.querySelectorAll('a[href*="/auth/"]')].map((a) => a.getAttribute('href'))

async function signInWithToken(el, token = 'root-token') {
  const input = el.querySelector('input[type=password]')
  input.value = token
  input.dispatchEvent(new Event('input'))
  el.querySelector('form').dispatchEvent(new Event('submit'))
  await settle()
}

beforeEach(() => {
  document.body.innerHTML = ''
  vi.clearAllMocks()
})
afterEach(() => {
  app?.unmount()
  vi.unstubAllGlobals()
})

describe('the login page', () => {
  const back = `${window.location.origin}/mcp/oauth2/authorize?client_id=a`

  // No public figures any more: the page says what AgentRQ is, and opens no
  // stream (jsdom has no EventSource, so following one would throw here).
  it('carries the tagline and no figures', async () => {
    const el = await mount({ config: { githubLoginEnabled: true } })
    expect(el.querySelector('aside').textContent.replace(/\s+/g, ' ')).toContain(
      'Self-learning, with distributed memory, shared skills and built-in project management.',
    )
    // The heading beside the form, and on a narrow screen the line under the name.
    const said = 'Task manager and orchestrator for AI agents'
    expect(el.querySelector('aside h2').textContent.replace(/\s+/g, ' ')).toBe(`${said}.`)
    expect([...el.querySelectorAll('p')].map((p) => p.textContent.trim())).toContain(said)
    expect(el.querySelector('dl')).toBeNull()
  })

  it('sends Google and GitHub back to the authorize step', async () => {
    const el = await mount({ query: { redirect_url: back }, config: { githubLoginEnabled: true } })
    const encoded = encodeURIComponent(back)
    expect(links(el)).toEqual([
      `/api/v1/auth/google/login?redirect_url=${encoded}`,
      `/api/v1/auth/github/login?redirect_url=${encoded}`,
    ])
  })

  it('drops a return address on another site', async () => {
    const el = await mount({ query: { redirect_url: 'https://evil.example/' }, config: { githubLoginEnabled: true } })
    expect(links(el)).toEqual(['/api/v1/auth/google/login', '/api/v1/auth/github/login'])
  })

  it('sends sign-ins to an allowed domain once the config has loaded', async () => {
    const away = 'https://app.example.com/after-login'
    const assign = vi.fn()
    vi.stubGlobal('location', { origin: window.location.origin, assign })
    const el = await mount({
      query: { redirect_url: away },
      config: { rootLoginEnabled: false, allowedRedirectDomains: ['app.example.com'] },
    })
    expect(links(el)).toEqual([`/api/v1/auth/google/login?redirect_url=${encodeURIComponent(away)}`])
    app.unmount()

    const root = await mount({
      query: { redirect_url: away },
      config: { rootLoginEnabled: true, allowedRedirectDomains: ['app.example.com'] },
    })
    await signInWithToken(root)
    expect(assign).toHaveBeenCalledWith(away)
  })

  it('returns a root-token sign-in to the authorize step', async () => {
    const assign = vi.fn()
    vi.stubGlobal('location', { origin: window.location.origin, assign })
    const el = await mount({ query: { redirect_url: back }, config: { rootLoginEnabled: true } })
    await signInWithToken(el)
    expect(assign).toHaveBeenCalledWith(back)
    expect(push).not.toHaveBeenCalled()
  })

  it('says why a provider sign-in was refused', async () => {
    const el = await mount({ query: { error: 'githubEmailUnverified' }, config: { githubLoginEnabled: true } })
    expect(el.querySelector('[role=alert]').textContent).toBe('Verify an email address on GitHub, then sign in again.')
    expect(links(el)).toEqual(['/api/v1/auth/google/login', '/api/v1/auth/github/login'])
  })

  it('offers each sign-in provider the operator added, with its icon or a key', async () => {
    const el = await mount({
      query: { redirect_url: back },
      config: { oauth2Providers: [
        { id: 'gitlab', name: 'GitLab', iconUrl: 'https://cdn.example/login-icons/abc' },
        { id: 'okta', name: 'Okta', iconUrl: '' },
      ] },
    })
    const encoded = encodeURIComponent(back)
    expect(links(el)).toEqual([
      `/api/v1/auth/google/login?redirect_url=${encoded}`,
      `/api/v1/auth/oauth2/gitlab/login?redirect_url=${encoded}`,
      `/api/v1/auth/oauth2/okta/login?redirect_url=${encoded}`,
    ])
    const buttons = [...el.querySelectorAll('[data-test="oauth2-login"]')]
    expect(buttons.map((b) => b.textContent.trim())).toEqual(['Continue with GitLab', 'Continue with Okta'])
    // A long name takes two lines, both centred.
    for (const b of buttons) expect(b.classList).toContain('text-center')
    const icon = buttons[0].querySelector('img')
    expect(icon.getAttribute('src')).toBe('https://cdn.example/login-icons/abc')
    expect(buttons[1].querySelector('img')).toBeNull()
    expect(buttons[1].querySelector('svg')).not.toBeNull()

    // An icon that does not load, such as in the desktop app, shows the key.
    icon.dispatchEvent(new Event('error'))
    await settle()
    expect(buttons[0].querySelector('img')).toBeNull()
    expect(buttons[0].querySelector('svg')).not.toBeNull()
  })

  it('offers no added provider on the admin sign-in', async () => {
    route.query = {}
    vi.stubGlobal('fetch', vi.fn(() => Promise.resolve({ json: () => Promise.resolve({ oauth2Providers: [{ id: 'gitlab', name: 'GitLab' }] }) })))
    const el = document.createElement('div')
    document.body.appendChild(el)
    app = createApp({ render: () => h(LoginView, { admin: true }) })
    app.mount(el)
    await settle()
    expect(el.querySelector('[data-test="oauth2-login"]')).toBeNull()
  })

  it('shows no message for a code it does not know', async () => {
    const el = await mount({ query: { error: 'anything at all' } })
    expect(el.querySelector('[role=alert]')).toBeNull()
  })

  it('says what the operator has to set in place of the root token form, and keeps the other ways to sign in', async () => {
    const config = { rootLoginEnabled: false, rootLoginClosed: true, githubLoginEnabled: false }
    const only = await mount({ config: { ...config, googleLoginEnabled: false } })
    expect(only.querySelector('[data-test="root-closed"]').textContent.trim()).toBe(
      'Nobody can sign in: AGENTRQ_AUTH_ROOT_ACCESS_TOKEN is not set, or is a public example. Set it to a secret (openssl rand -hex 24) and restart.'
    )
    expect(only.querySelector('form')).toBeNull()
    expect(only.querySelector('[data-test="no-sign-in"]')).toBeNull()

    // With another way to sign in, only root's is said to be closed.
    const closed = "Root sign-in is closed until this server's operator sets AGENTRQ_AUTH_ROOT_ACCESS_TOKEN to a value of their own, such as one made with openssl rand -hex 24."
    for (const other of [{ googleLoginEnabled: true }, { googleLoginEnabled: false, githubLoginEnabled: true }, { googleLoginEnabled: false, oauth2Providers: [{ id: 'acme', name: 'Acme' }] }]) {
      const el = await mount({ config: { ...config, ...other } })
      expect(el.querySelector('a[href*="/auth/"]')).not.toBeNull()
      expect(el.querySelector('[data-test="root-closed"]').textContent.trim()).toBe(closed)
    }

    const open = await mount({ config: { rootLoginEnabled: true } })
    expect(open.querySelector('[data-test="root-closed"]')).toBeNull()
  })

  it('sets the root token form apart only from another way to sign in', async () => {
    const config = { rootLoginEnabled: true, googleLoginEnabled: false }
    const only = await mount({ config })
    expect(only.querySelector('form')).not.toBeNull()
    expect(only.textContent).not.toContain('or use token')

    const google = await mount({ config: { ...config, googleLoginEnabled: true } })
    expect(google.textContent).toContain('or use token')
  })

  it('offers the root token, and no provider, when the config cannot be read', async () => {
    vi.spyOn(console, 'warn').mockImplementation(() => {})
    const el = await mount({ answer: { status: 500, json: () => Promise.reject(new SyntaxError('not JSON')) } })
    expect(el.querySelector('input[type=password]')).not.toBeNull()
    expect(links(el)).toEqual([])
    expect(el.querySelector('[data-test="no-sign-in"]')).toBeNull()
  })

  it('takes no config from an error answer', async () => {
    const el = await mount({ answer: { ok: false, status: 500, json: () => Promise.resolve({ error: 'failed' }) } })
    expect(el.querySelector('input[type=password]')).not.toBeNull()
    expect(el.querySelector('a[href*="/auth/google"]')).toBeNull()
  })

  it('asks a restarting server again, and says so meanwhile', async () => {
    vi.useFakeTimers()
    try {
      let restarting = true
      route.query = {}
      vi.stubGlobal('fetch', vi.fn(() => Promise.resolve(restarting
        ? { status: 502, json: () => Promise.reject(new SyntaxError('a proxy page')) }
        : { status: 200, json: () => Promise.resolve({ rootLoginEnabled: true, googleLoginEnabled: false }) })))
      const el = document.createElement('div')
      document.body.appendChild(el)
      app = createApp({ render: () => h(LoginView) })
      app.mount(el)
      await vi.advanceTimersByTimeAsync(0)
      expect(el.querySelector('[role=status]').textContent).toBe('The server is not available right now. Trying again…')
      expect(el.querySelector('input[type=password]')).toBeNull()
      restarting = false
      await vi.advanceTimersByTimeAsync(2000)
      expect(el.querySelector('input[type=password]')).not.toBeNull()
      expect(links(el)).toEqual([])
    } finally {
      vi.useRealTimers()
    }
  })

  it('says how long to wait once root sign-in has no tries left', async () => {
    const el = await mount({
      config: { rootLoginEnabled: true },
      rootLogin: { ok: false, status: 429, headers: new Headers({ 'Retry-After': '540' }), json: () => Promise.resolve({ error: 'too many attempts' }) },
    })
    await signInWithToken(el)
    expect(el.textContent).toContain('Too many attempts. Try again in 9 minutes.')
    expect(push).not.toHaveBeenCalled()
  })

  it('sends a pasted token without the spaces around it, and never an empty one', async () => {
    const el = await mount({ config: { rootLoginEnabled: true } })
    const sent = () => fetch.mock.calls.filter(([url]) => url.endsWith('/auth/root/login')).map(([, init]) => init.body)
    const header = () => fetch.mock.calls.at(-1)[1].headers['X-Requested-With']
    await signInWithToken(el, '   ')
    expect(sent()).toEqual([])
    await signInWithToken(el, ' root-token\t')
    expect(sent()).toEqual(['{"rootToken":"root-token"}'])
    // Over plain HTTP the server knows its own page by it.
    expect(header()).toBe('fetch')
  })

  it('says why a root-token sign-in failed', async () => {
    const el = await mount({
      config: { rootLoginEnabled: true },
      rootLogin: { ok: false, status: 401, json: () => Promise.resolve({ error: 'invalid root token' }) },
    })
    await signInWithToken(el)
    expect(el.textContent).toContain('invalid root token')
  })

  it('opens the app after a root-token sign-in with nowhere to return to', async () => {
    const el = await mount({ config: { rootLoginEnabled: true } })
    await signInWithToken(el)
    expect(push).toHaveBeenCalledWith('/')
  })
})
