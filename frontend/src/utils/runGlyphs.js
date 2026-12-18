// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * The status marks of events, workflows and hooks: what a run made, or how
 * a request went. Each is drawn on a diamond, the shape of a step a signal
 * passes through, so it never reads as an issue's hexagon or a task's dot.
 * An outline waits, a small diamond inside runs, a solid diamond is settled:
 * with a check done, with a bar stuck. An outline with a × was turned down,
 * with clock hands is scheduled, and with a dash was let pass.
 *
 * A glyph is a list of parts, `[tag, attrs, children?]`, that `GlyphParts`
 * draws inside the component's `<svg>`. One master per size, 12, 14 and
 * 16px, each on its own grid, never a scaled copy; a mark inside a solid
 * diamond is cut out with a mask, so whatever is under the icon shows
 * through.
 */

import { h } from 'vue'

export const SIZES = [12, 14, 16]
const sizeOf = (s) => (SIZES.includes(s) ? s : 14)

// A diamond `d` from its centre to each point.
const diamond = (s, d) => {
  const c = s / 2
  return `M${c} ${c - d}L${c + d} ${c}L${c} ${c + d}L${c - d} ${c}Z`
}
const STROKE = { fill: 'none', stroke: 'currentColor', 'stroke-linecap': 'round', 'stroke-linejoin': 'round' }
const line = (d, width = 1) => ['path', { d, ...STROKE, 'stroke-width': width }]
// The frame: 1px, its points far enough in that their joins stay inside.
const frame = (s) => line(diamond(s, s / 2 - 1.25))
const solid = (s) => ['path', { d: diamond(s, s / 2 - 0.75) }]

// A solid diamond with `cut` taken out of it. `id` names the mask and must
// be unique on the page.
function knockout(id, s, cut) {
  return [
    ['mask', { id, maskUnits: 'userSpaceOnUse' }, [
      ['g', { fill: '#fff' }, [solid(s)]],
      ['g', { fill: 'none', stroke: '#000', 'stroke-linecap': 'round', 'stroke-linejoin': 'round' }, cut],
    ]],
    ['g', { mask: `url(#${id})`, fill: 'currentColor' }, [solid(s)]],
  ]
}

// The marks, per size.
const MARK = {
  12: { core: 1.75, bar: 'M4.25 6H7.75', check: 'M4.2 6.1L5.5 7.3L7.8 4.8', checkWidth: 1.25, cross: 'M4.9 4.9L7.1 7.1M7.1 4.9L4.9 7.1', crossWidth: 1, hands: 'M6 4.25V6H7.5' },
  14: { core: 2.25, bar: 'M5 7H9', check: 'M4.9 7.1L6.4 8.5L9.1 5.6', checkWidth: 1.5, cross: 'M5.6 5.6L8.4 8.4M8.4 5.6L5.6 8.4', crossWidth: 1.25, hands: 'M7 4.75V7H8.75' },
  16: { core: 2.75, bar: 'M5.75 8H10.25', check: 'M5.6 8.1L7.3 9.7L10.4 6.4', checkWidth: 1.5, cross: 'M6.4 6.4L9.6 9.6M9.6 6.4L6.4 9.6', crossWidth: 1.5, hands: 'M8 5.5V8H10' },
}

// The running core breathes (style.css), and holds still for anyone who
// asked for less motion.
export const BREATHE = 'motion-safe:animate-[run-breathe_2.4s_ease-in-out_infinite]'

const GLYPH = {
  waiting: (s) => [frame(s)],
  running: (s) => [frame(s), ['path', { d: diamond(s, MARK[s].core), fill: 'currentColor', class: BREATHE, 'data-test': 'status-run' }]],
  stuck: (s, id) => knockout(id, s, [['path', { d: MARK[s].bar, 'stroke-width': 2 }]]),
  done: (s, id) => knockout(id, s, [['path', { d: MARK[s].check, 'stroke-width': MARK[s].checkWidth }]]),
  refused: (s) => [frame(s), line(MARK[s].cross, MARK[s].crossWidth)],
  scheduled: (s) => [frame(s), line(MARK[s].hands)],
  skipped: (s) => [frame(s), line(MARK[s].bar)],
}

/** The marks there is a glyph for. */
export const GLYPHS = Object.keys(GLYPH)

/**
 * A mark's glyph at a size; an unknown one draws waiting.
 *
 * @param {string} name
 * @param {number} size 12, 14 or 16; anything else is 14
 * @param {string} id a page-unique id for the mask a solid glyph cuts with
 */
export const runGlyph = (name, size, id) => (GLYPH[name] || GLYPH.waiting)(sizeOf(size), id)

/** Draws a glyph's parts, as children of an `<svg>`. */
export const GlyphParts = (props) => props.parts.map(([tag, attrs, kids], i) => h(tag, { key: i, ...attrs }, kids ? GlyphParts({ parts: kids }) : undefined))
GlyphParts.props = { parts: { type: Array, required: true } }

/** A mask id usable in `url(#…)`, from Vue's `useId()`. */
export const maskId = (uid, what) => `${what}-${String(uid).replace(/[^\w-]/g, '-')}`
