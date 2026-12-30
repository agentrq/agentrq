// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * The operator's config page: the calls behind it, and the page, one
 * vertical tab per config block.
 */

import { describe, it, expect, vi, afterEach } from 'vitest'
import { createApp, h, nextTick } from 'vue'

const replace = vi.fn()
vi.mock('vue-router', () => ({
  useRouter: () => ({ replace, push: vi.fn() }),
  useRoute: () => ({ path: '/admin/config', query: {} }),
}))

const RouterLink = { props: ['to'], setup: (props, { slots }) => () => h('a', { href: props.to }, slots.default?.()) }

import { fetchAdminConfigurations, updateAdminConfiguration, uploadAdminLoginIcon } from '../src/api'
import { useToasts } from '../src/composables/useToasts'
import AdminConfigView from '../src/views/AdminConfigView.vue'
import { CANCEL_BUTTON, PRIMARY_BUTTON } from '../src/utils/formStyles'
import { expectButtonRow } from './buttonRow'

const CONFIGS = '/admin/v1/configurations'
// What the server sends for a secret that is set.
const MASK = '••••••••'

const blocks = () => [
  { key: 'smtp', value: { enabled: true, host: 'mail', port: 587, password: MASK, from: null } },
  { key: 'auth', value: { apiJwtSecret: MASK, mcpJwtSecret: MASK, allowedRedirectDomains: ['a.com', 'b.com'] } },
  { key: 'ssl', value: { enabled: false, s3: { bucket: 'b', secretAccessKey: '' } } },
  { key: 'webPush', value: { subscriber: 'mailto:x' } },
  { key: 'skills', value: {} },
  { key: 'future', value: { on: true, name: 'x' } },
]

// Answers each call with the next reply for its method and path.
function serve(replies) {
  const seen = []
  vi.stubGlobal('fetch', vi.fn((url, init = {}) => {
    // The layout's license check is every admin page's, not this one's.
    if (url === '/admin/v1/license') return Promise.resolve(new Response(JSON.stringify({ status: 'notNeeded' }), { status: 200 }))
    // Cluster mode is off here; its tab has tests of its own.
    if (url === '/admin/v1/cluster') return Promise.resolve(new Response(JSON.stringify({ error: 'Not Found' }), { status: 404 }))
    // The SMTP tab's delivery status has tests of its own.
    if (url === '/admin/v1/email' && !replies[`GET ${url}`]) return Promise.resolve(new Response(JSON.stringify({ setUp: false }), { status: 200 }))
    // As do the emails to all accounts.
    if (url === '/admin/v1/email/mailings' && !replies[`GET ${url}`]) return Promise.resolve(new Response(JSON.stringify({ setUp: false, mailings: [] }), { status: 200 }))
    seen.push({ url, init })
    const key = `${init.method || 'GET'} ${url}`
    const [body, status] = replies[key]?.shift() ?? [{ error: { message: 'not found' } }, 404]
    return Promise.resolve(new Response(body === undefined ? null : JSON.stringify(body), { status }))
  }))
  return seen
}

const settle = () => new Promise((r) => setTimeout(r, 0))
const apps = []

afterEach(() => {
  apps.splice(0).forEach((app) => app.unmount())
  document.body.innerHTML = ''
  vi.unstubAllGlobals()
  replace.mockClear()
  const { toasts } = useToasts()
  toasts.value = []
})

describe('the admin config calls', () => {
  it('lists the blocks', async () => {
    serve({ [`GET ${CONFIGS}`]: [[{ configurations: blocks() }, 200]] })
    expect(await fetchAdminConfigurations()).toEqual(blocks())
  })

  it('saves a block as its value', async () => {
    const seen = serve({ [`PUT ${CONFIGS}/smtp`]: [[{ key: 'smtp', value: { port: 2525 } }, 200]] })
    expect(await updateAdminConfiguration('smtp', { port: 2525 }, 'new relay')).toEqual({ key: 'smtp', value: { port: 2525 } })
    expect(seen[0].init).toEqual({ method: 'PUT', headers: { 'Content-Type': 'application/json' }, body: '{"value":{"port":2525},"reason":"new relay"}' })
  })

  it('is null once the admin session has ended', async () => {
    serve({ [`GET ${CONFIGS}`]: [[{ error: 'admin session required' }, 401]], [`PUT ${CONFIGS}/smtp`]: [[{ error: 'admin session required' }, 401]] })
    expect(await fetchAdminConfigurations()).toBeNull()
    expect(await updateAdminConfiguration('smtp', {})).toBeNull()
  })

  it("says why, in the server's words", async () => {
    serve({
      [`GET ${CONFIGS}`]: [[null, 500]],
      [`PUT ${CONFIGS}/memory`]: [[{ error: { message: 'memory.maxFileSize: -1 bytes is not between 0 and 131072', code: 422 } }, 422]],
    })
    await expect(fetchAdminConfigurations()).rejects.toThrow('Failed to fetch the config')
    await expect(updateAdminConfiguration('memory', { maxFileSize: -1 })).rejects.toThrow('memory.maxFileSize: -1 bytes is not between 0 and 131072')
  })
})

async function mount() {
  const el = document.createElement('div')
  document.body.append(el)
  const app = createApp({ render: () => h(AdminConfigView) })
  app.component('RouterLink', RouterLink)
  app.mount(el)
  apps.push(app)
  await settle()
  await nextTick()
  return el
}

const q = (el, t) => el.querySelector(`[data-test="${t}"]`)
const qa = (el, t) => [...el.querySelectorAll(`[data-test="${t}"]`)]

async function openTab(el, key) {
  q(el, `config-tab-${key}`)?.click()
  await nextTick()
}

async function type(input, value) {
  input.value = value
  input.dispatchEvent(new Event('input'))
  await nextTick()
}

