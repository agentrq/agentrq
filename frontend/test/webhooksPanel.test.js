// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * The Webhooks tab: the list and its empty state, a webhook's page on the
 * route, the form to add or edit one, and a fork shown its parent's.
 */

import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { createApp, h } from 'vue'
import { createMemoryHistory, createRouter } from 'vue-router'

const api = vi.hoisted(() => ({
  listWebhooks: vi.fn(),
  fetchWebhookEventTypes: vi.fn(),
  createWebhook: vi.fn(),
  updateWebhook: vi.fn(),
  getWebhook: vi.fn(),
  deleteWebhook: vi.fn(),
  revealWebhookSecret: vi.fn(),
  rotateWebhookSecret: vi.fn(),
  testWebhook: vi.fn(),
  fetchWebhookDeliveries: vi.fn(),
  redeliverWebhook: vi.fn(),
}))
vi.mock('../src/api', () => api)

const { default: WebhooksPanel } = await import('../src/components/WebhooksPanel.vue')
const { notifyWebMCPChange } = await import('../src/composables/useWebMCPChanges')
const { toasts } = (await import('../src/composables/useToasts')).useToasts()

const settle = () => new Promise((r) => setTimeout(r, 0))
const flush = async () => { for (let i = 0; i < 6; i++) await settle() }
const q = (el, t) => el.querySelector(`[data-test="${t}"]`)
const qa = (el, t) => [...el.querySelectorAll(`[data-test="${t}"]`)]
const text = (el) => el.textContent.replace(/\s+/g, ' ').trim()
const messages = () => toasts.value.map((t) => t.message)
const modalButton = (label) => [...document.body.querySelectorAll('button')].filter((b) => b.textContent.trim() === label).at(-1)
const apps = []

const EVENT_TYPES = [{ type: 'task.created', description: 'A task is created.' }, { type: 'pano.updated', description: 'A Pano doc changes.' }]
const hook = (over = {}) => ({ id: 'h1', url: 'https://a.example.com/x', description: '', events: ['*'], enabled: true, ...over })

async function mount(props = {}, path = '/workspaces/ws1/settings?tab=webhooks') {
  const el = document.createElement('div')
  document.body.append(el)
  const router = createRouter({ history: createMemoryHistory(), routes: [{ path: '/:any(.*)*', component: { render: () => null } }] })
  await router.push(path)
  const app = createApp({ render: () => h(WebhooksPanel, { workspaceId: 'ws1', ...props }) })
  app.use(router)
  app.mount(el)
  apps.push(app)
  await flush()
  return { el, router }
}

async function click(el) {
  el.click()
  await flush()
}

async function type(input, value) {
  input.value = value
  input.dispatchEvent(new Event('input'))
  await flush()
}

beforeEach(() => {
  for (const fn of Object.values(api)) fn.mockReset()
  api.fetchWebhookEventTypes.mockResolvedValue({ eventTypes: EVENT_TYPES })
  api.fetchWebhookDeliveries.mockResolvedValue({ deliveries: [] })
  toasts.value = []
})

afterEach(() => {
  while (apps.length) apps.pop().unmount()
  document.body.innerHTML = ''
})

