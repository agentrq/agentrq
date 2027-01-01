// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

import { describe, it, expect, vi, afterEach } from 'vitest'
import { createPinia, setActivePinia } from 'pinia'
import { createApp, h, nextTick } from 'vue'

const replace = vi.fn()
const push = vi.fn()
vi.mock('vue-router', () => ({
  useRouter: () => ({ replace, push }),
  useRoute: () => ({ path: '/admin/hooks', query: {} }),
}))

// The sidebar's links, as plain anchors.
const RouterLink = { props: ['to'], setup: (props, { slots, attrs }) => () => h('a', { href: props.to, onClick: (e) => { e.preventDefault(); attrs.onClick?.(e) } }, slots.default?.()) }

import { adminLogin, adminLogout } from '../src/api'
import LoginView from '../src/views/LoginView.vue'
import AdminLayout from '../src/components/AdminLayout.vue'

// LoginView reads the platform store.
setActivePinia(createPinia())

// Answers by path.
function serve(routes) {
  const seen = []
  vi.stubGlobal('fetch', vi.fn((url, init) => {
    seen.push({ url, init })
    const [body, status, headers] = routes[url] ?? [{ error: 'not found' }, 404]
    return Promise.resolve(new Response(JSON.stringify(body), { status, headers }))
  }))
  return seen
}

const LOGIN = '/auth/admin/login'
const LOGOUT = '/auth/admin/logout'

const settle = () => new Promise((r) => setTimeout(r, 0))
const apps = []

afterEach(() => {
  apps.splice(0).forEach((app) => app.unmount())
  document.body.innerHTML = ''
  vi.unstubAllGlobals()
  vi.useRealTimers()
  replace.mockClear()
  push.mockClear()
})

// Relative, so they stay same-origin, and apart from the users' /api/v1.
describe('the admin calls', () => {
  it('signs in with the root access token', async () => {
    const seen = serve({ [LOGIN]: [{ token: 'jwt' }, 200] })
    await adminLogin('s3cret')
    expect(seen).toEqual([{ url: LOGIN, init: { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: '{"rootToken":"s3cret"}' } }])
  })

  it('says the token is wrong on a 401, and fails on anything else', async () => {
    serve({ [LOGIN]: [{ error: 'invalid root token' }, 401] })
    await expect(adminLogin('guess')).rejects.toThrow('Invalid root access token')
    serve({ [LOGIN]: [{ error: 'invalid payload' }, 400] })
    await expect(adminLogin('s3cret')).rejects.toThrow('Failed to sign in')
  })

  it('says how long to wait once the attempt is refused', async () => {
    serve({ [LOGIN]: [{ error: 'too many attempts' }, 429, { 'Retry-After': '540' }] })
    await expect(adminLogin('s3cret')).rejects.toThrow('Too many attempts. Try again in 9 minutes.')
    serve({ [LOGIN]: [{ error: 'too many attempts' }, 429, { 'Retry-After': '30' }] })
    await expect(adminLogin('s3cret')).rejects.toThrow('Try again in 1 minute.')
    serve({ [LOGIN]: [{ error: 'too many attempts' }, 429] })
    await expect(adminLogin('s3cret')).rejects.toThrow('Try again in 10 minutes.')
  })

  it('says it is the server\'s own page once taken for another site\'s', async () => {
    const answers = [403, 200]
    const sent = []
    vi.stubGlobal('fetch', vi.fn((url, init) => {
      sent.push(init.headers['X-Requested-With'])
      return Promise.resolve(new Response('{}', { status: answers.shift() }))
    }))
    await adminLogin('s3cret')
    expect(sent).toEqual([undefined, 'fetch'])
  })

  it('signs out', async () => {
    const seen = serve({ [LOGOUT]: [{ status: 'ok' }, 200] })
    await adminLogout()
    expect(seen).toEqual([{ url: LOGOUT, init: { method: 'POST' } }])
  })
})

const q = (el, test) => el.querySelector(`[data-test="${test}"]`)

async function mount(component, props = {}) {
  const el = document.createElement('div')
  document.body.append(el)
  const app = createApp({ render: () => h(component, props) })
  app.component('RouterLink', RouterLink)
  app.mount(el)
  apps.push(app)
  await settle()
  await nextTick()
  return el
}