describe('AdminConfigView', () => {
  it('shows a vertical tab per block, the first open, as a form', async () => {
    serve({ [`GET ${CONFIGS}`]: [[{ configurations: blocks() }, 200]] })
    const el = await mount()
    const tabs = [...el.querySelectorAll('[role="tab"]')]
    // In the sidebar's categories, a block none names under Other.
    expect(tabs.map((t) => t.textContent.trim())).toEqual(['Auth', 'SSL', 'SMTP', 'Web push', 'Skills', 'Future', 'History'])
    expect(qa(el, 'settings-group-name').map((g) => g.textContent.trim())).toEqual(['Security', 'Messaging', 'Features', 'Other', 'Versions'])
    expect(el.querySelector('[role="tablist"]').getAttribute('aria-orientation')).toBe('vertical')
    expect(tabs[0].getAttribute('aria-selected')).toBe('true')
    expect([...q(el, 'config-tab-select').options].map((o) => o.value)).toEqual(['auth', 'ssl', 'smtp', 'webPush', 'skills', 'future', 'history'])
    expect([...q(el, 'config-tab-select').querySelectorAll('optgroup')].map((g) => g.label)).toEqual(['Security', 'Messaging', 'Features', 'Other', 'Versions'])
    tabs[2].click()
    await nextTick()

    expect(q(el, 'config-smtp.enabled').getAttribute('aria-checked')).toBe('true')
    expect(q(el, 'config-smtp.host').value).toBe('mail')
    expect(q(el, 'config-smtp.port').type).toBe('text')
    expect(q(el, 'config-smtp.port').inputMode).toBe('numeric')
    expect(q(el, 'config-smtp.password').type).toBe('password')
    expect(q(el, 'config-smtp.from').value).toBe('')
    expect(q(el, 'config-reveal-smtp.host')).toBeNull()

    // A secret is hidden until its eye is pressed, and hidden again after.
    await type(q(el, 'config-smtp.password'), 'typed')
    const eye = q(el, 'config-reveal-smtp.password')
    expect(eye.getAttribute('aria-label')).toBe('Show password')
    eye.click()
    await nextTick()
    expect(q(el, 'config-smtp.password').type).toBe('text')
    expect(eye.getAttribute('aria-label')).toBe('Hide password')
    expect(eye.getAttribute('aria-pressed')).toBe('true')
    eye.click()
    await nextTick()
    expect(q(el, 'config-smtp.password').type).toBe('password')
    await type(q(el, 'config-smtp.password'), '')
    expect(el.textContent).toContain('Host')
    expect(q(el, 'config-save').disabled).toBe(true)

    tabs[0].click()
    await nextTick()
    expect(q(el, 'config-auth.apiJwtSecret').type).toBe('password')
    expect(q(el, 'config-auth.allowedRedirectDomains').value).toBe('a.com, b.com')
    expect(el.textContent).toContain('Allowed redirect domains')

    const select = q(el, 'config-tab-select')
    select.value = 'webPush'
    select.dispatchEvent(new Event('change'))
    await nextTick()
    expect(q(el, 'config-webPush.subscriber').value).toBe('mailto:x')
  })

  it("lists add-ons under Add-ons, and warns of one under a license of its own", async () => {
    const list = [
      ...blocks(),
      { key: 'webhook', value: { enabled: false }, addon: { name: 'webhook', license: 'PolyForm Noncommercial License 1.0.0', licenseUrl: 'https://polyformproject.org/licenses/noncommercial/1.0.0', licenseEmail: 'hi@agentrq.com', licenseSubject: 'Commercial License for Webhooks Add-on' } },
      { key: 'notes', value: { enabled: false }, addon: { name: 'notes', license: 'Notes License', licenseEmail: 'notes@example.com' } },
      { key: 'bare', value: { enabled: false }, addon: { name: 'bare', license: 'Bare License' } },
      { key: 'quiet', value: { enabled: false }, addon: { name: 'quiet' } },
    ]
    serve({ [`GET ${CONFIGS}`]: [[{ configurations: list }, 200]] })
    const el = await mount()
    expect(qa(el, 'settings-group-name').map((g) => g.textContent.trim())).toEqual(['Security', 'Messaging', 'Features', 'Add-ons', 'Other', 'Versions'])
    // The server's own blocks carry no warning.
    expect(q(el, 'config-addon-license')).toBeNull()

    await openTab(el, 'webhook')
    const note = q(el, 'config-addon-license')
    expect(note.textContent.replace(/\s+/g, ' ').trim()).toBe(
      "This add-on is under the PolyForm Noncommercial License 1.0.0, not AgentRQ's license. Check that its terms allow your use before you turn it on. For a commercial license, email hi@agentrq.com.")
    expect(q(el, 'config-addon-license-contact').getAttribute('href')).toBe('mailto:hi@agentrq.com?subject=Commercial%20License%20for%20Webhooks%20Add-on')
    const link = q(el, 'config-addon-license-link')
    expect(link.getAttribute('href')).toBe('https://polyformproject.org/licenses/noncommercial/1.0.0')
    expect(link.getAttribute('rel')).toBe('noopener noreferrer')

    // A license with no link is named all the same.
    await openTab(el, 'notes')
    expect(q(el, 'config-addon-license').textContent).toContain('Notes License')
    expect(q(el, 'config-addon-license-link')).toBeNull()
    // A contact with no subject is a plain mail link.
    expect(q(el, 'config-addon-license-contact').getAttribute('href')).toBe('mailto:notes@example.com')

    // One with no contact names its license and offers none.
    await openTab(el, 'bare')
    expect(q(el, 'config-addon-license').textContent).toContain('Bare License')
    expect(q(el, 'config-addon-license-contact')).toBeNull()

    // An add-on under the server's own license says nothing.
    await openTab(el, 'quiet')
    expect(q(el, 'config-addon-license')).toBeNull()
  })

  it('says the license of an add-on that is on quietly, with nothing left to decide', async () => {
    const on = (key, license) => ({ key, value: { enabled: true }, addon: { name: key, license, ...(key === 'webhook' && { licenseUrl: 'https://example.com/license', licenseEmail: 'hi@agentrq.com' }) } })
    serve({ [`GET ${CONFIGS}`]: [[{ configurations: [on('webhook', 'PolyForm Noncommercial License 1.0.0'), on('bare', 'Bare License'), { key: 'held', value: { enabled: false }, addon: { name: 'held', license: 'Held License', enabledEnv: 'AGENTRQ_HELD_ENABLED' } }] }, 200]] })
    const el = await mount()
    const said = () => q(el, 'config-addon-license').textContent.replace(/\s+/g, ' ').trim()
    await openTab(el, 'webhook')
    expect(said()).toBe('Licensed under the PolyForm Noncommercial License 1.0.0. For a commercial license, email hi@agentrq.com.')
    expect(q(el, 'config-addon-license-link').getAttribute('href')).toBe('https://example.com/license')
    await openTab(el, 'bare')
    expect(said()).toBe('Licensed under the Bare License.')
    // Turned on by the environment is on too.
    await openTab(el, 'held')
    expect(said()).toBe('Licensed under the Held License.')
  })

  it('has the unit beside a number, and says in the field what leaving it empty means', async () => {
    const saved = { maxSessions: 0 }
    const seen = serve({
      [`GET ${CONFIGS}`]: [[{ configurations: [{ key: 'machines', value: { maxSessions: 8 } }, { key: 'ratelimit', value: { maxPerIP: 0, window: '60s' } }] }, 200]],
      [`PUT ${CONFIGS}/machines`]: [[{ key: 'machines', value: saved }, 200]],
    })
    const el = await mount()
    await openTab(el, 'machines')
    const max = q(el, 'config-machines.maxSessions')
    expect(max.getAttribute('aria-describedby').split(' ').map((id) => document.getElementById(id).textContent)).toEqual(['The most agents one account may run on one machine.', 'agents a machine'])
    expect([max.value, max.placeholder]).toEqual(['8', 'No cap'])
    max.value = ''
    max.dispatchEvent(new Event('input'))
    await nextTick()
    q(el, 'config-save').click()
    await settle()
    expect(JSON.parse(seen.at(-1).init.body).value).toEqual(saved)
    expect(max.value, 'as empty as it was left').toBe('')

    // Typed over from its second digit: the 0 stays until the field is left.
    await type(max, '10')
    await type(max, '0')
    expect(max.value).toBe('0')
    await type(max, '20')
    expect(max.value).toBe('20')
    await type(max, '0')
    max.dispatchEvent(new Event('blur'))
    await nextTick()
    expect(max.value).toBe('')
    await type(max, '5')
    // Cancel leaves the cursor in the field, and takes what was typed away.
    q(el, 'config-reset').click()
    await nextTick()
    expect(max.value).toBe('')

    // A 0 that is only a number is shown.
    await openTab(el, 'ratelimit')
    expect([q(el, 'config-ratelimit.maxPerIP').value, q(el, 'config-ratelimit.maxPerIP').placeholder]).toEqual(['0', ''])
    expect(q(el, 'config-ratelimit.window').parentElement.className).toContain('w-28')
  })

  it('describes each block, group and setting in a line linked to its field', async () => {
    serve({ [`GET ${CONFIGS}`]: [[{ configurations: blocks() }, 200]] })
    const el = await mount()
    expect(q(el, 'panel-help').textContent).toBe('How people sign in to the web app.')
    // A group's line sits under its name.
    await openTab(el, 'ssl')
    expect(q(el, 'config-group').querySelector('[data-test="setting-help"]').textContent).toContain('A private bucket')
    expect(q(el, 'config-ssl.s3.bucket').value).toBe('b')
    await openTab(el, 'auth')

    // A field's line describes it, and its name is its label.
    const input = q(el, 'config-auth.apiJwtSecret')
    const line = document.getElementById(input.getAttribute('aria-describedby'))
    expect(line.textContent).toBe("Signs people's sessions. Changing it signs everyone out.")
    // The rest is behind More, and then part of what describes the field.
    const more = line.parentElement.querySelector('button')
    expect(more.getAttribute('aria-label')).toBe('More about API JWT secret')
    more.click()
    await nextTick()
    expect(line.textContent).toBe("Signs people's sessions. Changing it signs everyone out. Required. It also signs terminal and browser tickets and sign-in state.")
    expect(el.querySelector(`label[for="${input.id}"]`).textContent).toContain('API JWT secret')

    await openTab(el, 'smtp')
    const sw = q(el, 'config-smtp.enabled')
    expect(document.getElementById(sw.getAttribute('aria-describedby')).textContent).toBe('Sends email through the server below. Off, no email is sent.')
    expect(el.querySelector(`label[for="${sw.id}"]`).textContent).toBe('Enabled')

    // A block or setting with no help shows none.
    await openTab(el, 'future')
    expect(q(el, 'panel-help')).toBeNull()
    expect(q(el, 'setting-help')).toBeNull()
    expect(q(el, 'config-future.on').hasAttribute('aria-describedby')).toBe(false)
    expect(q(el, 'config-future.name').hasAttribute('aria-describedby')).toBe(false)
  })

  it('saves an edited block as its own types, then shows it as stored', async () => {
    const saved = { enabled: false, host: 'smtp.example.com', port: 2525, password: MASK, from: '' }
    const seen = serve({
      [`GET ${CONFIGS}`]: [[{ configurations: blocks() }, 200]],
      [`PUT ${CONFIGS}/smtp`]: [[{ key: 'smtp', value: saved }, 200]],
    })
    const el = await mount()
    await openTab(el, 'smtp')
    q(el, 'config-smtp.enabled').click()
    await type(q(el, 'config-smtp.host'), 'smtp.example.com')
    await type(q(el, 'config-smtp.port'), '2525')
    // Unset stays unset until something is typed; emptied, it is empty.
    await type(q(el, 'config-smtp.from'), '')
    await type(q(el, 'config-smtp.from'), 'x')
    await type(q(el, 'config-smtp.from'), '')
    expect(qa(el, 'settings-dirty')).toHaveLength(1)
    expect(q(el, 'config-tab-select').options[2].textContent).toBe('SMTP •')

    q(el, 'config-save').click()
    await settle()
    await nextTick()
    expect(JSON.parse(seen[1].init.body)).toEqual({ value: saved })
    expect(qa(el, 'settings-dirty')).toHaveLength(0)
    expect(useToasts().toasts.value.map((t) => t.message)).toEqual(['Saved SMTP. It takes effect when the server restarts.'])
  })

  it('saves a block with the revision it was shown at, the last save\'s next', async () => {
    const [smtp] = blocks()
    const seen = serve({
      [`GET ${CONFIGS}`]: [[{ configurations: [{ ...smtp, revision: 'r1' }] }, 200]],
      [`PUT ${CONFIGS}/smtp`]: [[{ ...smtp, revision: 'r2' }, 200], [{ error: { message: 'the config was changed meanwhile', code: 422 } }, 422]],
    })
    const el = await mount()
    await openTab(el, 'smtp')
    for (const host of ['one', 'two']) {
      await type(q(el, 'config-smtp.host'), host)
      q(el, 'config-save').click()
      await settle()
      await nextTick()
    }
    expect(seen.slice(1).map((s) => JSON.parse(s.init.body).revision)).toEqual(['r1', 'r2'])
    expect(q(el, 'config-conflict').textContent).toContain('Changed meanwhile')
    expect(q(el, 'config-error')).toBeNull()
    expect(q(el, 'config-smtp.host').value).toBe('two')
  })

  it('says no more that a block was changed meanwhile once it is saved', async () => {
    const [smtp] = blocks()
    serve({
      [`GET ${CONFIGS}`]: [[{ configurations: [smtp] }, 200]],
      [`PUT ${CONFIGS}/smtp`]: [[{ error: { message: 'the config was changed meanwhile', code: 422 } }, 422], [smtp, 200]],
    })
    const el = await mount()
    await openTab(el, 'smtp')
    await type(q(el, 'config-smtp.host'), 'mine')
    for (const there of [true, false]) {
      q(el, 'config-save').click()
      await settle()
      await nextTick()
      expect(q(el, 'config-conflict') !== null).toBe(there)
    }
  })

  it('reads a block again that somebody else saved, and keeps what is changed in another tab', async () => {
    const [smtp, ...others] = blocks()
    const theirs = { ...smtp, value: { ...smtp.value, host: 'theirs' }, revision: 'r9' }
    const lost = [{ error: { message: 'the config was changed meanwhile, by another save or a restart: reload the page and try again', code: 422 } }, 422]
    const seen = serve({
      [`GET ${CONFIGS}`]: [[{ configurations: [{ ...smtp, revision: 'r1' }, ...others] }, 200], [{ error: { message: 'down' } }, 500], [{ configurations: [theirs, ...others.map((b) => ({ ...b, revision: 'new' }))] }, 200]],
      [`PUT ${CONFIGS}/smtp`]: [lost, lost, [theirs, 200]],
    })
    const el = await mount()
    const save = async () => {
      q(el, 'config-save').click()
      await settle()
      await nextTick()
    }
    const reload = async () => {
      q(el, 'config-reload').click()
      await settle()
      await nextTick()
    }
    await openTab(el, 'ssl')
    q(el, 'config-ssl.enabled').click()
    await nextTick()
    const mine = q(el, 'config-ssl.enabled').getAttribute('aria-checked')
    await openTab(el, 'smtp')
    await type(q(el, 'config-smtp.host'), 'mine')
    await save()

    // Only on its own tab, and gone with what was changed.
    await openTab(el, 'ssl')
    expect(q(el, 'config-conflict')).toBeNull()
    await openTab(el, 'smtp')
    q(el, 'config-reset').click()
    await nextTick()
    expect(q(el, 'config-conflict')).toBeNull()

    await type(q(el, 'config-smtp.host'), 'mine')
    await save()
    await reload()
    expect(q(el, 'config-error').textContent.trim()).toBe('down')
    expect(q(el, 'config-smtp.host').value).toBe('mine')
    await reload()
    expect(q(el, 'config-conflict')).toBeNull()
    expect(q(el, 'config-smtp.host').value).toBe('theirs')
    expect(q(el, 'config-save').disabled).toBe(true)
    expect(document.activeElement).toBe(q(el, 'config-panel'))
    await type(q(el, 'config-smtp.host'), 'after')
    await save()
    expect(JSON.parse(seen.at(-1).init.body).revision).toBe('r9')

    // The other tab's change, and what it was made from, are as they were.
    await openTab(el, 'ssl')
    expect(q(el, 'config-ssl.enabled').getAttribute('aria-checked')).toBe(mine)
    expect(q(el, 'config-save').disabled).toBe(false)
  })

  it('says a wrong number and a wrong address at their fields, and sends nothing until they are right', async () => {
    const s3 = { key: 's3', value: { endpoint: 'stored as it is', publicUrl: '', size: 5 } }
    const seen = serve({ [`GET ${CONFIGS}`]: [[{ configurations: [s3] }, 200]], [`PUT ${CONFIGS}/s3`]: [[s3, 200]] })
    const el = await mount()
    const [endpoint, url, size] = ['endpoint', 'publicUrl', 'size'].map((k) => q(el, `config-s3.${k}`))
    const leave = async (field) => {
      field.dispatchEvent(new Event('change'))
      await nextTick()
    }
    const errors = () => qa(el, 'field-error').map((e) => e.textContent)
    await type(size, '12x')
    expect(size.value, 'kept as typed').toBe('12x')
    expect(errors(), 'not while it is typed').toEqual([])
    await leave(size)
    expect(errors()).toEqual(['Type a number, such as 5, 0.5 or -1.'])
    await type(size, '12')
    expect(errors()).toEqual([])
    await type(size, '')
    await type(url, 'cdn.example.com')

    q(el, 'config-save').click()
    await nextTick()
    expect(seen, 'only read').toHaveLength(1)
    expect(errors()).toEqual(['Type an address that starts with https:// or http://.', 'Type a number, such as 5, 0.5 or -1.'])
    expect(q(el, 'wrong-fields').textContent.trim()).toBe('Check: Public URL, Size')
    expect(document.activeElement).toBe(url)

    for (const wrong of ['https://', 'ftp://a.example', 'https://a b']) {
      await type(url, wrong)
      await leave(url)
      expect(url.getAttribute('aria-invalid'), wrong).toBe('true')
    }
    // One left as it is stored is not for this save.
    await type(endpoint, 'x')
    await type(endpoint, 'stored as it is')
    await type(url, 'https://cdn.example.com/files')
    await type(size, ' 12 ')
    expect(q(el, 'wrong-fields')).toBeNull()
    q(el, 'config-save').click()
    await settle()
    expect(JSON.parse(seen.at(-1).init.body).value).toEqual({ endpoint: 'stored as it is', publicUrl: 'https://cdn.example.com/files', size: 12 })
  })

  it('finds a setting by its name, its name in the config or its help, and goes to its field', async () => {
    serve({ [`GET ${CONFIGS}`]: [[{ configurations: blocks() }, 200]] })
    const el = await mount()
    const search = q(el, 'list-search')
    const results = () => qa(el, 'config-result').map((r) => [...r.children].map((c) => c.textContent))
    const press = async (key, on = document.activeElement) => {
      on.dispatchEvent(new KeyboardEvent('keydown', { key, bubbles: true, cancelable: true }))
      await settle()
      await nextTick()
    }
    const menu = q(el, 'config-tab-smtp').closest('nav')
    expect(q(el, 'config-found').textContent).toBe('')
    await press('/', document.body)
    expect(document.activeElement).toBe(search)

    // Named so first, then what is only described so; never by a value.
    await type(search, 'host')
    expect(results()[0]).toEqual(['Host', 'SMTP', 'smtp.host'])
    await type(search, 'smtp.host')
    expect(results()).toEqual([['Host', 'SMTP', 'smtp.host']])
    expect(q(el, 'config-found').textContent).toBe('1 setting found')
    expect(menu.style.display).toBe('none')
    await type(search, 'mail')
    expect(results().length).toBeGreaterThan(1)
    expect(q(el, 'config-found').textContent).toMatch(/^\d+ settings found$/)
    await type(search, '587')
    expect(results().map((r) => r[2])).toEqual(['smtp.port'])
    await type(search, 'nothing like it')
    expect(results()).toEqual([])
    expect(q(el, 'config-found').textContent).toBe('No setting matches “nothing like it”.')
    await press('Enter')
    expect(search.value, 'nothing to go to').toBe('nothing like it')

    // By the help of the group it is in.
    await type(search, 'instances share their certificates')
    expect(results().map((r) => r[2])).toContain('ssl.s3.bucket')

    // The finds start at their top, wherever the menu was.
    const scroller = q(el, 'config-found').parentElement
    scroller.scrollTop = 300
    await type(search, 'mail')
    await nextTick()
    expect(scroller.scrollTop).toBe(0)

    // Esc brings the menu back, with the open tab in view.
    const tab = q(el, 'config-tab-auth')
    tab.scrollIntoView = vi.fn()
    await press('Escape')
    expect(menu.style.display).toBe('')
    expect(tab.scrollIntoView).toHaveBeenCalledWith({ block: 'nearest' })

    // Enter goes to the first, in a group of another tab.
    await type(search, 's3 BUCKET')
    expect(results()[0]).toEqual(['Bucket', 'SSL, S3', 'ssl.s3.bucket'])
    await press('Enter')
    expect(search.value).toBe('')
    expect(q(el, 'config-tab-ssl').getAttribute('aria-selected')).toBe('true')
    expect(document.activeElement).toBe(q(el, 'config-ssl.s3.bucket'))

    // The arrows walk the finds; a tab is one too.
    await type(search, 'smtp')
    await press('ArrowDown', search)
    expect(document.activeElement).toBe(qa(el, 'config-result')[0])
    await press('ArrowDown')
    expect(document.activeElement).toBe(qa(el, 'config-result')[1])
    expect(results()[0]).toEqual(['SMTP', 'Messaging', 'smtp'])
    q(el, 'config-panel').scrollTop = 400
    qa(el, 'config-result')[0].click()
    await settle()
    await nextTick()
    expect(document.activeElement).toBe(q(el, 'config-panel'))
    expect(q(el, 'config-panel').scrollTop, 'from its heading').toBe(0)
    expect(q(el, 'config-smtp.host')).not.toBeNull()

    // Esc on a find: the menu, and on with the search.
    await type(search, 'smtp')
    await press('ArrowDown', search)
    await press('Escape')
    expect(menu.style.display).toBe('')
    expect(document.activeElement).toBe(search)

    // A tab with no settings of its own is found by its name.
    await type(search, 'history')
    expect(results()[0][2]).toBe('history')
  })

  it('finds what has exactly that name first, though SSL and its S3 stand before it', async () => {
    serve({ [`GET ${CONFIGS}`]: [[{ configurations: [...blocks(), { key: 's3', value: { bucket: 'b' } }] }, 200]] })
    const el = await mount()
    const first = async (words) => {
      await type(q(el, 'list-search'), words)
      return q(el, 'config-result').children[2].textContent
    }
    expect(await first('S3')).toBe('s3')
    expect(await first('s3.bucket')).toBe('s3.bucket')
  })

  it('goes to the panel for a switch the environment holds on, which takes no focus', async () => {
    const held = { key: 'held', value: { enabled: false }, addon: { name: 'held', enabledEnv: 'AGENTRQ_HELD_ENABLED' } }
    serve({ [`GET ${CONFIGS}`]: [[{ configurations: [...blocks(), held] }, 200]] })
    const el = await mount()
    await type(q(el, 'list-search'), 'held.enabled')
    const scrolled = vi.fn()
    Element.prototype.scrollIntoView = scrolled
    try {
      q(el, 'config-result').click()
      await settle()
      await nextTick()
    } finally {
      delete Element.prototype.scrollIntoView
    }
    expect(q(el, 'config-held.enabled').disabled).toBe(true)
    expect(scrolled.mock.contexts).toContain(q(el, 'config-held.enabled'))
    expect(document.activeElement).toBe(q(el, 'config-panel'))
  })

  it('reads lists and numbers back, and resets an edit', async () => {
    serve({ [`GET ${CONFIGS}`]: [[{ configurations: blocks() }, 200]] })
    const el = await mount()
    await openTab(el, 'smtp')
    await type(q(el, 'config-smtp.port'), '0')
    expect(q(el, 'config-smtp.port').value).toBe('0')
    expect(q(el, 'config-reset').textContent.trim()).toBe('Cancel')
    expectButtonRow(q(el, 'sticky-actions'), { labels: ['Cancel', 'Save'], primary: PRIMARY_BUTTON, cancel: CANCEL_BUTTON })
    expect(q(el, 'sticky-actions').contains(q(el, 'config-save'))).toBe(true)
    expect(q(el, 'admin-surface').classList).toContain('overflow-hidden')
    q(el, 'config-reset').click()
    await nextTick()
    expect(q(el, 'config-smtp.port').value).toBe('587')
    expect(q(el, 'config-save').disabled).toBe(true)

    el.querySelector('[data-test="config-tab-auth"]').click()
    await nextTick()
    await type(q(el, 'config-auth.allowedRedirectDomains'), 'x.com,')
    expect(q(el, 'config-auth.allowedRedirectDomains').value, 'the comma before the next').toBe('x.com,')
    await type(q(el, 'config-auth.allowedRedirectDomains'), 'x.com, , y.com')
    q(el, 'config-auth.allowedRedirectDomains').dispatchEvent(new Event('blur'))
    await nextTick()
    expect(q(el, 'config-auth.allowedRedirectDomains').value).toBe('x.com, y.com')
  })

  it('never shows a stored secret, and keeps it unless a new one is typed', async () => {
    const seen = serve({
      [`GET ${CONFIGS}`]: [[{ configurations: blocks() }, 200]],
      [`PUT ${CONFIGS}/smtp`]: [[{ key: 'smtp', value: blocks()[0].value }, 200]],
    })
    const el = await mount()
    await openTab(el, 'smtp')
    const input = q(el, 'config-smtp.password')
    expect(input.value).toBe('')
    expect(input.placeholder).toBe('Set. Type a new value to replace it')
    expect(q(el, 'config-reveal-smtp.password')).toBeNull()

    // Typed and emptied again, it is still the stored secret: nothing to save.
    await type(input, 'x')
    expect(qa(el, 'settings-dirty')).toHaveLength(1)
    await type(input, '')
    expect(qa(el, 'settings-dirty')).toHaveLength(0)

    await type(input, 'n3w$%#!')
    expect(input.value).toBe('n3w$%#!')
    q(el, 'config-save').click()
    await settle()
    expect(JSON.parse(seen[1].init.body).value.password).toBe('n3w$%#!')
    await nextTick()
    expect(input.value).toBe('')

    // An unset secret is an empty field, with nothing to keep.
    await openTab(el, 'ssl')
    expect(q(el, 'config-ssl.s3.secretAccessKey').placeholder).toBe('')
    await openTab(el, 'auth')
    expect(q(el, 'config-auth.apiJwtSecret').value).toBe('')
  })

  it('generates a random JWT secret, shown, and saves it', async () => {
    const seen = serve({
      [`GET ${CONFIGS}`]: [[{ configurations: blocks() }, 200]],
      [`PUT ${CONFIGS}/auth`]: [[{ key: 'auth', value: blocks()[1].value }, 200]],
    })
    const el = await mount()
    // Only a key the server signs with; a provider's secret is not made up.
    await openTab(el, 'ssl')
    expect(q(el, 'config-generate-ssl.s3.secretAccessKey')).toBeNull()
    await openTab(el, 'smtp')
    expect(q(el, 'config-generate-smtp.password')).toBeNull()
    expect(q(el, 'config-generate-smtp.host')).toBeNull()
    await openTab(el, 'auth')

    const button = q(el, 'config-generate-auth.mcpJwtSecret')
    expect(button.getAttribute('aria-label')).toBe('Generate MCP JWT secret')
    button.click()
    await nextTick()
    const input = q(el, 'config-auth.mcpJwtSecret')
    expect(input.type).toBe('text')
    expect(input.value).toMatch(/^[A-Za-z0-9_-]{64}$/)
    const first = input.value
    button.click()
    await nextTick()
    expect(input.value).not.toBe(first)
    expect(qa(el, 'settings-dirty')).toHaveLength(1)
    const generated = input.value

    q(el, 'config-save').click()
    await settle()
    const sent = JSON.parse(seen[1].init.body).value
    expect(sent.mcpJwtSecret).toBe(generated)
    expect(sent.apiJwtSecret).toBe(MASK)
  })

  it('says the server has no encryption key of its own, and how to change it', async () => {
    for (const publishedEncryptionKey of [true, undefined]) {
      serve({ [`GET ${CONFIGS}`]: [[{ configurations: [blocks()[0], { ...blocks()[1], publishedEncryptionKey }] }, 200]] })
      const el = await mount()
      expect(Boolean(q(el, 'config-key'))).toBe(Boolean(publishedEncryptionKey))
      if (publishedEncryptionKey) {
        expect(q(el, 'config-key').textContent).toContain('no encryption key of its own')
        expect(q(el, 'config-key-guide').href).toMatch(/docs\/ENCRYPTION_KEY\.md$/)
      }
    }
  })

  it('says which secrets the server made anew, on every tab, and who does what', async () => {
    for (const [secretsRenewed, want] of [
      [['apiJwtSecret', 'mcpJwtSecret', 'later'], /^The server made a new API JWT secret and MCP JWT secret at its start\. .*Everybody signs in again\. The agents of a machine start again by themselves .*Who does what now$/],
      [['mcpJwtSecret'], /^The server made a new MCP JWT secret at its start\. (?!.*signs in)/],
      [undefined, undefined],
    ]) {
      serve({ [`GET ${CONFIGS}`]: [[{ configurations: [blocks()[0], { ...blocks()[1], secretsRenewed }] }, 200]] })
      const el = await mount()
      await openTab(el, 'smtp')
      const said = q(el, 'config-secrets')?.textContent.replace(/\s+/g, ' ').trim()
      if (!want) {
        expect(said).toBeUndefined()
        continue
      }
      expect(said).toMatch(want)
      expect(said).not.toContain('later')
      expect(q(el, 'config-secrets-guide').href).toMatch(/SETUP_PRODUCTION\.md#replace-a-secret$/)
    }
  })

  it('says on every tab how many accounts are kept and not used, and how to bring them back', async () => {
    for (const [unusedAccounts, want] of [
      [1, /^1 account other than root is kept and not used\. Only root can sign in\. .*agentrq-pro image, add a Pro license and set AGENTRQ_AUTHN_ENABLED=true\.$/],
      [50, /^50 accounts other than root are kept and not used\./],
      [undefined, undefined],
    ]) {
      serve({ [`GET ${CONFIGS}`]: [[{ configurations: [blocks()[0], { ...blocks()[1], unusedAccounts }] }, 200]] })
      const el = await mount()
      await openTab(el, 'smtp')
      const said = q(el, 'config-unused-accounts')?.textContent.replace(/\s+/g, ' ').trim()
      if (!want) expect(said).toBeUndefined()
      else expect(said).toMatch(want)
    }
  })

  it('generates a 32-character Prometheus token, under Monitoring, and saves it', async () => {
    const prometheus = { key: 'prometheus', value: { enabled: false, token: '' } }
    const seen = serve({
      [`GET ${CONFIGS}`]: [[{ configurations: [...blocks(), prometheus] }, 200]],
      [`PUT ${CONFIGS}/prometheus`]: [[prometheus, 200]],
    })
    const el = await mount()
    expect(qa(el, 'settings-group-name').map((g) => g.textContent.trim())).toContain('Monitoring')
    await openTab(el, 'prometheus')
    expect(q(el, 'config-tab-prometheus').textContent.trim()).toBe('Prometheus')

    q(el, 'config-generate-prometheus.token').click()
    await nextTick()
    const input = q(el, 'config-prometheus.token')
    expect(input.type).toBe('text')
    expect(input.value).toMatch(/^[A-Za-z0-9_-]{32}$/)
    const generated = input.value

    q(el, 'config-save').click()
    await settle()
    expect(JSON.parse(seen[1].init.body).value).toEqual({ enabled: false, token: generated })
  })

  it('lists both Sentry blocks under Monitoring, each with its switch before the DSN', async () => {
    const sentry = [
      { key: 'sentry', value: { dsn: '', enabled: false } },
      { key: 'sentryFrontend', value: { dsn: '', enabled: false } },
    ]
    serve({ [`GET ${CONFIGS}`]: [[{ configurations: [...blocks(), ...sentry] }, 200]] })
    const el = await mount()
    const tabs = [...el.querySelectorAll('[role="tab"]')].map((t) => t.textContent.trim())
    expect(tabs.slice(-4)).toEqual(['Sentry', 'Sentry (frontend)', 'Future', 'History'])
    expect(qa(el, 'settings-group-name').map((g) => g.textContent.trim()).slice(-3)).toEqual(['Monitoring', 'Other', 'Versions'])
    for (const key of ['sentry', 'sentryFrontend']) {
      await openTab(el, key)
      const ids = [...el.querySelectorAll(`[data-test^="config-${key}."]`)].map((e) => e.dataset.test)
      expect(ids).toEqual([`config-${key}.enabled`, `config-${key}.dsn`])
    }
  })

  it("says which host the MCP servers are at, set in the server's environment, and never edits it", async () => {
    for (const [env, host] of [[{ host: 'agentrq.example.com' }, 'agentrq.example.com'], [{ host: '' }, 'mcp.<domain>'], [undefined, null]]) {
      serve({ [`GET ${CONFIGS}`]: [[{ configurations: [...blocks(), { key: 'mcp', value: { openaiAppsChallenge: '' }, env }] }, 200]] })
      const el = await mount()
      expect(q(el, 'mcp-host-env')).toBeNull()
      await openTab(el, 'mcp')
      expect(q(el, 'mcp-host-env')?.querySelector('code').textContent ?? null).toBe(host)
      if (host) expect(q(el, 'mcp-host-env').textContent).toContain('AGENTRQ_MCP_HOST')
      expect([...el.querySelectorAll('[data-test^="config-mcp."]')].map((e) => e.dataset.test)).toEqual(['config-mcp.openaiAppsChallenge'])
      apps.splice(0).forEach((app) => app.unmount())
    }
  })

  it('saves on Enter in a field, and only once something changed', async () => {
    const [smtp] = blocks()
    const seen = serve({ [`GET ${CONFIGS}`]: [[{ configurations: blocks() }, 200]], [`PUT ${CONFIGS}/smtp`]: [[smtp, 200]] })
    const el = await mount()
    await openTab(el, 'smtp')
    const sent = () => seen.filter((s) => s.init?.method === 'PUT').length
    const enter = async () => {
      q(el, 'config-panel').querySelector('form').dispatchEvent(new Event('submit', { bubbles: true, cancelable: true }))
      await nextTick()
    }
    await enter()
    expect(sent()).toBe(0)
    q(el, 'config-smtp.enabled').click()
    await nextTick()
    await enter()
    expect(sent()).toBe(1)
  })

  it('lists Telemetry under Monitoring, its two switches one under the other, and saves one turned off', async () => {
    const seen = serve({
      [`GET ${CONFIGS}`]: [[{ configurations: [...blocks(), { key: 'telemetry', value: { database: true, prometheus: true } }] }, 200]],
      [`PUT ${CONFIGS}/telemetry`]: [[{ key: 'telemetry', value: { database: false, prometheus: true } }, 200]],
    })
    const el = await mount()
    expect(qa(el, 'settings-group-name').map((g) => g.textContent.trim()).slice(-3)).toEqual(['Monitoring', 'Other', 'Versions'])
    await openTab(el, 'telemetry')
    expect([...q(el, 'config-panel').querySelectorAll('[data-test="setting-row"] [role="switch"]')].map((s) => s.dataset.test)).toEqual(['config-telemetry.database', 'config-telemetry.prometheus'])
    expect(qa(el, 'setting-help').map((p) => p.textContent).join(' ')).toContain('never an account or workspace')
    q(el, 'config-telemetry.database').click()
    await nextTick()
    q(el, 'config-save').click()
    await settle()
    expect(JSON.parse(seen.at(-1).init.body)).toEqual({ value: { database: false, prometheus: true } })
  })

  it("shows a refused save's reason and keeps the edit", async () => {
    serve({
      [`GET ${CONFIGS}`]: [[{ configurations: blocks() }, 200]],
      [`PUT ${CONFIGS}/smtp`]: [[{ error: { message: 'smtp: port must be a number', code: 422 } }, 422]],
    })
    const el = await mount()
    await openTab(el, 'smtp')
    await type(q(el, 'config-smtp.host'), 'other')
    q(el, 'config-save').click()
    await settle()
    await nextTick()
    expect(q(el, 'config-error').textContent.trim()).toBe('smtp: port must be a number')
    expect(q(el, 'config-smtp.host').value).toBe('other')
  })

  it('marks the setting a save was refused for, goes to it, and clears the mark once it is changed', async () => {
    const refused = [{ error: { message: 'smtp.host: "mail" is not valid: it must be a host name', code: 422 } }, 422]
    serve({ [`GET ${CONFIGS}`]: [[{ configurations: blocks() }, 200]], [`PUT ${CONFIGS}/smtp`]: [refused, refused] })
    const el = await mount()
    await openTab(el, 'smtp')
    const save = async () => {
      q(el, 'config-save').click()
      await settle()
      await nextTick()
    }
    await type(q(el, 'config-smtp.port'), '25')
    const host = q(el, 'config-smtp.host')
    host.scrollIntoView = vi.fn()
    expect(host.getAttribute('aria-invalid')).toBeNull()

    await save()
    // Said at the field, and in the bar as a link to it.
    expect(q(el, 'config-error')).toBeNull()
    expect(q(el, 'wrong-fields').textContent.trim()).toBe('Check: Host')
    expect(qa(el, 'field-error').map((e) => e.textContent)).toEqual(['It must be a host name.'])
    expect(el.querySelectorAll('[role=alert]'), 'said aloud once').toHaveLength(1)
    expect(host.getAttribute('aria-invalid')).toBe('true')
    expect(host.getAttribute('aria-describedby').split(' ')).toContain(q(el, 'field-error').id)
    expect(document.activeElement).toBe(host)
    expect(host.scrollIntoView).toHaveBeenCalledWith({ block: 'center' })

    // Another setting's change leaves it, its own takes it away.
    await type(q(el, 'config-smtp.port'), '26')
    expect(q(el, 'field-error')).not.toBeNull()
    await type(host, 'mail.example')
    expect(q(el, 'field-error')).toBeNull()
    expect(host.getAttribute('aria-invalid')).toBeNull()
    await save()
    expect(q(el, 'field-error')).not.toBeNull()
  })

  it('marks a switch a save was refused for, and keeps the mark through a save of another block', async () => {
    const all = blocks()
    const ssl = all.find((b) => b.key === 'ssl')
    serve({
      [`GET ${CONFIGS}`]: [[{ configurations: all }, 200]],
      [`PUT ${CONFIGS}/ssl`]: [[{ error: { message: 'ssl.enabled: it needs a certificate', code: 422 } }, 422]],
      [`PUT ${CONFIGS}/smtp`]: [[{ key: 'smtp', value: { ...all.find((b) => b.key === 'smtp').value, host: 'other' } }, 200]],
    })
    const el = await mount()
    const save = async () => {
      q(el, 'config-save').click()
      await settle()
      await nextTick()
    }
    await openTab(el, 'ssl')
    // Something to save beside the switch.
    q(el, 'config-ssl.enabled').click()
    await nextTick()
    await save()
    const sw = q(el, 'config-ssl.enabled')
    expect(ssl.value.enabled).not.toBe(sw.getAttribute('aria-checked') === 'true')
    expect(sw.getAttribute('aria-invalid')).toBe('true')
    expect(sw.getAttribute('aria-describedby').split(' ')).toContain(q(el, 'field-error').id)
    expect(q(el, 'field-error').textContent).toBe('It needs a certificate.')
    expect(document.activeElement).toBe(sw)

    await openTab(el, 'smtp')
    await type(q(el, 'config-smtp.host'), 'other')
    await save()
    await openTab(el, 'ssl')
    expect(q(el, 'config-ssl.enabled').getAttribute('aria-invalid')).toBe('true')

    // Changed, it is marked no more.
    q(el, 'config-ssl.enabled').click()
    await nextTick()
    expect(q(el, 'field-error')).toBeNull()
    expect(q(el, 'config-ssl.enabled').getAttribute('aria-invalid')).toBeNull()
  })

  it('takes the mark and the error away on Cancel, also when another setting caused the refusal', async () => {
    const sentry = { key: 'sentry', value: { dsn: '', enabled: false } }
    serve({
      [`GET ${CONFIGS}`]: [[{ configurations: [...blocks(), sentry] }, 200]],
      [`PUT ${CONFIGS}/sentry`]: [[{ error: { message: 'sentry.dsn: it must be set', code: 422 } }, 422]],
    })
    const el = await mount()
    await openTab(el, 'sentry')
    q(el, 'config-sentry.enabled').click()
    await nextTick()
    q(el, 'config-save').click()
    await settle()
    await nextTick()
    expect(q(el, 'wrong-fields').textContent.trim()).toBe('Check: DSN')
    expect(q(el, 'config-sentry.dsn').getAttribute('aria-invalid')).toBe('true')

    // Another block's Cancel leaves the mark, its own takes it away.
    await openTab(el, 'smtp')
    await type(q(el, 'config-smtp.host'), 'other')
    q(el, 'config-reset').click()
    await openTab(el, 'sentry')
    expect(q(el, 'field-error')).not.toBeNull()
    q(el, 'config-reset').click()
    await nextTick()
    expect(q(el, 'field-error')).toBeNull()
    expect(q(el, 'config-sentry.dsn').getAttribute('aria-invalid')).toBeNull()
    expect(q(el, 'config-error')).toBeNull()
  })

  it('says what a save was refused for on its own tab alone', async () => {
    serve({ [`GET ${CONFIGS}`]: [[{ configurations: blocks() }, 200]], [`PUT ${CONFIGS}/smtp`]: [[{ error: { message: 'smtp.host: it must be set', code: 422 } }, 422]] })
    const el = await mount()
    await openTab(el, 'smtp')
    await type(q(el, 'config-smtp.port'), '25')
    q(el, 'config-save').click()
    await settle()
    await nextTick()
    expect(q(el, 'wrong-fields').textContent.trim()).toBe('Check: Host')
    await openTab(el, 'ssl')
    expect(q(el, 'wrong-fields')).toBeNull()
    // Its field still says it.
    await openTab(el, 'smtp')
    expect(q(el, 'wrong-fields').textContent.trim()).toBe('Check: Host')
    expect(q(el, 'field-error').textContent).toBe('It must be set.')
  })

  it('says which block an error is about when another tab was opened before it came', async () => {
    for (const [message, want] of [
      ['smtp.host: it must be set', 'SMTP, Host: it must be set.'],
      ['the config was changed meanwhile', 'SMTP: the config was changed meanwhile'],
    ]) {
      serve({ [`GET ${CONFIGS}`]: [[{ configurations: blocks() }, 200]], [`PUT ${CONFIGS}/smtp`]: [[{ error: { message, code: 422 } }, 422]] })
      const answer = fetch
      let release
      const held = new Promise((resolve) => { release = resolve })
      vi.stubGlobal('fetch', async (url, init) => {
        if (init?.method === 'PUT') await held
        return answer(url, init)
      })
      const el = await mount()
      await openTab(el, 'smtp')
      await type(q(el, 'config-smtp.port'), '25')
      q(el, 'config-save').click()
      await openTab(el, 'ssl')
      expect(q(el, 'config-error')).toBeNull()
      release()
      await settle()
      await nextTick()
      expect(q(el, 'config-ssl.enabled')).not.toBeNull()
      expect(q(el, 'config-error').textContent.trim()).toBe(want)
    }
  })

  it('says at the top why a save was refused for a group, which has no field to say it at', async () => {
    serve({ [`GET ${CONFIGS}`]: [[{ configurations: blocks() }, 200]], [`PUT ${CONFIGS}/ssl`]: [[{ error: { message: 'ssl.s3: accessKey and secretAccessKey are set together', code: 422 } }, 422]] })
    const el = await mount()
    await openTab(el, 'ssl')
    await type(q(el, 'config-ssl.s3.bucket'), 'other')
    q(el, 'config-save').click()
    await settle()
    await nextTick()
    expect(q(el, 'config-error').textContent.trim()).toBe('SSL, S3: accessKey and secretAccessKey are set together.')
    expect(q(el, 'wrong-fields')).toBeNull()
  })

  it('says a refusal of one item of a comma separated list at its field, and which item it is', async () => {
    const auth = { key: 'auth', value: { allowedRedirectDomains: ['a.example', 'b c'], sources: '' } }
    const refused = (message) => [{ error: { message, code: 422 } }, 422]
    serve({ [`GET ${CONFIGS}`]: [[{ configurations: [auth] }, 200]], [`PUT ${CONFIGS}/auth`]: [
      refused('auth.allowedRedirectDomains[1]: "b c" is not valid: it must be a host name'),
      refused('auth.allowedRedirectDomains[1]: "b c" is no host name'),
      refused('auth.allowedRedirectDomains[7]: it must be a host name'),
    ] })
    const el = await mount()
    await openTab(el, 'auth')
    const domains = q(el, 'config-auth.allowedRedirectDomains')
    await type(q(el, 'config-auth.sources'), 'x')
    const said = async () => {
      q(el, 'config-save').click()
      await settle()
      await nextTick()
      return q(el, 'field-error')?.textContent
    }
    expect(await said()).toBe('“b c”: it must be a host name.')
    expect(q(el, 'wrong-fields').textContent.trim()).toBe('Check: Allowed redirect domains')
    expect(document.activeElement).toBe(domains)
    q(el, 'wrong-fields').querySelector('a').click()
    expect(document.activeElement).toBe(domains)
    expect(await said(), 'one that names it itself').toBe('"b c" is no host name.')
    expect(await said(), 'one that is not in the list').toBeUndefined()
    expect(q(el, 'config-error').textContent).toContain('it must be a host name')
  })

  it('takes a decimal and a minus where nobody says that only whole numbers do', async () => {
    const future = { key: 'future', value: { rate: 0.5, offset: 3 } }
    const s3 = { key: 'smtp', value: { port: 25 } }
    const seen = serve({ [`GET ${CONFIGS}`]: [[{ configurations: [future, s3] }, 200]], [`PUT ${CONFIGS}/future`]: [[future, 200]] })
    const el = await mount()
    await openTab(el, 'smtp')
    const port = q(el, 'config-smtp.port')
    expect(port.inputMode).toBe('numeric')
    for (const wrong of ['2.5', '-1']) {
      await type(port, wrong)
      port.dispatchEvent(new Event('change'))
      await nextTick()
      expect(q(el, 'field-error').textContent).toBe('Type a whole number, in digits only.')
    }
    q(el, 'config-reset').click()
    await nextTick()
    await openTab(el, 'future')
    const [rate, offset] = ['rate', 'offset'].map((k) => q(el, `config-future.${k}`))
    expect(rate.hasAttribute('inputmode'), 'a keyboard with a minus').toBe(false)
    for (const wrong of ['0.', '-', '1e3', '1234567890.1234567']) {
      await type(rate, wrong)
      rate.dispatchEvent(new Event('change'))
      await nextTick()
      expect(q(el, 'field-error')?.textContent, wrong).toBe('Type a number, such as 5, 0.5 or -1.')
    }
    await type(rate, '0.25')
    await type(offset, '-3')
    q(el, 'config-save').click()
    await settle()
    expect(JSON.parse(seen.at(-1).init.body).value).toEqual({ rate: 0.25, offset: -3 })
  })

  it('leaves a refusal that names no field of the block at the top alone', async () => {
    serve({ [`GET ${CONFIGS}`]: [[{ configurations: blocks() }, 200]], [`PUT ${CONFIGS}/smtp`]: [[{ error: { message: 'auth.gone[0].id: it must be set', code: 422 } }, 422]] })
    const el = await mount()
    await openTab(el, 'smtp')
    await type(q(el, 'config-smtp.host'), 'other')
    q(el, 'config-save').click()
    await settle()
    await nextTick()
    expect(q(el, 'config-error').textContent.trim()).toBe('auth.gone[0].id: it must be set')
    expect(q(el, 'field-error')).toBeNull()
  })

  it('goes to the sign-in once the admin session has ended', async () => {
    serve({ [`GET ${CONFIGS}`]: [[{ error: 'admin session required' }, 401]] })
    await mount()
    expect(replace).toHaveBeenCalledWith('/admin/login')
  })

  it('goes there too when reading how email stands finds it ended', async () => {
    serve({ [`GET ${CONFIGS}`]: [[{ configurations: blocks() }, 200]], 'GET /admin/v1/email': [[{ error: 'admin session required' }, 401]] })
    const el = await mount()
    await openTab(el, 'smtp')
    await settle()
    expect(replace).toHaveBeenCalledWith('/admin/login')
  })

  it('goes there too when reading the emails to all accounts finds it ended', async () => {
    serve({ [`GET ${CONFIGS}`]: [[{ configurations: blocks() }, 200]], 'GET /admin/v1/email/mailings': [[{ error: 'admin session required' }, 401]] })
    const el = await mount()
    await openTab(el, 'smtp')
    await settle()
    expect(replace).toHaveBeenCalledWith('/admin/login')
  })

  it('says why the config could not be read', async () => {
    serve({ [`GET ${CONFIGS}`]: [[null, 500]] })
    const el = await mount()
    await openTab(el, 'smtp')
    expect(q(el, 'config-error').textContent.trim()).toBe('Failed to fetch the config')
    expect(q(el, 'config-panel')).toBeNull()
  })

  it('shows nothing to edit with no blocks', async () => {
    serve({ [`GET ${CONFIGS}`]: [[{ configurations: [] }, 200]] })
    const el = await mount()
    await openTab(el, 'smtp')
    expect(el.querySelector('[role="tablist"]')).toBeNull()
  })
})

const ICONS = '/admin/v1/login-icons'

describe("an add-on's license, beside the server's own", () => {
  const COMMERCIAL = { edition: 'commercial', status: 'ok', locked: false, key: { type: 'commercial', serverName: 'a.example', addons: [] } }
  const REFUSED = 'config-notes.licenseKey'
  const notes = (addon = {}, value = {}) => ({
    key: 'notes', value: { enabled: false, greeting: 'hi', licenseKey: MASK, ...value },
    addon: { name: 'notes', license: 'Notes License', licenseEmail: 'notes@example.com', licenseField: 'licenseKey', ...addon },
  })
  // One the server's license covers, with no key of its own saved.
  const covered = (value = {}) => notes({ serverLicensed: true }, { licenseKey: '', ...value })
  const smtp = { key: 'smtp', value: { host: 'mail' } }
  const own = { key: 'license', value: { edition: 'agplv3', key: '' } }
  const list = (...all) => [{ configurations: all }, 200]
  const refusal = (message) => [{ error: { message, code: 422 } }, 422]

  // As serve, with the license the server answers for: state.license, now.
  function serveUnder(license, replies) {
    const seen = serve(replies)
    const state = { license, seen }
    const answer = fetch
    vi.stubGlobal('fetch', vi.fn((url, init) => (url === '/admin/v1/license' ? Promise.resolve(new Response(JSON.stringify(state.license), { status: state.license ? 200 : 401 })) : answer(url, init))))
    return state
  }
  const press = async (el, name) => {
    q(el, name).click()
    await settle()
    await nextTick()
  }
  const look = async () => {
    window.dispatchEvent(new Event('focus'))
    await settle()
    await nextTick()
  }
  async function find(el, text) {
    await type(q(el, 'list-search'), text)
    return qa(el, 'config-result').map((r) => r.lastElementChild.textContent.trim())
  }

  it.each([
    ['a commercial license', COMMERCIAL, false],
    ['one whose key expired and is in its grace', { edition: 'commercial', status: 'expired', locked: false, key: { expiresAt: '2026-12-20T00:00:00Z' } }, false],
    ['one whose key expired for good', { edition: 'commercial', status: 'expired', locked: true, key: { expiresAt: '2026-12-01T00:00:00Z' } }, true],
    ['one with no key', { edition: 'commercial', status: 'missing', locked: true }, true],
    ['one whose key is not genuine', { edition: 'commercial', status: 'invalid', locked: true }, true],
    ["another server's key", { edition: 'commercial', status: 'otherServer', locked: true, key: { serverName: 'b.example' } }, true],
    ['the noncommercial license', { ...COMMERCIAL, edition: 'polyform-noncommercial' }, true],
    ['the AGPL', { edition: 'agplv3', status: 'notNeeded', locked: false }, true],
    ['none that could be read', null, true],
  ])('is said, on or off, unless the server runs under a commercial license in force: %s', async (_, license, said) => {
    serveUnder(license, { [`GET ${CONFIGS}`]: [list(notes(), { ...notes({}, { enabled: true }), key: 'on' })] })
    const el = await mount()
    for (const key of ['notes', 'on']) {
      await openTab(el, key)
      expect(q(el, `config-${key}.greeting`)).not.toBeNull()
      expect(Boolean(q(el, 'config-addon-license')), key).toBe(said)
      // Its key has a field while the server does not say that it needs none.
      expect(q(el, `config-${key}.licenseKey`), key).not.toBeNull()
    }
  })

  it("asks for no key of its own while the server's license covers it, and finds none", async () => {
    serve({ [`GET ${CONFIGS}`]: [list(covered())] })
    const el = await mount()
    await openTab(el, 'notes')
    expect(q(el, 'config-notes.greeting')).not.toBeNull()
    expect(q(el, REFUSED)).toBeNull()
    expect(q(el, 'config-addon-covered')).toBeNull()
    expect(await find(el, 'notes.')).toEqual(['notes.enabled', 'notes.greeting'])
  })

  it('shows a saved key though the server\'s license covers it, to be removed', async () => {
    const seen = serve({ [`GET ${CONFIGS}`]: [list(notes({ serverLicensed: true }))], [`PUT ${CONFIGS}/notes`]: [[covered(), 200]] })
    const el = await mount()
    await openTab(el, 'notes')
    expect(q(el, REFUSED)).not.toBeNull()
    expect(q(el, 'config-addon-covered').textContent.trim()).toBe("The server's license covers this add-on: it needs no license key of its own.")
    expect(await find(el, 'notes.')).toContain('notes.licenseKey')
    await openTab(el, 'notes')
    q(el, 'config-remove-notes.licenseKey').click()
    await nextTick()
    // The dialog is at the end of the page, not in it.
    ;[...document.querySelector('[role="dialog"]').querySelectorAll('button')].find((b) => b.textContent.trim() === 'Remove').click()
    await nextTick()
    await press(el, 'config-save')
    expect(JSON.parse(seen.at(-1).init.body).value.licenseKey).toBe('')
    expect(q(el, REFUSED)).toBeNull()
    expect(q(el, 'config-addon-covered')).toBeNull()
  })

  it.each([
    ['does not cover it', { serverLicensed: false }], ['is not said to', {}],
    ['covers one that names no key of its own', { serverLicensed: true, licenseField: undefined }],
  ])("shows every setting where the server's license %s", async (_, addon) => {
    serve({ [`GET ${CONFIGS}`]: [list(notes(addon))] })
    const el = await mount()
    await openTab(el, 'notes')
    expect(q(el, REFUSED)).not.toBeNull()
    expect(await find(el, 'notes.')).toContain('notes.licenseKey')
  })

  it.each([
    ['a saved key, which may be why', MASK, true], ['no key of its own', '', false],
  ])('of a covered add-on that could not run, shows %s', async (_, licenseKey, shown) => {
    serve({ [`GET ${CONFIGS}`]: [list(notes({ serverLicensed: true, offReason: 'not licensed' }, { licenseKey }))] })
    const el = await mount()
    await openTab(el, 'notes')
    expect(Boolean(q(el, REFUSED))).toBe(shown)
  })

  it.each([
    ['names it', 'notes.licenseKey: the license key is not genuine', true],
    ['is about the license itself', 'the license key is not genuine', false],
  ])('shows the key once a license is refused with a word that %s', async (_, message, shown) => {
    serveUnder(COMMERCIAL, { [`GET ${CONFIGS}`]: [list(own, covered())], [`PUT ${CONFIGS}/license`]: [refusal(message)] })
    const el = await mount()
    await openTab(el, 'license')
    q(el, 'license-edition-commercial').click()
    await nextTick()
    await type(q(el, 'license-key'), 'a.b.c')
    await press(el, 'license-save')
    expect(el.textContent).toContain('the license key is not genuine')
    await openTab(el, 'notes')
    expect(Boolean(q(el, REFUSED))).toBe(shown)
  })

  it('sends the key that is not shown as it was', async () => {
    const seen = serve({ [`GET ${CONFIGS}`]: [list(covered())], [`PUT ${CONFIGS}/notes`]: [[covered({ greeting: 'yo' }), 200]] })
    const el = await mount()
    await openTab(el, 'notes')
    await type(q(el, 'config-notes.greeting'), 'yo')
    await press(el, 'config-save')
    expect(JSON.parse(seen.at(-1).init.body).value).toEqual({ enabled: false, greeting: 'yo', licenseKey: '' })
    expect(q(el, REFUSED)).toBeNull()
  })

  it.each([
    ['named, on its own tab', 'notes', 'notes.licenseKey: the license key is not genuine'],
    ['named, on another tab', 'smtp', 'notes.licenseKey: the license key is not genuine'],
    ['not named', 'smtp', 'the license key is not genuine'],
  ])('shows the key once a save is refused over it: %s', async (_, tab, message) => {
    const saved = tab === 'smtp' ? { ...smtp, value: { host: 'x' } } : covered({ greeting: 'x' })
    serve({ [`GET ${CONFIGS}`]: [list(smtp, covered())], [`PUT ${CONFIGS}/${tab}`]: [refusal(message), [saved, 200]] })
    const el = await mount()
    await openTab(el, tab)
    await type(q(el, tab === 'smtp' ? 'config-smtp.host' : 'config-notes.greeting'), 'x')
    await press(el, 'config-save')
    if (tab === 'notes') {
      expect(q(el, 'wrong-fields').textContent.trim()).toBe('Check: License key')
      expect(document.activeElement).toBe(q(el, REFUSED))
      // Its way out: another key, for which the field stays.
      await type(q(el, REFUSED), 'new')
    }
    await openTab(el, 'notes')
    expect(q(el, REFUSED)).not.toBeNull()
    await openTab(el, tab)
    await press(el, 'config-save')
    await openTab(el, 'notes')
    expect(q(el, REFUSED), 'a save that passed is not about it').toBeNull()
  })

  it('shows no key over a save refused for another setting, lost to another one or made once the session has ended', async () => {
    serve({ [`GET ${CONFIGS}`]: [list(covered())], [`PUT ${CONFIGS}/notes`]: [refusal('notes.greeting: it is too long'), refusal('the config was changed meanwhile'), [{ error: 'admin session required' }, 401]] })
    const el = await mount()
    await openTab(el, 'notes')
    await type(q(el, 'config-notes.greeting'), 'yo')
    for (let i = 0; i < 3; i++) {
      await press(el, 'config-save')
      expect(q(el, REFUSED)).toBeNull()
    }
  })

  it('shows no key over a save that never reached the server, or that it failed at', async () => {
    serve({ [`GET ${CONFIGS}`]: [list(smtp, covered())], [`PUT ${CONFIGS}/smtp`]: [[null, 502]] })
    const el = await mount()
    await openTab(el, 'smtp')
    await type(q(el, 'config-smtp.host'), 'x')
    await press(el, 'config-save')
    expect(q(el, 'config-error').textContent).toContain('Failed to save the config')
    vi.stubGlobal('fetch', vi.fn(() => Promise.reject(new TypeError('Failed to fetch'))))
    await press(el, 'config-save')
    expect(q(el, 'config-error').textContent).toContain('Failed to fetch')
    await openTab(el, 'notes')
    expect(q(el, REFUSED)).toBeNull()
  })

  it('goes by the last license asked for, whichever answer comes last', async () => {
    serveUnder(COMMERCIAL, { [`GET ${CONFIGS}`]: [list(notes()), list(notes()), list(notes())] })
    const el = await mount()
    await openTab(el, 'notes')
    const answer = fetch
    const held = []
    vi.stubGlobal('fetch', vi.fn((url, init) => (url === '/admin/v1/license' ? new Promise((r) => { held.push((l) => r(new Response(JSON.stringify(l), { status: 200 }))) }) : answer(url, init))))
    await look()
    await look()
    held[1]({ edition: 'agplv3', status: 'notNeeded', locked: false })
    await settle()
    await nextTick()
    expect(q(el, 'config-addon-license')).not.toBeNull()
    held[0](COMMERCIAL)
    await settle()
    await nextTick()
    expect(q(el, 'config-addon-license')).not.toBeNull()
  })

  it('follows a license saved on the page, and keeps a key being typed', async () => {
    const put = `PUT ${CONFIGS}/license`
    const state = serveUnder({ edition: 'agplv3', status: 'notNeeded', locked: false }, {
      [`GET ${CONFIGS}`]: [list(own, notes({}, { licenseKey: '' }), { ...notes({}, { licenseKey: '' }), key: 'typed' }), list(own, covered(), { ...covered(), key: 'typed' })],
      [put]: [[{ key: 'license', value: { edition: 'commercial', key: MASK } }, 200]],
    })
    const el = await mount()
    await openTab(el, 'typed')
    await type(q(el, 'config-typed.licenseKey'), 'mine')
    await openTab(el, 'notes')
    expect([q(el, 'config-addon-license'), q(el, REFUSED)]).not.toContain(null)

    await openTab(el, 'license')
    q(el, 'license-edition-commercial').click()
    await nextTick()
    await type(q(el, 'license-key'), 'a.b.c')
    state.license = COMMERCIAL
    await press(el, 'license-save')
    await settle()
    await openTab(el, 'notes')
    expect([q(el, 'config-addon-license'), q(el, REFUSED)]).toEqual([null, null])
    // An edit is never hidden with the change it makes to the block.
    await openTab(el, 'typed')
    expect(q(el, 'config-typed.licenseKey').value).toBe('mine')
    await press(el, 'config-reset')
    expect(q(el, 'config-typed.licenseKey')).toBeNull()
  })

  it('follows a license saved elsewhere once somebody comes back, and an ended session changes nothing', async () => {
    const state = serveUnder(COMMERCIAL, { [`GET ${CONFIGS}`]: [list(covered()), [{ error: 'admin session required' }, 401], list(notes({ serverLicensed: false }, { licenseKey: '' }))] })
    const el = await mount()
    await openTab(el, 'notes')
    const shown = () => [q(el, 'config-addon-license'), q(el, REFUSED)].map(Boolean)
    expect(shown()).toEqual([false, false])
    state.license = null
    await look()
    expect(shown()).toEqual([false, false])
    state.license = { edition: 'agplv3', status: 'notNeeded', locked: false }
    await look()
    expect(shown()).toEqual([true, true])
  })
})

describe('what waits for a restart', () => {
  const waiting = () => [
    { key: 'smtp', value: { enabled: true, host: 'mail2', password: MASK, relay: { port: 1 } }, waitsForRestart: ['host', 'relay.port'] },
    { key: 'ssl', value: { enabled: false, s3: { bucket: 'b' } }, waitsForRestart: ['s3'] },
    { key: 'app', value: { port: 1 }, waitsForRestart: [] },
    { key: 'regions', value: { list: [{ id: 'us', name: 'US' }] }, env: { current: 'us', home: true }, waitsForRestart: ['list'] },
    // A server that does not say.
    { key: 'skills', value: { maxFiles: 1 } },
  ]
  const marked = (el) => qa(el, 'setting-note').map((m) => m.parentElement.textContent.trim())

  it('is said beside the title and at each setting', async () => {
    serve({ [`GET ${CONFIGS}`]: [[{ configurations: waiting() }, 200]] })
    const el = await mount()
    const note = q(el, 'config-waiting')
    expect(note.textContent).toBe('Waiting for a restart: Regions, SSL, SMTP')
    expect(note.title).toBe(note.textContent)
    expect(marked(el)).toEqual([])
    await openTab(el, 'smtp')
    expect(marked(el)).toEqual(['smtp.host · Saved, waits for a restart', 'smtp.relay.port · Saved, waits for a restart'])
    // The field says it to a screen reader too.
    const said = q(el, 'config-smtp.host').getAttribute('aria-describedby').split(' ').map((id) => document.getElementById(id).textContent.trim())
    expect(said).toContain('· Saved, waits for a restart')
    await openTab(el, 'ssl')
    expect(marked(el)).toEqual(['ssl.s3 · Saved, waits for a restart'])
    await openTab(el, 'regions')
    expect(marked(el)).toEqual(['regions.list · Saved, waits for a restart'])
  })

  it('is read again with a reload, also for a tab whose changes are kept', async () => {
    const block = (key, waits) => ({ key, value: { host: 'saved' }, waitsForRestart: waits })
    serve({
      [`GET ${CONFIGS}`]: [[{ configurations: [block('smtp', ['host']), block('skills', [])] }, 200], [{ configurations: [block('smtp', []), block('skills', ['host'])] }, 200]],
      [`PUT ${CONFIGS}/skills`]: [[{ error: { message: 'the config was changed meanwhile', code: 422 } }, 422]],
    })
    const el = await mount()
    await openTab(el, 'smtp')
    await type(q(el, 'config-smtp.host'), 'mine')
    expect(marked(el)).toEqual(['smtp.host · Saved, waits for a restart'])
    await openTab(el, 'skills')
    await type(q(el, 'config-skills.host'), 'mine')
    q(el, 'config-save').click()
    await settle()
    await nextTick()
    q(el, 'config-reload').click()
    await settle()
    await nextTick()
    expect(q(el, 'config-waiting').textContent).toBe('Waiting for a restart: Skills')
    await openTab(el, 'smtp')
    expect(marked(el)).toEqual([])
    expect(q(el, 'config-smtp.host').value).toBe('mine')
  })

  it('follows a save, and says when the server uses it already', async () => {
    const smtp = (host, waits) => [{ key: 'smtp', value: { host }, waitsForRestart: waits }, 200]
    serve({ [`GET ${CONFIGS}`]: [[{ configurations: [smtp('mail', [])[0]] }, 200]], [`PUT ${CONFIGS}/smtp`]: [smtp('mail2', ['host']), smtp('mail', [])] })
    const el = await mount()
    expect(q(el, 'config-waiting').textContent).toBe('')
    expect(q(el, 'config-waiting').hasAttribute('title')).toBe(false)
    const save = async (host) => {
      await type(q(el, 'config-smtp.host'), host)
      q(el, 'config-save').click()
      await settle()
      await nextTick()
    }
    await save('mail2')
    expect(q(el, 'config-waiting').textContent).toBe('Waiting for a restart: SMTP')
    expect(marked(el)).toEqual(['smtp.host · Saved, waits for a restart'])
    await save('mail')
    expect(q(el, 'config-waiting').textContent).toBe('')
    expect(marked(el)).toEqual([])
    expect(useToasts().toasts.value.map((t) => t.message)).toEqual(['Saved SMTP. It takes effect when the server restarts.', 'Saved SMTP. The server uses it already.'])
  })

  describe('on a page left open', () => {
    const smtp = (waits, more = {}) => ({ key: 'smtp', value: { host: 'mail2', port: 587 }, revision: 'r1', waitsForRestart: waits, ...more })
    const list = (...blocks) => [{ configurations: blocks }, 200]
    const look = async (target = window, name = 'focus') => {
      target.dispatchEvent(new Event(name))
      await settle()
      await nextTick()
    }
    const note = (el) => q(el, 'config-waiting').textContent
    const open = async (replies, first = smtp(['host'])) => {
      const seen = serve({ [`GET ${CONFIGS}`]: [list(first), ...replies] })
      const el = await mount()
      await openTab(el, 'smtp')
      return { el, seen, reads: () => seen.filter((s) => s.url === CONFIGS).length }
    }

    it.each([['its window is entered', () => window, 'focus'], ['its tab is shown', () => document, 'visibilitychange'], ['the network is back', () => window, 'online']])('is read again when %s, and no edit is touched', async (_, target, name) => {
      // Somebody else saved the port meanwhile: what is typed here is still over the old one.
      const { el, seen } = await open([list(smtp([], { value: { host: 'mail2', port: 25 }, revision: 'r2' }), { key: 'new', value: {} })])
      expect(note(el)).toBe('Waiting for a restart: SMTP')
      await type(q(el, 'config-smtp.host'), 'typed')
      await look(target(), name)
      expect([note(el), marked(el)]).toEqual(['', []])
      expect([q(el, 'config-smtp.host').value, q(el, 'config-smtp.port').value]).toEqual(['typed', '587'])
      expect(q(el, 'config-tab-new')).toBeNull()
      q(el, 'config-save').click()
      await settle()
      await nextTick()
      expect(JSON.parse(seen.at(-1).init.body)).toMatchObject({ value: { host: 'typed', port: 587 }, revision: 'r1' })
    })

    it('waits for a server still restarting, with one read at a time', async () => {
      vi.spyOn(Math, 'random').mockReturnValue(0)
      const { el, reads } = await open([[{}, 503], list(smtp([]))])
      await look()
      await look()
      expect([reads(), note(el)]).toEqual([2, 'Waiting for a restart: SMTP'])
      await new Promise((r) => setTimeout(r, 600))
      expect([reads(), note(el)]).toEqual([3, ''])
      Math.random.mockRestore()
    })

    it('stays as it is when the read fails, the session has ended or a block is gone', async () => {
      const { el, reads } = await open([[{}, 500], [{ error: 'admin session required' }, 401], list()])
      for (const n of [2, 3, 4]) {
        await look()
        expect([reads(), note(el)]).toEqual([n, 'Waiting for a restart: SMTP'])
      }
      expect(replace).not.toHaveBeenCalled()
      expect(q(el, 'config-error')).toBeNull()
    })

    it('is not read while hidden, nor before there is a config, nor once left', async () => {
      const { el, reads } = await open([])
      const hidden = vi.spyOn(document, 'visibilityState', 'get').mockReturnValue('hidden')
      await look(document, 'visibilitychange')
      expect(reads()).toBe(1)
      hidden.mockRestore()
      apps.splice(0).forEach((app) => app.unmount())
      await look()
      expect([reads(), el.innerHTML]).toEqual([1, ''])
      const empty = await open([], undefined)
      expect(empty.reads()).toBe(1)
      apps.splice(0).forEach((app) => app.unmount())
      const seen = serve({ [`GET ${CONFIGS}`]: [[{}, 500]] })
      await mount()
      await look()
      expect(seen).toHaveLength(1)
    })

    it('takes no answer older than a save', async () => {
      const { el } = await open([])
      const answer = fetch
      const held = []
      vi.stubGlobal('fetch', vi.fn((url, init) => {
        if (url !== CONFIGS && !init?.method) return answer(url, init)
        if (init?.method === 'PUT') return Promise.resolve(new Response(JSON.stringify(smtp(['host', 'port'], { value: { host: 'mail3', port: 25 } })), { status: 200 }))
        return new Promise((r) => { held.push((block) => r(new Response(JSON.stringify({ configurations: [block] }), { status: 200 }))) })
      }))
      window.dispatchEvent(new Event('focus'))
      await type(q(el, 'config-smtp.host'), 'mail3')
      q(el, 'config-save').click()
      await settle()
      await nextTick()
      held[0](smtp(['host']))
      await settle()
      await nextTick()
      expect(marked(el)).toEqual(['smtp.host · Saved, waits for a restart', 'smtp.port · Saved, waits for a restart'])
      expect(held).toHaveLength(2)
      held[1](smtp([]))
      await settle()
      await nextTick()
      expect(marked(el)).toEqual([])
    })
  })

  it('does not say that an add-on left out at the start is in use', async () => {
    const addon = { name: 'notes', offReason: 'not licensed' }
    const notes = (enabled, waits) => ({ key: 'notes', value: { enabled }, waitsForRestart: waits, addon })
    serve({ [`GET ${CONFIGS}`]: [[{ configurations: [notes(true, [])] }, 200]], [`PUT ${CONFIGS}/notes`]: [[notes(false, ['enabled']), 200], [notes(true, []), 200]] })
    const el = await mount()
    for (let i = 0; i < 2; i += 1) {
      q(el, 'config-notes.enabled').click()
      await nextTick()
      q(el, 'config-save').click()
      await settle()
      await nextTick()
    }
    expect(useToasts().toasts.value.map((t) => t.message)).toEqual(Array(2).fill('Saved Notes. It takes effect when the server restarts.'))
  })

  it('speaks of one instance where there are several', async () => {
    serve({ [`GET ${CONFIGS}`]: [[{ configurations: waiting() }, 200]], [`PUT ${CONFIGS}/skills`]: [[{ key: 'skills', value: { maxFiles: 2 }, waitsForRestart: [] }, 200]] })
    const answer = fetch
    vi.stubGlobal('fetch', vi.fn((url, init) => (url === '/admin/v1/cluster' ? Promise.resolve(new Response(JSON.stringify({ instances: [] }), { status: 200 })) : answer(url, init))))
    const el = await mount()
    expect(q(el, 'config-waiting').textContent).toBe('This instance waits for a restart: Regions, SSL, SMTP')
    // The one that answered uses it already; the others may not.
    await openTab(el, 'skills')
    await type(q(el, 'config-skills.maxFiles'), '2')
    q(el, 'config-save').click()
    await settle()
    await nextTick()
    expect(useToasts().toasts.value.map((t) => t.message)).toEqual(['Saved Skills. It takes effect when the server restarts.'])
  })
})

describe('the login icon upload', () => {
  it('sends the file as it is and returns its link', async () => {
    const seen = serve({ [`POST ${ICONS}`]: [[{ url: 'https://cdn.example/login-icons/abc' }, 201]] })
    const file = new File(['png'], 'icon.png', { type: 'image/png' })
    expect(await uploadAdminLoginIcon(file)).toBe('https://cdn.example/login-icons/abc')
    expect(seen[0].init.headers).toEqual({ 'Content-Type': 'image/png' })
    expect(seen[0].init.body).toBe(file)
  })

  it('is null once the admin session has ended, and says why it was refused', async () => {
    serve({ [`POST ${ICONS}`]: [[{ error: 'admin session required' }, 401], [{ error: { message: 'the icon must be a PNG', code: 422 } }, 422]] })
    const typeless = new File(['x'], 'icon')
    expect(await uploadAdminLoginIcon(typeless)).toBeNull()
    await expect(uploadAdminLoginIcon(typeless)).rejects.toThrow('the icon must be a PNG')
  })
})

describe('AdminConfigView callback URLs', () => {
  const app = { key: 'app', value: { baseUrl: '' }, appUrl: 'https://app.example' }
  const auth = { key: 'auth', value: { allowedRedirectDomains: [], apiJwtSecret: MASK, mcpJwtSecret: MASK } }
  const githubApp = { key: 'githubApp', value: { enabled: false, appId: '', slug: '', clientId: '', clientSecret: MASK, privateKey: MASK } }

  async function openTabOf(key, replies) {
    const seen = serve(replies)
    const el = await mount()
    await openTab(el, key)
    return { el, seen }
  }
  const callback = (el) => q(el, 'config-callback-url').querySelector('code').textContent

  it('shows the MCP JWT secret right after the API one', async () => {
    const { el } = await openTabOf('auth', { [`GET ${CONFIGS}`]: [[{ configurations: [app, auth] }, 200]] })
    const ids = [...el.querySelectorAll('[data-test^="config-auth."]')].map((e) => e.dataset.test)
    expect(ids.slice(0, 3)).toEqual(['config-auth.allowedRedirectDomains', 'config-auth.apiJwtSecret', 'config-auth.mcpJwtSecret'])
  })

  it('copies a callback URL, or says it could not', async () => {
    const { el } = await openTabOf('githubApp', { [`GET ${CONFIGS}`]: [[{ configurations: [app, githubApp] }, 200]] })
    const writeText = vi.fn(() => Promise.resolve())
    vi.stubGlobal('navigator', { clipboard: { writeText } })
    const { toasts } = useToasts()
    const before = toasts.value.length
    const button = q(el, 'config-callback-copy')
    expect(button.textContent.trim()).toBe('Copy')
    button.click()
    await settle()
    expect(writeText).toHaveBeenCalledWith('https://app.example/github/callback')
    expect(button.textContent.trim()).toBe('Copied')
    expect(toasts.value).toHaveLength(before)
    await vi.waitFor(() => expect(button.textContent.trim()).toBe('Copy'), { timeout: 3000 })

    vi.stubGlobal('navigator', { clipboard: { writeText: () => Promise.reject(new Error('denied')) } })
    q(el, 'config-callback-copy').click()
    await settle()
    expect(toasts.value.at(-1).message).toBe('Could not copy. Select the URL and copy it.')
  })

  it('starts a callback URL with the page origin before the app block is known', async () => {
    const { el } = await openTabOf('githubApp', { [`GET ${CONFIGS}`]: [[{ configurations: [githubApp] }, 200]] })
    expect(callback(el)).toBe(`${window.location.origin}/github/callback`)
  })

  // In a region an unset app.baseUrl is the region's address, which only the
  // server knows; saving the regions can change it.
  it('starts a callback URL with the address the server sends, also after a save', async () => {
    const list = [{ id: 'us', name: 'US' }]
    const regions = { key: 'regions', value: { list }, env: { current: 'us', home: true }, appUrl: 'https://app.example' }
    const { el } = await openTabOf('githubApp', {
      [`GET ${CONFIGS}`]: [[{ configurations: [app, githubApp, regions] }, 200]],
      [`PUT ${CONFIGS}/regions`]: [[{ ...regions, appUrl: 'https://us.app.example' }, 200]],
    })
    expect(callback(el)).toBe('https://app.example/github/callback')
    await openTab(el, 'regions')
    await type(q(el, 'config-regions.list.0.name'), 'America')
    q(el, 'config-save').click()
    await settle()
    await openTab(el, 'githubApp')
    expect(callback(el)).toBe('https://us.app.example/github/callback')
  })

  it('starts it with the address read again after somebody else changed it', async () => {
    const github = { key: 'githubApp', value: { enabled: true, appId: 1 } }
    serve({
      [`GET ${CONFIGS}`]: [[{ configurations: [app, github] }, 200], [{ configurations: [{ ...app, appUrl: 'https://new.example' }, github] }, 200]],
      [`PUT ${CONFIGS}/githubApp`]: [[{ error: { message: 'the config was changed meanwhile', code: 422 } }, 422]],
    })
    const el = await mount()
    await openTab(el, 'githubApp')
    expect(callback(el)).toBe('https://app.example/github/callback')
    q(el, 'config-githubApp.enabled').click()
    await nextTick()
    q(el, 'config-save').click()
    await settle()
    await nextTick()
    q(el, 'config-reload').click()
    await settle()
    await nextTick()
    expect(callback(el)).toBe('https://new.example/github/callback')
  })

  it("shows the GitHub App's callback URL, under Features", async () => {
    const configs = [app, { key: 'githubApp', value: { enabled: false, appId: '', slug: '', clientId: '', clientSecret: MASK, privateKey: MASK } }]
    const { el } = await openTabOf('auth', { [`GET ${CONFIGS}`]: [[{ configurations: configs }, 200]] })
    await openTab(el, 'githubApp')
    const urls = qa(el, 'config-callback-url')
    expect(urls.map((u) => [u.querySelector('p').textContent, u.querySelector('code').textContent])).toEqual([
      ['Callback URL', 'https://app.example/github/callback'],
    ])
    expect(el.textContent).toContain('GitHub App')
  })

  it("shows the GitLab app's callback URL, under Features", async () => {
    const configs = [app, { key: 'gitlabApp', value: { enabled: false, host: 'gitlab.com', clientId: '', clientSecret: MASK } }]
    const { el } = await openTabOf('auth', { [`GET ${CONFIGS}`]: [[{ configurations: configs }, 200]] })
    await openTab(el, 'gitlabApp')
    const urls = qa(el, 'config-callback-url')
    expect(urls.map((u) => [u.querySelector('p').textContent, u.querySelector('code').textContent])).toEqual([
      ['Callback URL', 'https://app.example/gitlab/callback'],
    ])
    expect(el.textContent).toContain('GitLab app')
  })

  it("shows the Slack app's redirect and request URLs, and copies one", async () => {
    const configs = [app, { key: 'slack', value: { appId: '', clientId: '', clientSecret: MASK, enabled: false, signingSecret: MASK } }]
    const { el } = await openTabOf('auth', { [`GET ${CONFIGS}`]: [[{ configurations: configs }, 200]] })
    await openTab(el, 'slack')
    const urls = qa(el, 'config-callback-url')
    expect(urls.map((u) => [u.querySelector('p').textContent, u.querySelector('code').textContent])).toEqual([
      ['Redirect URL', 'https://app.example/slack/oauth/callback'],
      ['Events request URL', 'https://app.example/slack/events'],
      ['Interactivity request URL', 'https://app.example/slack/interactions'],
      ['Slash command request URL', 'https://app.example/slack/commands'],
    ])
    const writeText = vi.fn(() => Promise.resolve())
    vi.stubGlobal('navigator', { clipboard: { writeText } })
    q(urls[1], 'config-callback-copy').click()
    await settle()
    expect(writeText).toHaveBeenCalledWith('https://app.example/slack/events')
    expect(urls.map((u) => q(u, 'config-callback-copy').textContent.trim())).toEqual(['Copy', 'Copied', 'Copy', 'Copy'])
    // Another URL copied within the moment: the first one's timer leaves it be.
    q(urls[2], 'config-callback-copy').click()
    await settle()
    expect(q(urls[2], 'config-callback-copy').textContent.trim()).toBe('Copied')
    await vi.waitFor(() => expect(q(urls[2], 'config-callback-copy').textContent.trim()).toBe('Copy'), { timeout: 3000 })
  })

  it('shows no URLs on a block that registers with no provider', async () => {
    const { el } = await openTabOf('smtp', { [`GET ${CONFIGS}`]: [[{ configurations: [app, { key: 'smtp', value: { host: '' } }] }, 200]] })
    expect(q(el, 'config-urls')).toBeNull()
  })
})

describe('AdminConfigView secrets and autofill', () => {
  // Every secret name, in an add-on's block as the server sends it: set ones
  // masked, unset ones empty.
  const SECRETS = ['licenseKey', 'key', 'apiJwtSecret', 'clientSecret', 'password', 'privateKey', 'secretAccessKey', 'signingSecret', 'token', 'vapidPrivateKey', 'apiKey']
  const value = () => ({ ...Object.fromEntries(SECRETS.map((k, i) => [k, i % 2 ? '' : MASK])), host: 'h', tokenUrl: 'https://t', dsn: 'https://pub@sentry.example/1' })

  it('hides every secret behind a reveal button, and no field is remembered or filled', async () => {
    serve({ [`GET ${CONFIGS}`]: [[{ configurations: [{ key: 'future', value: value() }] }, 200]] })
    const el = await mount()
    for (const k of SECRETS) {
      const input = q(el, `config-future.${k}`)
      expect([k, input.type, input.getAttribute('autocomplete')]).toEqual([k, 'password', 'new-password'])
      expect(input.getAttribute('data-1p-ignore')).toBe('')
      expect(input.getAttribute('data-lpignore')).toBe('true')
      expect(input.getAttribute('data-form-type')).toBe('other')
      // Nothing to show until something is typed.
      expect(q(el, `config-reveal-future.${k}`)).toBeNull()
      await type(input, 'typed')
      q(el, `config-reveal-future.${k}`).click()
      await nextTick()
      expect([k, input.type, input.getAttribute('autocomplete')]).toEqual([k, 'text', 'off'])
      await type(input, '')
    }
    // A set one says so, and shows nothing of it.
    expect(q(el, 'config-future.licenseKey').value).toBe('')
    expect(q(el, 'config-future.licenseKey').placeholder).toBe('Set. Type a new value to replace it')
    for (const k of ['host', 'tokenUrl', 'dsn']) {
      const input = q(el, `config-future.${k}`)
      expect([k, input.type, input.getAttribute('autocomplete'), input.getAttribute('data-lpignore')]).toEqual([k, 'text', 'off', 'true'])
      expect(q(el, `config-reveal-future.${k}`)).toBeNull()
    }
  })
})

describe('a saved secret', () => {
  const smtp = (password = MASK, more = {}) => ({ key: 'smtp', value: { host: 'mail', password }, revision: 'r1', ...more })
  const eye = (el) => q(el, 'config-reveal-smtp.password')
  const field = (el) => q(el, 'config-smtp.password')
  const remove = (el) => q(el, 'config-remove-smtp.password')
  // The dialog is at the end of the page, not in it.
  const dialog = () => document.querySelector('[role="dialog"]')
  const press = async (label) => {
    [...dialog().querySelectorAll('button')].find((b) => b.textContent.trim() === label).click()
    await nextTick()
  }
  const click = async (b) => {
    b.click()
    await nextTick()
  }
  const save = async (el) => {
    q(el, 'config-save').click()
    await settle()
    await nextTick()
  }
  async function open(replies, block = smtp()) {
    const seen = serve({ [`GET ${CONFIGS}`]: [[{ configurations: [block] }, 200]], [`PUT ${CONFIGS}/${block.key}`]: replies })
    return { el: await mount(), sent: (i) => JSON.parse(seen[i].init.body).value }
  }
  // Whatever the page holds of a secret: its text, its fields and their attributes.
  const holds = (secret) => document.documentElement.outerHTML.includes(secret) || [...document.querySelectorAll('input, textarea')].some((f) => f.value.includes(secret))

  it('is shown only while it is typed, and hidden again for the next one', async () => {
    const { el } = await open([[smtp(), 200]])
    for (const end of [() => save(el), () => click(q(el, 'config-reset')), () => type(field(el), '')]) {
      expect(eye(el)).toBeNull()
      await type(field(el), 'typed-secret')
      await click(eye(el))
      expect(field(el).type).toBe('text')
      expect(holds('typed-secret')).toBe(true)
      await end()
      expect([eye(el), field(el).type, field(el).value]).toEqual([null, 'password', ''])
      expect(holds('typed-secret')).toBe(false)
      expect(field(el).placeholder).toBe('Set. Type a new value to replace it')
    }
  })

  it('is no longer on the page after a refused save is reloaded', async () => {
    const { el } = await open([[{ error: { message: 'the config was changed meanwhile, by another save or a restart: reload the page and try again', code: 422 } }, 422]])
    await type(field(el), 'typed-secret')
    await save(el)
    expect(q(el, 'config-conflict').textContent).toContain('Changed meanwhile')
    // What was typed is still there to send again, hidden; what is saved is not.
    expect([field(el).value, field(el).type]).toEqual(['typed-secret', 'password'])
    apps.splice(0).forEach((app) => app.unmount())
    document.body.innerHTML = ''
    const again = await open([])
    expect([field(again.el).value, holds('typed-secret')]).toEqual(['', false])
  })

  it('is removed with the next save, once confirmed', async () => {
    const { el, sent } = await open([[smtp(''), 200]])
    expect([remove(el).textContent.trim(), remove(el).getAttribute('aria-label')]).toEqual(['Remove', 'Remove password'])
    await click(remove(el))
    expect(dialog().textContent).toContain('It is removed when you save.')
    // Over the page, not confined to the form.
    expect(el.contains(dialog())).toBe(false)
    expect(document.activeElement.textContent.trim(), 'the question has the focus').toBe('Cancel')
    expect(dialog().contains(document.activeElement)).toBe(true)
    await press('Cancel')
    expect(document.activeElement, 'back where it was asked').toBe(remove(el))
    expect(q(el, 'config-save').disabled).toBe(true)
    await click(remove(el))
    await press('Remove')
    expect(field(el).placeholder).toBe('Removed when you save')
    expect(document.activeElement).toBe(remove(el))
    expect(q(el, 'config-save').disabled).toBe(false)
    await save(el)
    expect(sent(1)).toEqual({ host: 'mail', password: '' })
    // Nothing is left to remove.
    expect([remove(el), field(el).placeholder]).toEqual([null, ''])
  })

  it('can be kept after all, until the save', async () => {
    const { el } = await open([])
    for (const back of [() => click(remove(el)), () => click(q(el, 'config-reset')), async () => { await type(field(el), 'x'); await type(field(el), '') }]) {
      await click(remove(el))
      await press('Remove')
      expect([remove(el).textContent.trim(), remove(el).getAttribute('aria-label')]).toEqual(['Keep', 'Keep password'])
      await back()
      expect(remove(el).textContent.trim()).toBe('Remove')
      expect(field(el).placeholder).toBe('Set. Type a new value to replace it')
      expect(q(el, 'config-save').disabled).toBe(true)
    }
  })

  it('has no Remove where the server needs one, or where none is set', async () => {
    const { el } = await open([], { key: 'auth', value: { apiJwtSecret: MASK, mcpJwtSecret: MASK, clientSecret: '', token: MASK } })
    expect(['apiJwtSecret', 'mcpJwtSecret', 'clientSecret', 'token'].map((k) => !!q(el, `config-remove-auth.${k}`))).toEqual([false, false, false, true])
  })
})

describe('AdminConfigView base URL', () => {
  const app = (extra) => ({ key: 'app', value: { baseUrl: 'http://localhost:3000', port: 3000 }, appUrl: 'http://localhost:3000', ...extra })

  it("shows the region's address for a base URL left at its default, and saves it still empty", async () => {
    // In a region the server sends baseUrl empty, with the address it stands for.
    const regional = app({ value: { baseUrl: '', port: 3000 }, appUrl: 'https://west.app.example', defaultBaseUrl: 'https://west.app.example' })
    const seen = serve({
      [`GET ${CONFIGS}`]: [[{ configurations: [regional] }, 200]],
      [`PUT ${CONFIGS}/app`]: [[{ ...regional, value: { baseUrl: '', port: 3001 } }, 200]],
    })
    const el = await mount()
    const input = q(el, 'config-app.baseUrl')
    expect(input.value).toBe('')
    expect(input.placeholder).toBe("https://west.app.example (this region's address)")
    await type(q(el, 'config-app.port'), '3001')
    q(el, 'config-save').click()
    await settle()
    expect(JSON.parse(seen.at(-1).init.body)).toEqual({ value: { baseUrl: '', port: 3001 } })
    expect(q(el, 'config-app.baseUrl').placeholder).toBe("https://west.app.example (this region's address)")
  })

  it('shows a base URL that is set as it is, the region\'s address only once emptied', async () => {
    serve({ [`GET ${CONFIGS}`]: [[{ configurations: [app({ value: { baseUrl: 'https://agentrq.example.org', port: 3000 }, defaultBaseUrl: 'https://west.app.example' })] }, 200]] })
    const el = await mount()
    const input = q(el, 'config-app.baseUrl')
    expect(input.value).toBe('https://agentrq.example.org')
    await type(input, '')
    expect(input.placeholder).toBe("https://west.app.example (this region's address)")
  })

  it('shows the default as it is without regions', async () => {
    serve({ [`GET ${CONFIGS}`]: [[{ configurations: [app()] }, 200]] })
    const el = await mount()
    expect(q(el, 'config-app.baseUrl').value).toBe('http://localhost:3000')
    expect(q(el, 'config-app.baseUrl').placeholder).toBe('')
  })
})
