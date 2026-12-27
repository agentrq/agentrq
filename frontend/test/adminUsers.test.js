// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * The admins page: who may sign in to the admin pages, and the OIDC provider
 * they sign in with; and that provider's button on the admin sign-in page.
 */

import { describe, it, expect, vi, afterEach } from 'vitest'
import { createApp, h, nextTick } from 'vue'
import { createPinia } from 'pinia'

const replace = vi.fn()
const query = {}
vi.mock('vue-router', () => ({
  useRouter: () => ({ replace, push: vi.fn() }),
  useRoute: () => ({ path: '/admin/admins', query }),
}))

import { createAdmin, deleteAdmin, fetchAdminOidc, fetchAdmins, fetchAdminSession, fetchAdminSignIn, updateAdminOidc } from '../src/api'
import { useToasts } from '../src/composables/useToasts'
import AdminUsersView from '../src/views/AdminUsersView.vue'
import LoginView from '../src/views/LoginView.vue'

const API = '/admin/v1'
const SUPER = { id: '00000000001', role: 'sys_superadmin' }
const ADA = { id: '00000000007', email: 'ada@example.com', lastSignedInAt: '2026-12-24T06:00:00Z', createdAt: '2026-12-01T06:00:00Z', deletedAt: null }
const BOB = { id: '00000000008', email: 'bob@example.com', lastSignedInAt: null, createdAt: '2026-12-02T06:00:00Z', deletedAt: null }
const GONE = { ...BOB, id: '00000000009', email: '00000000009@deleted', deletedAt: '2026-12-03T06:00:00Z' }
const OKTA = {
  enabled: true, name: 'Okta', issuer: 'https://id.example', clientId: 'cid', hasClientSecret: true, scopes: 'openid email profile',
  icon: 'data:image/png;base64,AA==', callbackUrls: ['https://app.example/auth/admin/oidc/callback'],
}
const OFF = { ...OKTA, enabled: false, name: '', issuer: '', clientId: '', hasClientSecret: false, icon: '' }

// Answers each call by its method and path: the reply, or the next of a list.
function serve(replies) {
  const seen = []
  vi.stubGlobal('fetch', vi.fn((url, init = {}) => {
    if (url === `${API}/license`) return Promise.resolve(new Response(JSON.stringify({ status: 'notNeeded' }), { status: 200 }))
    const key = `${init.method || 'GET'} ${url}`
    seen.push({ key, body: init.body && JSON.parse(init.body) })
    const [body, status] = replies[key]?.shift() ?? [{ error: { message: 'not found' } }, 404]
    return Promise.resolve(new Response(body === undefined ? null : JSON.stringify(body), { status }))
  }))
  return seen
}

const page = (session, oidc, admins) => ({
  [`GET ${API}/session`]: [[session, 200], [session, 200]], [`GET ${API}/oidc`]: [[oidc, 200], [oidc, 200]], [`GET ${API}/admins`]: [[{ admins }, 200]],
})

const settle = () => new Promise((r) => setTimeout(r, 5))
const apps = []
async function mount(view, props) {
  const el = document.body.appendChild(document.createElement('div'))
  const app = createApp(view, props)
  app.use(createPinia())
  app.component('RouterLink', { props: ['to'], setup: (p, { slots }) => () => h('a', { href: p.to }, slots.default?.()) })
  app.mount(el)
  apps.push(app)
  await settle()
  return el
}
const q = (el, name) => el.querySelector(`[data-test="${name}"]`)
const all = (el, name) => [...el.querySelectorAll(`[data-test="${name}"]`)]
async function click(node) {
  node.click()
  await settle()
}
async function type(node, value) {
  node.value = value
  node.dispatchEvent(new Event('input'))
  await settle()
}
const users = async (el) => click(q(el, 'admins-tab-users').querySelector('input'))
const lastToast = () => useToasts().toasts.value.at(-1)?.message

afterEach(() => {
  apps.splice(0).forEach((app) => app.unmount())
  document.body.innerHTML = ''
  vi.unstubAllGlobals()
  replace.mockClear()
  delete query.error
  useToasts().toasts.value = []
})

