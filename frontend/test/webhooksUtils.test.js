// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/** The Webhooks tab's logic: the event picker, the form's checks and the labels. */

import { describe, it, expect } from 'vitest'
import {
  ALL_EVENTS,
  SNIPPETS,
  countCovered,
  covers,
  deliveryPill,
  deliveryState,
  eventsSummary,
  groupEventTypes,
  namespaceAll,
  refusalMessage,
  responseTone,
  statusText,
  toggleAll,
  toggleEvent,
  toggleNamespace,
  validateWebhook,
  webhookState,
  when,
} from '../src/utils/webhooks.js'

const t = (type) => ({ type, description: type })

describe('the event picker', () => {
  it('groups by namespace in its own order, a new namespace last, and leaves out the unsubscribable', () => {
    const groups = groupEventTypes([
      t('workspace.updated'),
      t('robot.waved'),
      t('task.created'),
      t('webhook.tested'),
      t('webhook.verification'),
      t('task.deleted'),
    ])
    expect(groups.map((g) => g.namespace)).toEqual(['task', 'workspace', 'robot'])
    expect(groups[0].events.map((e) => e.type)).toEqual(['task.created', 'task.deleted'])
  })

  it('covers a type by name, by namespace or as every event', () => {
    expect(covers(['task.created'], 'task.created')).toBe(true)
    expect(covers(['task.*'], 'task.deleted')).toBe(true)
    expect(covers([ALL_EVENTS], 'pano.updated')).toBe(true)
    expect(covers(['task.*', 'task.created'], 'pano.updated')).toBe(false)
  })

  it('ticks and unticks everything', () => {
    expect(toggleAll(['task.created'])).toEqual([ALL_EVENTS])
    expect(toggleAll([ALL_EVENTS])).toEqual([])
  })

  it('ticks a namespace in place of its events picked by name, and unticks it', () => {
    expect(namespaceAll('task')).toBe('task.*')
    expect(toggleNamespace(['task.created', 'pano.updated', ALL_EVENTS], 'task')).toEqual(['pano.updated', ALL_EVENTS, 'task.*'])
    expect(toggleNamespace(['task.*', 'pano.updated'], 'task')).toEqual(['pano.updated'])
  })

  it('ticks and unticks one event', () => {
    expect(toggleEvent(['task.created'], 'task.deleted')).toEqual(['task.created', 'task.deleted'])
    expect(toggleEvent(['task.created', 'task.deleted'], 'task.created')).toEqual(['task.deleted'])
  })

  it('counts how many of a group a subscription takes', () => {
    const group = { namespace: 'task', events: [t('task.created'), t('task.deleted')] }
    expect(countCovered(['task.created'], group)).toBe(1)
    expect(countCovered(['task.*'], group)).toBe(2)
  })

  it('sums a subscription up', () => {
    expect(eventsSummary([ALL_EVENTS])).toBe('All events')
    expect(eventsSummary(['task.*'])).toBe('1 event')
    expect(eventsSummary(['task.*', 'pano.updated'])).toBe('2 events')
  })
})

describe('the form', () => {
  const good = { url: 'https://hooks.example.com/agentrq', description: '', events: ['*'] }
  const urlError = (url) => validateWebhook({ ...good, url }).url

  it('takes a full http or https URL and some events', () => {
    expect(validateWebhook(good)).toEqual({})
    expect(validateWebhook({ ...good, url: '  http://example.com/x  ' })).toEqual({})
  })

  it('says what is wrong with the URL', () => {
    expect(urlError('  ')).toBe('Enter the URL to send events to.')
    expect(urlError(`https://x.test/${'a'.repeat(2048)}`)).toBe('A URL is at most 2048 characters.')
    expect(urlError('hooks.example.com')).toBe('Enter a full URL, starting with https://.')
    expect(urlError('ftp://example.com')).toBe('Enter a full URL, starting with https://.')
    expect(urlError('https://me:pw@example.com')).toMatch(/user name and password/)
    expect(urlError('https://example.com/#x')).toMatch(/#fragment/)
  })

  it('refuses localhost and loopback, however written', () => {
    for (const u of ['http://localhost:3000/in', 'https://LOCALHOST./in', 'https://app.localhost', 'http://127.0.0.1:8080', 'http://127.1',
      'http://0.0.0.0', 'http://[::1]:3000', 'http://[::]', 'http://[::ffff:127.0.0.1]', 'http://[::ffff:127.9.0.2]', 'http://[0:0:0:0:0:0:0:1]', 'http://2130706433']) {
      expect(urlError(u)).toMatch(/^localhost is the server's own machine/)
    }
    for (const u of ['https://localhost.example.com', 'https://mylocalhost.io', 'http://10.0.0.2/in', 'http://[fd00::1]']) {
      expect(urlError(u)).toBeUndefined()
    }
  })

  it('refuses a long description and no events', () => {
    expect(validateWebhook({ ...good, description: 'a'.repeat(256), events: [] })).toEqual({
      description: 'At most 255 characters.',
      events: 'Pick at least one event.',
    })
  })

  it('says a rate limit in its own words, and anything else in the server\'s', () => {
    expect(refusalMessage({ status: 429, message: 'too many' })).toMatch(/Wait a minute/)
    expect(refusalMessage({ status: 422, message: 'the endpoint did not verify' })).toBe('the endpoint did not verify')
  })
})

describe('the labels', () => {
  it('names a webhook\'s state', () => {
    expect(webhookState({ enabled: true })).toBe('on')
    expect(webhookState({ enabled: true, failingSince: '2026-12-09T00:00:00Z' })).toBe('failing')
    expect(webhookState({ enabled: false, disabledReason: 'failing' })).toBe('disabled')
    expect(webhookState({ enabled: false })).toBe('off')
  })

  it('colours a delivery and a response', () => {
    expect(deliveryPill('succeeded')).toMatch(/emerald/)
    expect(deliveryPill('unknown')).toMatch(/gray/)
    expect(responseTone(0)).toMatch(/gray/)
    expect(responseTone(204)).toMatch(/emerald/)
    expect(responseTone(500)).toMatch(/red/)
    expect(responseTone(-1)).toMatch(/red/)
    expect(responseTone(199)).toMatch(/red/)
  })

  it('reads a delivery\'s status: pending, an answer, or none', () => {
    expect([0, 200, 299, 302, 500, -1].map(deliveryState)).toEqual(['pending', 'succeeded', 'succeeded', 'failed', 'failed', 'failed'])
    expect([0, -1, 204].map(statusText)).toEqual(['—', 'no answer', '204'])
  })

  it('shows a time', () => {
    expect(when('2026-12-09T07:05:29Z')).toMatch(/\d/)
  })

  it('answers the endpoint check in every snippet', () => {
    for (const s of SNIPPETS) expect(s.code).toContain('webhook.verification')
  })
})
