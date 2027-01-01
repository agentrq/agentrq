// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * The server's license on the admin pages: the call behind it, the panel
 * that chooses it, the setup step that comes first, the banner on every
 * admin page, and its tab on the config page.
 */

import { describe, it, expect, vi, afterEach } from 'vitest'
import { createApp, h, nextTick, reactive } from 'vue'

const replace = vi.fn()
const push = vi.fn((to) => Object.assign(route, { query: {}, ...to }))
const route = reactive({ path: '/admin/hooks', query: {} })
vi.mock('vue-router', () => ({
  useRouter: () => ({ replace, push }),
  useRoute: () => route,
}))

const RouterLink = { props: ['to'], setup: (props, { slots }) => () => h('a', { href: props.to }, slots.default?.()) }

import { fetchAdminLicense } from '../src/api'
import { licensePeople } from '../src/utils/license'
import { useToasts } from '../src/composables/useToasts'
import AdminLicensePanel from '../src/components/AdminLicensePanel.vue'
import { CANCEL_BUTTON, PRIMARY_BUTTON } from '../src/utils/formStyles'
import { expectButtonRow } from './buttonRow'
import LicenseStatusNote from '../src/components/LicenseStatusNote.vue'
import AdminLayout from '../src/components/AdminLayout.vue'
import AdminSetupView from '../src/views/AdminSetupView.vue'
import AdminConfigView from '../src/views/AdminConfigView.vue'

const LICENSE = '/admin/v1/license'
const CONFIGS = '/admin/v1/configurations'
// What the server sends for a secret that is set.
const MASK = '••••••••'

// Answers each call with the next reply for its method and path.
function serve(replies) {
  const seen = []
  vi.stubGlobal('fetch', vi.fn((url, init = {}) => {
    seen.push({ url, init })
    const key = `${init.method || 'GET'} ${url}`
    const [body, status] = replies[key]?.shift() ?? [{ error: { message: 'not found' } }, 404]
    return Promise.resolve(new Response(body === undefined ? null : JSON.stringify(body), { status }))
  }))
  return seen
}

const settle = () => new Promise((r) => setTimeout(r, 0))
const apps = []
const q = (el, t) => el.querySelector(`[data-test="${t}"]`)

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

async function pick(el, id) {
  const radio = q(el, `license-edition-${id}`).querySelector('input')
  radio.checked = true
  radio.dispatchEvent(new Event('change'))
  await nextTick()
}

async function typeKey(el, value) {
  const area = q(el, 'license-key')
  area.value = value
  area.dispatchEvent(new Event('input'))
  await nextTick()
}

const OK = {
  edition: 'commercial', setupRequired: false, status: 'ok',
  key: { type: 'commercial', serverName: 'a.example', subject: 'Acme', addons: [], maxUsers: 5, maxRunningAgentsPerUser: 2, expiresAt: '2027-01-02T00:00:00Z' },
}

afterEach(() => {
  apps.splice(0).forEach((app) => app.unmount())
  document.body.innerHTML = ''
  vi.unstubAllGlobals()
  replace.mockClear()
  push.mockClear()
  Object.assign(route, { path: '/admin/hooks', query: {} })
  useToasts().toasts.value = []
})

describe('fetchAdminLicense', () => {
  it('reads the license, is null once signed out, and says what failed', async () => {
    serve({ [`GET ${LICENSE}`]: [[OK, 200], [{}, 401], [{ error: { message: 'boom' } }, 500]] })
    expect(await fetchAdminLicense()).toEqual(OK)
    expect(await fetchAdminLicense()).toBeNull()
    await expect(fetchAdminLicense()).rejects.toThrow('boom')
  })
})

