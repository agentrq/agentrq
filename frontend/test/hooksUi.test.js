// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * The account's hooks: the calls, the helpers, and the Hooks tab's pages.
 */

import { describe, it, expect, vi, afterEach, beforeEach } from 'vitest'
import { createApp, h, nextTick } from 'vue'
// What fetch's Response reads; jsdom's own Blob it would turn into text.
import { Blob } from 'node:buffer'

const push = vi.fn()
const route = { path: '/events/hooks', params: {}, query: {} }
vi.mock('vue-router', () => ({
  useRouter: () => ({ push, replace: vi.fn() }),
  useRoute: () => route,
}))

import {
  createHookRegistration, deleteHook, deleteHookRegistration, fetchAvailableHooks, fetchHookDeliveries,
  fetchHookRegistrations, getHookRegistration, replayHookDelivery, rotateHookToken, updateHookRegistration, uploadHook,
} from '../src/api'
import { useToasts } from '../src/composables/useToasts'
import { notifyWebMCPChange } from '../src/composables/useWebMCPChanges'
import {
  generateSecret, inputText, inputValue, notANumber, plural, rememberTokenUrl, takeTokenUrl,
} from '../src/utils/hooks'
import EventsTabs from '../src/components/EventsTabs.vue'
import HookRegistrationForm from '../src/components/HookRegistrationForm.vue'
import HooksView from '../src/views/HooksView.vue'
import HookNewView from '../src/views/HookNewView.vue'
import HookRegistrationView from '../src/views/HookRegistrationView.vue'
import EventsView from '../src/views/EventsView.vue'

const API = '/api/v1'

const ICON = 'data:image/svg+xml;base64,PHN2Zy8+'
const github = (over = {}) => ({
  id: 'gh1', builtIn: true, name: 'github', version: '1.0.0', description: 'GitHub webhooks', enabled: true,
  inputs: [
    { name: 'webhookSecret', label: 'Webhook secret', type: 'string', secret: true, required: true },
    { name: 'branches', placeholder: 'main, release/*', type: 'array', items: 'string', secret: false, required: false },
    { name: 'maxRuns', type: 'number', secret: false, required: false },
    { name: 'drafts', type: 'boolean', secret: false, required: false },
  ],
  events: [{ name: 'ci.failed', description: 'A run failed' }, { name: 'pr.opened' }],
  ...over,
})
const own = (over = {}) => github({ id: 'own1', builtIn: false, name: 'sentry', version: '0.2.1', description: '', ...over })
const events = [{ id: 'ev1', name: 'ci_failed' }, { id: 'ev2', name: 'review_pr' }]
const reg = (over = {}) => ({
  id: 'r1', hookId: 'gh1', hookName: 'github', hookAvailable: true, name: 'agentrq CI', enabled: true,
  inputs: { branches: ['main', 'release/*'], drafts: true }, secretsSet: ['webhookSecret'],
  routes: { 'ci.failed': 'ev1' }, url: 'https://x.test/api/v1/hooks/in/r1', allowAllCommandsEvents: [],
  ...over,
})
const delivery = (over = {}) => ({
  id: 'd1', registrationId: 'r1', receivedAt: '2026-11-12T04:12:00Z', status: 'published', attempts: 1,
  eventNames: ['ci.failed'], error: '', durationMs: 3, replayable: false, ...over,
})

