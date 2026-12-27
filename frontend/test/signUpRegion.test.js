// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * Signing up and in on a server with regions: the region is chosen before any
 * provider is offered, and someone with no account here is shown the others.
 */

import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { createPinia, setActivePinia } from 'pinia'
import { createApp } from 'vue'
import { createMemoryHistory, createRouter, RouterView } from 'vue-router'
import LoginView from '../src/views/LoginView.vue'
import { lastRegion, readRegions } from '../src/utils/regions'

// LoginView reads the platform store.
setActivePinia(createPinia())

const US = { id: 'us', name: 'United States', appUrl: 'https://us.app.test' }
const EU = { id: 'eu', name: 'Europe', appUrl: 'https://eu.app.test' }
const inUS = { regions: [US, EU], region: 'us', githubLoginEnabled: true }

describe('readRegions', () => {
  it('is empty without regions', () => {
    const none = { current: null, all: [], others: [] }
    expect(readRegions(undefined)).toEqual(none)
    expect(readRegions({ regions: [], region: '' })).toEqual(none)
    expect(readRegions({ regions: [EU], region: 'us' })).toEqual(none)
  })

  it('leaves out another region that has no address', () => {
    const own = { ...US, appUrl: '' }
    expect(readRegions({ regions: [own, EU, { id: 'ap', name: 'Asia', appUrl: '' }], region: 'us' }))
      .toEqual({ current: own, all: [own, EU], others: [EU] })
  })
})

describe('lastRegion', () => {
  const offered = [{ id: 'us' }, { id: 'eu-1' }]

  it('reads the hint among other cookies', () => {
    expect(lastRegion(offered, 'a=b; agentrq_region=eu-1; c=d')).toBe('eu-1')
    expect(lastRegion(offered, 'agentrq_region=us')).toBe('us')
  })

  it('takes the first that names a region offered here, past a parent domain\'s', () => {
    expect(lastRegion(offered, 'agentrq_region=ap; agentrq_region=us; agentrq_region=eu-1')).toBe('us')
  })

  it.each(['', 'not_agentrq_region=eu-1', 'agentrq_region=<b>', 'agentrq_region=ap'])('is empty for %j', (cookies) => {
    expect(lastRegion(offered, cookies)).toBe('')
  })
})

const settle = () => new Promise((r) => setTimeout(r, 0))
const text = (el) => el?.textContent.replace(/\s+/g, ' ').trim()
const providers = (el) => [...el.querySelectorAll('a[href*="/auth/"]')].map((a) => a.getAttribute('href'))
const picked = (el) => el.querySelector('input:checked')?.value
let app
let router
let assign

