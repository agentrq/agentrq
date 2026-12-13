// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * A locked license, as the users' app meets it: the refusal a call gets,
 * the locked page in place of every other, and the banner through an
 * expired key's grace.
 */

import { describe, it, expect, vi, afterEach } from 'vitest'
import { createApp, h, nextTick } from 'vue'
import { LOCKED_EVENT, isLockRefusal, lockMessage, noteLock, watchForLock } from '../src/utils/licenseLock'
import { fetchLicenseNotice } from '../src/api'
import LicenseLockedView from '../src/views/LicenseLockedView.vue'
import LicenseGraceBanner from '../src/components/LicenseGraceBanner.vue'

const locked = (body) => new Response(body, { status: 403, headers: { 'X-AgentRQ-License': 'locked' } })
const settle = () => new Promise((r) => setTimeout(r, 0))
const apps = []

async function mount(component, props = {}) {
  const el = document.createElement('div')
  document.body.append(el)
  const app = createApp({ render: () => h(component, props) })
  app.mount(el)
  apps.push(app)
  await settle()
  await nextTick()
  return el
}

afterEach(() => {
  apps.splice(0).forEach((a) => a.unmount())
  document.body.innerHTML = ''
  vi.unstubAllGlobals()
  lockMessage.value = ''
})

describe('the lock refusal', () => {
  it('is a 403 the header marks, and no other', () => {
    expect(isLockRefusal(locked())).toBe(true)
    expect(isLockRefusal(new Response(null, { status: 403 }))).toBe(false)
    expect(isLockRefusal(new Response(null, { status: 200, headers: { 'X-AgentRQ-License': 'locked' } }))).toBe(false)
    expect(isLockRefusal(undefined)).toBe(false)
    expect(isLockRefusal({ status: 403 })).toBe(false)
  })

  it('is noted in the server\'s words, or plain ones, and the app is told', () => {
    const target = new EventTarget()
    const heard = vi.fn()
    target.addEventListener(LOCKED_EVENT, heard)
    noteLock('Expired.', target)
    expect(lockMessage.value).toBe('Expired.')
    noteLock(undefined, target)
    expect(lockMessage.value).toBe("This server's license is not valid. Ask the server's admin.")
    expect(heard).toHaveBeenCalledTimes(2)
  })

  it('is noted when a call meets it, and the call still answers', async () => {
    const heard = vi.fn()
    window.addEventListener(LOCKED_EVENT, heard)
    const res = await watchForLock(async () => locked(JSON.stringify({ error: { message: 'Expired.' } })))('/api/v1/x')
    expect(res.status).toBe(403)
    expect(lockMessage.value).toBe('Expired.')
    await watchForLock(async () => locked('not json'))('/api/v1/x')
    expect(lockMessage.value).toBe("This server's license is not valid. Ask the server's admin.")
    const ok = await watchForLock(async () => new Response('{}'))('/api/v1/x')
    expect(ok.status).toBe(200)
    expect(heard).toHaveBeenCalledTimes(2)
    window.removeEventListener(LOCKED_EVENT, heard)
  })
})

describe('fetchLicenseNotice', () => {
  it('reads the notice past the cached user, null when there is none', async () => {
    const replies = [[{ id: 'u', license: { locked: true } }, 200], [{ id: 'u' }, 200], [{}, 500]]
    vi.stubGlobal('fetch', vi.fn(async () => { const [b, s] = replies.shift(); return new Response(JSON.stringify(b), { status: s }) }))
    expect(await fetchLicenseNotice()).toEqual({ locked: true })
    expect(await fetchLicenseNotice()).toBeNull()
    expect(await fetchLicenseNotice()).toBeNull()
  })
})

describe('LicenseLockedView', () => {
  const answer = (...bodies) => vi.stubGlobal('fetch', vi.fn(async () => {
    const b = bodies.shift()
    if (b instanceof Error) throw b
    return new Response(JSON.stringify(b), { status: 200 })
  }))

  it('says why, and reopens the app once the lock has lifted', async () => {
    lockMessage.value = 'Expired.'
    const reopen = vi.fn()
    answer({ id: 'u', license: { locked: true, message: 'Still expired.' } }, { id: 'u', license: { locked: true } }, new Error('offline'), { id: 'u' })
    const el = await mount(LicenseLockedView, { reopen })
    expect(el.textContent).toContain('This server is locked')
    expect(el.textContent).toContain('Expired.')
    const tryAgain = el.querySelector('[data-test="try-again"]')

    tryAgain.click(); await settle(); await nextTick()
    expect(el.textContent).toContain('Still expired.')
    expect(el.querySelector('[data-test="still-locked"]')).toBeTruthy()
    tryAgain.click(); await settle(); await nextTick()
    expect(el.textContent).toContain('Still expired.')
    tryAgain.click(); await settle(); await nextTick()
    expect(reopen).not.toHaveBeenCalled()
    tryAgain.click(); await settle(); await nextTick()
    expect(reopen).toHaveBeenCalledOnce()
  })

  it('reopens the app at its base path by default', async () => {
    const assign = vi.fn()
    vi.stubGlobal('location', { assign })
    answer({ id: 'u' })
    window.__AGENTRQ_BASE_PATH__ = '/app/'
    const el = await mount(LicenseLockedView)
    el.querySelector('[data-test="try-again"]').click(); await settle()
    expect(assign).toHaveBeenCalledWith('/app/')
    delete window.__AGENTRQ_BASE_PATH__
    answer({ id: 'u' })
    const el2 = await mount(LicenseLockedView)
    el2.querySelector('[data-test="try-again"]').click(); await settle()
    expect(assign).toHaveBeenLastCalledWith('/')
  })
})

describe('LicenseGraceBanner', () => {
  it('says when the server locks, through the grace only', async () => {
    const at = '2027-01-09T00:00:00Z'
    let el = await mount(LicenseGraceBanner, { load: async () => ({ license: { locked: false, message: 'Expired.', locksAt: at } }) })
    expect(el.textContent).toContain('Expired.')
    expect(el.textContent).toContain(`The server locks on ${new Date(at).toLocaleDateString()}.`)
    el = await mount(LicenseGraceBanner, { load: async () => ({ license: { locked: false, message: 'Not valid.' } }) })
    expect(el.textContent.trim()).toBe('Not valid.')
    for (const load of [async () => ({ license: { locked: true } }), async () => ({}), async () => null, async () => { throw new Error('x') }]) {
      el = await mount(LicenseGraceBanner, { load })
      expect(el.querySelector('[data-test="license-grace"]')).toBeNull()
    }
  })
})