describe('LoginView in admin mode', () => {
  // The public totals stream: nothing to follow in a test.
  function noStream() {
    vi.stubGlobal('EventSource', class { close() {} })
  }

  async function submit(el, token) {
    const input = el.querySelector('input[type="password"]')
    // The root token is no password a browser or manager may keep.
    expect([input.getAttribute('autocomplete'), input.getAttribute('data-1p-ignore'), input.getAttribute('data-lpignore'), input.getAttribute('data-form-type')]).toEqual(['new-password', '', 'true', 'other'])
    input.value = token
    input.dispatchEvent(new Event('input'))
    el.querySelector('form').dispatchEvent(new Event('submit'))
    await settle()
    await nextTick()
  }

  it('offers the root token alone, even where root sign-in is off for users', async () => {
    noStream()
    serve({ '/api/v1/auth/config': [{ rootLoginEnabled: false, githubLoginEnabled: true }, 200] })
    const el = await mount(LoginView, { admin: true })
    expect(el.textContent).toContain('Admin sign in')
    expect(el.querySelector('form')).not.toBeNull()
    expect(el.querySelector('a[href*="/auth/google/login"]')).toBeNull()
    expect(el.querySelector('a[href*="/auth/github/login"]')).toBeNull()
  })

  it('says what the operator has to set in place of the form, while the server has no usable root token', async () => {
    noStream()
    const closed = (el) => q(el, 'root-closed')?.textContent.trim()
    serve({ '/api/v1/auth/config': [{}, 200], '/auth/admin/config': [{ oidc: null, closed: true }, 200] })
    const el = await mount(LoginView, { admin: true })
    expect(closed(el)).toBe("The admin pages are closed until this server's operator sets AGENTRQ_AUTH_ROOT_ACCESS_TOKEN to a value of their own, such as one made with openssl rand -hex 24.")
    expect(el.querySelector('form')).toBeNull()
    expect(el.textContent).not.toContain('Paste the root access token')

    // Only the admin sign-in's own answer closes it, not root sign-in's.
    serve({ '/api/v1/auth/config': [{ rootLoginClosed: true }, 200], '/auth/admin/config': [{ oidc: null }, 200] })
    const open = await mount(LoginView, { admin: true })
    expect(closed(open)).toBeUndefined()
    expect(open.querySelector('form')).not.toBeNull()
  })

  it('signs in and opens Hooks', async () => {
    noStream()
    const seen = serve({ '/api/v1/auth/config': [{}, 200], [LOGIN]: [{ token: 'jwt' }, 200] })
    const el = await mount(LoginView, { admin: true })
    await submit(el, '  s3cret ')
    expect(seen.find((r) => r.url === LOGIN).init.body).toBe('{"rootToken":"s3cret"}')
    expect(push).toHaveBeenCalledWith('/admin/hooks')
  })

  it('shows a refusal and stays', async () => {
    noStream()
    serve({ '/api/v1/auth/config': [{}, 200], [LOGIN]: [{ error: 'invalid root token' }, 401] })
    const el = await mount(LoginView, { admin: true })
    await submit(el, 'guess')
    expect(el.textContent).toContain('Invalid root access token')
    expect(push).not.toHaveBeenCalled()
  })
})

describe('AdminLayout', () => {
  it('links the pages of the operator and signs out', async () => {
    const seen = serve({ [LOGOUT]: [{ status: 'ok' }, 200] })
    const el = await mount(AdminLayout)
    expect(el.querySelector('a[href="/admin/hooks"]').className).toContain('bg-gray-200')
    expect([...el.querySelectorAll('nav a')].map((a) => a.getAttribute('href'))).toEqual(['/admin/hooks', '/admin/config', '/admin/maintenance', '/admin/admins'])

    q(el, 'admin-logout').dispatchEvent(new MouseEvent('click'))
    await settle()
    expect(seen.at(-1).url).toBe(LOGOUT)
    expect(replace).toHaveBeenCalledWith('/admin/login')
  })

  it('opens the sidebar from the Menu button on a phone, and closes it on the overlay or a link', async () => {
    serve({})
    const el = await mount(AdminLayout)
    const nav = el.querySelector('nav')
    const open = async () => {
      q(el, 'admin-menu').dispatchEvent(new MouseEvent('click'))
      await nextTick()
      expect(nav.classList).toContain('flex')
    }
    expect(nav.classList).toContain('hidden')
    await open()
    q(el, 'admin-menu-overlay').dispatchEvent(new MouseEvent('click'))
    await nextTick()
    expect(nav.classList).toContain('hidden')
    expect(q(el, 'admin-menu-overlay')).toBeNull()

    await open()
    el.querySelector('a[href="/admin/hooks"]').dispatchEvent(new MouseEvent('click', { bubbles: true, cancelable: true }))
    await nextTick()
    expect(nav.classList).toContain('hidden')
  })

  it('starts with the sidebar collapsed to its icons, and expands it', async () => {
    serve({})
    const el = await mount(AdminLayout)
    const nav = q(el, 'admin-nav')
    const toggle = q(el, 'admin-collapse')
    expect(nav.classList).toContain('md:w-16')
    expect(nav.textContent).not.toContain('Hooks')
    expect(toggle.getAttribute('title')).toBe('Expand sidebar')
    expect(el.querySelector('a[href="/admin/hooks"]').getAttribute('title')).toBe('Hooks')
    expect(q(el, 'admin-logout').getAttribute('title')).toBe('Sign out')

    toggle.click()
    await nextTick()
    expect(nav.classList).toContain('md:w-64')
    expect(nav.textContent).toContain('Hooks')
    expect(nav.textContent).toContain('Sign out')
    expect(toggle.getAttribute('title')).toBe('Collapse sidebar')
    expect(el.querySelector('a[href="/admin/hooks"]').getAttribute('title')).toBeNull()
    expect(q(el, 'admin-logout').getAttribute('title')).toBeNull()

    // The open phone drawer shows the labels, collapsed or not.
    toggle.click()
    q(el, 'admin-menu').dispatchEvent(new MouseEvent('click'))
    await nextTick()
    expect(nav.textContent).toContain('Hooks')
  })

  it('scrolls the whole page on its surface, unless the page fills it', async () => {
    serve({})
    const el = await mount(AdminLayout)
    expect(q(el, 'admin-surface').classList).toContain('overflow-y-auto')
  })
})