describe('the admin user calls', () => {
  const calls = {
    fetchAdminSession: [() => fetchAdminSession(), `GET ${API}/session`, 'Failed to fetch the session'],
    fetchAdmins: [() => fetchAdmins(), `GET ${API}/admins`, 'Failed to fetch the admins'],
    createAdmin: [() => createAdmin('a@b.co'), `POST ${API}/admins`, 'Failed to add the admin'],
    deleteAdmin: [() => deleteAdmin('7'), `DELETE ${API}/admins/7`, 'Failed to delete the admin'],
    fetchAdminOidc: [() => fetchAdminOidc(), `GET ${API}/oidc`, 'Failed to fetch the provider'],
    updateAdminOidc: [() => updateAdminOidc({}), `PUT ${API}/oidc`, 'Failed to save the provider'],
  }
  it.each(Object.entries(calls))('%s says when the session has ended, and what went wrong', async (name, [call, key, fallback]) => {
    serve({ [key]: [[{ error: 'admin session required' }, 401], [{ error: { message: 'refused' } }, 422], [{}, 500]] })
    expect(await call()).toBe(name === 'deleteAdmin' ? false : null)
    await expect(call()).rejects.toThrow('refused')
    await expect(call()).rejects.toThrow(fallback)
  })

  it('reads what the sign-in page offers', async () => {
    serve({ 'GET /auth/admin/config': [[{ oidc: { name: 'Okta', icon: '' } }, 200], [{}, 500]] })
    expect(await fetchAdminSignIn()).toEqual({ oidc: { name: 'Okta', icon: '' } })
    await expect(fetchAdminSignIn()).rejects.toThrow('Failed to fetch the sign-in options')
  })
})

