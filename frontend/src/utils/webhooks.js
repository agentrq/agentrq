// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

import { withClock } from '../composables/useTimeFormat'

/** The Webhooks tab's icon, and its empty state's: three linked hooks. */
export const WEBHOOK_ICON =
  'M18 16.98h-5.99c-1.1 0-1.95.94-2.48 1.9A4 4 0 012 17c.01-.7.2-1.4.57-2M6 17l3.13-5.78c.53-.97.1-2.18-.5-3.1a4 4 0 116.89-4.06' +
  'M12 6l3.13 5.73C15.66 12.7 16.9 13 18 13a4 4 0 010 8'

/** Every event, now and later. */
export const ALL_EVENTS = '*'

/** A workspace holds up to this many webhooks; the server refuses one more. */
export const MAX_WEBHOOKS = 10

/** A page of the delivery log. */
export const DELIVERY_PAGE = 25

export const MAX_DESCRIPTION = 255
const MAX_URL = 2048

// Listed by the server, but sent only by the Test button and the endpoint
// check: a subscription to either is refused.
const UNSUBSCRIBABLE = new Set(['webhook.tested', 'webhook.verification'])

// The order the picker offers them in; a namespace the server adds later
// follows these.
const NAMESPACES = ['task', 'message', 'workspace', 'pano', 'skill', 'preset', 'session']

const namespaceOf = (type) => type.slice(0, type.indexOf('.'))
export const namespaceAll = (ns) => `${ns}.*`

/** The events a webhook may subscribe to, grouped by namespace in the picker's order. */
export function groupEventTypes(eventTypes) {
  const groups = new Map(NAMESPACES.map((ns) => [ns, []]))
  for (const e of eventTypes) {
    if (UNSUBSCRIBABLE.has(e.type)) continue
    const ns = namespaceOf(e.type)
    if (!groups.has(ns)) groups.set(ns, [])
    groups.get(ns).push(e)
  }
  return [...groups].filter(([, events]) => events.length).map(([namespace, events]) => ({ namespace, events }))
}

/** Whether a subscription takes `type`: by name, by its namespace, or as every event. */
export function covers(selected, type) {
  return selected.includes(ALL_EVENTS) || selected.includes(namespaceAll(namespaceOf(type))) || selected.includes(type)
}

/** Ticks or unticks every event. */
export function toggleAll(selected) {
  return selected.includes(ALL_EVENTS) ? [] : [ALL_EVENTS]
}

/**
 * Ticks or unticks a whole namespace. Ticked, it stands for each of its events,
 * ones added later too, so the ones picked by name are dropped.
 */
export function toggleNamespace(selected, ns) {
  const all = namespaceAll(ns)
  if (selected.includes(all)) return selected.filter((s) => s !== all)
  return [...selected.filter((s) => s.includes('*') || namespaceOf(s) !== ns), all]
}

export function toggleEvent(selected, type) {
  return selected.includes(type) ? selected.filter((s) => s !== type) : [...selected, type]
}

/** How many of a group's events a subscription takes. */
export function countCovered(selected, group) {
  return group.events.filter((e) => covers(selected, e.type)).length
}

/** A subscription in a few words, for the list. */
export function eventsSummary(events) {
  if (events.includes(ALL_EVENTS)) return 'All events'
  return events.length === 1 ? '1 event' : `${events.length} events`
}

/**
 * A URL host naming the server's own machine: localhost, a name under it, or
 * a loopback address (0.0.0.0 reaches it too). The server refuses these,
 * private networks allowed or not. `URL` gives an IPv6 host in brackets and
 * an IPv4 one in dotted form, however it was typed.
 */
export function isLoopbackHost(hostname) {
  const h = hostname.toLowerCase().replace(/\.$/, '')
  if (h === 'localhost' || h.endsWith('.localhost')) return true
  if (/^127\.\d+\.\d+\.\d+$/.test(h) || h === '0.0.0.0') return true
  // ::1, ::, and 127.0.0.0/8 mapped into IPv6, which URL writes in hex.
  return h === '[::1]' || h === '[::]' || /^\[::ffff:7f[0-9a-f]{2}:[0-9a-f]{1,4}\]$/.test(h)
}

/** What is wrong with the form, field by field; an empty object when nothing is. */
export function validateWebhook({ url, description, events }) {
  const errors = {}
  const u = url.trim()
  if (!u) errors.url = 'Enter the URL to send events to.'
  else if (u.length > MAX_URL) errors.url = `A URL is at most ${MAX_URL} characters.`
  else {
    let parsed = null
    try {
      parsed = new URL(u)
    } catch {
      // Left null: not a URL.
    }
    if (!parsed || !/^https?:$/.test(parsed.protocol)) errors.url = 'Enter a full URL, starting with https://.'
    else if (parsed.username || parsed.password) errors.url = 'Leave the user name and password out; check the signature instead.'
    else if (parsed.hash) errors.url = 'Leave the #fragment out: it is never sent.'
    else if (isLoopbackHost(parsed.hostname)) errors.url = 'localhost is the server\'s own machine, not your endpoint. Use a public URL, or a tunnel to your machine.'
  }
  if (description.trim().length > MAX_DESCRIPTION) errors.description = `At most ${MAX_DESCRIPTION} characters.`
  if (!events.length) errors.events = 'Pick at least one event.'
  return errors
}

