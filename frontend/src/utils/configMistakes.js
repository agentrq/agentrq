// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * What the config page can tell is wrong before a save: a number that is
 * none, and an address that is none. Everything else the server says.
 */
import { toRaw } from 'vue'
import { configWords } from './adminConfigHelp'
import { isBlock, storedEntry } from './configEntries'

// The settings that are numbers, by the block they are in: one typed wrong is
// held as the text it is, so its value no longer tells.
const numbers = new WeakMap()

export const isNumber = (fields, key) => typeof fields[key] === 'number' || Boolean(numbers.get(toRaw(fields))?.has(key))

/**
 * Whether a number setting takes whole numbers alone, given its words. Those
 * described do, unless they say anyNumber: a server may cut a decimal short
 * and say nothing. Of one nobody described, only the server knows.
 */
export const isWhole = (words) => Boolean(words.help) && !words.anyNumber

/** What a number field holds once text is typed: the number, or the text while it is none. words are the setting's. */
export function typedNumber(fields, key, text, words) {
  const raw = toRaw(fields)
  if (!numbers.has(raw)) numbers.set(raw, new Set())
  numbers.get(raw).add(key)
  const typed = text.trim()
  if (typed === '' && words.empty) return 0
  const read = isWhole(words) ? /^\d+$/ : /^-?\d+(\.\d+)?$/
  // More digits than these a number does not hold as typed.
  return read.test(typed) && typed.replace(/\D/g, '').length <= 15 ? Number(typed) : text
}

/** An http or https address with a host, as the server takes one. */
function isAddress(text) {
  try {
    return /^https?:\/\/[^/]/i.test(text.trim()) && Boolean(new URL(text.trim()).host)
  } catch {
    return false
  }
}

function mistake(fields, key, was, path) {
  const value = fields[key]
  if (typeof value !== 'string') return ''
  const words = configWords(path.replace(/\.\d+(?=\.|$)/g, ''))
  if (isNumber(fields, key)) return isWhole(words) ? 'Type a whole number, in digits only.' : 'Type a number, such as 5, 0.5 or -1.'
  if (words.url && value !== '' && value !== was && !isAddress(value)) return 'Type an address that starts with https:// or http://.'
  return ''
}

/**
 * The mistakes in the block at path, in the order of its settings:
 * [{ holder, key, path, message }], holder being the object the setting is in.
 * An address left as it is stored is none.
 */
export function configMistakes(block, stored, path) {
  return Object.entries(block).flatMap(([key, value]) => {
    const at = `${path}.${key}`
    if (Array.isArray(value)) return value.flatMap((item, i) => (isBlock(item) ? configMistakes(item, storedEntry(stored?.[key], item), `${at}.${i}`) : []))
    if (isBlock(value)) return configMistakes(value, stored?.[key], at)
    const message = mistake(block, key, stored?.[key], at)
    return message ? [{ holder: block, key, path: at, message }] : []
  })
}