describe('LicenseStatusNote', () => {
  const text = async (status) => (await mount(LicenseStatusNote, { status })).textContent.trim()

  it('says how the license stands', async () => {
    expect(await text(null)).toBe('')
    expect(await text({ status: 'unset' })).toContain('No license chosen yet')
    expect(await text({ status: 'notNeeded' })).toContain('no key, and no limit')
    expect(await text({ status: 'expired', reason: 'the license key expired on 2026-01-01' }))
      .toBe('The license key does not hold: the license key expired on 2026-01-01.')
    expect(await text({ status: 'expired', reason: 'it ended', locksAt: '2027-01-09T00:00:00Z' }))
      .toBe(`The license key does not hold: it ended. The server locks on ${new Date('2027-01-09T00:00:00Z').toLocaleDateString()} unless a new key is saved.`)
    expect(await text({ status: 'invalid', reason: 'not genuine', locked: true }))
      .toBe('The server is locked: not genuine. Users and agents are refused until a key that holds is saved here.')
    expect(await text(OK)).toBe(`Licensed to Acme for a.example, until ${new Date('2027-01-02T00:00:00Z').toLocaleDateString()}: 5 accounts, 2 running agents per account.`)
    expect(await text({ status: 'ok', key: { serverName: 'b.example', maxUsers: 0, maxRunningAgentsPerUser: 0 } }))
      .toBe('Licensed for b.example, with no end date: no limit on accounts, no limit on running agents per account.')
  })

  it('says there are more people than the key allows, after a key that does not hold', async () => {
    const over = { ...OK, accounts: 12, key: { ...OK.key, maxUsers: 10 } }
    const el = await mount(LicenseStatusNote, { status: over })
    expect(el.textContent.trim()).toBe('12 people have an account, and the license allows 10. Get a license for more people, or remove accounts. Until then nobody new can sign up.')
    expect(q(el, 'license-status').className).toContain('amber')
    // Exactly as many as allowed is the key in order.
    const full = await mount(LicenseStatusNote, { status: { ...over, accounts: 10 } })
    expect(full.textContent).toContain('10 accounts')
    expect(q(full, 'license-status').className).not.toContain('amber')
    expect(await text({ ...over, status: 'expired', reason: 'it ended' })).toBe('The license key does not hold: it ended.')
  })

  it('marks a key that does not hold', async () => {
    const el = await mount(LicenseStatusNote, { status: { status: 'otherServer', reason: 'x' } })
    expect(q(el, 'license-status').className).toContain('amber')
  })
})

describe('licensePeople', () => {
  it('counts the people against the number the key allows', () => {
    expect(licensePeople(null)).toBe('')
    expect(licensePeople(OK)).toBe('')
    expect(licensePeople({ ...OK, accounts: 3 })).toBe('3 of 5 people')
    expect(licensePeople({ accounts: 0, key: { maxUsers: 1 } })).toBe('0 of 1 person')
  })
})

