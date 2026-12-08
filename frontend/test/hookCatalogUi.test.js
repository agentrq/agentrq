// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * Adding a hook: the catalog calls, the list made from the catalog and the
 * server's hooks, the New registration page, and a secret input that names
 * one of the account's secrets.
 */

import { describe, it, expect, vi, afterEach, beforeEach } from 'vitest'
import { createApp, h, nextTick, reactive } from 'vue'

const push = vi.fn()
const route = reactive({ path: '/events/hooks/new', params: {}, query: {} })
vi.mock('vue-router', () => ({
  useRouter: () => ({ push, replace: vi.fn() }),
  useRoute: () => route,
}))

import { fetchHookCatalog, installCatalogHook } from '../src/api'
import { useToasts } from '../src/composables/useToasts'
import { notifyWebMCPChange } from '../src/composables/useWebMCPChanges'
import { takeTokenUrl } from '../src/utils/hooks'
import { BUILT_IN, YOURS, groupsOf, matches, pickable, sections } from '../src/utils/hookCatalog'
import HookRegistrationForm from '../src/components/HookRegistrationForm.vue'
import HookNewView from '../src/views/HookNewView.vue'

const API = '/api/v1'
const ICON = 'data:image/svg+xml;base64,PHN2Zy8+'

const secretInput = { name: 'webhookSecret', label: 'Signing secret', type: 'string', secret: true, required: true, fromProvider: true }
const hook = (over = {}) => ({
  id: 'pd1', builtIn: false, name: 'pagerduty', version: '1.2.0', description: 'PagerDuty incidents', enabled: true, icon: ICON,
  inputs: [secretInput, { name: 'services', type: 'array', items: 'string', secret: false, required: false }],
  events: [{ name: 'incident.triggered' }, { name: 'incident.resolved' }],
  ...over,
})
const entry = (over = {}) => ({
  name: 'pagerduty', version: '1.2.0', description: 'PagerDuty incidents', group: 'Incident management', category: 'Alerting', icon: ICON,
  inputs: [secretInput, { name: 'services', type: 'array', items: 'string', secret: false, required: false }],
  events: [{ name: 'incident.triggered', description: 'Opened' }, { name: 'incident.acknowledged' }, { name: 'incident.resolved' }, { name: 'incident.escalated' }],
  setup: null, docsUrl: 'https://github.com/agentrq/mesher-hooks/tree/main/hooks/pagerduty',
  release: { tag: 'pagerduty-v1.2.0', url: 'https://example.test/pagerduty.wasm' }, installed: null,
  ...over,
})
const github = (over = {}) => entry({
  name: 'github', version: '2.0.0', description: 'GitHub webhooks', group: 'Code', category: 'Source control',
  inputs: [{ name: 'token', type: 'string', secret: true, required: true }], events: [{ name: 'push' }], docsUrl: '', ...over,
})
const generic = (over = {}) => hook({ id: 'gen1', builtIn: true, name: 'generic', version: '1.0.0', description: 'Any JSON request', icon: '', inputs: [], events: [{ name: 'request.received' }], ...over })
const events = [{ id: 'ev1', name: 'incident' }]

function serve(replies) {
  const seen = []
  vi.stubGlobal('fetch', vi.fn((url, init = {}) => {
    seen.push({ url, init })
    const queue = replies[`${init.method || 'GET'} ${url}`]
    const [body, status] = (queue?.length > 1 ? queue.shift() : queue?.[0]) ?? [{ error: { message: 'not found' } }, 404]
    return Promise.resolve(new Response(body === undefined ? null : JSON.stringify(body), { status }))
  }))
  return seen
}

const settle = () => new Promise((r) => setTimeout(r, 0))
async function flush() {
  for (let i = 0; i < 8; i++) await settle()
  await nextTick()
}

const RouterLink = { props: ['to'], setup: (props, { slots, attrs }) => () => h('a', { ...attrs, href: props.to }, slots.default?.()) }
const apps = []
async function mount(component, props = {}) {
  const el = document.createElement('div')
  document.body.append(el)
  const app = createApp({ render: () => h(component, props) })
  app.component('RouterLink', RouterLink)
  app.mount(el)
  apps.push(app)
  await flush()
  return el
}

