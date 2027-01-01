// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * The line that says what going on agrees to: under the buttons that sign
 * somebody in, on a server whose operator names their terms, and nowhere else.
 */
import { afterEach, describe, expect, it, vi } from 'vitest'
import { createPinia, setActivePinia } from 'pinia'
import { createApp, h } from 'vue'

vi.mock('../addons/index.js', async () => ({ default: [(await import('./addOnFixture')).boards] }))
const route = { query: {} }
vi.mock('vue-router', () => ({ useRoute: () => route, useRouter: () => ({ push: vi.fn() }) }))

const { default: LoginView } = await import('../src/views/LoginView.vue')

setActivePinia(createPinia())

const TERMS = 'https://example.com/terms'
const PRIVACY = 'https://example.com/privacy'
const named = { termsUrl: TERMS, privacyUrl: PRIVACY }
const github = { githubLoginEnabled: true, googleLoginEnabled: false, rootLoginEnabled: true }

let app
async function mount(config, { props = {}, query = {} } = {}) {
  route.query = query
  vi.stubGlobal('fetch', vi.fn(() => Promise.resolve({ ok: true, json: () => Promise.resolve(config) })))
  const el = document.body.appendChild(document.createElement('div'))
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

const line = (el) => el.querySelector('[data-test="terms-line"]')
const text = (el) => line(el)?.textContent.replace(/\s+/g, ' ').trim()
const links = (el) => [...el.querySelectorAll('a[target="_blank"]')].map((a) => [a.textContent.trim(), a.getAttribute('href'), a.rel])

const FOOTER = [['Terms', 'https://agentrq.com/tos', 'noopener'], ['Privacy', 'https://agentrq.com/privacy', 'noopener']]

describe('the terms on the sign-in page', () => {
  it.each([['signing in', {}], ['signing up', { signUp: true }]])('are agreed to by %s', async (_, props) => {
    const el = await mount({ ...github, ...named }, { props })
    expect(text(el)).toBe('By continuing, you agree to the Terms of Service and the Privacy Policy.')
    // The footer names no others.
    expect(links(el)).toEqual([
      ['Terms of Service', TERMS, 'noopener'], ['Privacy Policy', PRIVACY, 'noopener'],
      ['Terms', TERMS, 'noopener'], ['Privacy', PRIVACY, 'noopener'],
    ])
  })

  it('stand under the last button and above the root token', async () => {
    const el = await mount({ ...github, ...named, boards: 'eu' })
    const order = [...el.querySelectorAll('a[href*="/auth/"], [data-test="terms-line"], input[type=password]')].map((n) => n.dataset.test ?? n.getAttribute('href') ?? 'token')
    expect(order).toEqual(['/api/v1/auth/github/login', 'board-sign-in', 'terms-line', 'token'])
  })

  it('are said without a privacy policy where none is named', async () => {
    const el = await mount({ ...github, termsUrl: TERMS, privacyUrl: '' })
    expect(text(el)).toBe('By continuing, you agree to the Terms of Service.')
    expect(links(el)).toEqual([['Terms of Service', TERMS, 'noopener'], ['Terms', TERMS, 'noopener']])
  })

  const US = { id: 'us', name: 'United States', appUrl: 'https://us.app.test' }
  it.each([
    ['the operator names no terms', { ...github, termsUrl: '', privacyUrl: '' }, {}],
    ['the operator names a privacy policy alone', { ...github, termsUrl: '', privacyUrl: PRIVACY }, {}],
    ['the server is older than the setting', github, {}],
    ['the admins sign in', { ...github, ...named }, { admin: true }],
  ])('are not said, and the footer stays as it was, when %s', async (_, config, props) => {
    const el = await mount(config, { props })
    expect(line(el)).toBeNull()
    expect(links(el)).toEqual(FOOTER)
  })

  it.each([
    ['nobody but root can sign in', { ...github, ...named, githubLoginEnabled: false }, {}],
    ['a region is chosen first', { ...github, ...named, regions: [US], region: 'us' }, { signUp: true }],
  ])('are not said when %s', async (_, config, props) => {
    expect(line(await mount(config, { props }))).toBeNull()
  })
})
