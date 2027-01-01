// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * An add-on's place on the login page: its buttons after the server's own,
 * signed out, when the server's sign-in config offers them.
 */
import { afterEach, describe, expect, it, vi } from 'vitest'
import { createPinia, setActivePinia } from 'pinia'
import { createApp, h } from 'vue'

vi.mock('../addons/index.js', async () => {
  const { boards } = await import('./addOnFixture')
  return { default: [boards, { name: 'plain' }] }
})
const route = { query: {} }
vi.mock('vue-router', () => ({ useRoute: () => route, useRouter: () => ({ push: vi.fn() }) }))

const { signInOffers, signUpNotes } = await import('../src/addons')
const { default: LoginView } = await import('../src/views/LoginView.vue')
const { BoardNote, BoardSignIn } = await import('./addOnFixture')

setActivePinia(createPinia())

let app
async function mount(config, { props = {}, query = {} } = {}) {
  route.query = query
  vi.stubGlobal('fetch', vi.fn((url) => (config || !url.endsWith('/auth/config')
    ? Promise.resolve({ ok: true, json: () => Promise.resolve(config ?? {}) })
    : Promise.reject(new Error('offline')))))
  const el = document.createElement('div')
  document.body.appendChild(el)
  app = createApp({ render: () => h(LoginView, props) })
  app.component('RouterLink', { props: ['to'], render() { return h('a', this.$slots.default?.()) } })
  app.mount(el)
  await new Promise((r) => setTimeout(r, 0))
  return el
}
afterEach(() => {
  app?.unmount()
  document.body.innerHTML = ''
  vi.unstubAllGlobals()
})

const button = (el) => el.querySelector('[data-test="board-sign-in"]')
const none = { googleLoginEnabled: false, githubLoginEnabled: false, oauth2Providers: [], rootLoginEnabled: false }

describe('signInOffers', () => {
  it('is what the add-ons offer by the config', () => {
    expect(signInOffers({ boards: 'eu' })).toEqual([{ name: 'boards', component: BoardSignIn }])
    expect(signInOffers({})).toEqual([])
    expect(signInOffers(null)).toEqual([])
    expect(signInOffers({ boards: 'eu' }, [])).toEqual([])
  })
})

describe('an add-on on the login page', () => {
  it('draws its button, told where to go after', async () => {
    const back = `${window.location.origin}/mcp/oauth2/authorize?client_id=a`
    const el = await mount({ ...none, boards: 'eu' }, { query: { redirect_url: back } })
    expect(button(el).getAttribute('href')).toBe('/api/v1/auth/boards/eu/login')
    expect(button(el).dataset).toMatchObject({ redirect: back, signUp: 'false' })
    expect(button(el).dataset.region).toBeUndefined()
    // It is a way to sign in.
    expect(el.querySelector('[data-test="no-sign-in"]')).toBeNull()
  })

  it('is never given an address on another site', async () => {
    const el = await mount({ ...none, boards: 'eu' }, { query: { redirect_url: 'https://evil.example/' } })
    expect(button(el).dataset.redirect).toBeUndefined()
  })

  it('stands after the server\'s own buttons and before the root token', async () => {
    const el = await mount({ githubLoginEnabled: true, rootLoginEnabled: true, boards: 'eu' })
    const order = [...el.querySelectorAll('a[href*="/auth/"], input[type=password]')].map((n) => n.getAttribute('href') ?? 'token')
    expect(order).toEqual(['/api/v1/auth/github/login', '/api/v1/auth/boards/eu/login', 'token'])
  })

  it('is told the region signed up in', async () => {
    const US = { id: 'us', name: 'United States', appUrl: 'https://us.app.test' }
    const config = { ...none, boards: 'eu', regions: [US], region: 'us' }
    let el = await mount(config, { props: { signUp: true }, query: { region: 'us' } })
    expect(button(el).dataset).toMatchObject({ region: 'us', signUp: 'true' })
    app.unmount()
    el = await mount(config, { props: { signUp: true } })
    expect(button(el)).toBeNull()
  })

  it.each([
    ['the config offers nothing of it', none, {}],
    ['the admins sign in', { ...none, boards: 'eu' }, { admin: true }],
    ['the config could not be read', null, {}],
  ])('draws nothing when %s', async (_, config, props) => {
    const el = await mount(config, { props })
    expect(button(el)).toBeNull()
  })

  it('leaves the page saying there is no way in without it', async () => {
    const el = await mount(none)
    expect(el.querySelector('[data-test="no-sign-in"]')).not.toBeNull()
  })
})

describe("an add-on's line on what signing up means", () => {
  const note = (el) => el.querySelector('[data-test="board-note"]')
  const github = { ...none, githubLoginEnabled: true }
  const US = { id: 'us', name: 'United States', appUrl: 'https://us.app.test' }
  const regions = { regions: [US], region: 'us' }

  it('is every bundled add-on\'s', () => {
    expect(signUpNotes()).toEqual([BoardNote])
    expect(signUpNotes([])).toEqual([])
  })

  it.each([
    ['signing up', github, { signUp: true }, {}],
    ['signing in, where that makes an account too', github, {}, {}],
    ['signing up in a region', { ...github, ...regions }, { signUp: true }, { region: 'us' }],
    ['signing up once invited', { ...github, signUpsOff: true, ...regions }, { signUp: true }, { region: 'us' }],
  ])('is drawn when %s', async (_, config, props, query) => {
    expect(note(await mount(config, { props, query }))).not.toBeNull()
  })

  it('stands under the buttons and the terms, above the root token', async () => {
    const el = await mount({ ...github, rootLoginEnabled: true, termsUrl: 'https://example.com/terms' })
    const order = [...el.querySelectorAll('a[href*="/auth/"], [data-test="terms-line"], [data-test="board-note"], input[type=password]')].map((n) => n.dataset.test ?? n.getAttribute('href') ?? 'token')
    expect(order).toEqual(['/api/v1/auth/github/login', 'terms-line', 'board-note', 'token'])
  })

  it.each([
    ['the admins sign in', github, { admin: true }, {}],
    ['a region\'s accounts sign in', { ...github, ...regions }, {}, {}],
    ['sign-ups are closed', { ...github, signUpsOff: true }, {}, {}],
    ['a region is chosen first', { ...github, ...regions }, { signUp: true }, {}],
    // It is no way to sign in.
    ['nobody but root can sign in', none, {}, {}],
  ])('is not drawn when %s', async (_, config, props, query) => {
    const el = await mount(config, { props, query })
    expect(note(el)).toBeNull()
    if (config === none) expect(el.querySelector('[data-test="no-sign-in"]')).not.toBeNull()
  })
})