// Answers each call with the next reply for its method and path; a path
// whose replies ran out keeps its last one.
function serve(replies) {
  const seen = []
  vi.stubGlobal('fetch', vi.fn((url, init = {}) => {
    seen.push({ url, init })
    const key = `${init.method || 'GET'} ${url}`
    const queue = replies[key]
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
const toastMessages = () => useToasts().toasts.value.map((t) => t.message)
const calls = (seen) => seen.map((s) => `${s.init.method || 'GET'} ${s.url}`)
const modalButton = (label) => [...document.body.querySelectorAll('[role="dialog"] button')].find((b) => b.textContent.trim() === label)
const showTab = async (el, test) => { q(el, test).querySelector('input').click(); await flush() }

// The error shown for a control: the first thing its aria-describedby names.
function errorFor(control) {
  const ids = (control.getAttribute('aria-describedby') || '').split(' ')
  return ids.map((id) => document.getElementById(id)).find((n) => n?.dataset.test === 'field-error') ?? null
}
const hookError = (el) => el.querySelector('fieldset [data-test="field-error"]')
const keydown = (target, key, mods = {}) => target.dispatchEvent(new KeyboardEvent('keydown', { key, bubbles: true, ...mods }))

function type(input, value) {
  input.value = value
  input.dispatchEvent(new Event('input'))
  input.dispatchEvent(new Event('change'))
}

beforeEach(() => {
  route.params = {}
})

afterEach(() => {
  apps.splice(0).forEach((app) => app.unmount())
  document.body.innerHTML = ''
  vi.unstubAllGlobals()
  push.mockClear()
  useToasts().toasts.value = []
})

describe('the hook calls', () => {
  it('reads the hooks, registrations and deliveries', async () => {
    const seen = serve({
      [`GET ${API}/hooks`]: [[{ hooks: [github()], allowUserHooks: true }, 200]],
      [`GET ${API}/hooks/registrations`]: [[{ registrations: [reg()] }, 200]],
      [`GET ${API}/hooks/registrations/r1`]: [[reg(), 200]],
      [`GET ${API}/hooks/registrations/r1/deliveries?limit=50`]: [[{ deliveries: [delivery()] }, 200]],
      [`GET ${API}/hooks/registrations/r1/deliveries?limit=10&before=d9`]: [[{ deliveries: [] }, 200]],
    })
    expect((await fetchAvailableHooks()).allowUserHooks).toBe(true)
    expect((await fetchHookRegistrations()).registrations).toHaveLength(1)
    expect((await getHookRegistration('r1')).name).toBe('agentrq CI')
    expect((await fetchHookDeliveries('r1')).deliveries).toHaveLength(1)
    expect((await fetchHookDeliveries('r1', { before: 'd9', limit: 10 })).deliveries).toEqual([])
    expect(seen).toHaveLength(5)
  })

  it('writes registrations as JSON', async () => {
    const seen = serve({
      [`POST ${API}/hooks/registrations`]: [[reg({ urlWithToken: 'u?t' }), 201]],
      [`PATCH ${API}/hooks/registrations/r1`]: [[reg({ enabled: false }), 200]],
      [`POST ${API}/hooks/registrations/r1/rotateToken`]: [[reg({ urlWithToken: 'u?t2' }), 200]],
      [`POST ${API}/hooks/registrations/r1/deliveries/d1/replay`]: [[undefined, 204]],
      [`DELETE ${API}/hooks/registrations/r1`]: [[undefined, 204]],
      [`DELETE ${API}/hooks/own1`]: [[undefined, 204]],
    })
    await createHookRegistration({ hookId: 'gh1', name: 'n' })
    expect(JSON.parse(seen[0].init.body)).toEqual({ hookId: 'gh1', name: 'n', enabled: true, inputs: {}, routes: {} })
    expect(seen[0].init.headers).toEqual({ 'Content-Type': 'application/json' })
    expect((await updateHookRegistration('r1', { enabled: false })).enabled).toBe(false)
    expect(seen[1].init.body).toBe('{"enabled":false}')
    expect((await rotateHookToken('r1')).urlWithToken).toBe('u?t2')
    expect(await replayHookDelivery('r1', 'd1')).toBe(true)
    expect(await deleteHookRegistration('r1')).toBe(true)
    expect(await deleteHook('own1')).toBe(true)
  })

  it('uploads a hook gzipped, adding or upgrading', async () => {
    const seen = serve({ [`POST ${API}/hooks`]: [[own(), 201]], [`PUT ${API}/hooks/own1`]: [[own({ version: '0.3.0' }), 200]] })
    expect((await uploadHook(new Blob(['\0asm']))).name).toBe('sentry')
    expect((await uploadHook(new Blob(['\0asm']), 'own1')).version).toBe('0.3.0')
    expect(seen.map((s) => [s.init.method, s.init.headers['Content-Encoding']])).toEqual([['POST', 'gzip'], ['PUT', 'gzip']])
  })

  it("throws the server's message, or a fallback", async () => {
    serve({
      [`POST ${API}/hooks/registrations`]: [[{ error: { message: 'a name is required' } }, 422]],
      [`GET ${API}/hooks`]: [[null, 500]],
    })
    await expect(createHookRegistration({ hookId: 'gh1', name: '' })).rejects.toThrow('a name is required')
    await expect(fetchAvailableHooks()).rejects.toThrow('Failed to fetch hooks')
    vi.stubGlobal('fetch', vi.fn(() => Promise.resolve(new Response('oops', { status: 502 }))))
    await expect(rotateHookToken('r1')).rejects.toThrow('Failed to rotate the token')
  })
})

describe('the hook helpers', () => {
  it('hands the URL with its token to the next page once', () => {
    rememberTokenUrl('r1', 'u?t')
    rememberTokenUrl('r2', '')
    expect(takeTokenUrl('r1')).toBe('u?t')
    expect(takeTokenUrl('r1')).toBe('')
    expect(takeTokenUrl('r2')).toBe('')
  })

  it('turns inputs into fields and back', () => {
    const [, list, num, bool] = github().inputs
    expect(inputText(list, ['a', 'b'])).toBe('a, b')
    expect(inputText(list, undefined)).toBe('')
    expect(inputText(bool, undefined)).toBe(false)
    expect(inputText(bool, 1)).toBe(true)
    expect(inputText(num, 3)).toBe('3')
    expect(inputValue(list, ' a, ,b ')).toEqual(['a', 'b'])
    expect(inputValue({ ...list, items: 'number' }, '1,2')).toEqual([1, 2])
    expect(inputValue(num, '7')).toBe(7)
    expect(inputValue(num, '  ')).toBeUndefined()
    expect(inputValue(num, null)).toBeUndefined()
    expect(inputValue(bool, '')).toBe(false)
    expect(inputValue({ type: 'string' }, ' s ')).toBe('s')
    expect(notANumber(inputValue(num, '10s'))).toBe(true)
    expect(notANumber(inputValue(num, '1e999'))).toBe(true)
    expect(notANumber(inputValue({ ...list, items: 'number' }, '1, x'))).toBe(true)
    expect(notANumber(inputValue({ ...list, items: 'number' }, '1, 2'))).toBe(false)
    expect(notANumber(inputValue(num, '7'))).toBe(false)
    expect(notANumber(inputValue(num, ''))).toBe(false)
    expect(notANumber(inputValue(list, 'a'))).toBe(false)
  })

  it('makes a secret, counts', () => {
    expect(generateSecret()).toMatch(/^[0-9a-f]{32}$/)
    expect(generateSecret()).not.toBe(generateSecret())
    expect(plural(1, 'route')).toBe('1 route')
    expect(plural(2, 'route')).toBe('2 routes')
  })
})

describe('the Events tabs', () => {
  it('marks the tab shown, and goes to the other', async () => {
    const el = await mount(EventsTabs, { active: 'hooks' })
    expect(q(el, 'tab-hooks').querySelector('input').checked).toBe(true)
    expect(q(el, 'tab-events').querySelector('input').checked).toBe(false)
    await showTab(el, 'tab-events')
    expect(push).toHaveBeenCalledWith('/events')
  })

  it('shows on the Events page', async () => {
    serve({ [`GET ${API}/events`]: [[{ events: [] }, 200]], [`GET ${API}/hooks/registrations`]: [[{}, 200]], [`GET ${API}/hooks`]: [[{}, 200]] })
    const el = await mount(EventsView)
    expect(q(el, 'tab-events').querySelector('input').checked).toBe(true)
    await showTab(el, 'tab-hooks')
    expect(push).toHaveBeenCalledWith('/events/hooks')
  })
})

describe('HooksView', () => {
  const now = new Date().toISOString()
  const list = (regs, available = { hooks: [github()], allowUserHooks: false }) => ({
    [`GET ${API}/hooks/registrations`]: [[{ registrations: regs }, 200]],
    [`GET ${API}/hooks`]: [[available, 200]],
  })
  const names = (el) => qa(el, 'reg-link').map((a) => a.textContent.trim())

  it('groups the registrations On and Off, each with its hook, routes and last request', async () => {
    serve(list([
      reg({ id: 'r1', name: 'zeta CI', lastDelivery: delivery({ receivedAt: now }) }),
      reg({ id: 'r2', name: 'alpha', routes: { 'ci.failed': 'ev1', 'pr.opened': 'ev2' }, allowAllCommandsEvents: ['pr.opened'], lastDelivery: delivery({ status: 'failed', receivedAt: now }) }),
      reg({ id: 'r3', name: 'beta', lastDelivery: delivery({ status: 'rejected', receivedAt: now }) }),
      reg({ id: 'r4', name: 'gamma', lastDelivery: delivery({ status: 'queued', receivedAt: now }) }),
      reg({ id: 'r5', name: 'old', enabled: false, hookAvailable: false, routes: {}, lastDelivery: null }),
    ]))
    const el = await mount(HooksView)
    expect(qa(q(el, 'regs-group-on'), 'reg-link').map((a) => a.getAttribute('href'))).toEqual(['/events/hooks/r2', '/events/hooks/r3', '/events/hooks/r4', '/events/hooks/r1'])
    expect(q(q(el, 'regs-group-off'), 'list-group-hint').textContent).toBe('Requests to their URL are refused')
    const [alpha, beta, gamma, zeta, old] = qa(el, 'reg-row')

    expect(q(alpha, 'reg-risky').getAttribute('aria-label')).toBe('Runs all commands')
    expect(q(zeta, 'reg-risky')).toBeNull()
    expect(q(alpha, 'reg-hook').textContent.trim()).toBe('github')
    expect(q(alpha, 'reg-routes').textContent).toBe('2')
    expect(q(alpha, 'reg-routes').title).toBe('2 routes')
    expect(q(alpha, 'reg-routes-chip').title).toBe('2 routes')
    expect(q(zeta, 'reg-last').textContent).toContain('Published')
    expect(q(zeta, 'reg-last').title).toMatch(/^Last request .+: published$/)
    expect(q(zeta, 'reg-last').querySelector('.bg-emerald-500')).not.toBeNull()
    expect(q(alpha, 'reg-last').querySelector('.bg-red-500')).not.toBeNull()
    expect(q(beta, 'reg-last').textContent).toContain('Rejected')
    expect(q(beta, 'reg-last').querySelector('.bg-amber-500')).not.toBeNull()
    expect(q(gamma, 'reg-last').textContent).toContain('Queued')

    expect(q(old, 'reg-link').className).toContain('text-gray-500')
    expect(q(old, 'reg-hook').textContent.trim()).toBe('Hook unavailable')
    expect(q(old, 'reg-hook').title).toBe('github: the hook is unavailable, so requests are refused')
    expect(q(old, 'reg-routes').textContent).toBe('')
    expect(q(old, 'reg-routes').title).toBe('No routes: its requests fire nothing')
    expect(q(old, 'reg-routes-chip')).toBeNull()
    expect(q(old, 'reg-last').textContent.trim()).toBe('No request yet')
    expect(q(old, 'reg-last').title).toBe('No request yet')

    expect(q(el, 'own-hooks')).toBeNull()
    q(el, 'reg-new').click()
    expect(push).toHaveBeenCalledWith('/events/hooks/new')
  })

  it("shows each registration's hook icon, or its name's first letter when the hook has none or is gone", async () => {
    serve(list(
      [reg(), reg({ id: 'r2', name: 'b', hookId: 'own1', hookName: 'sentry' }), reg({ id: 'r3', name: 'c', hookId: 'gone', hookName: 'jira' })],
      { hooks: [github({ icon: ICON }), own({ icon: undefined })], allowUserHooks: true },
    ))
    const el = await mount(HooksView)
    const rows = qa(el, 'reg-row')
    expect(q(rows[0], 'hook-icon').getAttribute('src')).toBe(ICON)
    expect(q(rows[1], 'hook-icon')).toBeNull()
    expect(rows[1].textContent).toContain('s')
    expect(q(rows[2], 'hook-icon')).toBeNull()
    expect(q(q(el, 'own-hook'), 'hook-icon')).toBeNull()
  })

  it('searches the names and the hooks, and says when nothing matches', async () => {
    serve(list([reg(), reg({ id: 'r2', name: 'Sentry prod', hookName: 'sentry' })], { hooks: [github(), own()], allowUserHooks: true }))
    const el = await mount(HooksView)
    const search = q(el, 'list-search')
    type(search, 'GITHUB')
    await flush()
    expect(names(el)).toEqual(['agentrq CI'])
    expect(qa(el, 'own-hook')).toHaveLength(0)
    expect(q(q(el, 'own-hooks'), 'list-group-count').textContent).toBe('0')
    type(search, 'sentry')
    await flush()
    expect(names(el)).toEqual(['Sentry prod'])
    expect(qa(el, 'own-hook')).toHaveLength(1)
    type(search, 'stripe')
    await flush()
    expect(q(el, 'regs-no-match').textContent).toBe('No registration matches “stripe”.')
    // Search, then ↓ into the rows, and C for a new registration.
    keydown(document.body, '/')
    expect(document.activeElement).toBe(search)
    type(search, '')
    await flush()
    keydown(search, 'ArrowDown')
    expect(document.activeElement).toBe(qa(el, 'reg-link')[0])
    keydown(document.activeElement, 'j')
    expect(document.activeElement).toBe(qa(el, 'reg-link')[1])
    // A group folds by its header.
    q(q(el, 'regs-group-on'), 'list-group-toggle').click()
    await flush()
    expect(names(el)).toEqual([])
    keydown(document.body, 'c')
    expect(push).toHaveBeenCalledWith('/events/hooks/new')
  })

  it('says so when there is none, and reloads on a WebMCP change', async () => {
    const seen = serve(list([]))
    const el = await mount(HooksView)
    expect(q(el, 'reg-empty')).not.toBeNull()
    q(el, 'reg-empty-new').click()
    expect(push).toHaveBeenCalledWith('/events/hooks/new')
    notifyWebMCPChange()
    await flush()
    expect(seen).toHaveLength(4)
  })

  it('reads answers with no lists as empty', async () => {
    serve({ [`GET ${API}/hooks`]: [[{}, 200]], [`GET ${API}/hooks/registrations`]: [[{}, 200]] })
    const el = await mount(HooksView)
    expect(q(el, 'reg-empty')).not.toBeNull()
    expect(q(el, 'own-hooks')).toBeNull()
  })

  it('shows a failed read with Try again, then a failed quiet reload as a toast', async () => {
    serve({
      [`GET ${API}/hooks`]: [[null, 500], [{ hooks: [] }, 200], [null, 500]],
      [`GET ${API}/hooks/registrations`]: [[{ registrations: [reg()] }, 200]],
    })
    const el = await mount(HooksView)
    expect(q(el, 'hooks-failed').textContent).toContain('Failed to fetch hooks')
    q(el, 'hooks-retry').click()
    await flush()
    expect(names(el)).toEqual(['agentrq CI'])
    notifyWebMCPChange()
    await flush()
    expect(toastMessages()).toEqual(['Failed to fetch hooks'])
    expect(names(el)).toEqual(['agentrq CI'])
  })

  it('keeps a failed read on screen when a quiet reload fails too', async () => {
    serve({ [`GET ${API}/hooks`]: [[null, 500]], [`GET ${API}/hooks/registrations`]: [[{ registrations: [] }, 200]] })
    const el = await mount(HooksView)
    notifyWebMCPChange()
    await flush()
    expect(q(el, 'hooks-failed')).not.toBeNull()
    expect(toastMessages()).toEqual([])
  })

  it('says when the account has no hook of its own yet', async () => {
    serve(list([reg()], { hooks: [github()], allowUserHooks: true }))
    const el = await mount(HooksView)
    expect(q(el, 'own-hooks-none')).not.toBeNull()
    q(q(el, 'own-hooks'), 'list-group-toggle').click()
    await flush()
    expect(q(el, 'own-hooks-none')).toBeNull()
  })

  it("lists, uploads, upgrades and deletes the account's own hooks", async () => {
    const seen = serve({
      ...list([], { hooks: [github(), own()], allowUserHooks: true }),
      [`POST ${API}/hooks`]: [[own({ id: 'own2', name: 'linear' }), 201]],
      [`PUT ${API}/hooks/own1`]: [[{ error: { message: 'no required secret input' } }, 422], [own({ version: '0.3.0' }), 200]],
      [`DELETE ${API}/hooks/own1`]: [[{ error: { message: 'registered' } }, 409], [undefined, 204]],
    })
    const el = await mount(HooksView)
    expect(qa(el, 'own-hook').map((r) => r.textContent)).toEqual([expect.stringContaining('sentry')])
    expect(q(el, 'own-hook').textContent).toContain('2 events · 4 inputs')
    const file = q(el, 'hook-file')
    const click = vi.spyOn(file, 'click').mockImplementation(() => {})
    const choose = async (files) => {
      Object.defineProperty(file, 'files', { configurable: true, value: files })
      file.dispatchEvent(new Event('change'))
      await flush()
    }

    q(el, 'hook-upload').click()
    expect(click).toHaveBeenCalled()
    await choose([])
    expect(calls(seen)).not.toContain(`POST ${API}/hooks`)
    // An upload gzips the file on a worker thread, which no count of ticks waits for.
    await choose([new Blob(['\0asm'])])
    await vi.waitFor(() => expect(toastMessages()).toEqual(['Added linear 0.2.1.']))

    q(el, 'own-hook-upgrade').click()
    await choose([new Blob(['\0asm'])])
    await vi.waitFor(() => expect(toastMessages()).toContain('no required secret input'))
    await choose([new Blob(['\0asm'])])
    await vi.waitFor(() => expect(toastMessages()).toContain('Upgraded sentry to 0.3.0.'))

    q(el, 'own-hook-delete').click()
    await flush()
    expect(document.body.textContent).toContain('Delete the hook sentry? This is refused while a registration uses it.')
    modalButton('Cancel').click()
    await flush()
    q(el, 'own-hook-delete').click()
    await flush()
    modalButton('Delete').click()
    await flush()
    expect(toastMessages()).toContain('registered')
    expect(qa(el, 'own-hook')).toHaveLength(1)
    q(el, 'own-hook-delete').click()
    await flush()
    modalButton('Delete').click()
    await flush()
    expect(qa(el, 'own-hook')).toHaveLength(0)
    expect(toastMessages()).toContain('Deleted sentry.')
  })
})

describe('HookRegistrationForm', () => {
  function triggers(map) {
    return Object.fromEntries(Object.entries(map).map(([id, allow]) => [
      `GET ${API}/events/${id}/triggers`, [[{ eventTriggers: [{ id: 't', allowAllCommands: allow }] }, 200]],
    ]))
  }

  async function form(props) {
    const onSubmit = vi.fn()
    const onCancel = vi.fn()
    const el = await mount(HookRegistrationForm, { hooks: [github(), own()], events, onSubmit, onCancel, ...props })
    return { el, onSubmit, onCancel }
  }

  it('asks for a name and a hook before anything else', async () => {
    serve({})
    const { el, onSubmit, onCancel } = await form()
    const nameInput = q(el, 'reg-name')
    expect(nameInput.maxLength).toBe(64) // the server's limit
    q(el, 'reg-submit').click()
    await flush()
    // Every problem at once, each under its field, the cursor on the first.
    expect(errorFor(nameInput).textContent.trim()).toBe('Give the registration a name.')
    expect(nameInput.getAttribute('aria-invalid')).toBe('true')
    expect(hookError(el).textContent.trim()).toBe('Pick a hook.')
    expect(document.activeElement).toBe(nameInput)
    type(nameInput, 'CI')
    await flush()
    expect(errorFor(nameInput)).toBeNull()
    q(el, 'reg-submit').click()
    await flush()
    expect(hookError(el).textContent.trim()).toBe('Pick a hook.')
    expect(document.activeElement).toBe(q(el, 'reg-hook').querySelector('input'))
    expect(onSubmit).not.toHaveBeenCalled()
    const radio = q(el, 'reg-hook').querySelector('input')
    radio.checked = true
    radio.dispatchEvent(new Event('change'))
    await flush()
    expect(hookError(el)).toBeNull()
    q(el, 'reg-cancel').click()
    expect(onCancel).toHaveBeenCalled()
  })

  it('says a number field holding text is not a number, and sends nothing', async () => {
    serve({})
    const hook = github({ inputs: [
      { name: 'maxRuns', label: 'Max runs', type: 'number', secret: false, required: false },
      { name: 'ids', type: 'array', items: 'number', secret: false, required: false },
    ] })
    const { el, onSubmit } = await form({ hooks: [hook] })
    type(q(el, 'reg-name'), 'CI')
    const radio = q(el, 'reg-hook').querySelector('input')
    radio.checked = true
    radio.dispatchEvent(new Event('change'))
    await flush()

    // A browser keeps "10s" out of a number field's value and flags it.
    const max = q(el, 'reg-input-maxRuns')
    expect(el.textContent).toContain('Numbers, separated by commas.')
    expect(el.textContent).toContain('A number.')
    Object.defineProperty(max, 'validity', { value: { badInput: true }, configurable: true })
    q(el, 'reg-submit').click()
    await flush()
    expect(errorFor(max).textContent.trim()).toBe('Max runs must be a number.')

    Object.defineProperty(max, 'validity', { value: { badInput: false }, configurable: true })
    type(q(el, 'reg-input-ids'), '1, x')
    q(el, 'reg-submit').click()
    await flush()
    expect(errorFor(q(el, 'reg-input-ids')).textContent.trim()).toBe('ids must be numbers, separated by commas.')
    expect(errorFor(max)).toBeNull()
    expect(onSubmit).not.toHaveBeenCalled()

    type(q(el, 'reg-input-ids'), '1, 2')
    type(max, '10')
    q(el, 'reg-submit').click()
    await flush()
    expect(el.querySelector('[data-test="field-error"]')).toBeNull()
    expect(onSubmit).toHaveBeenCalledWith({ hookId: 'gh1', name: 'CI', inputs: { maxRuns: 10, ids: [1, 2] }, routes: {} })
  })

  it('submits on Cmd+Enter, cancels on Esc, and leaves a plain text input undescribed', async () => {
    serve({})
    const hook = github({ inputs: [{ name: 'repo', label: 'Repository', type: 'string', secret: false, required: true }], events: [] })
    const { el, onSubmit, onCancel } = await form({ hooks: [hook] })
    type(q(el, 'reg-name'), 'CI')
    const radio = q(el, 'reg-hook').querySelector('input')
    radio.checked = true
    radio.dispatchEvent(new Event('change'))
    await flush()
    const repo = q(el, 'reg-input-repo')
    expect(repo.hasAttribute('aria-describedby')).toBe(false)
    keydown(repo, 'x')
    keydown(repo, 'Enter', { metaKey: true })
    await flush()
    expect(errorFor(repo).textContent.trim()).toBe('Repository is required.')
    expect(document.activeElement).toBe(repo)
    type(repo, 'agentrq/agentrq')
    keydown(repo, 'Enter', { ctrlKey: true })
    await flush()
    expect(onSubmit).toHaveBeenCalledWith({ hookId: 'gh1', name: 'CI', inputs: { repo: 'agentrq/agentrq' }, routes: {} })
    keydown(repo, 'Escape')
    expect(onCancel).toHaveBeenCalled()
  })

  it("keeps the name's error, and drops the old hook's, when another hook is picked", async () => {
    serve({})
    const { el } = await form({ hooks: [github(), own({ inputs: [] })] })
    const pick = async (i) => {
      const radio = qa(el, 'reg-hook')[i].querySelector('input')
      radio.checked = true
      radio.dispatchEvent(new Event('change'))
      await flush()
    }
    await pick(0)
    q(el, 'reg-submit').click()
    await flush()
    expect(errorFor(q(el, 'reg-input-webhookSecret')).textContent.trim()).toBe('Webhook secret is required.')
    q(el, 'reg-reveal-webhookSecret').click()
    await flush()
    await pick(1)
    expect(errorFor(q(el, 'reg-name')).textContent.trim()).toBe('Give the registration a name.')
    await pick(0)
    expect(errorFor(q(el, 'reg-input-webhookSecret'))).toBeNull()
    expect(q(el, 'reg-input-webhookSecret').type).toBe('password')
  })

  it('sends nothing while busy', async () => {
    serve({})
    const { el, onSubmit } = await form({ registration: reg(), busy: true })
    q(el, 'reg-submit').click()
    keydown(q(el, 'reg-name'), 'Enter', { metaKey: true })
    await flush()
    expect(onSubmit).not.toHaveBeenCalled()
  })

  it("shows each hook's icon in the picker", async () => {
    const { el } = await form({ hooks: [github({ icon: ICON }), own()] })
    const options = qa(el, 'reg-hook')
    expect(q(options[0], 'hook-icon').getAttribute('src')).toBe(ICON)
    expect(q(options[1], 'hook-icon')).toBeNull()
  })

  it('says when no hook is available', async () => {
    serve({})
    const { el } = await form({ hooks: [], events: [] })
    expect(q(el, 'reg-no-hooks')).not.toBeNull()
  })

  it("draws a hook's inputs and routes, warns of a risky route, and sends what was filled", async () => {
    serve(triggers({ ev1: false, ev2: true }))
    const { el, onSubmit } = await form()
    type(q(el, 'reg-name'), '  agentrq CI ')
    const pick = qa(el, 'reg-hook')
    expect(pick.map((p) => p.textContent)).toEqual([expect.stringContaining('built-in'), expect.stringContaining('yours')])
    const choose = async (i) => {
      const radio = pick[i].querySelector('input')
      radio.checked = true
      radio.dispatchEvent(new Event('change'))
      await flush()
    }
    await choose(1)
    type(q(el, 'reg-input-branches'), 'dropped')
    await choose(0)
    expect(q(el, 'reg-input-branches').value).toBe('')
    expect(qa(el, 'reg-input')).toHaveLength(4)
    expect(qa(el, 'reg-route')).toHaveLength(2)

    const secretInput = q(el, 'reg-input-webhookSecret')
    expect(secretInput.type).toBe('password')
    // No browser or password manager keeps or offers a secret.
    expect(secretInput.getAttribute('autocomplete')).toBe('new-password')
    expect([secretInput.getAttribute('data-1p-ignore'), secretInput.getAttribute('data-lpignore'), secretInput.getAttribute('data-form-type')]).toEqual(['', 'true', 'other'])
    expect(q(el, 'reg-input-branches').getAttribute('autocomplete')).toBe('off')
    expect(q(el, 'reg-copy-webhookSecret')).toBeNull()
    q(el, 'reg-generate-webhookSecret').click()
    await flush()
    const secret = secretInput.value
    expect(secret).toMatch(/^[0-9a-f]{32}$/)
    // A generated secret is shown, to be copied to the provider.
    expect(secretInput.type).toBe('text')
    expect(secretInput.getAttribute('autocomplete')).toBe('off')
    q(el, 'reg-reveal-webhookSecret').click()
    await flush()
    expect(secretInput.type).toBe('password')
    expect(q(el, 'reg-reveal-webhookSecret').getAttribute('aria-label')).toBe('Show Webhook secret')
    const writeText = vi.fn(() => Promise.resolve())
    vi.stubGlobal('navigator', { clipboard: { writeText } })
    q(el, 'reg-copy-webhookSecret').click()
    await flush()
    expect(writeText).toHaveBeenCalledWith(secret)
    expect(q(el, 'reg-copy-webhookSecret').textContent.trim()).toBe('Copied')
    await new Promise((r) => setTimeout(r, 2100))
    expect(q(el, 'reg-copy-webhookSecret').textContent.trim()).toBe('Copy')
    // Copied, then a failed copy: the first one's timer finds nothing to undo.
    q(el, 'reg-copy-webhookSecret').click()
    await flush()
    vi.stubGlobal('navigator', { clipboard: { writeText: () => Promise.reject(new Error('denied')) } })
    q(el, 'reg-copy-webhookSecret').click()
    await flush()
    expect(q(el, 'reg-copy-webhookSecret').textContent.trim()).toBe('Copy')
    await new Promise((r) => setTimeout(r, 2100))
    type(q(el, 'reg-input-branches'), 'main, release/*')
    const drafts = (state) => q(el, `reg-input-drafts-${state}`).querySelector('input')
    expect(q(el, 'reg-input-drafts').querySelector('legend').textContent.trim()).toBe('drafts')
    expect(drafts('off').checked).toBe(true)
    drafts('on').checked = true
    drafts('on').dispatchEvent(new Event('change'))
    await flush()
    expect(drafts('on').checked).toBe(true)
    drafts('off').checked = true
    drafts('off').dispatchEvent(new Event('change'))
    await flush()
    const routeTo = (event, id) => {
      const select = q(el, `reg-route-${event}`)
      select.value = id
      select.dispatchEvent(new Event('change'))
    }
    routeTo('ci.failed', 'ev1')
    await flush()
    expect(q(el, 'reg-warning')).toBeNull()
    routeTo('pr.opened', 'ev2')
    await flush()
    expect(q(el, 'reg-warning').textContent).toContain('review_pr has a trigger')
    routeTo('ci.failed', 'ev2')
    await flush()
    routeTo('ci.failed', 'ev1')
    await flush()

    q(el, 'reg-submit').click()
    await flush()
    expect(onSubmit).toHaveBeenCalledWith({
      hookId: 'gh1', name: 'agentrq CI',
      inputs: { webhookSecret: secret, branches: ['main', 'release/*'], drafts: false },
      routes: { 'ci.failed': 'ev1', 'pr.opened': 'ev2' },
    })
  })

  it('names every risky event, and ignores a trigger it could not read', async () => {
    serve({
      ...triggers({ ev1: true, ev2: true }),
    })
    const both = [{ id: 'ev1', name: 'ci_failed' }, { id: 'ev2', name: 'review_pr' }, { id: 'ev3', name: 'gone' }]
    const { el } = await form({ registration: reg({ routes: { 'ci.failed': 'ev1', 'pr.opened': 'ev2' } }), events: both })
    expect(q(el, 'reg-warning').textContent).toContain('ci_failed, review_pr have a trigger')
    const select = q(el, 'reg-route-pr.opened')
    select.value = 'ev3'
    select.dispatchEvent(new Event('change'))
    await flush()
    expect(q(el, 'reg-warning').textContent).toContain('ci_failed has a trigger')
  })

  it('asks for a secret the provider issues to be pasted, offering neither Generate nor Copy', async () => {
    serve({})
    const sentry = github({
      id: 'se1', name: 'sentry',
      inputs: [{ name: 'clientSecret', label: 'Client secret', type: 'string', secret: true, fromProvider: true, required: true }],
      events: [],
    })
    const { el, onSubmit } = await form({ hooks: [sentry] })
    type(q(el, 'reg-name'), 'Sentry')
    const radio = q(el, 'reg-hook').querySelector('input')
    radio.checked = true
    radio.dispatchEvent(new Event('change'))
    await flush()
    const secret = q(el, 'reg-input-clientSecret')
    expect(el.textContent).toContain('Paste the value the provider shows.')
    expect(q(el, 'reg-generate-clientSecret')).toBeNull()
    type(secret, 'from-sentry')
    await flush()
    expect(q(el, 'reg-copy-clientSecret')).toBeNull()
    expect(q(el, 'reg-reveal-clientSecret')).not.toBeNull()
    q(el, 'reg-submit').click()
    await flush()
    expect(onSubmit).toHaveBeenCalledWith({ hookId: 'se1', name: 'Sentry', inputs: { clientSecret: 'from-sentry' }, routes: {} })
  })

  it('edits a registration: its hook fixed, a blank secret kept', async () => {
    serve(triggers({ ev1: false }))
    const { el, onSubmit } = await form({ registration: reg(), events: [] })
    expect(qa(el, 'reg-hook')).toHaveLength(0)
    expect(q(el, 'reg-name').value).toBe('agentrq CI')
    expect(q(el, 'reg-input-webhookSecret').placeholder).toBe('•••••••• set')
    expect(el.textContent).toContain('Leave it blank to keep it')
    expect(q(el, 'reg-input-branches').value).toBe('main, release/*')
    expect(el.textContent).toContain('You have no events yet')
    expect(q(el, 'reg-submit').textContent.trim()).toBe('Save changes')
    q(el, 'reg-submit').click()
    await flush()
    expect(onSubmit).toHaveBeenCalledWith({
      name: 'agentrq CI', inputs: { branches: ['main', 'release/*'], drafts: true }, routes: { 'ci.failed': 'ev1' },
    })
  })

  it('shows a hook with neither inputs nor events, and a secret not yet set', async () => {
    serve({})
    const bare = github({ inputs: [], events: [] })
    const { el } = await form({ hooks: [bare], registration: reg({ routes: undefined, inputs: undefined, secretsSet: undefined }) })
    expect(qa(el, 'reg-input')).toHaveLength(0)
    expect(qa(el, 'reg-route')).toHaveLength(0)
    const { el: el2 } = await form({ hooks: [github()], registration: reg({ secretsSet: [] }) })
    expect(q(el2, 'reg-input-webhookSecret').placeholder).toBe('')
  })

  it("shows each input its own hook's example, and none when the hook gives none", async () => {
    serve({})
    const jira = github({
      id: 'jira1', name: 'jira',
      inputs: [
        { name: 'webhookSecret', type: 'string', secret: true, required: true },
        { name: 'projects', placeholder: 'ABC, OPS', type: 'array', items: 'string', secret: false, required: false },
        { name: 'labels', type: 'array', items: 'string', secret: false, required: false },
      ],
    })
    const { el } = await form({ hooks: [jira], registration: reg({ hookId: 'jira1', hookName: 'jira', inputs: {}, routes: {} }) })
    expect(q(el, 'reg-input-projects').placeholder).toBe('ABC, OPS')
    expect(q(el, 'reg-input-labels').placeholder).toBe('')
    const { el: el2 } = await form({ hooks: [github()], registration: reg() })
    expect(q(el2, 'reg-input-branches').placeholder).toBe('main, release/*')
    expect(q(el2, 'reg-input-maxRuns').placeholder).toBe('')
  })

  it('reads triggers answered with no list as none', async () => {
    serve({ [`GET ${API}/events/ev1/triggers`]: [[{}, 200]] })
    const { el } = await form({ registration: reg() })
    expect(q(el, 'reg-warning')).toBeNull()
  })

  it('ignores a failed trigger read', async () => {
    serve({ [`GET ${API}/events/ev1/triggers`]: [[null, 500]] })
    const { el } = await form({ registration: reg() })
    expect(q(el, 'reg-warning')).toBeNull()
  })
})

describe('HookNewView', () => {
  it('creates a registration and opens it with its token', async () => {
    const seen = serve({
      [`GET ${API}/hooks`]: [[{ hooks: [github(), own({ enabled: false })], allowUserHooks: true }, 200]],
      [`GET ${API}/events`]: [[{ events }, 200]],
      [`POST ${API}/hooks/registrations`]: [[{ error: { message: 'the hook is off' } }, 422], [reg({ id: 'r9', urlWithToken: 'https://x/r9?t=k' }), 201]],
    })
    const el = await mount(HookNewView)
    expect(qa(el, 'reg-hook')).toHaveLength(1)
    type(q(el, 'reg-name'), 'CI')
    const radio = q(el, 'reg-hook').querySelector('input')
    radio.checked = true
    radio.dispatchEvent(new Event('change'))
    await flush()
    type(q(el, 'reg-input-webhookSecret'), 's3cret')
    q(el, 'reg-submit').click()
    await flush()
    expect(toastMessages()).toEqual(['the hook is off'])
    expect(push).not.toHaveBeenCalled()
    q(el, 'reg-submit').click()
    await flush()
    expect(calls(seen).filter((c) => c.startsWith('POST'))).toHaveLength(2)
    expect(push).toHaveBeenCalledWith('/events/hooks/r9')
    expect(takeTokenUrl('r9')).toBe('https://x/r9?t=k')
    q(el, 'reg-cancel').click()
    expect(push).toHaveBeenLastCalledWith('/events/hooks')
  })

  it('reads answers with no lists as empty', async () => {
    serve({ [`GET ${API}/hooks`]: [[{}, 200]], [`GET ${API}/events`]: [[{}, 200]] })
    const el = await mount(HookNewView)
    expect(q(el, 'reg-no-hooks')).not.toBeNull()
  })

  it('shows a failed read', async () => {
    serve({ [`GET ${API}/hooks`]: [[{ hooks: [] }, 200]], [`GET ${API}/events`]: [[null, 500]] })
    const el = await mount(HookNewView)
    expect(toastMessages()).toEqual(['Failed to fetch events'])
    expect(q(el, 'reg-no-hooks')).not.toBeNull()
  })
})

describe('HookRegistrationView', () => {
  const R = `${API}/hooks/registrations/r1`
  const page = (over = {}) => ({
    [`GET ${R}`]: [[reg(), 200]],
    [`GET ${API}/hooks`]: [[{ hooks: [github()], allowUserHooks: false }, 200]],
    [`GET ${API}/events`]: [[{ events }, 200]],
    [`GET ${API}/events/ev1/triggers`]: [[{ eventTriggers: [] }, 200]],
    [`GET ${R}/deliveries?limit=50`]: [[{ deliveries: [] }, 200]],
    ...over,
  })

  beforeEach(() => {
    route.params = { id: 'r1' }
  })

  it('says when its hook takes no inputs', async () => {
    serve(page({ [`GET ${API}/hooks`]: [[{ hooks: [github({ inputs: [] })], allowUserHooks: false }, 200]] }))
    const el = await mount(HookRegistrationView)
    expect(q(el, 'reg-no-inputs').textContent).toBe('None: this hook takes no settings.')
    expect(q(el, 'reg-inputs').querySelector('dl')).toBeNull()
  })

  it('shows the URL, inputs and routes, and that the token was shown once', async () => {
    serve(page({ [`GET ${R}`]: [[reg({ allowAllCommandsEvents: ['ci.failed'], routes: { 'ci.failed': 'ev1', 'pr.opened': 'evX' }, inputs: { branches: ['main'], maxRuns: 2 } }), 200]] }))
    const el = await mount(HookRegistrationView)
    expect(q(el, 'reg-title').textContent).toBe('agentrq CI')
    expect(el.textContent).toContain('1.0.0 · built-in')
    expect(q(el, 'reg-url').textContent).toBe('https://x.test/api/v1/hooks/in/r1')
    expect(q(el, 'reg-token-once')).toBeNull()
    const inputs = q(el, 'reg-inputs').textContent.replace(/\s+/g, ' ')
    expect(inputs).toContain('Webhook secret•••••••• set')
    expect(inputs).toContain('branchesmain')
    expect(inputs).toContain('maxRuns2')
    expect(inputs).toContain('drafts—')
    const routes = q(el, 'reg-routes').textContent.replace(/\s+/g, ' ')
    expect(routes).toContain('ci.failed → ci_failed')
    expect(routes).toContain('pr.opened → evX')
    // A route's event links to its page; one no longer there is only named.
    expect(qa(el, 'reg-route-event').map((a) => [a.textContent, a.getAttribute('href')])).toEqual([['ci_failed', '/events/ev1']])
    expect(q(el, 'reg-no-inputs')).toBeNull()
    expect(qa(el, 'reg-route-risky')).toHaveLength(1)
    expect(q(el, 'reg-route-risky').textContent).toContain('YOLO')
    expect(q(el, 'runs')).toBeNull()
    await showTab(el, 'reg-tab-runs')
    expect(q(el, 'reg-url')).toBeNull()
    expect(q(el, 'runs-empty').textContent).toContain('No requests yet')
    // The way to the URL to give the provider.
    q(el, 'reg-show-url').click()
    await flush()
    expect(q(el, 'reg-url')).not.toBeNull()
  })

  it("shows the hook's icon beside the title, or none once the hook is gone", async () => {
    serve(page({ [`GET ${API}/hooks`]: [[{ hooks: [github({ icon: ICON })], allowUserHooks: false }, 200]] }))
    let el = await mount(HookRegistrationView)
    expect(q(el, 'hook-icon').getAttribute('src')).toBe(ICON)
    apps.splice(0).forEach((app) => app.unmount())
    serve(page({ [`GET ${API}/hooks`]: [[{ hooks: [], allowUserHooks: false }, 200]] }))
    el = await mount(HookRegistrationView)
    expect(q(el, 'hook-icon')).toBeNull()
  })

  it('shows the URL with its token right after the registration is made', async () => {
    serve(page())
    rememberTokenUrl('r1', 'https://x.test/api/v1/hooks/in/r1?agentrq_hook_token=k3x9q2ma')
    const writeText = vi.fn(() => Promise.resolve())
    vi.stubGlobal('navigator', { clipboard: { writeText } })
    const el = await mount(HookRegistrationView)
    expect(q(el, 'reg-url').textContent).toContain('agentrq_hook_token=k3x9q2ma')
    expect(q(el, 'reg-token-once')).not.toBeNull()
    q(el, 'reg-copy').click()
    await flush()
    expect(writeText).toHaveBeenCalledWith('https://x.test/api/v1/hooks/in/r1?agentrq_hook_token=k3x9q2ma')
    // Said on the button, not in a toast; it goes back after a while.
    expect(q(el, 'reg-copy').textContent.trim()).toBe('Copied')
    expect(toastMessages()).toEqual([])
    await new Promise((r) => setTimeout(r, 2100))
    expect(q(el, 'reg-copy').textContent.trim()).toBe('Copy URL')
  })

  it('says when copying fails', async () => {
    serve(page())
    vi.stubGlobal('navigator', { clipboard: { writeText: () => Promise.reject(new Error('denied')) } })
    const el = await mount(HookRegistrationView)
    q(el, 'reg-copy').click()
    await flush()
    expect(toastMessages()).toEqual(['Could not copy; select the URL instead.'])
  })

  it('says when the registration cannot be loaded', async () => {
    serve(page({ [`GET ${R}`]: [[{ error: { message: 'not found' } }, 404]] }))
    const el = await mount(HookRegistrationView)
    expect(q(el, 'reg-missing')).not.toBeNull()
    expect(toastMessages()).toEqual(['not found'])
  })

  it('marks a registration whose hook is gone, offering no edit', async () => {
    serve(page({ [`GET ${R}`]: [[reg({ hookAvailable: false, routes: {} }), 200]], [`GET ${API}/hooks`]: [[{ hooks: [own()] }, 200]] }))
    const el = await mount(HookRegistrationView)
    expect(el.textContent).toContain('its hook is gone or turned off')
    expect(q(el, 'reg-edit')).toBeNull()
    expect(q(el, 'reg-routes').textContent).toContain('Nothing routed')
  })

  it('turns the registration off, and shows a refused change', async () => {
    const seen = serve(page({ [`PATCH ${R}`]: [[reg({ enabled: false }), 200], [{ error: { message: 'nope' } }, 422]] }))
    const el = await mount(HookRegistrationView)
    q(el, 'reg-enabled').click()
    await flush()
    expect(JSON.parse(seen.find((s) => s.init.method === 'PATCH').init.body)).toEqual({ enabled: false })
    expect(q(el, 'reg-enabled').getAttribute('aria-checked')).toBe('false')
    q(el, 'reg-enabled').click()
    await flush()
    expect(toastMessages()).toEqual(['nope'])
    expect(q(el, 'reg-enabled').getAttribute('aria-checked')).toBe('false')
  })

  it('edits the inputs and routes', async () => {
    serve(page({ [`PATCH ${R}`]: [[{ error: { message: 'bad input' } }, 422], [reg({ name: 'renamed' }), 200]] }))
    const el = await mount(HookRegistrationView)
    q(el, 'reg-edit').click()
    await flush()
    type(q(el, 'reg-name'), 'renamed')
    q(el, 'reg-submit').click()
    await flush()
    expect(toastMessages()).toEqual(['bad input'])
    expect(q(el, 'reg-submit')).not.toBeNull()
    q(el, 'reg-submit').click()
    await flush()
    expect(q(el, 'reg-title').textContent).toBe('renamed')
    expect(q(el, 'reg-submit')).toBeNull()
    // The header's pencil opens the form from the Runs tab too.
    await showTab(el, 'reg-tab-runs')
    q(el, 'reg-edit').click()
    await flush()
    expect(q(el, 'reg-tab-configure').querySelector('input').checked).toBe(true)
    q(el, 'reg-cancel').click()
    await flush()
    expect(q(el, 'reg-submit')).toBeNull()
  })

  it('rotates the token once confirmed, showing the new URL', async () => {
    serve(page({ [`POST ${R}/rotateToken`]: [[reg({ urlWithToken: 'https://x/r1?agentrq_hook_token=new' }), 200]] }))
    const el = await mount(HookRegistrationView)
    q(el, 'reg-rotate').click()
    await flush()
    expect(document.body.textContent).toContain('The current URL stops working at once')
    modalButton('Cancel').click()
    await flush()
    q(el, 'reg-rotate').click()
    await flush()
    modalButton('Rotate').click()
    await flush()
    expect(q(el, 'reg-url').textContent).toBe('https://x/r1?agentrq_hook_token=new')
    expect(toastMessages()).toEqual(['New token made. The old URL no longer works.'])
  })

  it('shows a failed rotation', async () => {
    serve(page({ [`POST ${R}/rotateToken`]: [[null, 500]] }))
    const el = await mount(HookRegistrationView)
    q(el, 'reg-rotate').click()
    await flush()
    modalButton('Rotate').click()
    await flush()
    expect(toastMessages()).toEqual(['Failed to rotate the token'])
  })

  it('lists the requests by status, replays a failed one, and pages them', async () => {
    const first = Array.from({ length: 50 }, (_, i) => delivery({ id: `d${i}` }))
    first[1] = delivery({ id: 'd1', status: 'failed', eventNames: [], error: 'Timed out', attempts: 5, durationMs: 0, replayable: true })
    first[2] = delivery({ id: 'd2', status: 'rejected', eventNames: [], error: 'signature mismatch' })
    first[3] = delivery({ id: 'd3', status: 'queued', eventNames: [], durationMs: 0 })
    first[4] = delivery({ id: 'd4', status: 'ignored', eventNames: undefined, attempts: 2 })
    first[5] = delivery({ id: 'd5', status: 'routed', eventNames: [] })
    first[6] = delivery({ id: 'd6', status: 'new-kind', eventNames: [] })
    const seen = serve(page({
      [`GET ${R}/deliveries?limit=50`]: [[{ deliveries: first }, 200], [{ deliveries: first.slice(0, 3) }, 200]],
      [`GET ${R}/deliveries?limit=50&before=d49`]: [[{ deliveries: [delivery({ id: 'd50', status: 'duplicate', error: 'retry', attempts: 3 })] }, 200]],
      [`POST ${R}/deliveries/d1/replay`]: [[{ error: { message: 'gone' } }, 404], [undefined, 204]],
    }))
    const el = await mount(HookRegistrationView)
    await showTab(el, 'reg-tab-runs')
    // By status, in the order a request moves; the settled ones folded.
    const names = () => qa(el, 'list-group-name').map((n) => n.textContent)
    expect(names()).toEqual(['Queued', 'Routed', 'Failed', 'Published', 'Rejected', 'Ignored', 'new-kind'])
    expect(q(q(el, 'runs-group-published'), 'list-group-count').textContent).toBe('44')
    const [queued] = qa(q(el, 'runs-group-queued'), 'run-row')
    expect(q(queued, 'run-title').textContent).toBe('Waiting for its turn')
    expect(q(queued, 'run-title').className).toContain('text-gray-500')
    expect(q(queued, 'reg-delivery-took').textContent).toBe('')
    expect(q(queued, 'reg-replay')).toBeNull()
    expect(q(q(el, 'runs-group-routed'), 'run-title').textContent).toBe('Firing its events')
    expect(q(q(el, 'runs-group-new-kind'), 'run-title').textContent).toBe('Fired nothing')
    const failed = q(q(el, 'runs-group-failed'), 'run-row')
    expect(q(failed, 'run-title').textContent).toBe('Timed out · 5 attempts')
    expect(q(failed, 'status-icon').getAttribute('aria-label')).toBe('Failed')
    expect(q(failed, 'reg-replay').getAttribute('aria-label')).toBe('Replay this request')
    q(q(el, 'runs-group-published'), 'list-group-toggle').click()
    q(q(el, 'runs-group-ignored'), 'list-group-toggle').click()
    await flush()
    const published = q(q(el, 'runs-group-published'), 'run-row')
    expect(q(published, 'run-title').textContent).toBe('ci.failed')
    expect(q(published, 'run-title').className).toContain('font-mono')
    expect(q(published, 'reg-delivery-took').textContent).toBe('3 ms')
    expect(q(q(el, 'runs-group-ignored'), 'run-title').textContent).toBe('Nothing to fire · 2 attempts')

    q(el, 'runs-more').click()
    await flush()
    expect(q(el, 'runs-more')).toBeNull()
    q(q(el, 'runs-group-duplicate'), 'list-group-toggle').click()
    await flush()
    expect(q(q(el, 'runs-group-duplicate'), 'run-title').textContent).toBe('ci.failed · retry · 3 attempts')

    // A search reads the events, the error and the status.
    type(q(el, 'runs').querySelector('input[type="search"]'), 'signature')
    await flush()
    expect(names()).toEqual(['Rejected'])
    type(q(el, 'runs').querySelector('input[type="search"]'), '')
    await flush()

    q(el, 'reg-replay').click()
    await flush()
    expect(toastMessages()).toEqual(['gone'])
    q(el, 'reg-replay').click()
    await flush()
    expect(toastMessages()).toContain('Queued again.')
    expect(calls(seen).filter((c) => c === `GET ${R}/deliveries?limit=50`)).toHaveLength(2)
    expect(names()).toEqual(['Failed', 'Published', 'Rejected'])
  })

  it('says when a page fails, and when the requests do not load, with Try again', async () => {
    serve(page({
      [`GET ${R}/deliveries?limit=50`]: [[null, 500], [null, 500], [{ deliveries: Array.from({ length: 50 }, (_, i) => delivery({ id: `d${i}` })) }, 200], [null, 500]],
      [`GET ${R}/deliveries?limit=50&before=d49`]: [[null, 500]],
    }))
    const el = await mount(HookRegistrationView)
    // The rest of the page is there; the Runs tab says what failed.
    expect(q(el, 'reg-title').textContent).toBe('agentrq CI')
    expect(toastMessages()).toEqual([])
    await showTab(el, 'reg-tab-runs')
    expect(q(el, 'runs-failed').textContent).toContain("The requests didn't load")
    // A quiet reload that fails again keeps saying so.
    notifyWebMCPChange()
    await flush()
    expect(q(el, 'runs-failed')).not.toBeNull()
    expect(toastMessages()).toEqual([])
    q(el, 'runs-retry').click()
    await flush()
    expect(q(q(el, 'runs-group-published'), 'list-group-count').textContent).toBe('50')
    q(el, 'runs-more').click()
    await flush()
    expect(toastMessages()).toEqual(['Failed to fetch deliveries'])
    // With the list on screen, a failed quiet reload keeps it, and toasts.
    notifyWebMCPChange()
    await flush()
    expect(q(el, 'runs-group-published')).not.toBeNull()
    expect(toastMessages()).toEqual(['Failed to fetch deliveries', 'Failed to fetch deliveries'])
  })

  it("shows an own hook's registration, its secret not set, nothing routed", async () => {
    serve(page({
      [`GET ${R}`]: [[reg({ hookId: 'own1', hookName: 'sentry', routes: undefined, secretsSet: undefined }), 200]],
      [`GET ${API}/hooks`]: [[{ hooks: [own({ inputs: [{ name: 'clientSecret', type: 'string', secret: true, required: true }] })] }, 200]],
      [`GET ${R}/deliveries?limit=50`]: [[{ deliveries: Array.from({ length: 50 }, (_, i) => delivery({ id: `d${i}` })) }, 200]],
      [`GET ${R}/deliveries?limit=50&before=d49`]: [[{}, 200]],
    }))
    const el = await mount(HookRegistrationView)
    expect(el.textContent).toContain('0.2.1 · yours')
    expect(q(el, 'reg-inputs').textContent).toContain('clientSecretnot set')
    expect(q(el, 'reg-routes').textContent).toContain('Nothing routed')
    await showTab(el, 'reg-tab-runs')
    q(el, 'runs-more').click()
    await flush()
    expect(q(q(el, 'runs-group-published'), 'list-group-count').textContent).toBe('50')
    expect(q(el, 'runs-more')).toBeNull()
  })

  it('reads an answer with no lists as empty', async () => {
    serve(page({
      [`GET ${API}/hooks`]: [[{}, 200]], [`GET ${API}/events`]: [[{}, 200]],
      [`GET ${R}/deliveries?limit=50`]: [[{}, 200]],
    }))
    const el = await mount(HookRegistrationView)
    expect(q(el, 'reg-edit')).toBeNull()
    await showTab(el, 'reg-tab-runs')
    expect(q(el, 'runs-empty')).not.toBeNull()
  })

  it('deletes the registration once confirmed, and shows a refused delete', async () => {
    serve(page({ [`DELETE ${R}`]: [[{ error: { message: 'busy' } }, 500], [undefined, 204]] }))
    const el = await mount(HookRegistrationView)
    // In the header, right after the pencil.
    expect(q(el, 'reg-edit').nextElementSibling).toBe(q(el, 'reg-delete'))
    q(el, 'reg-delete').click()
    await flush()
    expect(document.body.textContent).toContain('Delete agentrq CI?')
    modalButton('Delete').click()
    await flush()
    expect(toastMessages()).toEqual(['busy'])
    expect(push).not.toHaveBeenCalled()
    q(el, 'reg-delete').click()
    await flush()
    modalButton('Delete').click()
    await flush()
    expect(push).toHaveBeenCalledWith('/events/hooks')
    expect(toastMessages()).toContain('Deleted agentrq CI.')
  })

  it('closes the delete dialog on cancel', async () => {
    const seen = serve(page())
    const el = await mount(HookRegistrationView)
    q(el, 'reg-delete').click()
    await flush()
    modalButton('Cancel').click()
    await vi.waitFor(() => expect(document.body.textContent).not.toContain('Delete agentrq CI?'))
    expect(calls(seen).some((c) => c.startsWith('DELETE'))).toBe(false)
  })

  it('reloads on a WebMCP change', async () => {
    const seen = serve(page())
    await mount(HookRegistrationView)
    notifyWebMCPChange()
    await flush()
    expect(calls(seen).filter((c) => c === `GET ${R}`)).toHaveLength(2)
  })
})