const q = (el, test) => el.querySelector(`[data-test="${test}"]`)
const qa = (el, test) => [...el.querySelectorAll(`[data-test="${test}"]`)]
const toasts = () => useToasts().toasts.value.map((t) => t.message)
const calls = (seen) => seen.map((s) => `${s.init.method || 'GET'} ${s.url}${s.init.body ? ` ${s.init.body}` : ''}`)
const card = (el, name) => el.querySelector(`[data-test="catalog-entry"][data-name="${name}"]`)
const names = (el) => qa(el, 'catalog-entry').map((c) => c.dataset.name)
function type(input, value) {
  input.value = value
  input.dispatchEvent(new Event('input'))
}
function errorFor(control) {
  const ids = (control.getAttribute('aria-describedby') || '').split(' ')
  return ids.map((id) => document.getElementById(id)).find((n) => n?.dataset.test === 'field-error')?.textContent.trim() ?? ''
}
function select(el, value) {
  el.value = value
  el.dispatchEvent(new Event('change'))
}

beforeEach(() => {
  route.query = {}
})

afterEach(() => {
  apps.splice(0).forEach((app) => app.unmount())
  document.body.innerHTML = ''
  vi.unstubAllGlobals()
  push.mockClear()
  useToasts().toasts.value = []
})

describe('the catalog calls', () => {
  it('read the catalog and install by name', async () => {
    const seen = serve({
      [`GET ${API}/hooks/catalog`]: [[{ enabled: true, reachable: true, hooks: [] }, 200]],
      [`POST ${API}/hooks/catalog/a%2Fb/install`]: [[hook(), 200], [{ error: { message: 'The release does not match the catalog' } }, 502]],
    })
    expect(await fetchHookCatalog()).toEqual({ enabled: true, reachable: true, hooks: [] })
    expect(await installCatalogHook('a/b')).toMatchObject({ id: 'pd1' })
    await expect(installCatalogHook('a/b')).rejects.toThrow('The release does not match the catalog')
    expect(calls(seen)).toEqual([`GET ${API}/hooks/catalog`, `POST ${API}/hooks/catalog/a%2Fb/install`, `POST ${API}/hooks/catalog/a%2Fb/install`])
  })
})

describe('the list to pick from', () => {
  const installed = (over = {}) => ({ hookId: 'pd1', version: '1.0.0', builtIn: false, fromCatalog: true, ...over })

  it('is the catalog and the server\'s other hooks, by name', () => {
    const list = pickable(
      { hooks: [hook({ version: '1.0.0' }), generic(), hook({ id: 'own2', name: 'acme', builtIn: false, inputs: undefined, events: undefined }), hook({ id: 'off', name: 'off', enabled: false })], allowUserHooks: true },
      { hooks: [entry({ installed: installed(), inputs: undefined, events: undefined }), github()] },
    )
    expect(list.map((e) => [e.name, e.group, e.version, e.hook?.id ?? null, e.upgrade])).toEqual([
      ['acme', YOURS, '1.2.0', 'own2', ''],
      ['generic', BUILT_IN, '1.0.0', 'gen1', ''],
      ['github', 'Code', '2.0.0', null, ''],
      ['pagerduty', 'Incident management', '1.0.0', 'pd1', '1.2.0'],
    ])
    expect(list[0]).toMatchObject({ inputs: [], events: [], entry: null })
    expect(list[3]).toMatchObject({ inputs: [], events: [] })
  })

  it('leaves out what installing would add when the account may not add hooks', () => {
    const list = pickable({ hooks: [hook({ version: '1.0.0' })] }, { hooks: [entry({ installed: installed() }), github()] })
    expect(list.map((e) => [e.name, e.upgrade])).toEqual([['pagerduty', '']])
  })

  it('offers an upgrade only of a hook the catalog installed, as the account\'s own', () => {
    const upgrades = (i) => pickable({ hooks: [hook({ version: '1.0.0' })], allowUserHooks: true }, { hooks: [entry({ installed: installed(i) })] })[0].upgrade
    expect(upgrades({})).toBe('1.2.0')
    expect(upgrades({ fromCatalog: false })).toBe('')
    expect(upgrades({ builtIn: true })).toBe('')
    expect(upgrades({ version: '1.2.0' })).toBe('')
  })

  it('finds a hook just installed by name while the catalog has yet to mark it', () => {
    const list = pickable({ hooks: [hook()] }, { hooks: [entry()] })
    expect(list.map((e) => [e.key, e.hook?.id])).toEqual([['catalog:pagerduty', 'pd1']])
  })

  it('leaves out a catalog hook installed but turned off, and reads empty answers as empty', () => {
    expect(pickable({ hooks: [hook({ enabled: false })], allowUserHooks: true }, { hooks: [entry({ installed: installed() })] })).toEqual([])
    expect(pickable(undefined, undefined)).toEqual([])
    expect(pickable({}, null)).toEqual([])
  })

  it('is searched by every word, and grouped and sectioned', () => {
    const list = pickable({ hooks: [generic()], allowUserHooks: true }, { hooks: [entry(), github()] })
    expect(list.filter((e) => matches(e, '  INCIDENT  resolved ')).map((e) => e.name)).toEqual(['pagerduty'])
    expect(list.filter((e) => matches(e, 'request.received')).map((e) => e.name)).toEqual(['generic'])
    expect(list.filter((e) => matches(e, '')).length).toBe(3)
    expect(groupsOf(list)).toEqual([BUILT_IN, 'Code', 'Incident management'])
    expect(groupsOf([{ group: '' }])).toEqual([])
    expect(sections(list).map((s) => [s.title, s.items.map((e) => e.name)])).toEqual([
      ['Alerting', ['pagerduty']], [BUILT_IN, ['generic']], ['Source control', ['github']],
    ])
    expect(sections([...list, { ...list.find((e) => e.name === 'github'), name: 'gitlab' }]).at(-1).items.map((e) => e.name)).toEqual(['github', 'gitlab'])
  })
})