describe('AdminLicensePanel', () => {
  it('shows the people beside the key, when the key limits them', async () => {
    serve({ [`GET ${LICENSE}`]: [[{ ...OK, accounts: 4 }, 200], [OK, 200]] })
    const el = await mount(AdminLicensePanel, { block: { edition: 'commercial', key: 'k1' } })
    expect(q(el, 'license-people').textContent).toBe('4 of 5 people')
    const none = await mount(AdminLicensePanel, { block: { edition: 'commercial', key: 'k1' } })
    expect(q(none, 'license-people')).toBeNull()
  })

  it('starts on the AGPLv3, with no key, and saves it', async () => {
    const seen = serve({
      [`GET ${LICENSE}`]: [[{ status: 'unset', setupRequired: true }, 200], [{ status: 'notNeeded' }, 200]],
      [`PUT ${CONFIGS}/license`]: [[{ key: 'license', value: { edition: 'agplv3', key: '' } }, 200]],
    })
    const saved = vi.fn()
    const el = await mount(AdminLicensePanel, { block: {}, onSaved: saved })
    expect(q(el, 'license-status').dataset.status).toBe('unset')
    expect(q(el, 'license-edition-agplv3').querySelector('input').checked).toBe(true)
    expect(q(el, 'license-key')).toBeNull()
    q(el, 'license-save').click()
    await settle()
    await nextTick()
    expect(JSON.parse(seen[1].init.body)).toEqual({ value: { edition: 'agplv3', key: '' } })
    expect(saved).toHaveBeenCalledWith({ key: 'license', value: { edition: 'agplv3', key: '' } })
    expect(q(el, 'license-status').dataset.status).toBe('notNeeded')
    expect(q(el, 'license-cancel').disabled).toBe(true)
  })

  it('cancels back to the license as stored, and a save moves what Cancel puts back', async () => {
    serve({
      [`GET ${LICENSE}`]: [[OK, 200], [OK, 200]],
      [`PUT ${CONFIGS}/license`]: [[{ key: 'license', value: { edition: 'commercial', key: 'k2' } }, 200], [{}, 200]],
    })
    const el = await mount(AdminLicensePanel, { block: { edition: 'polyform-noncommercial', key: 'k1' } })
    expect(q(el, 'sticky-actions').contains(q(el, 'license-save'))).toBe(true)
    expectButtonRow(q(el, 'sticky-actions'), { labels: ['Cancel', 'Save'], primary: PRIMARY_BUTTON, cancel: CANCEL_BUTTON })
    expect(q(el, 'license-cancel').disabled).toBe(true)
    await typeKey(el, 'k9')
    expect(q(el, 'license-cancel').disabled).toBe(false)
    await pick(el, 'agplv3')
    expect(q(el, 'license-cancel').disabled).toBe(false)
    q(el, 'license-cancel').click()
    await nextTick()
    expect(q(el, 'license-edition-polyform-noncommercial').querySelector('input').checked).toBe(true)
    expect(q(el, 'license-key').value).toBe('k1')

    await pick(el, 'commercial')
    await typeKey(el, 'k2')
    q(el, 'license-save').click()
    await settle()
    await nextTick()
    expect(q(el, 'license-cancel').disabled).toBe(true)

    // A stored block with nothing in it is the AGPLv3.
    q(el, 'license-save').click()
    await settle()
    await nextTick()
    expect(q(el, 'license-cancel').disabled).toBe(false)
  })

  it('keeps a key typed while another is saved', async () => {
    const seen = serve({
      [`GET ${LICENSE}`]: [[OK, 200], [OK, 200], [OK, 200]],
      [`PUT ${CONFIGS}/license`]: Array.from({ length: 2 }, () => [{ key: 'license', value: { edition: 'commercial', key: MASK } }, 200]),
    })
    const el = await mount(AdminLicensePanel, { block: { edition: 'commercial', key: '' } })
    await typeKey(el, 'wrong')
    q(el, 'config-reason').value = 'renewed'
    q(el, 'config-reason').dispatchEvent(new Event('input'))
    q(el, 'license-save').click()
    await typeKey(el, 'right')
    await settle()
    await nextTick()
    expect(JSON.parse(seen[1].init.body)).toEqual({ value: { edition: 'commercial', key: 'wrong' }, reason: 'renewed' })
    expect(q(el, 'license-key').value).toBe('right')
    expect(q(el, 'license-cancel').disabled, 'it is a change of its own').toBe(false)
    expect(q(el, 'config-reason').value, 'which the reason was not for').toBe('')

    // A reason written since is for it.
    q(el, 'license-save').click()
    await typeKey(el, 'third')
    q(el, 'config-reason').value = 'the third'
    q(el, 'config-reason').dispatchEvent(new Event('input'))
    await settle()
    await nextTick()
    expect(q(el, 'license-error')).toBeNull()
    expect(q(el, 'license-key').value).toBe('third')
    expect(q(el, 'config-reason').value).toBe('the third')
    // Nor does it go when another field is entered, the key still to be saved.
    q(el, 'license-key').dispatchEvent(new FocusEvent('focusin', { bubbles: true }))
    await nextTick()
    expect(q(el, 'config-reason').value).toBe('the third')
  })

  it('is saved, its key gone from the field, when its status cannot be read after', async () => {
    serve({
      [`GET ${LICENSE}`]: [[OK, 200], [{ error: { message: 'status is down' } }, 500]],
      [`PUT ${CONFIGS}/license`]: [[{ key: 'license', value: { edition: 'commercial', key: MASK } }, 200]],
    })
    const saved = vi.fn()
    const el = await mount(AdminLicensePanel, { block: { edition: 'agplv3', key: '' }, onSaved: saved })
    await pick(el, 'commercial')
    await typeKey(el, 'typed')
    q(el, 'license-save').click()
    await settle()
    await nextTick()
    expect(q(el, 'license-error').textContent).toBe('status is down')
    expect(q(el, 'license-key').value).toBe('')
    expect(saved).toHaveBeenCalledTimes(1)
  })

  it('needs a key for a licensed edition, and shows what the server refused', async () => {
    const seen = serve({
      [`GET ${LICENSE}`]: [[OK, 200]],
      [`PUT ${CONFIGS}/license`]: [[{ error: { message: 'license.key: not genuine' } }, 422]],
    })
    const el = await mount(AdminLicensePanel, { block: { edition: 'agplv3' } })
    await pick(el, 'commercial')
    expect(q(el, 'license-save').disabled).toBe(true)
    await typeKey(el, '  jwt  ')
    expect(q(el, 'license-save').disabled).toBe(false)
    q(el, 'license-save').click()
    await settle()
    await nextTick()
    expect(JSON.parse(seen[1].init.body)).toEqual({ value: { edition: 'commercial', key: 'jwt' } })
    expect(q(el, 'license-error').textContent).toContain('not genuine')
  })

  it('hides the key behind a reveal button, and no browser or password manager keeps it', async () => {
    serve({ [`GET ${LICENSE}`]: [[OK, 200]] })
    const el = await mount(AdminLicensePanel, { block: { edition: 'commercial', key: '' } })
    const marks = (f) => [f.getAttribute('data-1p-ignore'), f.getAttribute('data-lpignore'), f.getAttribute('data-form-type')]
    let field = q(el, 'license-key')
    expect([field.tagName, field.type, field.getAttribute('autocomplete')]).toEqual(['INPUT', 'password', 'new-password'])
    expect(marks(field)).toEqual(['', 'true', 'other'])
    await typeKey(el, 'eyJ.k')
    const eye = q(el, 'license-key-reveal')
    expect(eye.getAttribute('aria-label')).toBe('Show license key')
    eye.click()
    await nextTick()
    // Shown, the whole key, to read it through.
    field = q(el, 'license-key')
    expect([field.tagName, field.value, field.getAttribute('autocomplete')]).toEqual(['TEXTAREA', 'eyJ.k', 'off'])
    expect(marks(field)).toEqual(['', 'true', 'other'])
    expect(eye.getAttribute('aria-pressed')).toBe('true')
    // Typed while shown, the key is the same one hidden again.
    field.value = 'eyJ.k2'
    field.dispatchEvent(new Event('input'))
    await nextTick()
    eye.click()
    await nextTick()
    expect(q(el, 'license-key').type).toBe('password')
    expect(q(el, 'license-key').value).toBe('eyJ.k2')
  })

  it('shows a key only while it is typed, and hides the next one', async () => {
    serve({ [`GET ${LICENSE}`]: [[OK, 200], [OK, 200]], [`PUT ${CONFIGS}/license`]: [[{ key: 'license', value: { edition: 'commercial', key: MASK } }, 200]] })
    const el = await mount(AdminLicensePanel, { block: { edition: 'commercial', key: MASK } })
    const save = async () => {
      q(el, 'license-save').click()
      await settle()
      await nextTick()
    }
    for (const end of [save, () => q(el, 'license-cancel').click(), () => typeKey(el, '')]) {
      expect(q(el, 'license-key-reveal')).toBeNull()
      await typeKey(el, 'eyJ.typed')
      q(el, 'license-key-reveal').click()
      await nextTick()
      expect(q(el, 'license-key').tagName).toBe('TEXTAREA')
      await end()
      await nextTick()
      expect(q(el, 'license-key-reveal')).toBeNull()
      expect([q(el, 'license-key').tagName, q(el, 'license-key').value]).toEqual(['INPUT', ''])
      expect(el.innerHTML).not.toContain('eyJ.typed')
    }
  })

  it('goes on typing in the hidden field when a shown key is emptied', async () => {
    serve({ [`GET ${LICENSE}`]: [[OK, 200]] })
    const el = await mount(AdminLicensePanel, { block: { edition: 'commercial', key: MASK } })
    await typeKey(el, 'eyJ.typed')
    q(el, 'config-reason').value = 'renewed'
    q(el, 'config-reason').dispatchEvent(new Event('input'))
    q(el, 'license-key').focus()
    q(el, 'license-key-reveal').click()
    await nextTick()
    q(el, 'license-key').focus()
    await typeKey(el, '')
    await nextTick()
    expect(document.activeElement).toBe(q(el, 'license-key'))
    await typeKey(el, 'eyJ.next')
    expect([q(el, 'license-key').type, q(el, 'license-key').value]).toEqual(['password', 'eyJ.next'])
    // The same key's field to whoever types: the reason is still for it.
    expect(q(el, 'config-reason').value).toBe('renewed')
  })

  it('keeps a key typed while another is being saved', async () => {
    serve({ [`GET ${LICENSE}`]: [[OK, 200], [OK, 200]] })
    const answer = fetch
    let done
    vi.stubGlobal('fetch', vi.fn((url, init) => (init?.method === 'PUT' ? new Promise((r) => { done = r }) : answer(url, init))))
    const el = await mount(AdminLicensePanel, { block: { edition: 'commercial', key: MASK } })
    await typeKey(el, 'eyJ.sent')
    q(el, 'license-save').click()
    await nextTick()
    await typeKey(el, 'eyJ.next')
    done(new Response(JSON.stringify({ key: 'license', value: { edition: 'commercial', key: MASK } }), { status: 200 }))
    await settle()
    await nextTick()
    expect(q(el, 'license-key').value).toBe('eyJ.next')
    expect(q(el, 'license-cancel').disabled).toBe(false)
  })

  it('shows a stored key as set, never itself, and keeps it unless a new one is typed', async () => {
    const seen = serve({ [`GET ${LICENSE}`]: [[OK, 200], [OK, 200]], [`PUT ${CONFIGS}/license`]: [[{ key: 'license', value: { edition: 'commercial', key: MASK } }, 200]] })
    const el = await mount(AdminLicensePanel, { block: { edition: 'commercial', key: MASK } })
    expect(q(el, 'license-key').value).toBe('')
    expect(q(el, 'license-key').placeholder).toBe('Set. Type a new key to replace it')
    await typeKey(el, 'k2')
    expect(q(el, 'license-cancel').disabled).toBe(false)
    // Emptied again, it is the stored key: nothing changed.
    await typeKey(el, '')
    expect(q(el, 'license-cancel').disabled).toBe(true)
    expect(q(el, 'license-save').disabled).toBe(false)
    q(el, 'license-save').click()
    await settle()
    expect(JSON.parse(seen[1].init.body)).toEqual({ value: { edition: 'commercial', key: MASK } })
    // Without a stored key, emptied is empty.
    const fresh = await mount(AdminLicensePanel, { block: { edition: 'commercial' } })
    expect(q(fresh, 'license-key').placeholder).toBe('eyJhbGciOiJFZERTQSIs…')
  })

  it('keeps a stored key, and goes to sign-in once the session ended', async () => {
    serve({ [`GET ${LICENSE}`]: [[OK, 200]], [`PUT ${CONFIGS}/license`]: [[{}, 401]] })
    const el = await mount(AdminLicensePanel, { block: { edition: 'polyform-noncommercial', key: 'k1' } })
    expect(q(el, 'license-key').value).toBe('k1')
    q(el, 'license-save').click()
    await settle()
    expect(replace).toHaveBeenCalledWith('/admin/login')
  })

  it('goes to sign-in, or says what failed, when the status cannot be read', async () => {
    serve({ [`GET ${LICENSE}`]: [[{}, 401]] })
    await mount(AdminLicensePanel, { block: {} })
    expect(replace).toHaveBeenCalledWith('/admin/login')

    serve({ [`GET ${LICENSE}`]: [[{ error: { message: 'down' } }, 500]] })
    const el = await mount(AdminLicensePanel, { block: {} })
    expect(q(el, 'license-error').textContent).toContain('down')
  })
})

