// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * The sign-in and sign-up pages of a server that takes no new accounts: they
 * say so before anybody does anything, and where to sign up instead.
 */

import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { createPinia, setActivePinia } from 'pinia'
import { createApp } from 'vue'
import { createMemoryHistory, createRouter, RouterView } from 'vue-router'
import LoginView from '../src/views/LoginView.vue'

setActivePinia(createPinia())

const URL_ = 'https://app.example.com'
const SAID = `This server takes no new accounts. Sign up at ${URL_}`
const INVITED = 'If you were invited before, continue with the address the invitation was sent to.'
const US = { id: 'us', name: 'United States', appUrl: 'https://us.app.test' }
const EU = { id: 'eu', name: 'Europe', appUrl: 'https://eu.app.test' }
const OFF = { signUpsOff: true, signUpUrl: URL_, githubLoginEnabled: true, rootLoginEnabled: true }
const REGIONS = { ...OFF, regions: [US, EU], region: 'us' }

const settle = () => new Promise((r) => setTimeout(r, 0))
const text = (el) => el?.textContent.replace(/\s+/g, ' ').trim()
const providers = (el) => [...el.querySelectorAll('a[href*="/auth/"]')].map((a) => a.getAttribute('href'))
const box = (el) => el.querySelector('[data-test="sign-ups-off"]')
const invited = (el) => el.querySelector('[data-test="invited-before"]')
const other = (el) => el.querySelector('[data-test="other-page"]')
const links = (el) => [...el.querySelectorAll('li a')].map((a) => [text(a), a.getAttribute('href')])
let app

async function open(path, config) {
  vi.stubGlobal('fetch', vi.fn(() => Promise.resolve({ ok: true, json: () => Promise.resolve(config) })))
  const router = createRouter({
    history: createMemoryHistory(),
    routes: [
      { path: '/login', component: LoginView },
      { path: '/signup', component: LoginView, props: { signUp: true } },
      { path: '/admin/login', component: LoginView, props: { admin: true } },
    ],
  })
  await router.push(path)
  const el = document.body.appendChild(document.createElement('div'))
  app = createApp(RouterView)
  app.use(router)
  app.mount(el)
  await settle()
  return el
}

beforeEach(() => {
  document.body.innerHTML = ''
  vi.stubGlobal('location', { origin: 'https://us.app.test', assign: vi.fn() })
})
afterEach(() => {
  app?.unmount()
  vi.unstubAllGlobals()
})

describe('the sign-up page with sign-ups off', () => {
  it('says so in place of every way to sign up', async () => {
    const el = await open('/signup', OFF)
    expect(text(box(el))).toBe(`${SAID}${INVITED}`)
    expect(box(el).querySelector('a').getAttribute('href')).toBe(URL_)
    expect([...el.querySelectorAll('h1')].map(text)).toEqual(['Sign-ups are closed', 'Sign-ups are closed'])
    expect(text(el)).not.toContain('Set up your workspaces')
    expect(providers(el)).toEqual([])
    expect(el.querySelector('input')).toBeNull()
    expect(text(other(el))).toBe('Already have an account? Sign in')
  })

  it('names nowhere else when the admin does not', async () => {
    const el = await open('/signup', { ...OFF, signUpUrl: '' })
    expect(text(box(el))).toBe(`This server takes no new accounts.${INVITED}`)
    expect(box(el).querySelector('a[target]')).toBeNull()
  })

  it.each([
    ['/signup?redirect_url=/pano', OFF, '/login?redirect_url=https://us.app.test/pano'],
    ['/signup', REGIONS, '/signup?region=us'],
  ])('leads somebody invited from %s to the ways to sign in', async (path, config, to) => {
    const el = await open(path, config)
    expect(invited(el).querySelector('a').getAttribute('href')).toBe(to)
  })

  it('offers the other regions, which have a switch of their own', async () => {
    const el = await open('/signup', REGIONS)
    expect(text(box(el))).toContain(SAID)
    expect(el.querySelector('[data-test="region-chooser"]')).toBeNull()
    expect(links(el)).toEqual([['Sign up in Europe', 'https://eu.app.test/signup?region=eu']])
    expect(providers(el)).toEqual([])
  })

  it('lets somebody invited go on in the region they chose', async () => {
    const el = await open('/signup?region=us', REGIONS)
    expect(text(box(el))).toContain(INVITED)
    expect(invited(el).querySelector('a')).toBeNull()
    expect(providers(el)).toContain('/api/v1/auth/github/login?region=us')
  })
})

describe('the sign-in page with sign-ups off', () => {
  it('signs people in as before, and says it to who is new', async () => {
    const el = await open('/login', OFF)
    expect(box(el)).toBeNull()
    expect(providers(el)).toContain('/api/v1/auth/github/login')
    expect(text(other(el))).toBe(`New to AgentRQ? ${SAID}`)
  })

  it('says it once to somebody refused', async () => {
    const el = await open('/login?error=signUpsOff', OFF)
    expect(text(box(el))).toBe(SAID)
    expect(box(el).getAttribute('role')).toBe('alert')
    expect(other(el)).toBeNull()
    expect(providers(el)).toContain('/api/v1/auth/github/login')
  })

  it('leads who is refused to the region their account may be in', async () => {
    const el = await open('/login?error=signUpsOff', REGIONS)
    expect(links(el)).toEqual([['Sign in to Europe', 'https://eu.app.test/login']])
    expect(text(other(el))).toBe('New to AgentRQ? Sign up in another region')
  })

  it('leads who is new to the regions that may take them', async () => {
    const el = await open('/login', REGIONS)
    expect(text(other(el))).toBe(`New to AgentRQ? ${SAID} Sign up in another region`)
    expect([...other(el).querySelectorAll('a')].at(-1).getAttribute('href')).toBe('/signup')
  })

  it('still offers somebody invited an account in this region', async () => {
    const el = await open('/login?error=noAccountInRegion', REGIONS)
    expect(links(el)[0]).toEqual(['Create an account in United States', '/signup?region=us'])
    expect(box(el)).toBeNull()
  })

  it('says nothing to an admin, or where sign-ups are open', async () => {
    const admin = await open('/admin/login?error=signUpsOff', OFF)
    expect(text(admin)).not.toContain('no new accounts')
    app.unmount()
    const el = await open('/login', { ...OFF, signUpsOff: false })
    expect(text(el)).not.toContain('no new accounts')
  })
})
