// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * One webhook's page: its switch, which checks the endpoint, the signing
 * secret, why it is off, and its delivery log.
 */

import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { createApp, h, ref } from 'vue'

const api = vi.hoisted(() => ({
  getWebhook: vi.fn(),
  updateWebhook: vi.fn(),
  deleteWebhook: vi.fn(),
  revealWebhookSecret: vi.fn(),
  rotateWebhookSecret: vi.fn(),
  testWebhook: vi.fn(),
  fetchWebhookDeliveries: vi.fn(),
}))
vi.mock('../src/api', () => api)

const { default: WebhookDetail } = await import('../src/components/WebhookDetail.vue')
const { default: WebhookDeliveries } = await import('../src/components/WebhookDeliveries.vue')
const { notifyWebMCPChange } = await import('../src/composables/useWebMCPChanges')
const { toasts } = (await import('../src/composables/useToasts')).useToasts()

const settle = () => new Promise((r) => setTimeout(r, 0))
const flush = async () => { for (let i = 0; i < 5; i++) await settle() }
const q = (el, t) => el.querySelector(`[data-test="${t}"]`)
const qa = (el, t) => [...el.querySelectorAll(`[data-test="${t}"]`)]
const text = (el) => el.textContent.replace(/\s+/g, ' ').trim()
const messages = () => toasts.value.map((t) => t.message)
// The modal's button, which follows the page's own of the same name.
const modalButton = (label) => [...document.body.querySelectorAll('button')].filter((b) => b.textContent.trim() === label).at(-1)
const apps = []

const hour = 3600 * 1000
const iso = (ms) => new Date(Date.now() + ms).toISOString()
const hook = (over = {}) => ({ id: 'h1', url: 'https://hooks.example.com/x', description: 'Releases', events: ['*', 'task.created'], enabled: true, ...over })
const delivery = (over = {}) => ({ id: 'd1', messageId: 'msg_d1', eventType: 'task.created', status: 200, createdAt: iso(-hour), ...over })

function mount(component, props, listeners = {}) {
  const el = document.createElement('div')
  document.body.append(el)
  const app = createApp({ render: () => h(component, { ...props, ...listeners }) })
  app.mount(el)
  apps.push(app)
  return el
}

async function click(el) {
  el.click()
  await flush()
}

beforeEach(() => {
  for (const fn of Object.values(api)) fn.mockReset()
  api.fetchWebhookDeliveries.mockResolvedValue({ deliveries: [] })
  toasts.value = []
})

afterEach(() => {
  vi.useRealTimers()
  while (apps.length) apps.pop().unmount()
  document.body.innerHTML = ''
})

