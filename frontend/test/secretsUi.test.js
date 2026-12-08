// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * The account's secrets: the calls, the helpers, Settings › Secrets, and the
 * page an agent's request for a secret links to.
 */

import { describe, it, expect, vi, afterEach, beforeEach } from 'vitest'
import { createApp, h, nextTick } from 'vue'

const { route, router } = vi.hoisted(() => {
  const { reactive } = require('vue')
  return {
    route: reactive({ path: '/secrets/request/tok', params: { token: 'tok' }, query: {} }),
    router: {
      push: () => {},
      replace: () => {},
      resolve: (to) => ({ href: typeof to === 'string' ? to : `${to.path}?${new URLSearchParams(to.query)}` }),
    },
  }
})
vi.mock('vue-router', () => ({
  useRouter: () => router,
  useRoute: () => route,
}))
// Who is signed in, set by each test.
vi.mock('../src/api', async (original) => ({ ...(await original()), fetchUser: vi.fn() }))

import {
  answerSecretRequest, createSecret, declineSecretRequest, deleteSecret, fetchSecretRequest, fetchSecrets, fetchUser, rotateSecret,
} from '../src/api'
import { useToasts } from '../src/composables/useToasts'
import { notifyWebMCPChange } from '../src/composables/useWebMCPChanges'
import { withClock } from '../src/composables/useTimeFormat'
import { nameError, requestMessageHtml, requestToken, toSecretName, usedBySentence, valueError } from '../src/utils/secrets'
import SecretsPanel from '../src/components/SecretsPanel.vue'
import SecretValueInput from '../src/components/SecretValueInput.vue'
import SecretRequestView from '../src/views/SecretRequestView.vue'

const API = '/api/v1'
const secret = (over = {}) => ({
  id: 's1', name: 'PD_SECRET', createdAt: '2026-12-01T00:00:00Z', updatedAt: new Date(Date.now() - 3 * 86400000).toISOString(),
  usedBy: [{ kind: 'hookRegistration', id: 'r1', name: 'PagerDuty prod' }], ...over,
})
const request = (over = {}) => ({
  name: 'PD_SECRET', message: 'The **PagerDuty** hook needs it.', workspaceId: 'w1', taskId: 't1',
  expiresAt: new Date(Date.now() + 14 * 60000 - 1000).toISOString(), exists: false, usedBy: [], ...over,
})

// Answers each call with the next reply for its method and path; a path
// whose replies ran out keeps its last one.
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
const dialog = () => document.body.querySelector('[role="dialog"]')
const dialogButton = (label) => [...dialog().querySelectorAll('button')].find((b) => b.textContent.trim() === label)
function type(input, value) {
  input.value = value
  input.dispatchEvent(new Event('input'))
}
const fieldError = () => dialog().querySelector('[data-test="field-error"]')?.textContent.trim() ?? ''

afterEach(() => {
  apps.splice(0).forEach((app) => app.unmount())
  document.body.innerHTML = ''
  vi.unstubAllGlobals()
  vi.useRealTimers()
  useToasts().toasts.value = []
})

describe('the secret calls', () => {
  it('send names and values, and read back names only', async () => {
    const seen = serve({
      [`GET ${API}/secrets`]: [[{ secrets: [] }, 200]],
      [`POST ${API}/secrets`]: [[secret(), 201]],
      [`PUT ${API}/secrets/s1`]: [[secret(), 200]],
      [`DELETE ${API}/secrets/s1`]: [[undefined, 204]],
      [`GET ${API}/secret-requests/a%2Fb`]: [[request(), 200]],
      [`POST ${API}/secret-requests/a%2Fb`]: [[{ name: 'PD_SECRET', agentWaiting: true }, 200]],
      [`POST ${API}/secret-requests/a%2Fb/decline`]: [[{ name: 'PD_SECRET', agentWaiting: false }, 200]],
    })
    expect(await fetchSecrets()).toEqual({ secrets: [] })
    await createSecret({ name: 'PD_SECRET', value: 'v' })
    await rotateSecret('s1', 'v2')
    expect(await deleteSecret('s1')).toBe(true)
    await fetchSecretRequest('a/b')
    await answerSecretRequest('a/b', 'v3')
    await declineSecretRequest('a/b')
    expect(calls(seen)).toEqual([
      `GET ${API}/secrets`, `POST ${API}/secrets {"name":"PD_SECRET","value":"v"}`, `PUT ${API}/secrets/s1 {"value":"v2"}`,
      `DELETE ${API}/secrets/s1`, `GET ${API}/secret-requests/a%2Fb`, `POST ${API}/secret-requests/a%2Fb {"value":"v3"}`,
      `POST ${API}/secret-requests/a%2Fb/decline`,
    ])
  })

  it('throw the server\'s message with its status, or a fallback', async () => {
    serve({ [`POST ${API}/secrets`]: [[{ error: { message: 'there is already a secret A' } }, 409]], [`GET ${API}/secrets`]: [[{}, 500]] })
    await expect(createSecret({ name: 'A', value: 'v' })).rejects.toMatchObject({ message: 'there is already a secret A', status: 409 })
    await expect(fetchSecrets()).rejects.toMatchObject({ message: 'Failed to fetch secrets', status: 500 })
  })
})

