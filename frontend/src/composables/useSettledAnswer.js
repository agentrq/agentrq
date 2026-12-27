// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * The one rule for every answer button on a card: a click counts only for the
 * card the person was looking at. An answered card goes at once and the next
 * one moves under the pointer, so without this a double click answers both.
 *
 * `v-settled="id"` goes on a card's row of answers, `id` naming the card. A
 * click there is dropped, never queued, while the card is new or has just
 * moved, or when it is a later click of a sequence that began elsewhere. The
 * buttons look the same meanwhile. An `id` of null holds nothing back.
 *
 * A card's place is read in its scrolling ancestors' content, so the person's
 * own scrolling is no move. Where the app scrolls for them, call cardsMoved.
 */

/** How long a card stands before it takes an answer. Tests set it. */
export const settle = { ms: 500 }

const SAMPLE_MS = 100
// Sub-pixel rounding while scrolling is not a move.
const TOLERANCE_PX = 4

const rows = new Map()
let timer = null
// The card the running click sequence began on.
let began = null

function placeOf(el) {
  const rect = el.getBoundingClientRect()
  let x = 0
  let y = 0
  for (let p = el.parentElement; p; p = p.parentElement) {
    x += p.scrollLeft
    y += p.scrollTop
  }
  return [rect.left + x, rect.top + y, rect.right + x]
}

function restart(row) {
  row.at = placeOf(row.el)
  row.since = performance.now()
}

function look(row) {
  if (placeOf(row.el).some((v, i) => Math.abs(v - row.at[i]) > TOLERANCE_PX)) restart(row)
}

/** The app scrolled `container` itself: every card in it has moved. */
export function cardsMoved(container) {
  for (const row of rows.values()) if (container.contains(row.el)) restart(row)
}

// A first click anywhere ends the sequence before it; the row it lands on then
// takes it up.
function startSequence(e) {
  if (e.detail <= 1) began = null
}

function onClick(e) {
  const row = rows.get(e.currentTarget)
  if (row.id == null) return
  look(row)
  // detail counts the clicks of a sequence; a key press is 0.
  if (e.detail <= 1) began = { row, id: row.id }
  if (began?.row === row && began.id === row.id && performance.now() - row.since >= settle.ms) return
  e.preventDefault()
  e.stopImmediatePropagation()
}

// A held Enter clicks again and again, on whatever card is there by then.
function onKeydown(e) {
  if (e.repeat && e.key === 'Enter' && rows.get(e.currentTarget).id != null) e.preventDefault()
}

export const vSettled = {
  mounted(el, { value }) {
    const row = { el, id: value }
    rows.set(el, row)
    restart(row)
    el.addEventListener('click', onClick, true)
    el.addEventListener('keydown', onKeydown, true)
    if (timer) return
    window.addEventListener('click', startSequence, true)
    timer = setInterval(() => rows.forEach(look), SAMPLE_MS)
  },
  updated(el, { value }) {
    const row = rows.get(el)
    if (row.id === value) return look(row)
    row.id = value
    restart(row)
  },
  unmounted(el) {
    rows.delete(el)
    el.removeEventListener('click', onClick, true)
    el.removeEventListener('keydown', onKeydown, true)
    if (rows.size) return
    clearInterval(timer)
    timer = null
    window.removeEventListener('click', startSequence, true)
  },
}