describe('AdminLayout', () => {
  it('sends an admin to setup until a license is chosen', async () => {
    serve({ [`GET ${LICENSE}`]: [[{ status: 'unset', setupRequired: true }, 200]] })
    await mount(AdminLayout)
    expect(replace).toHaveBeenCalledWith('/admin/setup')
  })

  it('stays on setup itself', async () => {
    route.path = '/admin/setup'
    serve({ [`GET ${LICENSE}`]: [[{ status: 'unset', setupRequired: true }, 200]] })
    await mount(AdminLayout)
    expect(replace).not.toHaveBeenCalled()
  })

  it('shows a key that does not hold on every page', async () => {
    serve({ [`GET ${LICENSE}`]: [[{ edition: 'commercial', status: 'expired', reason: 'it ended' }, 200]] })
    const el = await mount(AdminLayout)
    expect(q(el, 'admin-license-banner').textContent).toContain('it ended')
    expect(replace).not.toHaveBeenCalled()
  })

  it('says there are more people than the key allows on every page', async () => {
    serve({ [`GET ${LICENSE}`]: [[{ ...OK, accounts: 6 }, 200]] })
    const el = await mount(AdminLayout)
    expect(q(el, 'admin-license-banner').textContent).toContain('6 people have an account, and the license allows 5.')
    expect(el.querySelectorAll('[data-test="admin-license-banner"]')).toHaveLength(1)
  })

  it('does not say it again on a page that says it itself', async () => {
    serve({ [`GET ${LICENSE}`]: [[{ ...OK, accounts: 6 }, 200]] })
    expect(q(await mount(AdminLayout, { licenseShown: true }), 'admin-license-banner')).toBeNull()
  })

  it('shows nothing for a license that holds, or one it cannot read', async () => {
    serve({ [`GET ${LICENSE}`]: [[OK, 200]] })
    expect(q(await mount(AdminLayout), 'admin-license-banner')).toBeNull()
    serve({ [`GET ${LICENSE}`]: [[{}, 401]] })
    expect(q(await mount(AdminLayout), 'admin-license-banner')).toBeNull()
    serve({})
    expect(q(await mount(AdminLayout), 'admin-license-banner')).toBeNull()
    expect(replace).not.toHaveBeenCalled()
  })
})