describe('HookNewView', () => {
  const page = ({ hooks = [generic()], allowUserHooks = true, catalog = { enabled: true, reachable: true, hooks: [entry(), github()] } } = {}) => ({
    [`GET ${API}/hooks`]: [[{ hooks, allowUserHooks }, 200]],
    [`GET ${API}/events`]: [[{ events }, 200]],
    [`GET ${API}/hooks/catalog`]: [catalog === 'fails' ? [{ error: { message: 'down' } }, 500] : [catalog, 200]],
  })

  it('lists the catalog and the server\'s hooks, each with what it checks and the events it writes', async () => {
    serve(page())
    const el = await mount(HookNewView)
    expect(names(el)).toEqual(['pagerduty', 'generic', 'github'])
    expect(q(el, 'catalog-unreachable')).toBeNull()
    const pd = card(el, 'pagerduty')
    expect(q(pd, 'catalog-needs').textContent).toContain('Signing secret')
    expect(qa(pd, 'catalog-events')[0].textContent).toContain('+1')
    expect(pd.querySelector('[title="incident.escalated"]')).not.toBeNull()
    expect(q(pd, 'catalog-pick').textContent.trim()).toBe('Add')
    expect(q(pd, 'catalog-docs').getAttribute('href')).toBe('https://github.com/agentrq/mesher-hooks/tree/main/hooks/pagerduty')
    expect(q(pd, 'hook-icon')).not.toBeNull()
    const gen = card(el, 'generic')
    expect(q(gen, 'catalog-installed').textContent).toBe('built in')
    expect(q(gen, 'catalog-pick').textContent.trim()).toBe('Use')
    expect(q(gen, 'catalog-needs')).toBeNull()
    expect(q(gen, 'catalog-docs')).toBeNull()
    expect(q(card(el, 'github'), 'catalog-events').textContent).not.toContain('+')
    expect(q(card(el, 'github'), 'catalog-needs').textContent).toContain('token')
  })

  it('filters by group and by search, and shows them all again', async () => {
    serve(page())
    const el = await mount(HookNewView)
    const chips = qa(el, 'catalog-group')
    expect(chips.map((c) => c.textContent)).toEqual(['All', BUILT_IN, 'Code', 'Incident management'])
    chips[2].click()
    await flush()
    expect(names(el)).toEqual(['github'])
    expect(chips[2].getAttribute('aria-pressed')).toBe('true')
    chips[2].click()
    await flush()
    expect(names(el)).toHaveLength(3)
    chips[3].click()
    await flush()
    chips[0].click()
    await flush()
    expect(names(el)).toHaveLength(3)
    type(q(el, 'catalog-search'), 'push')
    await flush()
    expect(names(el)).toEqual(['github'])
    chips[3].click()
    await flush()
    expect(names(el)).toEqual([])
    q(el, 'catalog-none').querySelector('button').click()
    await flush()
    expect(names(el)).toHaveLength(3)
    expect(q(el, 'catalog-search').value).toBe('')
  })

  it('installs a catalog hook, then opens the form with it picked, and registers it', async () => {
    const seen = serve({
      ...page(),
      [`GET ${API}/hooks`]: [[{ hooks: [generic()], allowUserHooks: true }, 200], [{ hooks: [generic(), hook()], allowUserHooks: true }, 200]],
      [`POST ${API}/hooks/catalog/pagerduty/install`]: [[hook(), 200]],
      [`POST ${API}/hooks/registrations`]: [[{ error: { message: 'the hook is off' } }, 422], [{ id: 'r9', name: 'PD', urlWithToken: 'https://x/r9?t=k' }, 201]],
    })
    const el = await mount(HookNewView)
    q(card(el, 'pagerduty'), 'catalog-pick').click()
    await flush()
    expect(toasts()).toEqual(['Installed pagerduty 1.2.0.'])
    expect(push).toHaveBeenCalledWith({ path: '/events/hooks/new', query: { hook: 'pd1' } })
    expect(q(el, 'reg-picked').textContent).toContain('pagerduty')
    expect(q(el, 'reg-hook')).toBeNull()
    type(q(el, 'reg-name'), 'PD')
    type(q(el, 'reg-input-webhookSecret'), 's3cret')
    q(el, 'reg-submit').click()
    await flush()
    expect(toasts()).toContain('the hook is off')
    q(el, 'reg-submit').click()
    await flush()
    expect(calls(seen).filter((c) => c.startsWith('POST'))).toEqual([
      `POST ${API}/hooks/catalog/pagerduty/install`,
      `POST ${API}/hooks/registrations {"hookId":"pd1","name":"PD","enabled":true,"inputs":{"webhookSecret":"s3cret"},"routes":{}}`,
      `POST ${API}/hooks/registrations {"hookId":"pd1","name":"PD","enabled":true,"inputs":{"webhookSecret":"s3cret"},"routes":{}}`,
    ])
    expect(push).toHaveBeenLastCalledWith('/events/hooks/r9')
    expect(takeTokenUrl('r9')).toBe('https://x/r9?t=k')
    q(el, 'reg-cancel').click()
    expect(push).toHaveBeenLastCalledWith('/events/hooks')
    q(el, 'reg-change-hook').click()
    await flush()
    expect(push).toHaveBeenLastCalledWith({ path: '/events/hooks/new', query: {} })
    expect(names(el)).toHaveLength(3)
  })

  it('says why an install was refused, and stays on the list', async () => {
    let release
    const seen = serve(page())
    const el = await mount(HookNewView)
    fetch.mockImplementationOnce((url, init) => {
      seen.push({ url, init })
      return new Promise((r) => { release = () => r(new Response(JSON.stringify({ error: { message: 'The release does not match the catalog: version. Nothing was installed.' } }), { status: 502 })) })
    })
    q(card(el, 'pagerduty'), 'catalog-pick').click()
    await flush()
    expect(q(card(el, 'pagerduty'), 'catalog-pick').textContent.trim()).toBe('Installing…')
    expect(q(card(el, 'generic'), 'catalog-pick').disabled).toBe(true)
    release()
    await flush()
    expect(toasts()).toEqual(['The release does not match the catalog: version. Nothing was installed.'])
    expect(push).not.toHaveBeenCalled()
    expect(q(card(el, 'pagerduty'), 'catalog-pick').disabled).toBe(false)
  })

  it('uses a hook already installed, and upgrades one the catalog installed', async () => {
    let release
    const installed = { hookId: 'pd1', version: '1.0.0', builtIn: false, fromCatalog: true }
    const seen = serve({
      ...page({ hooks: [hook({ version: '1.0.0' })], catalog: { enabled: true, reachable: true, hooks: [entry({ installed })] } }),
      [`POST ${API}/hooks/catalog/pagerduty/install`]: [[{ error: { message: 'too big' } }, 422]],
    })
    const el = await mount(HookNewView)
    const pd = card(el, 'pagerduty')
    expect(q(pd, 'catalog-installed').textContent).toBe('installed')
    q(pd, 'catalog-upgrade').click()
    await flush()
    expect(toasts()).toEqual(['too big'])
    fetch.mockImplementationOnce((url, init) => {
      seen.push({ url, init })
      return new Promise((r) => { release = () => r(new Response(JSON.stringify(hook()), { status: 200 })) })
    })
    q(pd, 'catalog-upgrade').click()
    await flush()
    expect(q(pd, 'catalog-upgrade').textContent.trim()).toBe('Upgrading…')
    expect(q(pd, 'catalog-pick').textContent.trim()).toBe('Use')
    release()
    await flush()
    expect(toasts()).toEqual(['too big', 'Upgraded pagerduty to 1.2.0.'])
    q(card(el, 'pagerduty'), 'catalog-pick').click()
    await flush()
    expect(push).toHaveBeenCalledWith({ path: '/events/hooks/new', query: { hook: 'pd1' } })
  })

  it('opens on the hook ?hook= names, and follows the query', async () => {
    route.query = { hook: 'gen1' }
    serve(page())
    const el = await mount(HookNewView)
    expect(q(el, 'reg-picked').textContent).toContain('generic')
    route.query = {}
    await flush()
    expect(q(el, 'reg-picked')).toBeNull()
    route.query = { hook: 'nope' }
    await flush()
    expect(names(el)).toHaveLength(3)
  })

  it('says when the catalog could not be read, but not when it is off', async () => {
    serve(page({ catalog: 'fails' }))
    let el = await mount(HookNewView)
    expect(q(el, 'catalog-unreachable')).not.toBeNull()
    expect(names(el)).toEqual(['generic'])

    serve(page({ catalog: { enabled: true, reachable: false, hooks: [] } }))
    el = await mount(HookNewView)
    expect(q(el, 'catalog-unreachable')).not.toBeNull()

    serve(page({ catalog: { enabled: false, reachable: false, hooks: [] } }))
    el = await mount(HookNewView)
    expect(q(el, 'catalog-unreachable')).toBeNull()
  })

  it('reads answers with no lists as empty, says a failed read, and reads again on a WebMCP change', async () => {
    serve({ ...page({ catalog: { enabled: false } }), [`GET ${API}/hooks`]: [[{}, 200], [{ hooks: [generic()] }, 200]], [`GET ${API}/events`]: [[{}, 200]] })
    const el = await mount(HookNewView)
    expect(q(el, 'catalog-empty')).not.toBeNull()
    expect(qa(el, 'catalog-group')).toHaveLength(0)
    notifyWebMCPChange()
    await flush()
    expect(names(el)).toEqual(['generic'])

    serve({ ...page(), [`GET ${API}/events`]: [[null, 500]] })
    await mount(HookNewView)
    expect(toasts()).toEqual(['Failed to fetch events'])
  })
})