describe('a webhook\'s page', () => {
  const mountDetail = async (props = {}) => {
    const on = { back: vi.fn(), edit: vi.fn(), changed: vi.fn(), deleted: vi.fn() }
    const el = mount(WebhookDetail, { workspaceId: 'ws1', webhookId: 'h1', ...props },
      { onBack: on.back, onEdit: on.edit, onChanged: on.changed, onDeleted: on.deleted })
    await flush()
    return { el, on }
  }

  it('shows where it sends, its state and its events', async () => {
    api.getWebhook.mockResolvedValue({ webhook: hook() })
    const { el, on } = await mountDetail()
    expect(api.getWebhook).toHaveBeenCalledWith('ws1', 'h1')
    expect(text(q(el, 'webhook-title'))).toBe('https://hooks.example.com/x')
    expect(el.textContent).toContain('Releases')
    expect(text(q(el, 'webhook-state'))).toBe('On')
    expect([...q(el, 'webhook-detail-events').children].map(text)).toEqual(['All events', 'task.created'])
    expect(q(el, 'webhook-secret-masked')).not.toBeNull()
    expect(q(el, 'webhook-failing-banner')).toBeNull()
    await click(q(el, 'webhook-edit'))
    expect(on.edit).toHaveBeenCalledWith(hook())
    await click(q(el, 'webhook-back'))
    expect(on.back).toHaveBeenCalled()
  })

  it('says it could not be loaded, and goes back', async () => {
    api.getWebhook.mockRejectedValue(new Error('not found'))
    const { el, on } = await mountDetail()
    expect(q(el, 'webhook-missing')).not.toBeNull()
    expect(messages()).toContain('not found')
    await click(q(el, 'webhook-missing').querySelector('button'))
    expect(on.back).toHaveBeenCalled()
  })

  it('warns while it fails, and says why it was turned off', async () => {
    api.getWebhook.mockResolvedValue({ webhook: hook({ failingSince: iso(-2 * hour) }) })
    const { el } = await mountDetail()
    expect(text(q(el, 'webhook-state'))).toBe('Failing')
    expect(text(q(el, 'webhook-failing-banner'))).toMatch(/^Failing since .+ Deliveries are retried/)
    apps.pop().unmount()

    api.getWebhook.mockResolvedValue({ webhook: hook({ enabled: false, disabledReason: 'failing', failingSince: iso(-25 * hour) }) })
    const off = (await mountDetail()).el
    expect(text(q(off, 'webhook-failing-banner'))).toMatch(/Turned off after failing for a day\. Every delivery failed from .+, so AgentRQ/)
    apps.pop().unmount()

    api.getWebhook.mockResolvedValue({ webhook: hook({ enabled: false, disabledReason: 'failing' }) })
    const unknown = (await mountDetail()).el
    expect(text(q(unknown, 'webhook-failing-banner'))).toContain('Every delivery failed, so AgentRQ')
  })

  it('turns it off, then on again after its endpoint passes the check', async () => {
    api.getWebhook.mockResolvedValue({ webhook: hook() })
    const { el, on } = await mountDetail()
    let answer
    api.updateWebhook.mockReturnValueOnce(new Promise((r) => { answer = r }))
    q(el, 'webhook-enabled').click()
    await flush()
    expect(el.textContent).toContain('Turning off…')
    answer({ webhook: hook({ enabled: false }) })
    await flush()
    expect(api.updateWebhook).toHaveBeenCalledWith('ws1', 'h1', { enabled: false })
    expect(on.changed).toHaveBeenCalledWith(hook({ enabled: false }))
    expect(messages()).toContain('Turned off: no events are sent to it.')
    expect(el.textContent).toContain('Not sending')
    expect(q(el, 'webhook-test').disabled).toBe(true)

    api.updateWebhook.mockReturnValueOnce(new Promise((r) => { answer = r }))
    q(el, 'webhook-enabled').click()
    await flush()
    expect(el.textContent).toContain('Checking…')
    answer({ webhook: hook() })
    await flush()
    expect(messages()).toContain('Turned on: the endpoint passed its check.')
    expect(el.textContent).toContain('Sending')
  })

  it('says what the check found when it fails, and a rate limit in its own words', async () => {
    api.getWebhook.mockResolvedValue({ webhook: hook({ enabled: false }) })
    const { el, on } = await mountDetail()
    api.updateWebhook.mockRejectedValueOnce(Object.assign(new Error('the endpoint did not verify: 404'), { status: 422 }))
    await click(q(el, 'webhook-enabled'))
    expect(text(q(el, 'webhook-check-error'))).toBe('Not turned on. the endpoint did not verify: 404')
    expect(on.changed).not.toHaveBeenCalled()
    api.updateWebhook.mockRejectedValueOnce(Object.assign(new Error('too many'), { status: 429 }))
    await click(q(el, 'webhook-enabled'))
    expect(text(q(el, 'webhook-check-error'))).toMatch(/Wait a minute/)
  })

  it('sends a test event and reads the log again, even if that read fails', async () => {
    api.getWebhook.mockResolvedValue({ webhook: hook() })
    const { el } = await mountDetail()
    api.testWebhook.mockResolvedValue({ queued: true })
    api.fetchWebhookDeliveries.mockResolvedValue({ deliveries: [delivery({ eventType: 'webhook.tested' })] })
    await click(q(el, 'webhook-test'))
    expect(api.testWebhook).toHaveBeenCalledWith('ws1', 'h1')
    expect(messages()).toContain('Test event queued.')
    expect(el.textContent).toContain('webhook.tested')

    api.fetchWebhookDeliveries.mockRejectedValue(new Error('offline'))
    await click(q(el, 'webhook-test'))
    expect(el.textContent).toContain('webhook.tested')

    api.testWebhook.mockRejectedValue(new Error('the webhook is off'))
    await click(q(el, 'webhook-test'))
    expect(messages()).toContain('the webhook is off')
  })

  it('shows the secret a create answered, once, with a notice to copy it', async () => {
    api.getWebhook.mockResolvedValue({ webhook: hook() })
    const { el } = await mountDetail({ freshSecret: 'whsec_fresh' })
    expect(q(el, 'webhook-secret-value').value).toBe('whsec_fresh')
    expect(text(q(el, 'webhook-secret-notice'))).toMatch(/Copy it now/)
    await click(q(el, 'webhook-hide'))
    expect(q(el, 'webhook-secret-value')).toBeNull()
    expect(q(el, 'webhook-secret-notice')).toBeNull()
  })

  it('reveals the secret, or says why it cannot', async () => {
    api.getWebhook.mockResolvedValue({ webhook: hook() })
    const { el } = await mountDetail()
    api.revealWebhookSecret.mockResolvedValueOnce({ webhook: { secret: 'whsec_shown' } })
    await click(q(el, 'webhook-reveal'))
    expect(q(el, 'webhook-secret-value').value).toBe('whsec_shown')
    await click(q(el, 'webhook-hide'))
    api.revealWebhookSecret.mockRejectedValueOnce(new Error('nope'))
    await click(q(el, 'webhook-reveal'))
    expect(q(el, 'webhook-secret-value')).toBeNull()
    expect(messages()).toContain('nope')
  })

  it('rotates the secret after asking, and says until when the old one signs', async () => {
    const until = iso(24 * hour)
    api.getWebhook.mockResolvedValue({ webhook: hook({ previousSecretExpiresAt: iso(-hour) }) })
    const { el, on } = await mountDetail()
    // A rotation long past says nothing.
    expect(q(el, 'webhook-previous-expires')).toBeNull()
    await click(q(el, 'webhook-rotate'))
    await click(modalButton('Cancel'))
    expect(api.rotateWebhookSecret).not.toHaveBeenCalled()

    api.rotateWebhookSecret.mockResolvedValueOnce({ webhook: hook({ secret: 'whsec_new', previousSecretExpiresAt: until }) })
    await click(q(el, 'webhook-rotate'))
    await click(modalButton('Rotate'))
    expect(api.rotateWebhookSecret).toHaveBeenCalledWith('ws1', 'h1')
    expect(q(el, 'webhook-secret-value').value).toBe('whsec_new')
    expect(text(q(el, 'webhook-secret-notice'))).toMatch(/^New secret made\./)
    expect(q(el, 'webhook-previous-expires')).not.toBeNull()
    expect(on.changed).toHaveBeenCalledWith(hook({ previousSecretExpiresAt: until }))

    api.rotateWebhookSecret.mockRejectedValueOnce(new Error('later'))
    await click(q(el, 'webhook-rotate'))
    await click(modalButton('Rotate'))
    expect(messages()).toContain('later')
  })

  it('deletes it after asking', async () => {
    api.getWebhook.mockResolvedValue({ webhook: hook() })
    const { el, on } = await mountDetail()
    api.deleteWebhook.mockRejectedValueOnce(new Error('busy'))
    await click(q(el, 'webhook-delete'))
    expect(document.body.textContent).toContain('Delete the webhook to https://hooks.example.com/x?')
    await click(modalButton('Delete'))
    expect(messages()).toContain('busy')
    expect(on.deleted).not.toHaveBeenCalled()
    await click(q(el, 'webhook-delete'))
    await click(modalButton('Cancel'))
    api.deleteWebhook.mockResolvedValueOnce(true)
    await click(q(el, 'webhook-delete'))
    await click(modalButton('Delete'))
    expect(api.deleteWebhook).toHaveBeenCalledWith('ws1', 'h1')
    expect(messages()).toContain('Webhook deleted.')
    expect(on.deleted).toHaveBeenCalledWith('h1')
  })

  it('shows a fork its parent\'s webhook with nothing to change', async () => {
    api.getWebhook.mockResolvedValue({ webhook: hook() })
    const { el } = await mountDetail({ readOnly: true })
    for (const t of ['webhook-enabled', 'webhook-test', 'webhook-edit', 'webhook-delete', 'webhook-rotate', 'webhook-reveal']) expect(q(el, t)).toBeNull()
    expect(el.textContent).toContain("Reveal it on the parent workspace's settings.")
  })

  it('reads again quietly after an agent\'s change, keeping what is shown unless it is gone', async () => {
    api.getWebhook.mockResolvedValue({ webhook: hook() })
    const { el } = await mountDetail()
    api.getWebhook.mockResolvedValue({ webhook: hook({ url: 'https://moved.example.com' }) })
    notifyWebMCPChange()
    await flush()
    expect(text(q(el, 'webhook-title'))).toBe('https://moved.example.com')
    api.getWebhook.mockRejectedValue(Object.assign(new Error('offline'), { status: 503 }))
    notifyWebMCPChange()
    await flush()
    expect(text(q(el, 'webhook-title'))).toBe('https://moved.example.com')
    api.getWebhook.mockRejectedValue(Object.assign(new Error('gone'), { status: 404 }))
    notifyWebMCPChange()
    await flush()
    expect(q(el, 'webhook-missing')).not.toBeNull()
    // With the page gone, there is no log to read again.
    notifyWebMCPChange()
    await flush()
  })

  it('opens another webhook when the route moves to it', async () => {
    api.getWebhook.mockResolvedValue({ webhook: hook() })
    const id = ref('h1')
    const el = document.createElement('div')
    document.body.append(el)
    const app = createApp({ render: () => h(WebhookDetail, { workspaceId: 'ws1', webhookId: id.value }) })
    app.mount(el)
    apps.push(app)
    await flush()
    api.getWebhook.mockResolvedValue({ webhook: hook({ id: 'h2', url: 'https://two.example.com' }) })
    id.value = 'h2'
    await flush()
    expect(api.getWebhook).toHaveBeenLastCalledWith('ws1', 'h2')
    expect(text(q(el, 'webhook-title'))).toBe('https://two.example.com')
  })
})