async function open(path, config = inUS) {
  vi.stubGlobal('fetch', vi.fn(() => Promise.resolve({ ok: true, json: () => Promise.resolve(config) })))
  router = createRouter({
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

async function choose(el, id) {
  if (id) {
    const input = el.querySelector(`[data-test="region-${id}"] input`)
    input.checked = true
    input.dispatchEvent(new Event('change'))
    await settle()
  }
  el.querySelector('[data-test="region-chooser"]').dispatchEvent(new Event('submit', { cancelable: true }))
  await settle()
  await settle()
}

beforeEach(() => {
  document.body.innerHTML = ''
  assign = vi.fn()
  vi.stubGlobal('location', { origin: 'https://us.app.test', assign })
})
afterEach(() => {
  app?.unmount()
  document.cookie = 'agentrq_region=; max-age=0'
  vi.unstubAllGlobals()
})

describe('the sign-up page with regions', () => {
  it('asks for the region before it offers a provider, and picks none itself', async () => {
    const el = await open('/signup')
    expect(text(el.querySelector('legend'))).toBe('Choose your region')
    expect(providers(el)).toEqual([])
    expect(picked(el)).toBeUndefined()
    expect(document.activeElement).toBe(document.body)

    await choose(el)
    expect(text(el.querySelector('[data-test="field-error"]'))).toBe('Choose a region to continue.')
    await choose(el, 'us')
    expect(el.querySelector('[data-test="field-error"]')).toBeNull()
  })

  it('signs up here through every provider, and returns where the person was going', async () => {
    const back = encodeURIComponent('https://us.app.test/invite')
    const el = await open(`/signup?redirect_url=${back}`, { ...inUS, oauth2Providers: [{ id: 'okta', name: 'Okta', iconUrl: '' }] })
    await choose(el, 'us')
    expect(text(el.querySelector('[data-test="sign-up-region"]'))).toContain('Region: United States')
    expect(providers(el)).toEqual(['google', 'github', 'oauth2/okta'].map((p) => `/api/v1/auth/${p}/login?redirect_url=${back}&region=us`))
    expect(document.activeElement).toBe(el.querySelector('a[href*="/auth/"]'))
    expect(assign).not.toHaveBeenCalled()
  })

  it('puts the focus on the region picked, not the first one', async () => {
    const el = await open('/signup?region=us', { ...inUS, regions: [EU, US] })
    el.querySelector('[aria-label="Change region"]').click()
    await settle()
    await settle()
    expect(picked(el)).toBe('us')
    expect(document.activeElement).toBe(el.querySelector('[data-test="region-us"] input'))
  })

  it('lets the choice be changed, keeping it picked', async () => {
    const el = await open('/signup?region=us')
    el.querySelector('[aria-label="Change region"]').click()
    await settle()
    await settle()
    expect(router.currentRoute.value.fullPath).toBe('/signup')
    expect(picked(el)).toBe('us')
    expect(document.activeElement).toBe(el.querySelector('input:checked'))
  })

  it("opens another region's own sign-up page", async () => {
    const el = await open('/signup')
    await choose(el, 'eu')
    expect(assign).toHaveBeenCalledWith('https://eu.app.test/signup?region=eu')
    expect(providers(el)).toEqual([])
  })

  it('starts on the region last used, or the one in the address', async () => {
    document.cookie = 'agentrq_region=eu'
    expect(picked(await open('/signup'))).toBe('eu')
    app.unmount()
    document.cookie = 'agentrq_region=gone'
    expect(picked(await open('/signup'))).toBeUndefined()
    app.unmount()
    expect(picked(await open('/signup?region=eu'))).toBe('eu')
  })
})

describe('the sign-in page with regions', () => {
  it('makes no account, and links to the page that does', async () => {
    const el = await open('/login?redirect_url=/invite')
    expect(providers(el).every((href) => !href.includes('region='))).toBe(true)
    const link = el.querySelector('[data-test="other-page"] a')
    expect(text(link)).toBe('Create an account')
    expect(link.getAttribute('href')).toBe('/signup?redirect_url=https://us.app.test/invite')
  })

  it('links to no sign-up where no account can be made', async () => {
    const el = await open('/login', { ...inUS, googleLoginEnabled: false, githubLoginEnabled: false, rootLoginEnabled: true })
    expect(el.querySelector('input[type=password]')).not.toBeNull()
    expect(el.querySelector('[data-test="other-page"]')).toBeNull()
  })

  it('offers someone with no account here a sign-up here, or the other regions', async () => {
    const el = await open(`/login?error=noAccountInRegion&redirect_url=${encodeURIComponent('https://us.app.test/invite')}`)
    const panel = el.querySelector('[data-test="no-account"]')
    expect([...panel.querySelectorAll('p')].map(text)).toEqual(['No account in United States', 'Create one here, or sign in to the region your account is in.'])
    expect([...panel.querySelectorAll('li')].map(text)).toEqual(['Create an account in United States', 'Sign in to Europe'])
    expect([...panel.querySelectorAll('a')].map((a) => a.getAttribute('href'))).toEqual(['/signup?redirect_url=https://us.app.test/invite&region=us', 'https://eu.app.test/login'])
    expect(el.querySelector('[data-test="other-page"]')).toBeNull()

    // Someone invited, with no account yet, signs up and still lands on the invitation.
    panel.querySelector('a').click()
    await settle()
    await settle()
    expect(el.querySelector('[data-test="no-account"]')).toBeNull()
    expect(el.querySelector('[data-test="region-chooser"]')).toBeNull()
    const back = 'redirect_url=https%3A%2F%2Fus.app.test%2Finvite&region=us'
    expect(providers(el)).toEqual([`/api/v1/auth/google/login?${back}`, `/api/v1/auth/github/login?${back}`])
  })

  it('names no other region when there is none', async () => {
    const el = await open('/login?error=noAccountInRegion', { regions: [US], region: 'us' })
    expect([...el.querySelectorAll('[data-test="no-account"] p')].map(text)).toEqual(['No account in United States', 'Create one, or sign in with another account.'])
    expect([...el.querySelectorAll('[data-test="no-account"] li')].map(text)).toEqual(['Create an account in United States'])
  })

  it('offers the region last used when it is another one', async () => {
    document.cookie = 'agentrq_region=eu'
    const el = await open('/login')
    const line = el.querySelector('[data-test="last-region"]')
    expect(text(line)).toBe('You last used Europe. Sign in there')
    expect(line.querySelector('a').getAttribute('href')).toBe('https://eu.app.test/login')
    app.unmount()
    document.cookie = 'agentrq_region=us'
    expect((await open('/login')).querySelector('[data-test="last-region"]')).toBeNull()
  })

  // A parent domain's hint beside this server's, which names this region.
  it('offers no other region when this one is the first named', async () => {
    const cookie = vi.spyOn(document, 'cookie', 'get').mockReturnValue('agentrq_region=us; agentrq_region=eu')
    expect((await open('/login')).querySelector('[data-test="last-region"]')).toBeNull()
    cookie.mockRestore()
  })

  it("leaves the operator's page alone", async () => {
    document.cookie = 'agentrq_region=eu'
    const el = await open('/admin/login?error=noAccountInRegion')
    for (const part of ['no-account', 'last-region', 'other-page', 'sign-up-region']) {
      expect(el.querySelector(`[data-test="${part}"]`)).toBeNull()
    }
    expect(el.querySelector('input[type=password]')).not.toBeNull()
  })

  // The browser has an address bar: another region is a link like any other,
  // and the desktop app's move is never offered or resumed.
  it('leaves the move to another region to the desktop app', async () => {
    sessionStorage.setItem('agentrq:region-page', '/signup?region=eu')
    const el = await open('/login?error=noAccountInRegion&chooseRegion=1')
    expect(router.currentRoute.value.path).toBe('/login')
    expect(sessionStorage.getItem('agentrq:region-page')).toBe('/signup?region=eu')
    expect(el.querySelector('[data-test="sign-in-region"]')).toBeNull()
    expect(el.querySelector('[data-test="region-chooser"]')).toBeNull()

    const link = el.querySelector('[data-test="no-account"] a[href^="https://eu"]')
    // Added after the app's own handler, so it runs after it: it reads what the
    // app did, then stops jsdom navigating.
    let preventedByApp
    link.addEventListener('click', (e) => { preventedByApp = e.defaultPrevented; e.preventDefault() }, { once: true })
    link.dispatchEvent(new MouseEvent('click', { cancelable: true }))
    expect(preventedByApp).toBe(false)
    sessionStorage.clear()
  })
})

describe('without regions', () => {
  it('signs up straight away', async () => {
    const el = await open('/signup', { regions: [], region: '' })
    expect(el.querySelector('[data-test="region-chooser"]')).toBeNull()
    expect(providers(el)).toEqual(['/api/v1/auth/google/login'])
    expect(text(el.querySelector('[data-test="other-page"]'))).toBe('Already have an account? Sign in')
  })

  it('leaves the sign-in page as it was', async () => {
    document.cookie = 'agentrq_region=eu'
    const el = await open('/login?error=noAccountInRegion', { regions: [], region: '' })
    for (const part of ['no-account', 'last-region', 'other-page']) {
      expect(el.querySelector(`[data-test="${part}"]`)).toBeNull()
    }
    expect(el.querySelector('[role=alert]')).toBeNull()
  })
})

describe('RegionChooser', () => {
  it('offers each region by name, picking none itself, and reports the id chosen', async () => {
    const { default: RegionChooser } = await import('../src/components/RegionChooser.vue')
    const { h, ref } = await import('vue')
    const picked = ref('')
    const el = document.body.appendChild(document.createElement('div'))
    app = createApp(() => h(RegionChooser, { regions: [US, EU], modelValue: picked.value, 'onUpdate:modelValue': (v) => { picked.value = v }, error: picked.value ? '' : 'Pick one.' }))
    app.mount(el)
    expect(text(el.querySelector('legend'))).toBe('Choose your region')
    expect([...el.querySelectorAll('label')].map(text)).toEqual(['United States', 'Europe'])
    expect(picked.value).toBe('')
    expect(text(el.querySelector('[data-test="field-error"]'))).toBe('Pick one.')
    const input = el.querySelector('[data-test="region-eu"] input')
    input.checked = true
    input.dispatchEvent(new Event('change'))
    await settle()
    expect(picked.value).toBe('eu')
    expect(el.querySelector('[data-test="field-error"]')).toBeNull()
  })
})

// The desktop app talks to one region's address and has no address bar: it
// moves its profile to another region through the shell, which reloads it.
describe('in the desktop app', () => {
  let save
  let locked
  beforeEach(async () => {
    setActivePinia(createPinia())
    const { usePlatformStore } = await import('../src/stores/platformStore')
    usePlatformStore().setPlatform('desktop')
    save = vi.fn(async () => ({ ok: true }))
    locked = false
    window.agentrq = { connection: { save, get: async () => ({ configured: true, locked }) } }
    sessionStorage.clear()
  })
  afterEach(() => {
    delete window.agentrq
    setActivePinia(createPinia())
  })

  it('says which region it signs in to, and moves to another with Change', async () => {
    const el = await open('/login')
    const row = el.querySelector('[data-test="sign-in-region"]')
    expect(text(row)).toBe('Region: United StatesChange')
    expect(row.querySelector('a').getAttribute('aria-label')).toBe('Change region')

    row.querySelector('a').click()
    await settle()
    await settle()
    expect(router.currentRoute.value.fullPath).toBe('/login?chooseRegion=1')
    expect(text(el.querySelector('legend'))).toBe("Choose your account's region")
    expect(text(el.querySelector('[data-test="region-chooser"] p'))).toBe('Your account is in the region you signed up in.')
    expect(picked(el)).toBe(undefined)

    await choose(el, 'us')
    expect(router.currentRoute.value.fullPath).toBe('/login')
    expect(save).not.toHaveBeenCalled()

    await router.push('/login?chooseRegion=1')
    await settle()
    await choose(el, 'eu')
    expect(save).toHaveBeenCalledWith('https://eu.app.test')
    expect(sessionStorage.getItem('agentrq:region-page')).toBe('/login')
    expect(assign).not.toHaveBeenCalled()
  })

  it('asks for a region before moving', async () => {
    const el = await open('/login?chooseRegion=1')
    await choose(el)
    expect(text(el.querySelector('[data-test="field-error"]'))).toBe('Choose a region to continue.')
    expect(save).not.toHaveBeenCalled()
  })

  it('signs up in another region by moving there, and opens its sign-up page after', async () => {
    const el = await open('/signup')
    await choose(el, 'eu')
    expect(save).toHaveBeenCalledWith('https://eu.app.test')
    expect(sessionStorage.getItem('agentrq:region-page')).toBe('/signup?region=eu')
    expect(assign).not.toHaveBeenCalled()

    // The shell reloads the window at its start page, which sends it here.
    app.unmount()
    const after = await open('/login', { regions: [US, EU], region: 'eu', githubLoginEnabled: true })
    await settle()
    expect(router.currentRoute.value.fullPath).toBe('/signup?region=eu')
    expect(sessionStorage.getItem('agentrq:region-page')).toBeNull()
    expect(text(after.querySelector('[data-test="sign-up-region"]'))).toBe('Region: EuropeChange')
  })

  it('opens no page it was not sent to', async () => {
    sessionStorage.setItem('agentrq:region-page', 'https://elsewhere.test/login')
    await open('/login')
    expect(router.currentRoute.value.fullPath).toBe('/login')
    expect(sessionStorage.getItem('agentrq:region-page')).toBeNull()
  })

  it('follows the other regions\' links by moving, not by leaving for the browser', async () => {
    const el = await open('/login?error=noAccountInRegion')
    const link = el.querySelector('[data-test="no-account"] a[href^="https://eu"]')
    const click = new MouseEvent('click', { bubbles: true, cancelable: true })
    link.dispatchEvent(click)
    expect(click.defaultPrevented).toBe(true)
    await settle()
    expect(save).toHaveBeenCalledWith('https://eu.app.test')

    app.unmount()
    document.cookie = 'agentrq_region=eu'
    const last = await open('/login')
    last.querySelector('[data-test="last-region"] a').click()
    await settle()
    expect(save).toHaveBeenLastCalledWith('https://eu.app.test')
  })

  it('says why the shell refused a move, and stays', async () => {
    save.mockResolvedValueOnce({ ok: false, reason: 'Server is pinned by AGENTRQ_SERVER_URL' })
    save.mockResolvedValueOnce({ ok: false })
    save.mockRejectedValueOnce(new Error('the shell is gone'))
    const el = await open('/signup')
    for (const reason of ['Server is pinned by AGENTRQ_SERVER_URL', 'Could not open Europe.', 'the shell is gone']) {
      await choose(el, 'eu')
      expect(text(el.querySelector('[data-test="move-error"]'))).toBe(reason)
      expect(el.querySelector('[data-test="move-error"]').getAttribute('role')).toBe('alert')
      expect(sessionStorage.getItem('agentrq:region-page')).toBeNull()
    }
  })

  it('offers no other region on a server it is pinned to', async () => {
    locked = true
    const el = await open('/login?error=noAccountInRegion')
    expect(el.querySelector('[data-test="sign-in-region"]')).toBeNull()
    expect([...el.querySelectorAll('[data-test="no-account"] p')].map(text)).toEqual(['No account in United States', 'Create one, or sign in with another account.'])
    app.unmount()
    const signup = await open('/signup')
    expect(signup.querySelectorAll('[data-test="region-chooser"] input').length).toBe(1)
  })

  it('takes a shell that cannot say whether it is pinned as not pinned', async () => {
    window.agentrq.connection.get = async () => { throw new Error('no answer') }
    const el = await open('/login')
    expect(el.querySelector('[data-test="sign-in-region"]')).not.toBeNull()
  })

  it('shows no region row without regions, nor on the operator\'s page', async () => {
    expect((await open('/login', { regions: [], region: '' })).querySelector('[data-test="sign-in-region"]')).toBeNull()
    app.unmount()
    expect((await open('/admin/login')).querySelector('[data-test="sign-in-region"]')).toBeNull()
  })
})

// Google is offered only by a server that has a client for it; an older
// server says nothing, and keeps its button.
describe('the sign-in providers', () => {
  it('leaves Google out when the server has no client for it', async () => {
    const google = (el) => providers(el).filter((h) => h.includes('/auth/google/'))
    expect(google(await open('/login', { githubLoginEnabled: true, googleLoginEnabled: false }))).toEqual([])
    app.unmount()
    expect(google(await open('/login', { githubLoginEnabled: false, googleLoginEnabled: true })).length).toBe(1)
    app.unmount()
    expect(google(await open('/login', {})).length).toBe(1)
  })

  it('keeps Google beside the root token form, but for a server that says nothing of Google', async () => {
    const google = (el) => providers(el).filter((h) => h.includes('/auth/google/')).length
    for (const [config, buttons] of [
      [{ rootLoginEnabled: true, googleLoginEnabled: true }, 1],
      [{ rootLoginEnabled: true, googleLoginEnabled: false }, 0],
      // An older server, as the desktop app may talk to.
      [{ rootLoginEnabled: true }, 0],
      [{ rootLoginEnabled: false }, 1],
    ]) {
      expect(google(await open('/login', config))).toBe(buttons)
      app.unmount()
    }
  })

  it('leads back once the server could not tell who is signed in', async () => {
    const again = (el) => el.querySelector('[data-test="try-again"]')?.getAttribute('href')
    const back = '/workspaces/x/tasks/y?tab=files'
    expect(again(await open(`/login?error=signInUnavailable&redirect_url=${encodeURIComponent(back)}`))).toBe(window.location.origin + back)
    app.unmount()
    // Never to another site, whatever the address says.
    expect(again(await open('/login?error=signInUnavailable&redirect_url=https://evil.example/'))).toBe('/')
    app.unmount()
    expect(again(await open('/login?error=signInFailed'))).toBeUndefined()
  })

  it('says why only root can sign in while the sign-in add-on is not running', async () => {
    const off = (el) => el.querySelector('[data-test="sign-in-off"]')
    const config = { googleLoginEnabled: false, githubLoginEnabled: false, oauth2Providers: [], addOnSignIn: true }
    for (const rootLoginEnabled of [true, false]) {
      const el = await open('/login', { ...config, rootLoginEnabled, addOnSignInOff: true })
      expect(text(off(el))).toContain("the add-on that signs people in is on, but it isn't running")
      expect(el.querySelector('[data-test="no-sign-in"]')).toBeNull()
      app.unmount()
    }
    expect(off(await open('/login', { ...config, rootLoginEnabled: true, addOnSignInOff: false }))).toBeNull()
    app.unmount()
    // Not "only root can sign in" above "root sign-in is closed".
    const closed = await open('/login', { ...config, rootLoginEnabled: false, rootLoginClosed: true, addOnSignInOff: true })
    expect(off(closed)).toBeNull()
    expect(closed.querySelector('[data-test="root-closed"]')).not.toBeNull()
    app.unmount()
    expect(off(await open('/admin/login', { ...config, addOnSignInOff: true }))).toBeNull()
  })

  it('says that there is no sign-in with a provider, where the server keeps accounts it cannot sign in', async () => {
    const note = (el) => el.querySelector('[data-test="no-provider-sign-in"]')
    const config = { googleLoginEnabled: false, githubLoginEnabled: false, oauth2Providers: [], rootLoginEnabled: true, providerSignInUnavailable: true }
    const el = await open('/login', config)
    expect(text(note(el))).toBe('Signing in with a provider is not available on this server. Ask whoever runs it.')
    // Root still signs in beside it.
    expect(el.querySelector('form')).not.toBeNull()
    app.unmount()
    for (const [path, other] of [['/login', { providerSignInUnavailable: false }], ['/admin/login', {}], ['/login', { oauth2Providers: [{ id: 'acme', name: 'Acme' }] }]]) {
      expect(note(await open(path, { ...config, ...other }))).toBeNull()
      app.unmount()
    }
  })

  it('says so when the server offers no way to sign in', async () => {
    const el = await open('/login', { googleLoginEnabled: false, githubLoginEnabled: false, oauth2Providers: [] })
    expect(text(el.querySelector('[data-test="no-sign-in"]'))).toBe('No way to sign in is set up on this server yet. Its admin sets one up on the Config page.')
    app.unmount()
    for (const config of [{ googleLoginEnabled: false, rootLoginEnabled: true }, { googleLoginEnabled: false, oauth2Providers: [{ id: 'acme', name: 'Acme' }] }, {}]) {
      expect((await open('/login', config)).querySelector('[data-test="no-sign-in"]')).toBeNull()
      app.unmount()
    }
    expect((await open('/admin/login', { googleLoginEnabled: false })).querySelector('[data-test="no-sign-in"]')).toBeNull()
  })
})
