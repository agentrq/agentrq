// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * The operator's config page: the calls behind it, and the page, one
 * vertical tab per config block.
 */

import { describe, it, expect, vi, afterEach } from 'vitest'
import { createApp, h, nextTick } from 'vue'
import { readFileSync } from 'node:fs'
import { resolve } from 'node:path'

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
import { giveReason } from './configReason'
import { SIGN_IN_MOVES } from '../src/utils/adminConfigHelp'

const CONFIGS = '/admin/v1/configurations'
// What the server sends for a secret that is set.
const MASK = '••••••••'

const blocks = () => [
  { key: 'smtp', value: { enabled: true, host: 'mail', port: 587, password: MASK, from: null } },
  { key: 'auth', value: { apiJwtSecret: MASK, mcpJwtSecret: MASK, allowedRedirectDomains: ['a.com', 'b.com'], google: { clientId: 'g', clientSecret: '' } } },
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
    expect(tabs.map((t) => t.textContent.trim())).toEqual(['Auth', 'SMTP', 'Web push', 'Skills', 'Future', 'History'])
    expect(qa(el, 'settings-group-name').map((g) => g.textContent.trim())).toEqual(['Security', 'Messaging', 'Features', 'Other', 'Versions'])
    expect(el.querySelector('[role="tablist"]').getAttribute('aria-orientation')).toBe('vertical')
    expect(tabs[0].getAttribute('aria-selected')).toBe('true')
    expect([...q(el, 'config-tab-select').options].map((o) => o.value)).toEqual(['auth', 'smtp', 'webPush', 'skills', 'future', 'history'])
    expect([...q(el, 'config-tab-select').querySelectorAll('optgroup')].map((g) => g.label)).toEqual(['Security', 'Messaging', 'Features', 'Other', 'Versions'])
    tabs[1].click()
    await nextTick()

    expect(q(el, 'config-smtp.enabled').getAttribute('aria-checked')).toBe('true')
    expect(q(el, 'config-smtp.host').value).toBe('mail')
    expect(q(el, 'config-smtp.port').type).toBe('number')
    expect(q(el, 'config-smtp.password').type).toBe('password')
    expect(q(el, 'config-smtp.from').value).toBe('')
    expect(q(el, 'config-reveal-smtp.host')).toBeNull()

    // A secret is hidden until its eye is pressed, and hidden again after.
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
    expect(el.textContent).toContain('Host')
    expect(q(el, 'config-save').disabled).toBe(true)

    tabs[0].click()
    await nextTick()
    expect(q(el, 'config-auth.apiJwtSecret').type).toBe('password')
    expect(q(el, 'config-auth.allowedRedirectDomains').value).toBe('a.com, b.com')
    expect(qa(el, 'config-group')).toHaveLength(1)
    expect(q(el, 'config-auth.google.clientId').value).toBe('g')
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

  it('describes each block, group and setting in a line linked to its field', async () => {
    serve({ [`GET ${CONFIGS}`]: [[{ configurations: blocks() }, 200]] })
    const el = await mount()
    expect(q(el, 'config-block-help').textContent).toBe('How people sign in to the web app.')
    // A group's line sits under its name.
    expect(q(el, 'config-group').querySelector('[data-test="config-help"]').textContent).toBe('Sign in with a Google account.')

    // A field's line describes it, and its name is its label.
    const input = q(el, 'config-auth.apiJwtSecret')
    const line = document.getElementById(input.getAttribute('aria-describedby'))
    expect(line.textContent).toBe("The key a person's session tokens, terminal and browser tickets and sign-in state are signed with. Required. Changing it signs everyone out.")
    expect(el.querySelector(`label[for="${input.id}"]`).textContent).toContain('Api jwt secret')

    await openTab(el, 'smtp')
    const sw = q(el, 'config-smtp.enabled')
    expect(document.getElementById(sw.getAttribute('aria-describedby')).textContent).toBe('Sends email through the server below. Off, no email is sent.')
    expect(el.querySelector(`label[for="${sw.id}"]`).textContent).toBe('Enabled')

    // A block or setting with no help shows none.
    await openTab(el, 'future')
    expect(q(el, 'config-block-help')).toBeNull()
    expect(q(el, 'config-help')).toBeNull()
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
    expect(q(el, 'config-tab-select').options[1].textContent).toBe('SMTP •')

    q(el, 'config-save').click()
    await giveReason()
    await settle()
    await nextTick()
    expect(JSON.parse(seen[1].init.body)).toEqual({ value: saved, reason: 'why' })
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
      await giveReason()
      await settle()
      await nextTick()
    }
    expect(seen.slice(1).map((s) => JSON.parse(s.init.body).revision)).toEqual(['r1', 'r2'])
    expect(el.textContent).toContain('the config was changed meanwhile')
    expect(q(el, 'config-smtp.host').value).toBe('two')
  })

  it('reads lists and numbers back, and resets an edit', async () => {
    serve({ [`GET ${CONFIGS}`]: [[{ configurations: blocks() }, 200]] })
    const el = await mount()
    await openTab(el, 'smtp')
    await type(q(el, 'config-smtp.port'), '')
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
    await type(q(el, 'config-auth.allowedRedirectDomains'), 'x.com, , y.com')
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
    q(el, 'config-reveal-smtp.password').click()
    await nextTick()
    expect(input.value).toBe('')

    // Typed and emptied again, it is still the stored secret: nothing to save.
    await type(input, 'x')
    expect(qa(el, 'settings-dirty')).toHaveLength(1)
    await type(input, '')
    expect(qa(el, 'settings-dirty')).toHaveLength(0)

    await type(input, 'n3w$%#!')
    expect(input.value).toBe('n3w$%#!')
    q(el, 'config-save').click()
    await giveReason()
    await settle()
    expect(JSON.parse(seen[1].init.body).value.password).toBe('n3w$%#!')
    await nextTick()
    expect(input.value).toBe('')

    // An unset secret is an empty field, with nothing to keep.
    await openTab(el, 'auth')
    expect(q(el, 'config-auth.google.clientSecret').placeholder).toBe('')
    expect(q(el, 'config-auth.apiJwtSecret').value).toBe('')
  })

  it('generates a random JWT secret, shown, and saves it', async () => {
    const seen = serve({
      [`GET ${CONFIGS}`]: [[{ configurations: blocks() }, 200]],
      [`PUT ${CONFIGS}/auth`]: [[{ key: 'auth', value: blocks()[1].value }, 200]],
    })
    const el = await mount()
    // Only a key the server signs with; a provider's secret is not made up.
    expect(q(el, 'config-generate-auth.google.clientSecret')).toBeNull()
    await openTab(el, 'smtp')
    expect(q(el, 'config-generate-smtp.password')).toBeNull()
    expect(q(el, 'config-generate-smtp.host')).toBeNull()
    await openTab(el, 'auth')

    const button = q(el, 'config-generate-auth.mcpJwtSecret')
    expect(button.getAttribute('aria-label')).toBe('Generate mcp jwt secret')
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
    await giveReason()
    await settle()
    const sent = JSON.parse(seen[1].init.body).value
    expect(sent.mcpJwtSecret).toBe(generated)
    expect(sent.apiJwtSecret).toBe(MASK)
  })

  it('says which secrets to replace, on every tab, and then to restart', async () => {
    const auth = (secretsToReplace, secretsReplaced) => ({ ...blocks()[1], secretsToReplace, secretsReplaced })
    serve({
      [`GET ${CONFIGS}`]: [[{ configurations: [blocks()[0], auth(['apiJwtSecret', 'mcpJwtSecret', 'later'])] }, 200]],
      [`PUT ${CONFIGS}/auth`]: [[auth(['apiJwtSecret'], ['mcpJwtSecret']), 200], [auth(undefined, ['apiJwtSecret', 'mcpJwtSecret']), 200]],
    })
    const el = await mount()
    const said = () => q(el, 'config-secrets')?.textContent.replace(/\s+/g, ' ').trim()
    await openTab(el, 'smtp')
    expect(said()).toMatch(/^Replace Api jwt secret and Mcp jwt secret\. .*everybody signs in again\. .*every MCP client connected again\. Who does what afterwards$/)
    expect(said()).not.toContain('later')
    expect(q(el, 'config-secrets-restart')).toBeNull()
    expect(q(el, 'config-secrets-guide').href).toMatch(/SETUP_PRODUCTION\.md#replace-a-secret$/)
    q(el, 'config-secrets-open').click()
    await nextTick()

    for (const [field, left, saved] of [['mcpJwtSecret', /^Replace Api jwt secret\. (?!.*MCP client)/, 'Mcp jwt secret'], ['apiJwtSecret', undefined, 'Api jwt secret and Mcp jwt secret']]) {
      q(el, `config-generate-auth.${field}`).click()
      await nextTick()
      q(el, 'config-save').click()
      await giveReason()
      await settle()
      if (left) expect(said()).toMatch(left)
      else expect(said()).toBeUndefined()
      expect(q(el, 'config-secrets-restart').textContent.trim()).toBe(`Restart the server. The new ${saved} is saved, and is used only after that.`)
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
    await giveReason()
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

  it('lists Telemetry under Monitoring, its two switches side by side, and saves one turned off', async () => {
    const seen = serve({
      [`GET ${CONFIGS}`]: [[{ configurations: [...blocks(), { key: 'telemetry', value: { database: true, prometheus: true } }] }, 200]],
      [`PUT ${CONFIGS}/telemetry`]: [[{ key: 'telemetry', value: { database: false, prometheus: true } }, 200]],
    })
    const el = await mount()
    expect(qa(el, 'settings-group-name').map((g) => g.textContent.trim()).slice(-3)).toEqual(['Monitoring', 'Other', 'Versions'])
    expect(q(el, 'config-side-by-side')).toBeNull()
    await openTab(el, 'telemetry')
    const cards = q(el, 'config-side-by-side')
    expect([...cards.querySelectorAll('[role="switch"]')].map((s) => s.dataset.test)).toEqual(['config-telemetry.database', 'config-telemetry.prometheus'])
    expect(qa(el, 'config-help').map((p) => p.textContent).join(' ')).toContain('never an account or workspace')
    q(el, 'config-telemetry.database').click()
    await nextTick()
    q(el, 'config-save').click()
    await giveReason()
    await settle()
    expect(JSON.parse(seen.at(-1).init.body)).toEqual({ value: { database: false, prometheus: true }, reason: 'why' })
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
    await giveReason()
    await settle()
    await nextTick()
    expect(q(el, 'config-error').textContent.trim()).toBe('smtp: port must be a number')
    expect(q(el, 'config-smtp.host').value).toBe('other')
  })

  it('goes to the sign-in once the admin session has ended', async () => {
    serve({ [`GET ${CONFIGS}`]: [[{ error: 'admin session required' }, 401]] })
    await mount()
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

describe('AdminConfigView sign-in providers', () => {
  const provider = { id: 'gitlab', name: 'GitLab', clientId: 'cid', clientSecret: MASK, authUrl: 'https://gl/a', tokenUrl: 'https://gl/t', userInfoUrl: 'https://gl/u', scopes: ['openid'], iconUrl: '' }
  const withProviders = (providers) => [
    { key: 'app', value: { baseUrl: '' }, appUrl: 'https://app.example' },
    { key: 'auth', value: { allowedRedirectDomains: [], apiJwtSecret: MASK, github: { clientId: '' }, mcpJwtSecret: MASK, oauth2Providers: providers } },
  ]

  async function openAuth(replies) {
    const seen = serve(replies)
    const el = await mount()
    await openTab(el, 'auth')
    return { el, seen }
  }

  it('shows the MCP JWT secret right after the API one', async () => {
    const { el } = await openAuth({ [`GET ${CONFIGS}`]: [[{ configurations: withProviders([]) }, 200]] })
    const ids = [...el.querySelectorAll('[data-test^="config-auth."]')].map((e) => e.dataset.test)
    expect(ids.slice(0, 3)).toEqual(['config-auth.allowedRedirectDomains', 'config-auth.apiJwtSecret', 'config-auth.mcpJwtSecret'])
  })

  it('lists the providers, each with its callback URL, and adds and removes them', async () => {
    const { el, seen } = await openAuth({
      [`GET ${CONFIGS}`]: [[{ configurations: withProviders([provider]) }, 200]],
      [`PUT ${CONFIGS}/auth`]: [[{ key: 'auth', value: {} }, 200]],
    })
    expect(qa(el, 'config-list-item')).toHaveLength(1)
    expect(q(el, 'config-auth.oauth2Providers.0.clientSecret').type).toBe('password')
    expect(q(el, 'config-auth.oauth2Providers.0.clientSecret').placeholder).toContain('Set.')
    // A link is never a secret, even when its name says token.
    expect(q(el, 'config-auth.oauth2Providers.0.tokenUrl').type).toBe('text')
    expect(q(el, 'config-reveal-auth.oauth2Providers.0.tokenUrl')).toBeNull()
    expect(q(el, 'config-list').querySelector('[data-test="config-help"]').textContent).toContain('OpenID Connect')
    const idInput = q(el, 'config-auth.oauth2Providers.0.id')
    expect(document.getElementById(idInput.getAttribute('aria-describedby')).textContent).toContain('lowercase letters')
    expect(q(q(el, 'config-list-item'), 'config-callback-url').querySelector('code').textContent).toBe('https://app.example/api/v1/auth/oauth2/gitlab/callback')

    q(el, 'config-list-add').click()
    await nextTick()
    const items = qa(el, 'config-list-item')
    expect(items).toHaveLength(2)
    expect(items[1].textContent).toContain('New provider')
    expect(q(items[1], 'config-callback-url').querySelector('code').textContent).toBe('https://app.example/api/v1/auth/oauth2/<id>/callback')
    expect(q(items[1], 'config-callback-copy').disabled).toBe(true)
    expect(q(el, 'config-auth.oauth2Providers.1.scopes').value).toBe('openid, email, profile')
    expect(q(el, 'config-auth.oauth2Providers.1.clientSecret').placeholder).toBe('')
    await type(q(el, 'config-auth.oauth2Providers.1.id'), 'okta')
    await type(q(el, 'config-auth.oauth2Providers.1.name'), 'Okta')
    expect(qa(el, 'config-list-item')[1].textContent).toContain('Okta')
    expect(q(qa(el, 'config-list-item')[1], 'config-callback-url').querySelector('code').textContent).toBe('https://app.example/api/v1/auth/oauth2/okta/callback')

    qa(el, 'config-list-remove')[0].click()
    await nextTick()
    expect(qa(el, 'config-list-item')).toHaveLength(1)
    q(el, 'config-save').click()
    await giveReason()
    await settle()
    const sent = JSON.parse(seen.find((s) => s.init.method === 'PUT').init.body).value.oauth2Providers
    expect(sent).toEqual([{ id: 'okta', name: 'Okta', clientId: '', clientSecret: '', authUrl: '', tokenUrl: '', userInfoUrl: '', scopes: ['openid', 'email', 'profile'], iconUrl: '' }])
  })

  it('copies a callback URL, or says it could not', async () => {
    const { el } = await openAuth({ [`GET ${CONFIGS}`]: [[{ configurations: withProviders([provider]) }, 200]] })
    const writeText = vi.fn(() => Promise.resolve())
    vi.stubGlobal('navigator', { clipboard: { writeText } })
    const { toasts } = useToasts()
    const before = toasts.value.length
    const button = q(q(el, 'config-list-item'), 'config-callback-copy')
    expect(button.textContent.trim()).toBe('Copy')
    button.click()
    await settle()
    expect(writeText).toHaveBeenCalledWith('https://app.example/api/v1/auth/oauth2/gitlab/callback')
    expect(button.textContent.trim()).toBe('Copied')
    expect(toasts.value).toHaveLength(before)
    await vi.waitFor(() => expect(button.textContent.trim()).toBe('Copy'), { timeout: 3000 })

    vi.stubGlobal('navigator', { clipboard: { writeText: () => Promise.reject(new Error('denied')) } })
    q(q(el, 'config-list-item'), 'config-callback-copy').click()
    await settle()
    expect(toasts.value.at(-1).message).toBe('Could not copy. Select the URL and copy it.')
  })

  it('starts a callback URL with the page origin before the app block is known', async () => {
    const { el } = await openAuth({ [`GET ${CONFIGS}`]: [[{ configurations: withProviders([provider]).slice(1) }, 200]] })
    expect(q(q(el, 'config-list-item'), 'config-callback-url').querySelector('code').textContent).toBe(`${window.location.origin}/api/v1/auth/oauth2/gitlab/callback`)
  })

  // In a region an unset app.baseUrl is the region's address, which only the
  // server knows; saving the regions can change it.
  it('starts a callback URL with the address the server sends, also after a save', async () => {
    const list = [{ id: 'us', name: 'US' }]
    const configs = [...withProviders([provider]), { key: 'regions', value: { list }, env: { current: 'us', home: true }, appUrl: 'https://app.example' }]
    const { el } = await openAuth({
      [`GET ${CONFIGS}`]: [[{ configurations: configs }, 200]],
      [`PUT ${CONFIGS}/regions`]: [[{ key: 'regions', value: { list }, env: { current: 'us', home: true }, appUrl: 'https://us.app.example' }, 200]],
      [`PUT ${CONFIGS}/auth`]: [[configs[1], 200]],
    })
    const callback = () => q(q(el, 'config-list-item'), 'config-callback-url').querySelector('code').textContent
    expect(callback()).toBe('https://app.example/api/v1/auth/oauth2/gitlab/callback')
    await openTab(el, 'regions')
    const name = q(el, 'config-regions.list.0.name')
    name.value = 'America'
    name.dispatchEvent(new Event('input'))
    await settle()
    q(el, 'config-save').click()
    await giveReason()
    await settle()
    await openTab(el, 'auth')
    expect(callback()).toBe('https://us.app.example/api/v1/auth/oauth2/gitlab/callback')
  })

  it('shows the Google and GitHub callback URLs in their groups', async () => {
    const configs = withProviders([])
    configs[1].value.google = { clientId: '', clientSecret: '' }
    const { el } = await openAuth({ [`GET ${CONFIGS}`]: [[{ configurations: configs }, 200]] })
    const shown = qa(el, 'config-group').map((g) => [g.querySelector('legend').textContent, q(g, 'config-callback-url').querySelector('code').textContent])
    expect(shown).toEqual([
      [expect.stringContaining('auth.github'), 'https://app.example/api/v1/auth/github/callback'],
      [expect.stringContaining('auth.google'), 'https://app.example/api/v1/auth/google/callback'],
    ])
    expect(qa(el, 'config-callback-copy').every((b) => !b.disabled)).toBe(true)
  })

  // The home region also signs people in at its address with no region, where
  // desktop apps and extensions start, so each provider needs a callback there.
  it('shows a sign-in callback URL at each address the server names, also after a save', async () => {
    const list = [{ id: 'us', name: 'US' }]
    const regions = (signInUrls) => ({ key: 'regions', value: { list }, env: { current: 'us', home: true }, appUrl: signInUrls[0], signInUrls })
    const configs = [...withProviders([provider]), regions(['https://us.app.example', 'https://app.example'])]
    configs[1].value.google = { clientId: '', clientSecret: '' }
    const { el } = await openAuth({
      [`GET ${CONFIGS}`]: [[{ configurations: configs }, 200]],
      [`PUT ${CONFIGS}/regions`]: [[regions(['https://us.app.example', 'https://app.example', 'https://other.example']), 200]],
    })
    const google = () => qa(el, 'config-group').find((g) => g.querySelector('legend').textContent.includes('auth.google'))
    const shown = () => qa(google(), 'config-callback-url').map((u) => [u.querySelector('p').textContent, u.querySelector('code').textContent])
    expect(shown()).toEqual([
      ['Callback URL', 'https://us.app.example/api/v1/auth/google/callback'],
      ['Callback URL at app.example', 'https://app.example/api/v1/auth/google/callback'],
    ])
    expect(qa(q(el, 'config-list-item'), 'config-callback-url').map((u) => u.querySelector('code').textContent)).toEqual([
      'https://us.app.example/api/v1/auth/oauth2/gitlab/callback', 'https://app.example/api/v1/auth/oauth2/gitlab/callback',
    ])
    await openTab(el, 'regions')
    const name = q(el, 'config-regions.list.0.name')
    name.value = 'America'
    name.dispatchEvent(new Event('input'))
    await settle()
    q(el, 'config-save').click()
    await giveReason()
    await settle()
    await openTab(el, 'auth')
    expect(shown().map(([, url]) => url)).toEqual([
      'https://us.app.example/api/v1/auth/google/callback', 'https://app.example/api/v1/auth/google/callback', 'https://other.example/api/v1/auth/google/callback',
    ])
  })

  it("shows the GitHub App's callback URL, under Features", async () => {
    const configs = [withProviders([])[0], { key: 'githubApp', value: { enabled: false, appId: '', slug: '', clientId: '', clientSecret: MASK, privateKey: MASK } }]
    const { el } = await openAuth({ [`GET ${CONFIGS}`]: [[{ configurations: configs }, 200]] })
    await openTab(el, 'githubApp')
    const urls = qa(el, 'config-callback-url')
    expect(urls.map((u) => [u.querySelector('p').textContent, u.querySelector('code').textContent])).toEqual([
      ['Callback URL', 'https://app.example/github/callback'],
    ])
    expect(el.textContent).toContain('GitHub App')
  })

  it("shows the GitLab app's callback URL, under Features", async () => {
    const configs = [withProviders([])[0], { key: 'gitlabApp', value: { enabled: false, host: 'gitlab.com', clientId: '', clientSecret: MASK } }]
    const { el } = await openAuth({ [`GET ${CONFIGS}`]: [[{ configurations: configs }, 200]] })
    await openTab(el, 'gitlabApp')
    const urls = qa(el, 'config-callback-url')
    expect(urls.map((u) => [u.querySelector('p').textContent, u.querySelector('code').textContent])).toEqual([
      ['Callback URL', 'https://app.example/gitlab/callback'],
    ])
    expect(el.textContent).toContain('GitLab app')
  })

  it("shows the Slack app's redirect and request URLs, and copies one", async () => {
    const configs = [withProviders([])[0], { key: 'slack', value: { appId: '', clientId: '', clientSecret: MASK, enabled: false, signingSecret: MASK } }]
    const { el } = await openAuth({ [`GET ${CONFIGS}`]: [[{ configurations: configs }, 200]] })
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
    const configs = [withProviders([])[0], { key: 'smtp', value: { host: '' } }]
    const { el } = await openAuth({ [`GET ${CONFIGS}`]: [[{ configurations: configs }, 200]] })
    await openTab(el, 'smtp')
    expect(q(el, 'config-urls')).toBeNull()
  })

  it('says nothing of providers an add-on that is on has taken over', async () => {
    const auth = { google: { clientId: 'g' }, github: { clientId: 'h' }, oauth2Providers: [{ id: 'okta' }] }
    for (const [takenOver, notices] of [
      [undefined, 1],
      [['google', 'github', 'oauth2Providers'], 0],
      [['google.clientId', 'github', 'oauth2Providers'], 0],
      [['google', 'github'], 1],
      [['google.clientSecret', 'github', 'oauth2Providers'], 1],
    ]) {
      serve({ [`GET ${CONFIGS}`]: [[{ configurations: [{ key: 'auth', value: auth, takenOver }] }, 200]] })
      const el = await mount()
      await openTab(el, 'auth')
      expect([takenOver, qa(el, 'config-sign-in-moves').length]).toEqual([takenOver, notices])
      apps.splice(0).forEach((app) => app.unmount())
      document.body.innerHTML = ''
    }
  })

  it('says, above the providers, that this sign-in moves to AgentRQ Pro, only while one is set', async () => {
    const none = { github: { clientId: '' }, google: { clientId: null }, oauth2Providers: [] }
    for (const [set, shown] of [
      [{}, false],
      [{ google: { clientId: 'g' } }, true],
      [{ github: { clientId: 'gh' } }, true],
      [{ oauth2Providers: [provider] }, true],
      [{ google: { clientId: 'g' }, github: { clientId: 'gh' }, oauth2Providers: [provider] }, true],
    ]) {
      const configs = withProviders([])
      Object.assign(configs[1].value, none, set)
      const { el } = await openAuth({ [`GET ${CONFIGS}`]: [[{ configurations: configs }, 200]] })
      const notices = qa(el, 'config-sign-in-moves')
      expect(notices, JSON.stringify(set)).toHaveLength(shown ? 1 : 0)
      if (!shown) continue
      const text = notices[0].textContent
      for (const part of Object.values(SIGN_IN_MOVES)) expect(text).toContain(part)
      expect(text).toContain('To get AgentRQ Pro, email hi@agentrq.com.')
      const ask = new URL(q(el, 'config-sign-in-moves-ask').getAttribute('href'))
      expect([ask.protocol, ask.pathname, ask.searchParams.get('subject')]).toEqual(['mailto:', 'hi@agentrq.com', 'AgentRQ Pro: sign-in providers'])
      // Right above the first provider, after the settings that are not one.
      const after = (node) => Boolean(notices[0].compareDocumentPosition(node) & Node.DOCUMENT_POSITION_FOLLOWING)
      expect(after(q(el, 'config-auth.mcpJwtSecret'))).toBe(false)
      expect(after(qa(el, 'config-group')[0])).toBe(true)
    }
  })

  it('says it with no Google or GitHub settings, and not on another block', async () => {
    const configs = [...withProviders([provider]), { key: 'githubApp', value: { clientId: 'x', enabled: true } }]
    delete configs[1].value.github
    const { el } = await openAuth({ [`GET ${CONFIGS}`]: [[{ configurations: configs }, 200]] })
    expect(qa(el, 'config-sign-in-moves')).toHaveLength(1)
    await openTab(el, 'githubApp')
    expect(q(el, 'config-sign-in-moves')).toBeNull()
  })

  // Root sign-in is off by default: without this the upgrade locks everyone out.
  it('names the setting that turns root sign-in on, as the page labels it', async () => {
    const configs = withProviders([provider])
    configs[1].value.rootLoginEnabled = false
    const { el } = await openAuth({ [`GET ${CONFIGS}`]: [[{ configurations: configs }, 200]] })
    expect(el.textContent).toContain('auth.rootLoginEnabled')
    const label = 'Root login enabled'
    expect([...el.querySelectorAll('label, span, p')].some((n) => n.textContent.trim() === label)).toBe(true)
    expect(q(el, 'config-sign-in-moves').textContent).toContain(`turn on ${label}, under Auth on the admin config page`)
    // The admin pages and root sign-in are both closed without one.
    expect(q(el, 'config-sign-in-moves').textContent).toContain('Set a strong AGENTRQ_AUTH_ROOT_ACCESS_TOKEN of your own first')
  })

  // The server logs the same words at each start.
  it('says what the server logs', () => {
    const go = readFileSync(resolve(__dirname, '../../backend/internal/service/auth/sign_in_moves.go'), 'utf8')
    const logged = [...go.slice(go.indexOf('const SignInMovesNotice')).split('\n\n')[0].matchAll(/"([^"]*)"/g)].map((m) => m[1]).join('')
    expect(logged).toBe(Object.values(SIGN_IN_MOVES).join(' '))
    expect(logged).toContain('A server that already has AgentRQ Pro turns on its sign-in add-on before that upgrade.')
  })

  it('is said by the setup docs too, with how to get AgentRQ Pro', () => {
    for (const doc of ['DOCKER.md', 'SETUP.md', 'docs/SETUP_PRODUCTION.md']) {
      const text = readFileSync(resolve(__dirname, '../..', doc), 'utf8')
      expect(text, doc).toContain(SIGN_IN_MOVES.text)
      expect(text, doc).toContain(SIGN_IN_MOVES.unaffected)
      expect(text, doc).toContain('To get AgentRQ Pro, email [hi@agentrq.com](mailto:hi@agentrq.com).')
    }
  })

  it('uploads an icon into the provider, or says why not', async () => {
    const { el } = await openAuth({
      [`GET ${CONFIGS}`]: [[{ configurations: withProviders([provider]) }, 200]],
      [`POST ${ICONS}`]: [
        [{ url: 'https://cdn.example/login-icons/abc' }, 201],
        [{ error: { message: 'the icon must be a PNG', code: 422 } }, 422],
        [{ error: 'admin session required' }, 401],
      ],
    })
    expect(q(el, 'config-icon-preview')).toBeNull()
    const input = q(el, 'config-upload-auth.oauth2Providers.0.iconUrl').querySelector('input[type=file]')
    const pick = async (files) => {
      Object.defineProperty(input, 'files', { value: files, configurable: true })
      input.dispatchEvent(new Event('change'))
      await settle()
      await nextTick()
    }

    await pick([])
    expect(q(el, 'config-auth.oauth2Providers.0.iconUrl').value).toBe('')

    await pick([new File(['png'], 'i.png', { type: 'image/png' })])
    expect(q(el, 'config-auth.oauth2Providers.0.iconUrl').value).toBe('https://cdn.example/login-icons/abc')
    expect(q(el, 'config-icon-preview').getAttribute('src')).toBe('https://cdn.example/login-icons/abc')
    expect(q(el, 'config-upload-error')).toBeNull()

    await pick([new File(['x'], 'i.svg', { type: 'image/svg+xml' })])
    expect(q(el, 'config-upload-error').textContent).toBe('the icon must be a PNG')

    await pick([new File(['x'], 'i.png', { type: 'image/png' })])
    expect(q(el, 'config-upload-error').textContent).toBe('The admin session has ended. Sign in again to upload.')
    expect(q(el, 'config-auth.oauth2Providers.0.iconUrl').value).toBe('https://cdn.example/login-icons/abc')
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
      const eye = q(el, `config-reveal-future.${k}`)
      expect(eye).not.toBeNull()
      eye.click()
      await nextTick()
      expect([k, input.type, input.getAttribute('autocomplete')]).toEqual([k, 'text', 'off'])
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
    await giveReason()
    await settle()
    expect(JSON.parse(seen.at(-1).init.body)).toEqual({ value: { baseUrl: '', port: 3001 }, reason: 'why' })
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