describe('AdminSetupView', () => {
  it('saves the license, then asks for the regions', async () => {
    route.path = '/admin/setup'
    serve({
      [`GET ${LICENSE}`]: [[{ status: 'unset', setupRequired: true }, 200], [{ status: 'unset', setupRequired: true }, 200], [{ status: 'notNeeded' }, 200]],
      [`GET ${CONFIGS}`]: [[{ configurations: [{ key: 'app', value: {} }, { key: 'license', value: { edition: '', key: '' } }] }, 200]],
      [`PUT ${CONFIGS}/license`]: [[{ key: 'license', value: { edition: 'agplv3', key: '' } }, 200]],
    })
    const el = await mount(AdminSetupView)
    expect(q(el, 'license-save').textContent.trim()).toBe('Save and continue')
    expect(q(el, 'license-cancel')).toBeNull()
    q(el, 'license-save').click()
    await settle()
    await nextTick()
    expect(push).toHaveBeenCalledWith({ path: '/admin/setup', query: { step: 'regions' } })
    expect(replace).not.toHaveBeenCalled()
    // The next step says it was saved; a toast would cover its button.
    expect(useToasts().toasts.value).toEqual([])
    expect(q(el, 'setup-step').textContent).toBe('Setup · step 2 of 2')
    // Not told which region it is in, the server can't list any: one way on.
    expect(q(el, 'region-own').textContent).toContain('set AGENTRQ_REGION')
    expect(q(el, 'config-list')).toBeNull()
    expect(q(el, 'setup-save')).toBeNull()
    expect(q(el, 'setup-skip').textContent.trim()).toBe('Continue without regions')
    q(el, 'setup-skip').click()
    expect(replace).toHaveBeenCalledWith('/admin/hooks')
  })

  it('warns on the regions step of a key saved for fewer people than there are', async () => {
    route.path = '/admin/setup'
    const over = { ...OK, accounts: 6 }
    serve({
      [`GET ${LICENSE}`]: [[{ status: 'unset' }, 200], [{ status: 'unset' }, 200], [over, 200], [over, 200]],
      [`GET ${CONFIGS}`]: [[{ configurations: [{ key: 'license', value: { edition: '', key: '' } }] }, 200]],
      [`PUT ${CONFIGS}/license`]: [[{ key: 'license', value: { edition: 'agplv3', key: '' } }, 200]],
    })
    const el = await mount(AdminSetupView)
    q(el, 'license-save').click()
    await settle()
    await nextTick()
    expect(q(el, 'setup-step').textContent).toBe('Setup · step 2 of 2')
    expect(q(el, 'admin-license-banner').textContent).toContain('6 people have an account')
  })

  it('starts empty without a stored block, signs in again, and says what failed', async () => {
    route.path = '/admin/setup'
    serve({ [`GET ${CONFIGS}`]: [[{ configurations: [] }, 200]] })
    expect(q(await mount(AdminSetupView), 'license-panel')).not.toBeNull()

    serve({ [`GET ${CONFIGS}`]: [[{}, 401]] })
    await mount(AdminSetupView)
    expect(replace).toHaveBeenCalledWith('/admin/login')

    serve({ [`GET ${CONFIGS}`]: [[{ error: { message: 'db down' } }, 500]] })
    expect(q(await mount(AdminSetupView), 'setup-error').textContent).toContain('db down')
  })
})