describe('the secret helpers', () => {
  it('make a typed name one the server takes', () => {
    expect(toSecretName('pager-duty.webhook secret!')).toBe('PAGER_DUTY_WEBHOOK_SECRET')
    expect(toSecretName('x'.repeat(70))).toHaveLength(64)
  })

  it('say why a name or value cannot be saved', () => {
    expect(nameError('')).toBe('Give the secret a name.')
    expect(nameError('1ABC')).toBe('Start with a letter; then letters, digits and _.')
    expect(nameError('PD_SECRET')).toBe('')
    expect(valueError('')).toBe('Enter the value.')
    expect(valueError('é'.repeat(2049))).toBe('At most 4096 bytes.')
    expect(valueError('v')).toBe('')
  })

  it('name the uses as a sentence, and read a link\'s token', () => {
    expect(usedBySentence()).toBe('')
    expect(usedBySentence([{ name: 'A' }])).toBe('A')
    expect(usedBySentence([{ name: 'A' }, { name: 'B' }, { name: 'C' }])).toBe('A, B and C')
    expect(requestToken('https://rq.example/base/secrets/request/AbC123?x=1')).toBe('AbC123')
    expect(requestToken(undefined)).toBe('')
  })
})

describe('SecretValueInput', () => {
  it('masks the value, shows it on request, and hands on what is typed', async () => {
    const got = []
    const el = await mount(SecretValueInput, { modelValue: 'abc', id: 'v', invalid: true, 'onUpdate:modelValue': (v) => got.push(v) })
    const input = q(el, 'secret-value')
    // Masked by CSS: a password field invites the browser's password manager.
    expect(input.type).toBe('text')
    expect(input.getAttribute('autocomplete')).toBe('off')
    expect(input.hasAttribute('data-1p-ignore')).toBe(true)
    expect(input.getAttribute('data-lpignore')).toBe('true')
    expect(input.classList).toContain('[-webkit-text-security:disc]')
    expect(input.getAttribute('aria-invalid')).toBe('true')
    q(el, 'secret-reveal').click()
    await nextTick()
    expect(input.type).toBe('text')
    expect(input.classList).not.toContain('[-webkit-text-security:disc]')
    expect(q(el, 'secret-reveal').getAttribute('aria-label')).toBe('Hide the value')
    q(el, 'secret-reveal').click()
    await nextTick()
    expect(q(el, 'secret-reveal').getAttribute('aria-label')).toBe('Show the value')
    type(input, 'pasted')
    expect(got).toEqual(['pasted'])
  })
})