describe('the Webhooks tab', () => {
  it('explains webhooks when there are none, and adds the first one', async () => {
    api.listWebhooks.mockResolvedValue({ webhooks: [] })
    const { el, router } = await mount()
    expect(api.listWebhooks).toHaveBeenCalledWith('ws1')
    expect(text(q(el, 'webhooks-empty'))).toMatch(/^No webhooks yet A webhook sends an HTTP POST/)
    expect(q(el, 'webhooks-count')).toBeNull()

    await click(q(el, 'webhook-add-first'))
    expect(q(el, 'webhook-form')).not.toBeNull()
    await type(q(el, 'webhook-url'), 'https://a.example.com/x')
    q(el, 'webhook-events-all').querySelector('input').click()
    await flush()
    api.createWebhook.mockResolvedValue({ webhook: hook({ secret: 'whsec_new' }) })
    api.getWebhook.mockResolvedValue({ webhook: hook() })
    await click(q(el, 'webhook-save'))
    // Its page opens on the route, with the secret shown once.
    expect(router.currentRoute.value.query).toEqual({ tab: 'webhooks', webhook: 'h1' })
    expect(q(el, 'webhook-detail')).not.toBeNull()
    expect(q(el, 'webhook-secret-value').value).toBe('whsec_new')

    await click(q(el, 'webhook-back'))
    expect(router.currentRoute.value.query).toEqual({ tab: 'webhooks' })
    expect(qa(el, 'webhook-row').length).toBe(1)
    expect(text(q(el, 'webhooks-count'))).toBe('1 of 10')
  })

  it('lists each webhook\'s state, events and last delivery', async () => {
    api.listWebhooks.mockResolvedValue({
      webhooks: [
        hook({ description: 'Releases', lastDeliveryAt: '2026-12-09T07:00:00Z', lastStatus: 'succeeded' }),
        hook({ id: 'h2', url: 'https://b.example.com', enabled: false, disabledReason: 'failing', events: ['task.created', 'task.deleted', 'pano.*', 'message.created'] }),
      ],
    })
    const { el } = await mount()
    const [first, second] = qa(el, 'webhook-row')
    expect(first.getAttribute('aria-label')).toBe('Open the webhook to https://a.example.com/x')
    expect(first.textContent).toContain('Releases')
    expect(text(q(first, 'webhook-row-state'))).toBe('On')
    expect(text(q(first, 'webhook-row-events'))).toBe('All events')
    expect(q(first, 'webhook-row-last').children[0].textContent).toBe('succeeded')
    expect(text(q(second, 'webhook-row-state'))).toBe('Turned off: failing')
    expect(text(q(second, 'webhook-row-events'))).toBe('4 events')
    expect(second.textContent).toContain('pano.*')
    expect(second.textContent).not.toContain('message.created')
    expect(second.textContent).toContain('+1')
    expect(text(q(second, 'webhook-row-last'))).toBe('Nothing sent yet')
  })

  it('stops adding at the limit', async () => {
    api.listWebhooks.mockResolvedValue({ webhooks: Array.from({ length: 10 }, (_, i) => hook({ id: `h${i}` })) })
    const { el } = await mount()
    expect(q(el, 'webhook-add').disabled).toBe(true)
    expect(q(el, 'webhook-add').title).toBe('A workspace has up to 10 webhooks')
  })

  it('adds another from the header, or thinks better of it', async () => {
    api.listWebhooks.mockResolvedValue({ webhooks: [hook()] })
    const { el } = await mount()
    expect(q(el, 'webhook-add').title).toBe('')
    await click(q(el, 'webhook-add'))
    expect(q(el, 'webhook-form')).not.toBeNull()
    await click(q(el, 'webhook-cancel'))
    expect(q(el, 'webhook-form')).toBeNull()
    expect(qa(el, 'webhook-row').length).toBe(1)
  })

  it('opens a webhook\'s page from the list or a link, edits it and deletes it', async () => {
    api.listWebhooks.mockResolvedValue({ webhooks: [hook(), hook({ id: 'h2', url: 'https://b.example.com' })] })
    api.getWebhook.mockResolvedValue({ webhook: hook() })
    const { el, router } = await mount({}, '/workspaces/ws1/settings?tab=webhooks&webhook=h1')
    expect(q(el, 'webhook-detail')).not.toBeNull()
    expect(q(el, 'webhook-secret-value')).toBeNull()

    await click(q(el, 'webhook-edit'))
    expect(q(el, 'webhook-url').value).toBe('https://a.example.com/x')
    await type(q(el, 'webhook-description'), 'Renamed')
    api.updateWebhook.mockResolvedValue({ webhook: hook({ description: 'Renamed' }) })
    await click(q(el, 'webhook-save'))
    expect(q(el, 'webhook-form')).toBeNull()
    expect(q(el, 'webhook-detail')).not.toBeNull()

    // Turned off on its page: the list says so on the way back.
    api.updateWebhook.mockResolvedValue({ webhook: hook({ description: 'Renamed', enabled: false }) })
    await click(q(el, 'webhook-enabled'))
    api.deleteWebhook.mockResolvedValue(true)
    await click(q(el, 'webhook-delete'))
    await click(modalButton('Delete'))
    expect(router.currentRoute.value.query).toEqual({ tab: 'webhooks' })
    expect(qa(el, 'webhook-row').map((r) => r.getAttribute('aria-label'))).toEqual(['Open the webhook to https://b.example.com'])

    api.getWebhook.mockResolvedValue({ webhook: hook({ id: 'h2', url: 'https://b.example.com' }) })
    await click(q(el, 'webhook-row'))
    expect(router.currentRoute.value.query.webhook).toBe('h2')
  })

  it('keeps an edit in the list when a webhook is changed on its page', async () => {
    api.listWebhooks.mockResolvedValue({ webhooks: [hook(), hook({ id: 'h2', url: 'https://b.example.com' })] })
    api.getWebhook.mockResolvedValue({ webhook: hook() })
    const { el } = await mount({}, '/workspaces/ws1/settings?tab=webhooks&webhook=h1')
    api.updateWebhook.mockResolvedValue({ webhook: hook({ enabled: false }) })
    await click(q(el, 'webhook-enabled'))
    await click(q(el, 'webhook-back'))
    expect(qa(el, 'webhook-row-state').map(text)).toEqual(['Off', 'On'])
  })

  it('shows a fork its parent\'s webhooks, with a link to change them there', async () => {
    api.listWebhooks.mockResolvedValue({ webhooks: [hook()] })
    const { el } = await mount({ readOnly: true, parentId: 'p1', parentName: 'api' })
    expect(text(q(el, 'webhooks-fork-note'))).toMatch(/^These are api's webhooks/)
    expect(q(el, 'webhooks-fork-note').querySelector('a').getAttribute('href')).toBe('/workspaces/p1/settings?tab=webhooks')
    expect(q(el, 'webhook-add')).toBeNull()
    apps.pop().unmount()

    api.listWebhooks.mockResolvedValue({ webhooks: [] })
    const empty = (await mount({ readOnly: true, parentId: 'p1', parentName: 'api' })).el
    expect(q(empty, 'webhooks-empty')).not.toBeNull()
    expect(q(empty, 'webhook-add-first')).toBeNull()
  })

  it('says why the list could not be read', async () => {
    api.listWebhooks.mockRejectedValue(new Error('offline'))
    const { el } = await mount()
    expect(messages()).toContain('offline')
    expect(q(el, 'webhooks-empty')).not.toBeNull()
  })

  it('reads again quietly after an agent\'s change, fetching the event types only once', async () => {
    api.listWebhooks.mockResolvedValue({ webhooks: [] })
    const { el } = await mount()
    api.listWebhooks.mockResolvedValue({ webhooks: [hook()] })
    notifyWebMCPChange()
    await flush()
    expect(qa(el, 'webhook-row').length).toBe(1)
    expect(api.fetchWebhookEventTypes).toHaveBeenCalledTimes(1)
  })
})
