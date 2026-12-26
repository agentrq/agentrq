// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * What the hook pages share: turning a hook's inputs into form fields and
 * back, and the URL with its token, which the server gives only once.
 */

import { onForgetPerson } from './personState'

// The URL with its token, from the create or rotate that made it, kept for
// the registration page that follows. Taking it forgets it: a reload shows
// the URL without the token, as the server does.
const tokenUrls = new Map()
onForgetPerson(() => tokenUrls.clear())

export function rememberTokenUrl(id, url) {
  if (id && url) tokenUrls.set(id, url)
}

export function takeTokenUrl(id) {
  const url = tokenUrls.get(id) || ''
  tokenUrls.delete(id)
  return url
}

// A form field's text for an input's stored value: a list as comma-separated.
export function inputText(input, value) {
  if (value === undefined || value === null) return input.type === 'boolean' ? false : ''
  if (input.type === 'array') return value.join(', ')
  if (input.type === 'boolean') return !!value
  return String(value)
}

// The value to send for a field's text, or undefined to leave it out.
export function inputValue(input, text) {
  if (input.type === 'boolean') return !!text
  const s = String(text ?? '').trim()
  if (!s) return undefined
  if (input.type === 'array') {
    const items = s.split(',').map((t) => t.trim()).filter(Boolean)
    return input.items === 'number' ? items.map(Number) : items
  }
  if (input.type === 'number') return Number(s)
  return s
}

// Whether a value from inputValue holds text that was not a number: JSON
// would send it as null, which the server takes for a field left out.
export function notANumber(value) {
  return [].concat(value).some((n) => typeof n === 'number' && !Number.isFinite(n))
}

// 32 random hex characters. Not crypto.randomUUID, which a page served over
// plain HTTP does not have.
export function randomHex() {
  const bytes = crypto.getRandomValues(new Uint8Array(16))
  return [...bytes].map((b) => b.toString(16).padStart(2, '0')).join('')
}

// A random secret for a provider's webhook secret.
export const generateSecret = randomHex

export function plural(n, noun) {
  return `${n} ${noun}${n === 1 ? '' : 's'}`
}