describe('SecretsPanel', () => {
  it('lists the secrets by name, with what uses each, and never a value', async () => {
    const uses = [1, 2, 3, 4].map((i) => ({ kind: 'hookRegistration', id: `r${i}`, name: `Hook ${i}` }))
    serve({ [`GET ${API}/secrets`]: [[{ secrets: [secret({ usedBy: uses }), secret({ id: 's2', name: 'UNUSED', usedBy: [] })] }, 200]] })
    const el = await mount(SecretsPanel)
    const rows = qa(el, 'secret-row')
    expect(rows.map((r) => q(r, 'secret-name').textContent)).toEqual(['PD_SECRET', 'UNUSED'])
    expect(qa(rows[0], 'secret-use').map((a) => [a.textContent, a.getAttribute('href')])).toEqual([['Hook 1', '/events/hooks/r1'], ['Hook 2', '/events/hooks/r2']])
    expect(q(rows[0], 'secret-uses').textContent).toContain('+2')
    expect(q(rows[0], 'secret-uses').querySelector('[title]').title).toBe('Hook 3 and Hook 4')
    expect(q(rows[1], 'secret-uses').textContent.trim()).toBe('Not used')
    expect(rows[0].textContent).toContain('Updated 3d ago')
    // Wrapped under the name on a phone, the actions start in its column.
    expect(q(rows[0], 'secret-actions').classList).toContain('pl-7')
  })

  it('names the time of the last update by the account\'s clock', async () => {
    serve({ [`GET ${API}/secrets`]: [[{ secrets: [secret({ updatedAt: '2026-12-01T15:04:00Z' })] }, 200]] })
    const el = await mount(SecretsPanel)
    const title = q(el, 'secret-row').querySelector('[title]:not([data-test])').title
    expect(title).not.toBe('2026-12-01T15:04:00Z')
    expect(title).toBe(new Date('2026-12-01T15:04:00Z').toLocaleString([], withClock({ year: 'numeric', month: 'short', day: 'numeric', hour: '2-digit', minute: '2-digit' })))
  })

  it('keeps the caret where it was as a name is made one the server takes', async () => {
    serve({ [`GET ${API}/secrets`]: [[{ secrets: [] }, 200]] })
    const el = await mount(SecretsPanel)
    q(el, 'secret-add-empty').click()
    await flush()
    const input = q(document.body, 'secret-name-input')
    input.value = 'PDx_SECRET'
    input.setSelectionRange(3, 3)
    input.dispatchEvent(new Event('input'))
    expect(input.value).toBe('PDX_SECRET')
    expect(input.selectionStart).toBe(3)
    input.value = 'PDX_SECRET'
    input.setSelectionRange(2, 2)
    input.dispatchEvent(new Event('input'))
    expect(input.selectionStart).toBe(2)
  })

  it('offers to add one when there is none, and reloads on a WebMCP change', async () => {
    serve({ [`GET ${API}/secrets`]: [[{}, 200], [{ secrets: [secret()] }, 200]] })
    const el = await mount(SecretsPanel)
    expect(q(el, 'secrets-empty').textContent).toContain('let an agent ask you for one')
    expect(q(el, 'secret-add')).toBeNull()
    notifyWebMCPChange()
    await flush()
    expect(qa(el, 'secret-row')).toHaveLength(1)
  })

  it('says a failed read', async () => {
    serve({ [`GET ${API}/secrets`]: [[{ error: { message: 'down' } }, 500]] })
    await mount(SecretsPanel)
    expect(toasts()).toEqual(['Failed to fetch secrets'])
  })

  it('adds a secret, checking the name and value as they are typed', async () => {
    const seen = serve({
      [`GET ${API}/secrets`]: [[{ secrets: [] }, 200], [{ secrets: [secret()] }, 200]],
      [`POST ${API}/secrets`]: [[secret(), 201]],
    })
    const el = await mount(SecretsPanel)
    q(el, 'secret-add-empty').click()
    await flush()
    expect(dialog().textContent).toContain('Add secret')
    // Nothing said before anything is typed.
    expect(fieldError()).toBe('')
    dialogButton('Save secret').click()
    await flush()
    expect(fieldError()).toBe('Give the secret a name.')
    const name = q(document.body, 'secret-name-input')
    type(name, 'pd secret')
    await flush()
    expect(name.value).toBe('PD_SECRET')
    expect(fieldError()).toBe('Enter the value.')
    type(q(document.body, 'secret-value'), 'v')
    await flush()
    expect(fieldError()).toBe('')
    q(document.body, 'secret-save').click()
    await flush()
    expect(calls(seen)).toContain(`POST ${API}/secrets {"name":"PD_SECRET","value":"v"}`)
    expect(toasts()).toEqual(['Added PD_SECRET.'])
    expect(dialog()).toBeNull()
    expect(qa(el, 'secret-row')).toHaveLength(1)
  })

  it('says a taken name beside the name, and other refusals as a toast', async () => {
    serve({
      [`GET ${API}/secrets`]: [[{ secrets: [secret()] }, 200]],
      [`POST ${API}/secrets`]: [[{ error: { message: 'there is already a secret PD_SECRET; give it a new value instead' } }, 409], [{ error: { message: 'you have 100 secrets' } }, 422]],
    })
    const el = await mount(SecretsPanel)
    q(el, 'secret-add').click()
    await flush()
    type(q(document.body, 'secret-name-input'), 'PD_SECRET')
    type(q(document.body, 'secret-value'), 'v')
    q(document.body, 'secret-save').click()
    await flush()
    expect(fieldError()).toBe('there is already a secret PD_SECRET; give it a new value instead')
    type(q(document.body, 'secret-name-input'), 'OTHER')
    await flush()
    expect(fieldError()).toBe('')
    q(document.body, 'secret-save').click()
    await flush()
    expect(toasts()).toEqual(['you have 100 secrets'])
    expect(dialog()).not.toBeNull()
    dialogButton('Cancel').click()
    await flush()
    expect(dialog()).toBeNull()
    // Opened again, it starts empty, and its ✕ closes it too.
    q(el, 'secret-add').click()
    await flush()
    expect(q(document.body, 'secret-name-input').value).toBe('')
    q(document.body, 'modal-close').click()
    await flush()
    expect(dialog()).toBeNull()
  })

  it('says nothing of hooks when rotating a secret none uses', async () => {
    serve({ [`GET ${API}/secrets`]: [[{ secrets: [secret({ usedBy: [] })] }, 200]] })
    const el = await mount(SecretsPanel)
    q(el, 'secret-rotate').click()
    await flush()
    expect(dialog().textContent).toContain('Rotate PD_SECRET')
    expect(q(document.body, 'secret-rotate-uses')).toBeNull()
  })

  it('rotates a value, and sends nothing while busy', async () => {
    let release
    const seen = serve({ [`GET ${API}/secrets`]: [[{ secrets: [secret()] }, 200]] })
    const el = await mount(SecretsPanel)
    q(el, 'secret-rotate').click()
    await flush()
    expect(dialog().textContent).toContain('Rotate PD_SECRET')
    expect(q(document.body, 'secret-rotate-uses').textContent).toBe('Used by PagerDuty prod: they get the new value on their next delivery.')
    expect(q(document.body, 'secret-name-input')).toBeNull()
    type(q(document.body, 'secret-value'), 'v2')
    fetch.mockImplementationOnce((url, init) => {
      seen.push({ url, init })
      return new Promise((r) => { release = () => r(new Response(JSON.stringify(secret()), { status: 200 })) })
    })
    q(document.body, 'secret-save').click()
    await flush()
    expect(q(document.body, 'secret-save').textContent.trim()).toBe('Saving…')
    q(document.body, 'secret-save').click()
    await flush()
    release()
    await flush()
    expect(calls(seen).filter((c) => c.startsWith('PUT'))).toEqual([`PUT ${API}/secrets/s1 {"value":"v2"}`])
    expect(toasts()).toEqual(['Saved a new value for PD_SECRET.'])
  })

  it('warns what uses a secret before deleting it', async () => {
    const seen = serve({
      [`GET ${API}/secrets`]: [[{ secrets: [secret(), secret({ id: 's2', name: 'FREE', usedBy: [] })] }, 200]],
      [`DELETE ${API}/secrets/s1`]: [[undefined, 204]],
      [`DELETE ${API}/secrets/s2`]: [[{ error: { message: 'gone' } }, 404]],
    })
    const el = await mount(SecretsPanel)
    qa(el, 'secret-delete')[0].click()
    await flush()
    // The title asks; the message says what breaks, without asking again.
    expect(dialog().textContent).toContain('Used by PagerDuty prod: their deliveries fail until you give them another secret. This cannot be undone.')
    expect(dialog().textContent.match(/Delete PD_SECRET\?/g)).toHaveLength(1)
    dialogButton('Cancel').click()
    await flush()
    qa(el, 'secret-delete')[0].click()
    await flush()
    dialogButton('Delete').click()
    await flush()
    expect(calls(seen)).toContain(`DELETE ${API}/secrets/s1`)
    expect(qa(el, 'secret-row')).toHaveLength(1)
    qa(el, 'secret-delete')[0].click()
    await flush()
    expect(dialog().textContent.match(/Delete FREE\?/g)).toHaveLength(1)
    expect(dialog().textContent).toContain('This cannot be undone.')
    dialogButton('Delete').click()
    await flush()
    expect(toasts()).toEqual(['Deleted PD_SECRET.', 'gone'])
    // Deleted elsewhere already: its row goes too.
    expect(qa(el, 'secret-row')).toHaveLength(0)
  })

  it('keeps a row whose delete failed for another reason', async () => {
    serve({ [`GET ${API}/secrets`]: [[{ secrets: [secret()] }, 200]], [`DELETE ${API}/secrets/s1`]: [[{ error: { message: 'down' } }, 500]] })
    const el = await mount(SecretsPanel)
    q(el, 'secret-delete').click()
    await flush()
    dialogButton('Delete').click()
    await flush()
    expect(toasts()).toEqual(['Failed to delete the secret'])
    expect(qa(el, 'secret-row')).toHaveLength(1)
  })

  it('says the limit, and offers no Add past it', async () => {
    const many = Array.from({ length: 100 }, (_, i) => secret({ id: `s${i}`, name: `S${i}` }))
    serve({ [`GET ${API}/secrets`]: [[{ secrets: many }, 200]] })
    const el = await mount(SecretsPanel)
    expect(q(el, 'secrets-limit').textContent).toContain('You have 100 secrets')
    expect(q(el, 'secret-add').disabled).toBe(true)
  })
})