describe('a secret input that names a saved secret', () => {
  async function form(props = {}, secrets = [{ name: 'PD_SECRET' }, { name: 'OTHER' }]) {
    // 'fails' answers 500; null, an answer with no list.
    serve({ [`GET ${API}/secrets`]: [secrets === 'fails' ? [{}, 500] : [secrets === null ? {} : { secrets }, 200]] })
    const onSubmit = vi.fn()
    const el = await mount(HookRegistrationForm, { hooks: [hook()], hookId: 'pd1', events, onSubmit, ...props })
    return { el, onSubmit }
  }
  const pickSaved = async (el) => {
    q(el, 'reg-source-webhookSecret-saved').click()
    await flush()
  }

  it('sends the name of the secret picked, never a value', async () => {
    const { el, onSubmit } = await form()
    expect(q(el, 'reg-hook')).toBeNull()
    expect(q(el, 'reg-ref-webhookSecret')).toBeNull()
    await pickSaved(el)
    const pick = q(el, 'reg-ref-webhookSecret')
    expect([...pick.options].map((o) => o.value)).toEqual(['', 'OTHER', 'PD_SECRET'])
    expect(el.textContent).toContain('Its value stays in your secrets')
    type(q(el, 'reg-name'), 'PD')
    q(el, 'reg-submit').click()
    await flush()
    expect(errorFor(pick)).toBe('Pick one of your secrets for Signing secret.')
    select(pick, 'PD_SECRET')
    await flush()
    expect(errorFor(pick)).toBe('')
    q(el, 'reg-submit').click()
    await flush()
    expect(onSubmit).toHaveBeenCalledWith({ name: 'PD', hookId: 'pd1', inputs: { webhookSecret: { secret: 'PD_SECRET' } }, routes: {} })
  })

  it('leaves out an optional one with none picked, and offers to add a secret when there is none', async () => {
    const optional = hook({ inputs: [{ ...secretInput, required: false }] })
    const { el, onSubmit } = await form({ hooks: [optional] }, [])
    await pickSaved(el)
    expect(q(el, 'reg-no-secrets').querySelector('a').getAttribute('href')).toBe('/settings?tab=secrets')
    type(q(el, 'reg-name'), 'PD')
    q(el, 'reg-submit').click()
    await flush()
    expect(onSubmit).toHaveBeenCalledWith({ name: 'PD', hookId: 'pd1', inputs: {}, routes: {} })
  })

  it('reads a list it cannot fetch, or an answer with none, as none', async () => {
    let { el } = await form({}, 'fails')
    await pickSaved(el)
    expect(q(el, 'reg-no-secrets')).not.toBeNull()
    ;({ el } = await form({}, null))
    await pickSaved(el)
    expect(q(el, 'reg-no-secrets')).not.toBeNull()
  })

  it('opens a registration on the secret it names, even one since deleted, and says what blank keeps', async () => {
    const registration = { id: 'r1', hookId: 'pd1', name: 'PD', inputs: {}, secretsSet: ['webhookSecret'], secretRefs: { webhookSecret: 'GONE' }, routes: {} }
    const { el, onSubmit } = await form({ registration, hookId: '' })
    const pick = q(el, 'reg-ref-webhookSecret')
    expect(pick.value).toBe('GONE')
    expect([...pick.options].map((o) => o.value)).toEqual(['', 'GONE', 'OTHER', 'PD_SECRET'])
    q(el, 'reg-source-webhookSecret-value').click()
    await flush()
    expect(el.textContent).toContain('Set from your secret GONE. Leave it blank to keep it, or enter a value.')
    q(el, 'reg-submit').click()
    await flush()
    expect(onSubmit).toHaveBeenCalledWith({ name: 'PD', inputs: {}, routes: {} })
  })

  it('offers no saved secret for a secret input that is not text', async () => {
    const { el } = await form({ hooks: [hook({ inputs: [{ name: 'pin', type: 'number', secret: true, required: false }, { ...secretInput, type: undefined }] })] })
    expect(q(el, 'reg-source-pin-saved')).toBeNull()
    expect(q(el, 'reg-source-webhookSecret-saved')).not.toBeNull()
  })
})

