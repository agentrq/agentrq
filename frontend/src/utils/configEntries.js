// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * The entries of the config page's lists: what each was when first shown, and
 * what tells it from the others on screen, however its list changes.
 */
import { toRaw } from 'vue'
import { SECRET_MASK } from './secretFields'

const shown = new WeakMap()
const keys = new WeakMap()
let lastKey = 0

export const isBlock = (v) => v !== null && typeof v === 'object' && !Array.isArray(v)

export function entryKey(item, i) {
  if (!isBlock(item)) return `plain-${i}`
  const raw = toRaw(item)
  if (!keys.has(raw)) keys.set(raw, ++lastKey)
  return keys.get(raw)
}

/**
 * The stored block of item, one of a list stored as list: the one with its id
 * when first shown, so an id typed later never takes another entry's.
 */
export function storedEntry(list, item) {
  if (!isBlock(item)) return {}
  const raw = toRaw(item)
  if (!shown.has(raw)) {
    const stored = Array.isArray(list) && list.find((o) => o && item.id && o.id === item.id)
    shown.set(raw, { id: item.id, stored: stored || {} })
  }
  return shown.get(raw).stored
}

/**
 * Whether an entry's id is no longer the one it was shown with. The server
 * keeps secrets by that id, so the entry then has none until one is typed.
 */
export function isRenamed(item) {
  const was = isBlock(item) && shown.get(toRaw(item))
  return !!was && was.id !== item.id
}

/** A block as it is saved: under a renamed entry, no secret is sent as kept. */
export function asSent(value, renamed = false) {
  if (value === SECRET_MASK) return renamed ? '' : value
  if (Array.isArray(value)) return value.map((v) => asSent(v, renamed))
  if (!isBlock(value)) return value
  const none = renamed || isRenamed(value)
  return Object.fromEntries(Object.entries(value).map(([k, v]) => [k, asSent(v, none)]))
}

/**
 * Keeps each entry's place on screen when a saved block takes the place of the
 * draft it was saved from, so that an upload under way still reaches it.
 */
export function keepEntries(was, now) {
  if (Array.isArray(was)) {
    if (!Array.isArray(now) || now.length !== was.length) return
    was.forEach((item, i) => {
      if (isBlock(item) && isBlock(now[i]) && keys.has(toRaw(item))) keys.set(toRaw(now[i]), keys.get(toRaw(item)))
      keepEntries(item, now[i])
    })
  } else if (isBlock(was) && isBlock(now)) {
    for (const [k, v] of Object.entries(was)) keepEntries(v, now[k])
  }
}
