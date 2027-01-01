// Copyright 2027 Contextual, Inc. https://agentrq.com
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
 * Adds to into what block has of set secrets, blank: '' for one, the same of a
 * group, and of a list's entries, together, as that list's one entry.
 */
function blankSecrets(into, block) {
  for (const [k, v] of Object.entries(block)) {
    if (v === SECRET_MASK) into[k] = ''
    else if (Array.isArray(v)) {
      const entry = v.filter(isBlock).reduce(blankSecrets, Array.isArray(into[k]) ? into[k][0] : {})
      if (Object.keys(entry).length) into[k] = [entry]
    } else if (isBlock(v)) {
      const group = blankSecrets(isBlock(into[k]) ? into[k] : {}, v)
      if (Object.keys(group).length) into[k] = group
    }
  }
  return into
}

/**
 * sent, with each secret of blanks that it has not, in the groups and list
 * entries it is sent with. A group left out is filled in by the server too, a
 * list left out is not.
 */
function under(blanks, sent) {
  const out = { ...sent }
  for (const [k, v] of Object.entries(blanks)) {
    if (Array.isArray(v)) {
      if (Array.isArray(out[k])) out[k] = out[k].map((item) => (isBlock(item) ? under(v[0], item) : item))
    } else if (isBlock(v)) {
      const group = under(v, isBlock(out[k]) ? out[k] : {})
      if (isBlock(out[k]) || (!Object.hasOwn(out, k) && Object.keys(group).length)) out[k] = group
    } else if (!Object.hasOwn(out, k)) out[k] = v
  }
  return out
}

/**
 * The stored block of item, one of a list stored as list: the one with its id
 * when first shown, so an id typed later never takes another entry's.
 */
export function storedEntry(list, item) {
  if (!isBlock(item)) return {}
  const raw = toRaw(item)
  if (!shown.has(raw)) {
    const all = Array.isArray(list) ? list.filter(isBlock) : []
    const stored = all.find((o) => item.id && o.id === item.id)
    // The secrets any entry of the list has set.
    const secrets = all.reduce(blankSecrets, {})
    shown.set(raw, { id: item.id, stored: stored || {}, secrets })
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
  const own = isRenamed(value)
  const sent = Object.fromEntries(Object.entries(value).map(([k, v]) => [k, asSent(v, renamed || own)]))
  if (!own) return sent
  // The server fills a secret left out from the entry that had the id before.
  return under(shown.get(toRaw(value)).secrets, sent)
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

/** The path of the object holder in the block at path now, wherever its list has moved it; '' once it is gone. */
export function pathOf(holder, block, path) {
  if (toRaw(holder) === toRaw(block)) return path
  for (const [key, value] of Object.entries(block)) {
    const found = value !== null && typeof value === 'object' && pathOf(holder, value, `${path}.${key}`)
    if (found) return found
  }
  return ''
}
