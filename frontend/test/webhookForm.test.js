// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * Adding or editing a webhook: the endpoint check said first, the fields'
 * errors once left, the event picker, and the server's refusals.
 */

import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { createApp, h, ref } from 'vue'

const api = vi.hoisted(() => ({ createWebhook: vi.fn(), updateWebhook: vi.fn() }))
vi.mock('../src/api', () => api)

const { default: WebhookForm } = await import('../src/components/WebhookForm.vue')
const { default: WebhookEventPicker } = await import('../src/components/WebhookEventPicker.vue')

const settle = () => new Promise((r) => setTimeout(r, 0))
const q = (el, t) => el.querySelector(`[data-test="${t}"]`)
const text = (el) => el.textContent.replace(/\s+/g, ' ').trim()
const apps = []

const EVENT_TYPES = [
  { type: 'task.created', description: 'A task is created.' },
  { type: 'task.completed', description: 'A task is completed.' },
  { type: 'pano.updated', description: 'A Pano doc is changed.' },
  { type: 'robot.waved', description: 'A namespace the picker has no name for.' },
  { type: 'webhook.tested', description: 'Never offered.' },
]

function mountOn(component, props, listeners = {}) {
  const el = document.createElement('div')
  document.body.append(el)
  const app = createApp({ render: () => h(component, { ...props, ...listeners }) })
  app.mount(el)
  apps.push(app)
  return el
}

async function type(input, value) {
  input.value = value
  input.dispatchEvent(new Event('input'))
  await settle()
}

async function click(el) {
  el.click()
  await settle()
}

afterEach(() => {
  while (apps.length) apps.pop().unmount()
  document.body.innerHTML = ''
})

describe('the event picker', () => {
  function mountPicker(initial, props = {}) {
    const model = ref(initial)
    const el = document.createElement('div')
    document.body.append(el)
    const app = createApp({
      render: () => h(WebhookEventPicker, { modelValue: model.value, 'onUpdate:modelValue': (v) => { model.value = v }, eventTypes: EVENT_TYPES, ...props }),
    })
    app.mount(el)
    apps.push(app)
    return { el, model }
  }
  const box = (el, t) => q(el, t).querySelector('input') ?? q(el, t)

  it('groups events by namespace, names an unknown one by itself and never offers the test event', () => {
    const { el } = mountPicker([])
    const toggles = [...el.querySelectorAll('[data-test^="webhook-ns-"][data-test$="-toggle"]')]
    expect(toggles.map((b) => [...b.children].slice(0, 3).map(text))).toEqual([
      ['Tasks', 'task.*', '0 of 2'], ['Pano', 'pano.*', '0 of 1'], ['robot', 'robot.*', '0 of 1'],
    ])
    expect(el.textContent).not.toContain('webhook.tested')
  })

  it('opens a namespace with events picked by name, and folds one open or shut', async () => {
    const { el } = mountPicker(['pano.updated'])
    expect(q(el, 'webhook-event-pano.updated')).not.toBeNull()
    expect(q(el, 'webhook-event-task.created')).toBeNull()
    await click(q(el, 'webhook-ns-task-toggle'))
    expect(q(el, 'webhook-ns-task-toggle').getAttribute('aria-expanded')).toBe('true')
    expect(q(el, 'webhook-event-task.created')).not.toBeNull()
    await click(q(el, 'webhook-ns-task-toggle'))
    expect(q(el, 'webhook-event-task.created')).toBeNull()
  })

  it('ticks events one by one, shows a namespace partly ticked, then ticks it whole', async () => {
    const { el, model } = mountPicker([])
    await click(q(el, 'webhook-ns-task-toggle'))
    box(el, 'webhook-event-task.created').click()
    await settle()
    expect(model.value).toEqual(['task.created'])
    expect(q(el, 'webhook-ns-task-all').indeterminate).toBe(true)
    expect(text(q(el, 'webhook-ns-task-toggle'))).toContain('1 of 2')
    q(el, 'webhook-ns-task-all').click()
    await settle()
    expect(model.value).toEqual(['task.*'])
    // Taken whole: its events show ticked, and are unticked at the namespace.
    expect(box(el, 'webhook-event-task.completed').checked).toBe(true)
    expect(box(el, 'webhook-event-task.completed').disabled).toBe(true)
    box(el, 'webhook-event-task.created').dispatchEvent(new Event('change'))
    await settle()
    expect(model.value).toEqual(['task.*', 'task.created'])
  })

  it('ticks every event, which locks the namespaces, and shows its error', async () => {
    const { el, model } = mountPicker([], { error: 'Pick at least one event.', id: 'ev' })
    expect(q(el, 'webhook-events').getAttribute('aria-describedby')).toBe('ev-error')
    expect(el.textContent).toContain('Pick at least one event.')
    box(el, 'webhook-events-all').click()
    await settle()
    expect(model.value).toEqual(['*'])
    expect(q(el, 'webhook-ns-task-all').disabled).toBe(true)
    expect(q(el, 'webhook-ns-task-all').checked).toBe(true)
  })

  it('leaves the fieldset undescribed with no error', () => {
    const { el } = mountPicker([])
    expect(q(el, 'webhook-events').hasAttribute('aria-describedby')).toBe(false)
  })
})