describe('AdminUsersView', () => {
  it('turns the provider on, sending every setting', async () => {
    const seen = serve({ ...page(SUPER, OFF, []), [`PUT ${API}/oidc`]: [[{ error: { message: "the issuer's discovery document could not be read: status 404" } }, 422], [{ error: { message: 'A setting is longer than 2048 bytes.' } }, 422], [{ error: { message: 'The icon must be a PNG' } }, 422], [OKTA, 200]] })
    const el = await mount(AdminUsersView)
    expect(q(el, 'admins-readonly')).toBeNull()
    expect(q(el, 'oidc-name')).toBeNull()
    expect(q(el, 'oidc-save').disabled).toBe(true)
    await click(q(el, 'oidc-enabled'))
    expect(q(el, 'oidc-callback').textContent).toBe('https://app.example/auth/admin/oidc/callback')
    await type(q(el, 'oidc-name'), 'Okta')
    await type(q(el, 'oidc-issuer'), 'https://id.example')
    await type(q(el, 'oidc-clientId'), 'cid')
    const file = q(el, 'oidc-icon-file')
    Object.defineProperty(file, 'files', { value: [new File(['x'], 'i.png', { type: 'image/png' })], configurable: true })
    file.dispatchEvent(new Event('change'))
    await vi.waitFor(() => expect(q(el, 'oidc-icon')?.getAttribute('src')).toBe('data:image/png;base64,eA=='))
    const save = async () => {
      q(el, 'oidc-form').querySelector('form').requestSubmit()
      await settle()
    }
    // What is empty is said here, and nothing is sent.
    await type(q(el, 'oidc-name'), ' ')
    await save()
    expect(all(el, 'field-error').map((e) => e.textContent)).toEqual(['Type the name.', 'Type the client secret.'])
    expect(q(el, 'wrong-fields').textContent.trim()).toBe('Check: Name, Client secret')
    expect(document.activeElement).toBe(q(el, 'oidc-name'))
    expect(seen.some((s) => s.key.startsWith('PUT'))).toBe(false)
    await type(q(el, 'oidc-name'), 'Okta')
    expect(q(el, 'oidc-reveal'), 'nothing typed to show').toBeNull()
    await type(q(el, 'oidc-clientSecret'), 's3cret')
    expect(q(el, 'wrong-fields')).toBeNull()
    expect(q(el, 'oidc-clientSecret').type).toBe('password')
    await click(q(el, 'oidc-reveal'))
    expect([q(el, 'oidc-clientSecret').type, q(el, 'oidc-clientSecret').autocomplete], 'shown, no browser keeps it').toEqual(['text', 'off'])
    await type(q(el, 'oidc-clientSecret'), '')
    await type(q(el, 'oidc-clientSecret'), 's3cret')
    expect(q(el, 'oidc-clientSecret').type, 'typed anew, hidden again').toBe('password')

    // The server's refusals: at the field they are about, or beside Save.
    await save()
    expect(all(el, 'field-error').map((e) => e.textContent)).toEqual(["The issuer's discovery document could not be read: status 404"])
    expect(document.activeElement).toBe(q(el, 'oidc-issuer'))
    await save()
    expect([q(el, 'field-error'), q(el, 'oidc-error').textContent]).toEqual([null, 'A setting is longer than 2048 bytes.'])
    await save()
    expect(q(el, 'wrong-fields').textContent.trim()).toBe('Check: Icon')
    await save()
    expect(seen.at(-1)).toEqual({ key: `PUT ${API}/oidc`, body: {
      enabled: true, name: 'Okta', issuer: 'https://id.example', clientId: 'cid', clientSecret: 's3cret', scopes: 'openid email profile', icon: 'data:image/png;base64,eA==',
    } })
    // What was saved is what the form holds: the secret is gone, and nothing is left to save.
    expect(q(el, 'oidc-clientSecret').value).toBe('')
    expect(q(el, 'oidc-icon').getAttribute('src')).toBe(OKTA.icon)
    expect(q(el, 'oidc-error')).toBeNull()
    expect(q(el, 'oidc-save').disabled).toBe(true)
    expect(lastToast()).toBe('Saved. Admins can sign in with Okta.')
  })

  it('asks no more for a secret once the stored one is kept again', async () => {
    const seen = serve(page(SUPER, OKTA, []))
    const el = await mount(AdminUsersView)
    await vi.waitFor(() => expect(q(el, 'oidc-issuer')).not.toBeNull())
    await type(q(el, 'oidc-issuer'), 'https://other.example')
    q(el, 'oidc-form').querySelector('form').requestSubmit()
    await settle()
    expect(q(el, 'wrong-fields').textContent.trim()).toBe('Check: Client secret')
    await type(q(el, 'oidc-issuer'), OKTA.issuer)
    expect([q(el, 'wrong-fields'), q(el, 'field-error')]).toEqual([null, null])
    expect(seen.some((s) => s.key.startsWith('PUT'))).toBe(false)
  })

  it('puts the stored settings back, and turns the provider off', async () => {
    serve({ ...page(SUPER, OKTA, []), [`PUT ${API}/oidc`]: [[{ ...OKTA, enabled: false }, 200]] })
    const el = await mount(AdminUsersView)
    expect(q(el, 'oidc-clientSecret').placeholder).toBe('Set. Type a new value to replace it')
    expect(el.textContent).toContain('Belongs to the issuer and client ID above.')
    await type(q(el, 'oidc-clientId'), 'other')
    expect(el.textContent).toContain('Another issuer or client ID needs its own secret.')
    expect(q(el, 'oidc-clientSecret').placeholder).toBe('')
    await click(q(el, 'oidc-icon-remove'))
    expect(q(el, 'oidc-icon')).toBeNull()
    q(el, 'oidc-icon-file').dispatchEvent(new Event('change'))
    await type(q(el, 'oidc-scopes'), 'openid email groups')
    // A look at the other tab loses nothing.
    await users(el)
    expect(q(el, 'oidc-form').style.display).toBe('none')
    await click(q(el, 'admins-tab-oidc').querySelector('input'))
    expect([q(el, 'oidc-form').style.display, q(el, 'oidc-scopes').value]).toEqual(['', 'openid email groups'])
    await click(q(el, 'oidc-cancel'))
    expect([q(el, 'oidc-scopes').value, q(el, 'oidc-icon').getAttribute('src')]).toEqual(['openid email profile', OKTA.icon])
    await click(q(el, 'oidc-enabled'))
    await click(q(el, 'oidc-save'))
    expect(lastToast()).toBe('Saved. Admins who signed in with the provider are signed out.')
  })

  it('says a refusal beside Save while the provider is off, with no field to say it at', async () => {
    serve({ ...page(SUPER, OKTA, []), [`PUT ${API}/oidc`]: [[{ error: { message: 'The icon must be a PNG' } }, 422]] })
    const el = await mount(AdminUsersView)
    await click(q(el, 'oidc-enabled'))
    await click(q(el, 'oidc-save'))
    expect(q(el, 'oidc-error').textContent).toBe('The icon must be a PNG')
    expect(q(el, 'wrong-fields')).toBeNull()
  })

  it('reads the admins alone again after one is deleted, not the provider being saved', async () => {
    const replies = { ...page(SUPER, OKTA, [ADA, BOB]) }
    for (const { id } of [ADA, BOB]) replies[`DELETE ${API}/admins/${id}`] = [[undefined, 204]]
    replies[`GET ${API}/admins`].push([{ admins: [BOB] }, 200], [{ error: { message: 'db down' } }, 500])
    const seen = serve(replies)
    const el = await mount(AdminUsersView)
    await type(q(el, 'oidc-name'), 'Mine')
    const remove = async () => {
      await click(q(el, 'admin-delete'))
      const dialog = el.querySelector('[role=dialog]')
      expect(q(el, 'admin-users').contains(dialog), 'over the whole page').toBe(false)
      await click([...dialog.querySelectorAll('button')].find((b) => b.textContent.trim() === 'Delete'))
    }
    await remove()
    expect(all(el, 'admin-row')).toHaveLength(1)
    expect(q(el, 'oidc-name').value).toBe('Mine')
    expect(seen.filter((s) => s.key === `GET ${API}/oidc`)).toHaveLength(1)

    await remove()
    expect(q(el, 'admins-error').textContent).toContain('db down')
    expect(all(el, 'admin-row'), 'as last read').toHaveLength(1)
  })

  it('goes to sign in when the session ends as the admins are read again', async () => {
    const replies = { ...page(SUPER, OKTA, [ADA]), [`DELETE ${API}/admins/${ADA.id}`]: [[undefined, 204]] }
    replies[`GET ${API}/admins`].push([{}, 401])
    serve(replies)
    const el = await mount(AdminUsersView)
    await click(q(el, 'admin-delete'))
    await click([...el.querySelectorAll('[role=dialog] button')].find((b) => b.textContent.trim() === 'Delete'))
    expect(replace).toHaveBeenCalledWith('/admin/login')
  })

  it('has no field to check once the provider is turned off', async () => {
    serve(page(SUPER, { ...OFF, enabled: true }, []))
    const el = await mount(AdminUsersView)
    await type(q(el, 'oidc-name'), 'Okta')
    await click(q(el, 'oidc-save'))
    expect(q(el, 'wrong-fields')).not.toBeNull()
    await click(q(el, 'oidc-enabled'))
    expect(q(el, 'wrong-fields')).toBeNull()
  })

  it('lists the admins, adds one and deletes one', async () => {
    const replies = { ...page(SUPER, OKTA, [ADA, GONE]), [`POST ${API}/admins`]: [[{ error: { message: 'An admin with this email already exists.' } }, 409], [BOB, 201]], [`DELETE ${API}/admins/${ADA.id}`]: [[{ error: { message: 'db down' } }, 500], [undefined, 204]] }
    replies[`GET ${API}/admins`].push([{ admins: [{ ...ADA, email: `${ADA.id}@deleted`, deletedAt: BOB.createdAt }, GONE, BOB] }, 200])
    const seen = serve(replies)
    const el = await mount(AdminUsersView)
    await users(el)
    expect(q(el, 'superadmin-row').textContent).toContain('You')
    const rows = all(el, 'admin-row')
    expect(rows[0].textContent).toContain('Last signed in')
    expect(rows[1].textContent).toMatch(/00000000009@deleted\s*Deleted/)
    // A deleted admin cannot be deleted again.
    expect(all(el, 'admin-delete')).toHaveLength(1)

    expect(q(el, 'admin-add').disabled).toBe(true)
    await type(q(el, 'admin-email'), ' bob@example.com ')
    q(el, 'admin-add').click()
    await nextTick()
    expect(q(el, 'admin-email').readOnly, 'as it is sent').toBe(true)
    await settle()
    expect(q(el, 'admin-email').readOnly).toBe(false)
    expect(q(q(el, 'admin-add-form'), 'field-error').textContent).toContain('already exists')
    await click(q(el, 'admin-add'))
    expect(seen.at(-1).body).toEqual({ email: 'bob@example.com' })
    expect(all(el, 'admin-row')).toHaveLength(3)
    expect(all(el, 'admin-row')[2].textContent).toContain('Never signed in')
    expect([q(el, 'admin-email').value, lastToast()]).toEqual(['', 'Added bob@example.com.'])

    const button = (label) => [...el.querySelectorAll('[role=dialog] button')].find((b) => b.textContent.trim() === label)
    await click(all(el, 'admin-delete')[0])
    await click(button('Cancel'))
    expect(seen.some((s) => s.key.startsWith('DELETE'))).toBe(false)
    await click(all(el, 'admin-delete')[0])
    expect(el.querySelector('[role=dialog]').textContent).toContain('Delete ada@example.com?')
    expect(el.querySelector('[role=dialog]').textContent).toContain('Their email address is erased.')
    await click(button('Delete'))
    expect(q(all(el, 'admin-row')[0], 'admin-error').textContent, 'said at the admin').toBe('db down')
    expect(q(q(el, 'admin-add-form'), 'field-error')).toBeNull()
    await click(all(el, 'admin-delete')[0])
    await click(button('Delete'))
    expect(lastToast()).toBe('Deleted ada@example.com.')
    expect(all(el, 'admin-row')[0].textContent).toContain(`${ADA.id}@deleted`)
  })

  it('shows an admin everything, with nothing to change', async () => {
    serve(page({ id: ADA.id, role: 'sys_admin' }, OKTA, [ADA]))
    const el = await mount(AdminUsersView)
    expect(q(el, 'admins-readonly').textContent).toContain('Only the superadmin')
    expect([q(el, 'oidc-save'), q(el, 'oidc-icon-file')]).toEqual([null, null])
    expect([q(el, 'oidc-enabled').disabled, q(el, 'oidc-name').disabled]).toEqual([true, true])
    await users(el)
    expect([q(el, 'admin-add-form'), q(el, 'admin-delete')]).toEqual([null, null])
    expect(q(el, 'admin-row').textContent).toContain('You')
    expect(q(el, 'superadmin-row').textContent).not.toContain('You')
  })

  it('goes to sign in once the session has ended, wherever that shows', async () => {
    serve({ [`GET ${API}/session`]: [[{}, 401]], [`GET ${API}/oidc`]: [[{}, 401]], [`GET ${API}/admins`]: [[{}, 401]] })
    await mount(AdminUsersView)
    expect(replace).toHaveBeenCalledWith('/admin/login')

    replace.mockClear()
    serve({ ...page(SUPER, OKTA, [ADA]), [`PUT ${API}/oidc`]: [[{}, 401]], [`POST ${API}/admins`]: [[{}, 401]], [`DELETE ${API}/admins/${ADA.id}`]: [[{}, 401]] })
    const el = await mount(AdminUsersView)
    await type(q(el, 'oidc-name'), 'Entra')
    await click(q(el, 'oidc-save'))
    expect(replace).toHaveBeenCalledTimes(1)
    await users(el)
    await type(q(el, 'admin-email'), 'x@example.com')
    await click(q(el, 'admin-add'))
    expect(replace).toHaveBeenCalledTimes(2)
    await click(q(el, 'admin-delete'))
    await click([...el.querySelectorAll('[role=dialog] button')].find((b) => b.textContent.trim() === 'Delete'))
    expect(replace).toHaveBeenCalledTimes(3)
    expect(useToasts().toasts.value).toEqual([])
  })

  it('says what went wrong', async () => {
    serve({ ...page(SUPER, OKTA, []), [`GET ${API}/admins`]: [[{ error: { message: 'db down' } }, 500]] })
    const el = await mount(AdminUsersView)
    expect(q(el, 'admins-error').textContent).toContain('db down')
    expect(q(el, 'oidc-form')).toBeNull()
  })
})