describe('checking as it is typed', () => {
  it('says what is wrong once a field is left, and stops saying it once it is fixed', async () => {
    serve({})
    const el = await mount(HookRegistrationForm, { hooks: [hook({ inputs: [secretInput, { name: 'max', type: 'number', secret: false, required: false }] })], hookId: 'pd1', events })
    const name = q(el, 'reg-name')
    const secret = q(el, 'reg-input-webhookSecret')
    // Typing in a field not yet left says nothing.
    type(secret, '')
    await flush()
    expect(errorFor(secret)).toBe('')
    secret.dispatchEvent(new Event('blur'))
    await flush()
    expect(errorFor(secret)).toBe('Signing secret is required.')
    type(secret, 'x')
    await flush()
    expect(errorFor(secret)).toBe('')
    type(secret, '')
    await flush()
    expect(errorFor(secret)).toBe('Signing secret is required.')

    type(name, '')
    await flush()
    expect(errorFor(name)).toBe('')
    name.dispatchEvent(new Event('blur'))
    await flush()
    expect(errorFor(name)).toBe('Give the registration a name.')
    type(name, 'PD')
    await flush()
    expect(errorFor(name)).toBe('')

    // A saved secret left unpicked says so too.
    q(el, 'reg-source-webhookSecret-saved').click()
    await flush()
    const pick = q(el, 'reg-ref-webhookSecret')
    pick.dispatchEvent(new Event('blur'))
    await flush()
    expect(errorFor(pick)).toBe('Pick one of your secrets for Signing secret.')
  })
})