describe('the webhook form', () => {
  beforeEach(() => {
    api.createWebhook.mockReset()
    api.updateWebhook.mockReset()
  })

  const mountForm = (props = {}) => {
    const saved = vi.fn()
    const cancel = vi.fn()
    const el = mountOn(WebhookForm, { workspaceId: 'ws1', eventTypes: EVENT_TYPES, ...props }, { onSaved: saved, onCancel: cancel })
    return { el, saved, cancel }
  }

  it('says how the check is passed, with an example to copy in either flavour', async () => {
    const { el } = mountForm()
    expect(text(el)).toContain('Add a webhook')
    expect(text(q(el, 'webhook-check-help'))).toContain('webhook.verification')
    expect(q(el, 'webhook-snippet')).toBeNull()
    await click(q(el, 'webhook-snippet-toggle'))
    expect(q(el, 'webhook-snippet').textContent).toContain("from 'standardwebhooks'")
    q(el, 'webhook-snippet-hmac').querySelector('input').click()
    await settle()
    expect(q(el, 'webhook-snippet').textContent).toContain("from 'node:crypto'")
    await click(q(el, 'webhook-snippet-toggle'))
    expect(q(el, 'webhook-snippet')).toBeNull()
  })

  it('shows each field\'s error once it is left, and every one when sent', async () => {
    const { el } = mountForm()
    expect(el.textContent).not.toContain('Enter the URL')
    q(el, 'webhook-url').dispatchEvent(new Event('blur'))
    await settle()
    expect(el.textContent).toContain('Enter the URL to send events to.')
    await type(q(el, 'webhook-description'), 'a'.repeat(256))
    q(el, 'webhook-description').dispatchEvent(new Event('blur'))
    await settle()
    expect(el.textContent).toContain('256/255')
    expect(el.textContent).toContain('At most 255 characters.')
    await click(q(el, 'webhook-save'))
    expect(el.textContent).toContain('Pick at least one event.')
    expect(api.createWebhook).not.toHaveBeenCalled()
  })

  it('adds a webhook from the Enter key, saying it checks the endpoint meanwhile', async () => {
    let answer
    api.createWebhook.mockReturnValue(new Promise((r) => { answer = r }))
    const { el, saved } = mountForm()
    await type(q(el, 'webhook-url'), ' https://hooks.example.com/agentrq ')
    await type(q(el, 'webhook-description'), ' Releases ')
    q(el, 'webhook-events-all').querySelector('input').click()
    await settle()
    q(el, 'webhook-description').dispatchEvent(new KeyboardEvent('keydown', { key: 'Enter' }))
    await settle()
    expect(text(q(el, 'webhook-save'))).toBe('Checking endpoint…')
    expect(q(el, 'webhook-save').disabled).toBe(true)
    // A second Enter while it runs sends nothing more.
    q(el, 'webhook-url').dispatchEvent(new KeyboardEvent('keydown', { key: 'Enter' }))
    await settle()
    expect(api.createWebhook).toHaveBeenCalledTimes(1)
    expect(api.createWebhook).toHaveBeenCalledWith('ws1', { url: 'https://hooks.example.com/agentrq', description: 'Releases', events: ['*'] })
    answer({ webhook: { id: 'h1', secret: 'whsec_x' } })
    await settle()
    expect(saved).toHaveBeenCalledWith({ id: 'h1', secret: 'whsec_x' })
    expect(text(q(el, 'webhook-save'))).toBe('Add webhook')
  })

  it('shows a failed check under the URL until it is changed', async () => {
    api.createWebhook.mockRejectedValue(Object.assign(new Error('the endpoint did not verify: 500'), { status: 422 }))
    const { el, saved } = mountForm({ webhook: null })
    await type(q(el, 'webhook-url'), 'https://hooks.example.com/x')
    q(el, 'webhook-events-all').querySelector('input').click()
    await settle()
    await click(q(el, 'webhook-save'))
    await settle()
    expect(saved).not.toHaveBeenCalled()
    expect(el.textContent).toContain('the endpoint did not verify: 500')
    expect(q(el, 'webhook-throttled')).toBeNull()
    await type(q(el, 'webhook-url'), 'https://hooks.example.com/y')
    expect(el.textContent).not.toContain('did not verify')
  })

  it('says the rate limit apart from the URL', async () => {
    api.createWebhook.mockRejectedValue(Object.assign(new Error('too many'), { status: 429 }))
    const { el } = mountForm()
    await type(q(el, 'webhook-url'), 'https://hooks.example.com/x')
    q(el, 'webhook-events-all').querySelector('input').click()
    await settle()
    await click(q(el, 'webhook-save'))
    await settle()
    expect(text(q(el, 'webhook-throttled'))).toMatch(/Wait a minute/)
    expect(q(el, 'webhook-url').getAttribute('aria-invalid')).not.toBe('true')
  })

  it('edits a webhook, checking again only when one that is on moves', async () => {
    api.updateWebhook.mockResolvedValue({ webhook: { id: 'h1' } })
    const webhook = { id: 'h1', url: 'https://a.test/x', description: 'Old', events: ['task.created'], enabled: true }
    const { el, saved, cancel } = mountForm({ webhook })
    expect(text(el)).toContain('Edit webhook')
    expect(q(el, 'webhook-url').value).toBe('https://a.test/x')
    expect(q(el, 'webhook-event-task.created')).not.toBeNull()

    let answer
    api.updateWebhook.mockReturnValueOnce(new Promise((r) => { answer = r }))
    q(el, 'webhook-save').click()
    await settle()
    expect(text(q(el, 'webhook-save'))).toBe('Saving…')
    answer({ webhook: { id: 'h1' } })
    await settle()

    await type(q(el, 'webhook-url'), 'https://b.test/x')
    api.updateWebhook.mockReturnValueOnce(new Promise((r) => { answer = r }))
    q(el, 'webhook-save').click()
    await settle()
    expect(text(q(el, 'webhook-save'))).toBe('Checking endpoint…')
    answer({ webhook: { id: 'h1' } })
    await settle()
    expect(api.updateWebhook).toHaveBeenLastCalledWith('ws1', 'h1', { url: 'https://b.test/x', description: 'Old', events: ['task.created'] })
    expect(saved).toHaveBeenCalledTimes(2)
    expect(text(q(el, 'webhook-save'))).toBe('Save changes')

    await click(q(el, 'webhook-cancel'))
    await click(q(el, 'webhook-form-back'))
    expect(cancel).toHaveBeenCalledTimes(2)
  })

  it('never checks an edit to a webhook that is off', async () => {
    let answer
    api.updateWebhook.mockReturnValue(new Promise((r) => { answer = r }))
    const { el } = mountForm({ webhook: { id: 'h1', url: 'https://a.test/x', events: ['*'], enabled: false } })
    expect(q(el, 'webhook-description').value).toBe('')
    await type(q(el, 'webhook-url'), 'https://b.test/x')
    q(el, 'webhook-save').click()
    await settle()
    expect(text(q(el, 'webhook-save'))).toBe('Saving…')
    answer({ webhook: { id: 'h1' } })
    await settle()
  })
})