describe('the delivery log', () => {
  const mountLog = async (props = {}) => {
    const el = mount(WebhookDeliveries, { workspaceId: 'ws1', webhookId: 'h1', ...props })
    await flush()
    return el
  }
  // Each cell's text; the answer and time share a wrapper, for phones.
  const row = (li) => [...li.children].flatMap((c) => (c.children.length ? [...c.children] : [c])).map(text)

  it('says when nothing has been sent', async () => {
    const el = await mountLog()
    expect(text(q(el, 'webhook-no-deliveries'))).toMatch(/^Nothing sent in the last 3 days/)
    expect(q(el, 'webhook-more')).toBeNull()
    expect(el.textContent).toContain('kept for 3 days, without their payloads')
  })

  it('says why the log could not be read', async () => {
    api.fetchWebhookDeliveries.mockRejectedValue(new Error('offline'))
    await mountLog()
    expect(messages()).toContain('offline')
  })

  it('shows each delivery on one line: its state, event, status and time', async () => {
    api.fetchWebhookDeliveries.mockResolvedValue({
      deliveries: [
        delivery(),
        delivery({ id: 'd2', status: 0 }),
        delivery({ id: 'd3', status: 500, eventType: 'pano.updated' }),
        delivery({ id: 'd4', status: -1 }),
        delivery({ id: 'd5', status: 302 }),
      ],
    })
    const el = await mountLog()
    expect(api.fetchWebhookDeliveries).toHaveBeenCalledWith('ws1', 'h1', { limit: 25 })
    const rows = qa(el, 'webhook-delivery').map(row)
    expect(rows.map((r) => r.slice(0, 3))).toEqual([
      ['succeeded', 'task.created', '200'],
      ['pending', 'task.created', '—'],
      ['failed', 'pano.updated', '500'],
      ['failed', 'task.created', 'no answer'],
      ['failed', 'task.created', '302'],
    ])
    expect(rows[0][3]).toMatch(/\d/)
    const tones = qa(el, 'webhook-delivery-status').map((s) => s.className)
    expect(tones[0]).toMatch(/emerald/)
    expect(tones[1]).toMatch(/gray/)
    expect(tones[3]).toMatch(/red/)
    expect(q(el, 'webhook-redeliver')).toBeNull()
  })

  it('filters the failed ones, and says when none is loaded', async () => {
    api.fetchWebhookDeliveries.mockResolvedValue({ deliveries: [delivery(), delivery({ id: 'd2', status: 0 }), delivery({ id: 'd3', status: -1 })] })
    const el = await mountLog()
    expect(text(q(el, 'webhook-failed-count'))).toBe('1')
    await click(q(el, 'webhook-filter-failed'))
    expect(qa(el, 'webhook-delivery').map((li) => row(li)[0])).toEqual(['failed'])
    await click(q(el, 'webhook-filter-all'))
    expect(qa(el, 'webhook-delivery').length).toBe(3)
    apps.pop().unmount()

    api.fetchWebhookDeliveries.mockResolvedValue({ deliveries: [delivery()] })
    const none = await mountLog()
    expect(q(none, 'webhook-failed-count')).toBeNull()
    await click(q(none, 'webhook-filter-failed'))
    expect(text(q(none, 'webhook-no-deliveries'))).toBe('No failed deliveries in what is loaded.')
  })

  it('loads older deliveries a page at a time', async () => {
    const page = (from, n) => Array.from({ length: n }, (_, i) => delivery({ id: `d${from + i}` }))
    api.fetchWebhookDeliveries.mockResolvedValueOnce({ deliveries: page(0, 25) })
    const el = await mountLog()
    api.fetchWebhookDeliveries.mockResolvedValueOnce({ deliveries: page(25, 3) })
    await click(q(el, 'webhook-more'))
    expect(api.fetchWebhookDeliveries).toHaveBeenLastCalledWith('ws1', 'h1', { before: 'd24', limit: 25 })
    expect(qa(el, 'webhook-delivery').length).toBe(28)
    expect(q(el, 'webhook-more')).toBeNull()
  })

  it('says why an older page could not be loaded', async () => {
    api.fetchWebhookDeliveries.mockResolvedValueOnce({ deliveries: Array.from({ length: 25 }, (_, i) => delivery({ id: `d${i}` })) })
    const el = await mountLog()
    api.fetchWebhookDeliveries.mockRejectedValueOnce(new Error('offline'))
    await click(q(el, 'webhook-more'))
    expect(messages()).toContain('offline')
    expect(qa(el, 'webhook-delivery').length).toBe(25)
  })

  it('looks again while a delivery is pending, up to a limit', async () => {
    vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] })
    api.fetchWebhookDeliveries.mockImplementation(async () => ({ deliveries: [delivery({ status: 0 })] }))
    mount(WebhookDeliveries, { workspaceId: 'ws1', webhookId: 'h1' })
    await vi.advanceTimersByTimeAsync(0)
    expect(api.fetchWebhookDeliveries).toHaveBeenCalledTimes(1)
    // One failed look leaves the log as it was, and the next still runs.
    api.fetchWebhookDeliveries.mockRejectedValueOnce(new Error('offline'))
    await vi.advanceTimersByTimeAsync(2000)
    await vi.advanceTimersByTimeAsync(2000)
    expect(api.fetchWebhookDeliveries).toHaveBeenCalledTimes(3)
    await vi.advanceTimersByTimeAsync(60000)
    expect(api.fetchWebhookDeliveries).toHaveBeenCalledTimes(16)
  })

  it('stops looking once nothing is pending', async () => {
    vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] })
    api.fetchWebhookDeliveries.mockResolvedValueOnce({ deliveries: [delivery({ status: 0 })] })
    mount(WebhookDeliveries, { workspaceId: 'ws1', webhookId: 'h1' })
    await vi.advanceTimersByTimeAsync(0)
    api.fetchWebhookDeliveries.mockResolvedValue({ deliveries: [delivery()] })
    await vi.advanceTimersByTimeAsync(10000)
    expect(api.fetchWebhookDeliveries).toHaveBeenCalledTimes(2)
  })

  it('reads as many as are shown when read again', async () => {
    api.fetchWebhookDeliveries.mockResolvedValue({ deliveries: Array.from({ length: 30 }, (_, i) => delivery({ id: `d${i}` })) })
    const logRef = ref(null)
    const el = document.createElement('div')
    document.body.append(el)
    const app = createApp({ render: () => h(WebhookDeliveries, { ref: logRef, workspaceId: 'ws1', webhookId: 'h1' }) })
    app.mount(el)
    apps.push(app)
    await flush()
    await logRef.value.reload()
    expect(api.fetchWebhookDeliveries).toHaveBeenLastCalledWith('ws1', 'h1', { limit: 30 })
  })
})
