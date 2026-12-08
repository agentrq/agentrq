// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

import DOMPurify from 'dompurify'
import { marked } from 'marked'

/** The account's secrets: names as the server takes them, and how uses read. */

// The server's rule for a name, and its limits.
export const SECRET_NAME = /^[A-Z][A-Z0-9_]{0,63}$/
export const MAX_SECRET_VALUE = 4096
export const MAX_SECRETS = 100

/** A name as it is typed, made one the server takes: capitals, digits and _. */
export function toSecretName(typed) {
  return String(typed).toUpperCase().replace(/[\s.-]/g, '_').replace(/[^A-Z0-9_]/g, '').slice(0, 64)
}

/** Why a name cannot be saved, or "". */
export function nameError(name) {
  if (!name) return 'Give the secret a name.'
  if (!SECRET_NAME.test(name)) return 'Start with a letter; then letters, digits and _.'
  return ''
}

/** Why a value cannot be saved, or "". */
export function valueError(value) {
  if (!value) return 'Enter the value.'
  if (new TextEncoder().encode(value).length > MAX_SECRET_VALUE) return `At most ${MAX_SECRET_VALUE} bytes.`
  return ''
}

/** The names of what uses a secret, as a sentence: "A", "A and B", "A, B and C". */
export function usedBySentence(uses = []) {
  const names = uses.map((u) => u.name)
  if (names.length < 2) return names.join('')
  return `${names.slice(0, -1).join(', ')} and ${names[names.length - 1]}`
}

/** The token of a secret request's link, from the URL an agent's question carries. */
export function requestToken(url) {
  const m = /\/secrets\/request\/([^/?#]+)/.exec(String(url || ''))
  return m ? m[1] : ''
}

/**
 * An agent's question as HTML for the page a secret is typed on: sanitised,
 * and with no link or image, so nothing there leads to another site or loads
 * one. A link keeps its text.
 */
export function requestMessageHtml(text) {
  return DOMPurify.sanitize(marked.parse(text || '', { breaks: true }), { FORBID_TAGS: ['a', 'img'] })
}
