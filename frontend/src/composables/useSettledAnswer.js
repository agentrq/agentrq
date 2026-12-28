// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * A click counts only for the card the person was looking at: answered, it goes
 * and the next moves under the pointer, so a double click would answer both.
 * `v-settled="id"` goes on a card's row of answers; a null id holds nothing
 * back, as `data-not-an-answer` does for one button.
 */

/** How long a card stands before it takes an answer. Tests set it. */
export const settle = { ms: 500 }

const SAMPLE_MS = 100
// Sub-pixel rounding is not a move.
const TOLERANCE_PX = 4
// How soon a rebuilt card is back.
const REBUILD_MS = 1000

const rows = new Map()
// Cards just taken down, by id.
const gone = new Map()
let timer = null
// The card the running click sequence began on.
let began = null

// Where el is on the screen and in its scrolling ancestors' content, and the
// size of those: a box that grows moves the card with no scroll of the person's.
function placeOf(el) {
  const { left, top, right } = el.getBoundingClientRect()
  let x = 0
  let y = 0
  let height = 0
  let box = 0
  let width = 0
  let across = 0
  for (let p = el.parentElement; p; p = p.parentElement) {
    x += p.scrollLeft
    y += p.scrollTop
    height += p.scrollHeight
    box += p.clientHeight
    width += p.scrollWidth
    across += p.clientWidth
  }
  return { screen: [left, top, right], content: [left + x, top + y, right + x], size: [height, box, width, across] }
}

const differs = (a, b) => a.some((v, i) => Math.abs(v - b[i]) > TOLERANCE_PX)

function restart(row, at = placeOf(row.el)) {
  row.at = at
  row.since = performance.now()
}

function look(row) {
  const now = placeOf(row.el)
  if (!differs(now.screen, row.at.screen)) {
    row.at = { ...now, screen: row.at.screen }
  } else if (differs(now.content, row.at.content) || differs(now.size, row.at.size)) {
    restart(row, now)
  } else {
    // Scrolled, and nothing else.
    row.at = now
  }
}

/**
 * A scroll the app makes itself. To a click it looks like the person's own, so
 * the cards it moves are held anew here.
 */
export function scrollByApp(box, top) {
  const from = box.scrollTop
  box.scrollTop = top
  if (Math.abs(box.scrollTop - from) <= TOLERANCE_PX) return
  for (const row of rows.values()) if (box.contains(row.el)) restart(row)
}

// A first click anywhere ends the sequence before it; the row it lands on then
// takes it up.
function startSequence(e) {
  if (e.detail <= 1) began = null
}

const answers = (e) => rows.get(e.currentTarget).id != null && !e.target.closest('[data-not-an-answer]')

function onClick(e) {
  if (!answers(e)) return
  const row = rows.get(e.currentTarget)
  look(row)
  // detail counts the clicks of a sequence; a key press is 0.
  if (e.detail <= 1) began = { row, id: row.id }
  if (began?.row === row && began.id === row.id && performance.now() - row.since >= settle.ms) return
  e.preventDefault()
  e.stopImmediatePropagation()
}

// A held Enter clicks again and again, on whatever card is there by then.
function onKeydown(e) {
  if (e.repeat && e.key === 'Enter' && answers(e)) e.preventDefault()
}

export const vSettled = {
  mounted(el, { value }) {
    const row = { el, id: value }
    rows.set(el, row)
    restart(row)
    const before = gone.get(value)
    if (before && row.since - before.left < REBUILD_MS && !differs(row.at.screen, before.screen)) row.since = before.since
    gone.delete(value)
    el.addEventListener('click', onClick, true)
    el.addEventListener('keydown', onKeydown, true)
    if (timer) return
    window.addEventListener('click', startSequence, true)
    timer = setInterval(() => rows.forEach((r) => r.id != null && look(r)), SAMPLE_MS)
  },
  updated(el, { value }) {
    const row = rows.get(el)
    if (row.id === value) return look(row)
    row.id = value
    restart(row)
  },
  unmounted(el) {
    const { id, since, at } = rows.get(el)
    const left = performance.now()
    for (const [other, card] of gone) if (left - card.left >= REBUILD_MS) gone.delete(other)
    if (id != null) gone.set(id, { since, left, screen: at.screen })
    rows.delete(el)
    el.removeEventListener('click', onClick, true)
    el.removeEventListener('keydown', onKeydown, true)
    if (rows.size) return
    clearInterval(timer)
    timer = null
    window.removeEventListener('click', startSequence, true)
  },
}