describe('SecretRequestView', () => {
  const TOKEN_KEY = 'agentrq:secret-request-token'
  const asked = { sender: 'agent', agent: 'claude-code', metadata: { mode: 'secret', url: 'https://rq.example/secrets/request/tok' } }
  const others = { sender: 'agent', agent: 'codex', metadata: { mode: 'secret', url: 'https://rq.example/secrets/request/other' } }
  const workspaceReply = [[{ workspace: { id: 'w1', name: 'agentrq-code' } }, 200]]
  const taskReply = (over = {}) => [[{ task: { id: 't1', title: 'Connect PagerDuty', messages: [others, asked], ...over } }, 200]]

  beforeEach(() => {
    route.params.token = 'tok'
    router.replace = vi.fn()
    fetchUser.mockResolvedValue({ id: 'u1' })
  })
  afterEach(() => sessionStorage.clear())

  it('says who asks, on which task, the name it is saved as, and that the agent never sees the value', async () => {
    const seen = serve({
      [`GET ${API}/secret-requests/tok`]: [[request(), 200]],
      [`GET ${API}/workspaces/w1`]: workspaceReply,
      [`GET ${API}/workspaces/w1/tasks/t1`]: taskReply(),
      [`POST ${API}/secret-requests/tok`]: [[{ name: 'PD_SECRET', agentWaiting: false, workspaceId: 'w1', taskId: 't1' }, 200]],
    })
    const el = await mount(SecretRequestView)
    const card = q(el, 'secret-request')
    expect(card.dataset.state).toBe('ready')
    expect(q(el, 'secret-request-heading').textContent).toBe('Claude Code in agentrq-code asks for a secret')
    expect(q(el, 'secret-request-for').textContent).toBe('Connect PagerDuty')
    expect(q(el, 'secret-request-for').getAttribute('href')).toBe('/workspaces/w1/tasks/t1')
    expect(q(el, 'secret-request-expires').textContent).toBe('Expires in 14 min')
    expect(q(el, 'secret-request-message').innerHTML).toContain('<strong>PagerDuty</strong>')
    expect(card.textContent).toContain('Saved as PD_SECRET')
    expect(q(el, 'secret-request-private').textContent).toBe('The agent gets the name, never the value.')
    q(el, 'secret-request-save').click()
    await flush()
    expect(el.querySelector('[data-test="field-error"]').textContent.trim()).toBe('Enter the value.')
    expect(calls(seen).some((c) => c.startsWith('POST'))).toBe(false)
    type(q(el, 'secret-value'), 's3cr3t')
    await flush()
    q(el, 'secret-request-save').click()
    await flush()
    expect(calls(seen)).toContain(`POST ${API}/secret-requests/tok {"value":"s3cr3t"}`)
    expect(card.dataset.state).toBe('saved')
    // Saved as the name, and nothing else.
    expect(q(el, 'secret-request-done').textContent).toBe('Saved as PD_SECRET')
    expect([...card.children].map((c) => c.textContent.trim())).toEqual(['Saved as PD_SECRET', 'Back to the task'])
    expect(q(el, 'secret-request-task').getAttribute('href')).toBe('/workspaces/w1/tasks/t1')
    expect(card.innerHTML).not.toContain('s3cr3t')
    expect(sessionStorage.getItem(TOKEN_KEY)).toBeNull()
  })

  it('takes the token out of the address bar, keeping it for this tab only', async () => {
    serve({ [`GET ${API}/secret-requests/tok`]: [[request(), 200]] })
    await mount(SecretRequestView)
    expect(router.replace).toHaveBeenCalledWith('/secrets/request')
    expect(sessionStorage.getItem(TOKEN_KEY)).toBe('tok')
  })

  it('opens the link when this tab\'s storage is blocked', async () => {
    const blocked = { getItem: () => { throw new Error('blocked') }, setItem: () => { throw new Error('blocked') }, removeItem: () => { throw new Error('blocked') }, clear: () => {} }
    vi.stubGlobal('sessionStorage', blocked)
    serve({ [`GET ${API}/secret-requests/tok`]: [[request(), 200]] })
    const el = await mount(SecretRequestView)
    expect(q(el, 'secret-request').dataset.state).toBe('ready')
  })

  it('names the task\'s agent, or an agent, when the question names none', async () => {
    serve({
      [`GET ${API}/secret-requests/tok`]: [[request(), 200]],
      [`GET ${API}/workspaces/w1`]: workspaceReply,
      [`GET ${API}/workspaces/w1/tasks/t1`]: [[{ task: { id: 't1', title: 'T', chosenAgent: 'claude-code', messages: [] } }, 200]],
    })
    let el = await mount(SecretRequestView)
    expect(q(el, 'secret-request-heading').textContent).toBe('Claude Code in agentrq-code asks for a secret')

    serve({
      [`GET ${API}/secret-requests/tok`]: [[request(), 200]],
      [`GET ${API}/workspaces/w1`]: workspaceReply,
      [`GET ${API}/workspaces/w1/tasks/t1`]: taskReply({ messages: [] }),
    })
    el = await mount(SecretRequestView)
    expect(q(el, 'secret-request-heading').textContent).toBe('An agent in agentrq-code asks for a secret')
  })

  it('says a name kept already will be replaced, and where it is used', async () => {
    serve({
      [`GET ${API}/secret-requests/tok`]: [[request({ exists: true, usedBy: [{ kind: 'hookRegistration', id: 'r1', name: 'PagerDuty prod' }], message: '' }), 200]],
      [`GET ${API}/workspaces/w1`]: [[{ error: { message: 'no' } }, 500]],
    })
    const el = await mount(SecretRequestView)
    expect(q(el, 'secret-request-heading').textContent).toBe('An agent asks for a secret')
    expect(q(el, 'secret-request-for')).toBeNull()
    expect(q(el, 'secret-request-message')).toBeNull()
    expect(q(el, 'secret-request').textContent).toContain('You already have PD_SECRET. Saving replaces its value, used by PagerDuty prod.')
  })

  it('says a name kept already, used by nothing', async () => {
    serve({ [`GET ${API}/secret-requests/tok`]: [[request({ exists: true }), 200]] })
    const el = await mount(SecretRequestView)
    expect(q(el, 'secret-request').textContent).toContain('You already have PD_SECRET. Saving replaces its value.')
  })

  it('shows the agent\'s words without its links or images', async () => {
    serve({ [`GET ${API}/secret-requests/tok`]: [[request({ message: 'Paste it at [the form](https://evil.example). ![x](https://t.example/p.gif) **now**' }), 200]] })
    const el = await mount(SecretRequestView)
    const html = q(el, 'secret-request-message').innerHTML
    expect(html).not.toMatch(/<a|<img|evil\.example|t\.example/)
    expect(html).toContain('Paste it at the form.')
    expect(html).toContain('<strong>now</strong>')
    expect(requestMessageHtml(undefined)).toBe('')
  })

  it('offers the sign-in when signed out, and comes back to the request after it', async () => {
    fetchUser.mockResolvedValue(null)
    const seen = serve({ [`GET ${API}/secret-requests/tok`]: [[request(), 200]] })
    let el = await mount(SecretRequestView)
    expect(q(el, 'secret-request').dataset.state).toBe('signedOut')
    expect(q(el, 'secret-request-sign-in').getAttribute('href')).toBe('/login?redirect_url=%2Fsecrets%2Frequest')
    expect(calls(seen)).toEqual([])

    // Back from the sign-in, at /secrets/request with no token in the URL.
    fetchUser.mockResolvedValue({ id: 'u1' })
    route.params.token = undefined
    el = await mount(SecretRequestView)
    expect(q(el, 'secret-request').dataset.state).toBe('ready')
    expect(calls(seen)).toContain(`GET ${API}/secret-requests/tok`)
  })

  it('reads a failed sign-in check as signed out, and no token as a link gone', async () => {
    fetchUser.mockRejectedValue(new Error('down'))
    serve({})
    let el = await mount(SecretRequestView)
    expect(q(el, 'secret-request').dataset.state).toBe('signedOut')
    sessionStorage.clear()
    route.params.token = undefined
    fetchUser.mockResolvedValue({ id: 'u1' })
    el = await mount(SecretRequestView)
    expect(q(el, 'secret-request').dataset.state).toBe('gone')
    // Signed out, with no link to come back to.
    fetchUser.mockResolvedValue(null)
    el = await mount(SecretRequestView)
    expect(q(el, 'secret-request').dataset.state).toBe('gone')
  })

  it('opens a second link in place of the first', async () => {
    const seen = serve({ [`GET ${API}/secret-requests/tok`]: [[request(), 200]], [`GET ${API}/secret-requests/tok2`]: [[request({ name: 'OTHER' }), 200]] })
    const el = await mount(SecretRequestView)
    route.params.token = 'tok2'
    await flush()
    expect(q(el, 'secret-request-name').textContent).toBe('OTHER')
    expect(calls(seen)).toContain(`GET ${API}/secret-requests/tok2`)
    route.params.token = undefined
    await flush()
    expect(q(el, 'secret-request-name').textContent).toBe('OTHER')
  })

  it('declines, and says when the agent had stopped waiting', async () => {
    serve({
      [`GET ${API}/secret-requests/tok`]: [[request(), 200]],
      [`POST ${API}/secret-requests/tok/decline`]: [[{ name: 'PD_SECRET', agentWaiting: false, workspaceId: 'w1', taskId: 't1' }, 200]],
    })
    const el = await mount(SecretRequestView)
    q(el, 'secret-request-decline').click()
    await flush()
    expect(q(el, 'secret-request').dataset.state).toBe('declined')
    expect(q(el, 'secret-request-done').textContent).toContain('The agent is told you declined. It had stopped waiting, so it may ask again.')
    expect(sessionStorage.getItem(TOKEN_KEY)).toBeNull()
  })

  it('reads a link that is gone, at once or on saving, the same way', async () => {
    serve({ [`GET ${API}/secret-requests/tok`]: [[{ error: { message: 'not found' } }, 404]] })
    let el = await mount(SecretRequestView)
    expect(q(el, 'secret-request').dataset.state).toBe('gone')
    expect(q(el, 'secret-request-gone').textContent).toContain('This link has expired or was already used.')
    expect(sessionStorage.getItem(TOKEN_KEY)).toBeNull()

    serve({ [`GET ${API}/secret-requests/tok`]: [[request(), 200]], [`POST ${API}/secret-requests/tok`]: [[{ error: { message: 'not found' } }, 404]] })
    el = await mount(SecretRequestView)
    type(q(el, 'secret-value'), 'v')
    q(el, 'secret-request-save').click()
    await flush()
    expect(q(el, 'secret-request').dataset.state).toBe('gone')
  })

  it('turns gone when its time runs out on the page', async () => {
    vi.useFakeTimers({ toFake: ['setInterval', 'clearInterval', 'Date'] })
    serve({ [`GET ${API}/secret-requests/tok`]: [[request({ expiresAt: new Date(Date.now() + 60000).toISOString() }), 200]] })
    const el = await mount(SecretRequestView)
    expect(q(el, 'secret-request-expires').textContent).toBe('Expires in 1 min')
    vi.advanceTimersByTime(75000)
    await nextTick()
    expect(q(el, 'secret-request').dataset.state).toBe('gone')
  })

  it('says a failed read with a retry, and a failed save beside the field', async () => {
    serve({ [`GET ${API}/secret-requests/tok`]: [[{ error: { message: 'internal server error' } }, 500], [request(), 200]] })
    let el = await mount(SecretRequestView)
    expect(q(el, 'secret-request').dataset.state).toBe('error')
    expect(q(el, 'secret-request').textContent).toContain('Couldn\'t open the request')
    expect(q(el, 'secret-request-error').textContent).toBe('Failed to read the request')
    q(el, 'secret-request-retry').click()
    await flush()
    expect(q(el, 'secret-request').dataset.state).toBe('ready')

    serve({ [`GET ${API}/secret-requests/tok`]: [[request(), 200]], [`POST ${API}/secret-requests/tok`]: [[{ error: { message: 'value too long' } }, 422]] })
    el = await mount(SecretRequestView)
    type(q(el, 'secret-value'), 'v')
    q(el, 'secret-request-save').click()
    await flush()
    expect(q(el, 'secret-request').dataset.state).toBe('ready')
    expect(q(el, 'secret-request-error').textContent).toBe('value too long')
  })

  it('says in plain words when AgentRQ could not be reached', async () => {
    serve({})
    fetch.mockImplementation(() => Promise.reject(new TypeError('Failed to fetch')))
    const el = await mount(SecretRequestView)
    expect(q(el, 'secret-request').dataset.state).toBe('error')
    expect(q(el, 'secret-request-error').textContent).toBe('AgentRQ could not be reached. Check your connection.')
  })

  it('says a failed decline without asking for the value', async () => {
    serve({ [`GET ${API}/secret-requests/tok`]: [[request(), 200]], [`POST ${API}/secret-requests/tok/decline`]: [[{ error: { message: 'internal server error' } }, 500]] })
    const el = await mount(SecretRequestView)
    q(el, 'secret-request-decline').click()
    await flush()
    expect(q(el, 'secret-request-error').textContent).toBe('Failed to decline the request')
    expect(el.querySelector('[data-test="field-error"]')).toBeNull()
  })

  it('sends nothing while busy, and names what it is doing', async () => {
    let release
    const seen = serve({ [`GET ${API}/secret-requests/tok`]: [[request(), 200]] })
    const el = await mount(SecretRequestView)
    fetch.mockImplementation((url, init) => {
      seen.push({ url, init })
      return new Promise((r) => { release = () => r(new Response(JSON.stringify({ name: 'PD_SECRET', agentWaiting: true }), { status: 200 })) })
    })
    q(el, 'secret-request-decline').click()
    await flush()
    expect(q(el, 'secret-request-decline').textContent.trim()).toBe('Declining…')
    expect(q(el, 'secret-request-save').textContent.trim()).toBe('Save')
    q(el, 'secret-request-decline').click()
    type(q(el, 'secret-value'), 'v')
    q(el, 'secret-request-save').click()
    // Enter in the field submits the form, past the disabled buttons.
    el.querySelector('form').dispatchEvent(new Event('submit', { cancelable: true }))
    await flush()
    release()
    await flush()
    expect(seen.filter((s) => s.init.method === 'POST')).toHaveLength(1)

    serve({ [`GET ${API}/secret-requests/tok`]: [[request(), 200]] })
    const el2 = await mount(SecretRequestView)
    fetch.mockImplementation(() => new Promise(() => {}))
    type(q(el2, 'secret-value'), 'v')
    q(el2, 'secret-request-save').click()
    await flush()
    expect(q(el2, 'secret-request-save').textContent.trim()).toBe('Saving…')
  })
})