/**
 * What to say when the server refuses a change. A 429 is the rate limit on
 * endpoint checks, which lifts within a minute.
 */
export function refusalMessage(err) {
  if (err.status === 429) return 'Too many endpoint checks just now. Wait a minute, then try again.'
  return err.message
}

/** A webhook's state: on, off by hand, or off because it kept failing. */
export function webhookState(w) {
  if (w.enabled) return w.failingSince ? 'failing' : 'on'
  return w.disabledReason === 'failing' ? 'disabled' : 'off'
}

export const STATE_LABELS = { on: 'On', failing: 'Failing', off: 'Off', disabled: 'Turned off: failing' }

// The dot beside a state, and its text.
export const STATE_STYLES = {
  on: { dot: 'bg-emerald-500', text: 'text-emerald-700 dark:text-emerald-400' },
  failing: { dot: 'bg-amber-500', text: 'text-amber-700 dark:text-amber-400' },
  off: { dot: 'bg-gray-300 dark:bg-zinc-600', text: 'text-gray-500 dark:text-zinc-400' },
  disabled: { dot: 'bg-red-500', text: 'text-red-600 dark:text-red-400' },
}

const PILLS = {
  succeeded: 'text-emerald-700 bg-emerald-50 dark:text-emerald-300 dark:bg-emerald-500/10',
  failed: 'text-red-700 bg-red-50 dark:text-red-300 dark:bg-red-500/10',
  pending: 'text-amber-700 bg-amber-50 dark:text-amber-300 dark:bg-amber-500/10',
}

/** A delivery status's pill. */
export function deliveryPill(status) {
  return PILLS[status] || 'text-gray-600 bg-gray-100 dark:text-zinc-300 dark:bg-zinc-800'
}

// A delivery's status: 0 until it is answered, -1 when no answer came (a
// network error or a timeout), otherwise the last attempt's HTTP status.
export const PENDING = 0
export const NO_ANSWER = -1

const ok = (status) => status >= 200 && status < 300

/** A delivery's state, from its status: pending, succeeded or failed. */
export function deliveryState(status) {
  if (status === PENDING) return 'pending'
  return ok(status) ? 'succeeded' : 'failed'
}

/** A delivery's status in a word or a number. */
export function statusText(status) {
  if (status === PENDING) return '—'
  return status === NO_ANSWER ? 'no answer' : String(status)
}

/** The colour of a status: 2xx fine, pending quiet, anything else not. */
export function responseTone(status) {
  if (status === PENDING) return 'text-gray-400 dark:text-zinc-500'
  return ok(status) ? 'text-emerald-700 dark:text-emerald-400' : 'text-red-600 dark:text-red-400'
}

/** A time on the account's clock: the date, then hours and minutes. */
export function when(iso) {
  return new Date(iso).toLocaleString(undefined, withClock({ month: 'short', day: 'numeric', hour: '2-digit', minute: '2-digit' }))
}

/**
 * What an endpoint runs to take AgentRQ's events: check the signature, and
 * answer the check with its challenge. Short on purpose, to read at a glance.
 */
export const SNIPPETS = [
  {
    id: 'standardwebhooks',
    label: 'standardwebhooks',
    code: `// npm install standardwebhooks
import express from 'express'
import { Webhook } from 'standardwebhooks'

const wh = new Webhook(process.env.AGENTRQ_WEBHOOK_SECRET) // whsec_…
const app = express()

app.post('/agentrq', express.raw({ type: 'application/json' }), (req, res) => {
  let event
  try {
    event = wh.verify(req.body, req.headers) // throws on a bad signature
  } catch {
    return res.sendStatus(401)
  }
  if (event.type === 'webhook.verification') {
    return res.json({ challenge: event.data.challenge })
  }
  console.log(event.type, event.data)
  res.sendStatus(204)
})`,
  },
  {
    id: 'hmac',
    label: 'node:crypto',
    code: `import crypto from 'node:crypto'

const key = Buffer.from(process.env.AGENTRQ_WEBHOOK_SECRET.split('_')[1], 'base64')

// body is the raw request body, as a string
function verify(body, headers) {
  const id = headers['webhook-id']
  const ts = headers['webhook-timestamp']
  if (Math.abs(Date.now() / 1000 - Number(ts)) > 300) return false
  const mac = crypto.createHmac('sha256', key).update(\`\${id}.\${ts}.\${body}\`).digest('base64')
  const want = Buffer.from(\`v1,\${mac}\`)
  // A rotation signs with both secrets for a day: any one may match.
  return headers['webhook-signature'].split(' ').some((sig) =>
    sig.length === want.length && crypto.timingSafeEqual(Buffer.from(sig), want))
}

// Then answer the endpoint check with its challenge:
// if (event.type === 'webhook.verification') reply { "challenge": event.data.challenge }`,
  },
]