describe('AdminConfigView', () => {
  it('drops the banner over the page once a key that holds is saved', async () => {
    const other = { edition: 'commercial', status: 'otherServer', reason: 'it names another server', locked: true }
    serve({
      [`GET ${LICENSE}`]: [[other, 200], [other, 200], [OK, 200], [OK, 200]],
      [`GET ${CONFIGS}`]: [[{ configurations: [{ key: 'license', value: { edition: 'commercial', key: MASK } }, { key: 'app', value: { port: 3000 } }] }, 200]],
      [`PUT ${CONFIGS}/license`]: [[{ key: 'license', value: { edition: 'commercial', key: MASK } }, 200]],
    })
    const el = await mount(AdminConfigView)
    // The License tab says it once, in its own note; another tab, over the page.
    expect(q(el, 'license-status').textContent).toContain('it names another server')
    expect(q(el, 'admin-license-banner')).toBeNull()
    q(el, 'config-tab-app').click()
    await nextTick()
    expect(q(el, 'admin-license-banner').textContent).toContain('it names another server')
    q(el, 'config-tab-license').click()
    await settle()
    await typeKey(el, 'a-good-key')
    q(el, 'license-save').click()
    await settle()
    await nextTick()
    q(el, 'config-tab-app').click()
    await nextTick()
    expect(q(el, 'config-panel'), 'the other tab').not.toBeNull()
    expect(q(el, 'admin-license-banner')).toBeNull()
  })

  it.each([
    [[], 'Saved the license. It takes effect now.'],
    [['edition', 'key'], 'Saved the license. It takes effect now, for the add-ons after a restart.'],
  ])('lists the license first, and saves it from its own panel, %j waiting', async (waitsForRestart, said) => {
    serve({
      [`GET ${LICENSE}`]: [[OK, 200], [OK, 200], [OK, 200]],
      [`GET ${CONFIGS}`]: [[{ configurations: [{ key: 'app', value: { port: 3000 } }, { key: 'license', value: { edition: 'commercial', key: 'k' } }] }, 200]],
      [`PUT ${CONFIGS}/license`]: [[{ key: 'license', value: { edition: 'agplv3', key: '' }, waitsForRestart }, 200]],
    })
    const el = await mount(AdminConfigView)
    expect(q(el, 'license-panel')).not.toBeNull()
    expect(q(el, 'config-save')).toBeNull()
    await pick(el, 'agplv3')
    q(el, 'license-save').click()
    await settle()
    await nextTick()
    expect(useToasts().toasts.value.map((t) => t.message)).toEqual([said])
    expect(q(el, 'license-edition-agplv3').querySelector('input').checked).toBe(true)
  })
})