describe('the admin sign-in page', () => {
  const login = (oidc) => serve({ 'GET /auth/admin/config': [oidc], 'GET /api/v1/auth/config': [[{}, 200]] })

  it("offers the admins' provider beside the root token", async () => {
    login([{ oidc: { name: 'Okta', icon: OKTA.icon } }, 200])
    const el = await mount(LoginView, { admin: true })
    const link = q(el, 'admin-oidc-login')
    expect([link.getAttribute('href'), link.textContent.trim(), link.querySelector('img').getAttribute('src')]).toEqual(['/auth/admin/oidc/login', 'Continue with Okta', OKTA.icon])
    expect(el.querySelector('input[type=password]')).not.toBeNull()
    expect(el.textContent).toContain('or use token')
  })

  it('draws a key for a provider with no icon', async () => {
    login([{ oidc: { name: 'Okta', icon: '' } }, 200])
    const link = q(await mount(LoginView, { admin: true }), 'admin-oidc-login')
    expect([link.querySelector('img'), !!link.querySelector('svg')]).toEqual([null, true])
  })

  it('offers only the root token while it is off or unread, and says why a sign-in was refused', async () => {
    query.error = 'adminNotAllowed'
    for (const reply of [[{ oidc: null }, 200], [{}, 500]]) {
      login(reply)
      const el = await mount(LoginView, { admin: true })
      expect(q(el, 'admin-oidc-login')).toBeNull()
      expect(el.textContent).not.toContain('or use token')
      expect(el.querySelector('[role=alert]').textContent).toContain('not an admin of this server')
    }
  })
})
