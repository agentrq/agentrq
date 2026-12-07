// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * Team Projects' own icon set, built on the AgentRQ hexagon (Pano
 * 0nDqRZ2XUrd). A glyph is a list of parts, `[tag, attrs, children?]`, that
 * `GlyphParts` draws inside the component's `<svg>`.
 *
 * Statuses and priorities have one master per size, 12, 14 and 16px, each
 * drawn on its own pixel grid, never a scaled copy: lines are 1px on half
 * pixels, flat marks 2px on whole ones. A mark inside a solid shape is cut
 * out with a mask, so whatever is under the icon shows through it.
 */

import { h } from 'vue';

export const SIZES = [12, 14, 16];
const sizeOf = (s) => (SIZES.includes(s) ? s : 14);

const LINE = { stroke: 'currentColor', 'stroke-linecap': 'round', 'stroke-linejoin': 'round' };
const line = (d, width = 1, extra = {}) => ['path', { d, ...LINE, 'stroke-width': width, ...extra }];

// A solid `shape` with `cut` taken out of it. `id` names the mask and must be
// unique on the page.
function knockout(id, shape, cut) {
  return [
    ['mask', { id, maskUnits: 'userSpaceOnUse' }, [
      ['g', { fill: '#fff', stroke: '#fff' }, [shape]],
      ['g', { fill: '#000', stroke: '#000' }, cut],
    ]],
    ['g', { mask: `url(#${id})`, fill: 'currentColor', stroke: 'currentColor' }, [shape]],
  ];
}

// ---------------------------------------------------------------------------
// The frame: the hexagon of the AgentRQ mark, pointy side up. Its sides are
// vertical lines on half pixels, so they stay crisp; its points sit 1px in.

const HEX = {
  12: { x1: 1.5, x2: 10.5, c: 6, shoulder: 3.5 },
  14: { x1: 1.5, x2: 12.5, c: 7, shoulder: 3.5 },
  16: { x1: 1.5, x2: 14.5, c: 8, shoulder: 4.5 },
};

function hexFrame(s) {
  const { x1, x2, c, shoulder } = HEX[s];
  const low = s - shoulder;
  const bottom = s - 1;
  return {
    outline: `M${c} 1L${x2} ${shoulder}V${low}L${c} ${bottom}L${x1} ${low}V${shoulder}Z`,
    // The frame with its top off: an open box.
    tray: `M${x1} ${shoulder}V${low}L${c} ${bottom}L${x2} ${low}V${shoulder}`,
    // The seam of a closed lid.
    lid: `M${x1} ${shoulder}H${x2}`,
  };
}

// The marks inside a frame, per size.
const MARK = {
  12: { play: 'M4.75 4.25L4.75 7.75L7.75 6Z', bar: [4, 8], check: 'M3.9 6.2L5.4 7.7L8.1 4.6', cross: 'M4.4 4.4L7.6 7.6M7.6 4.4L4.4 7.6' },
  14: { play: 'M5.5 5L5.5 9L9 7Z', bar: [4.5, 9.5], check: 'M4.5 7.3L6.3 9.1L9.5 5.4', cross: 'M5.1 5.1L8.9 8.9M8.9 5.1L5.1 8.9', handle: 'M5.5 7.5H8.5' },
  16: { play: 'M6.5 5.75L6.5 10.25L10.5 8Z', bar: [5, 11], check: 'M5.2 8.3L7.2 10.3L10.8 6.2', cross: 'M5.9 5.9L10.1 10.1M10.1 5.9L5.9 10.1', handle: 'M6.5 8.5H9.5' },
};

// Ongoing's ▶ breathes, a quieter form of the pulse on a task's ongoing dot,
// and stands still for anyone who asked for less motion.
export const BREATHE = 'motion-safe:animate-[hex-breathe_2.4s_ease-in-out_infinite]';

const solid = (d) => ['path', { d, 'stroke-width': 1, 'stroke-linejoin': 'round' }];

const STATUS = {
  backlog: (s) => [line(hexFrame(s).tray)],
  notstarted: (s) => [line(hexFrame(s).outline)],
  ongoing: (s) => [
    line(hexFrame(s).outline),
    ['path', { d: MARK[s].play, fill: 'currentColor', stroke: 'currentColor', 'stroke-width': 1, 'stroke-linejoin': 'round', class: BREATHE, 'data-test': 'status-run' }],
  ],
  blocked: (s, id) => {
    const [a, b] = MARK[s].bar;
    return knockout(id, solid(hexFrame(s).outline), [['path', { d: `M${a} ${s / 2}H${b}`, 'stroke-width': 2, 'stroke-linecap': 'round' }]]);
  },
  completed: (s, id) => knockout(id, solid(hexFrame(s).outline),
    [['path', { d: MARK[s].check, fill: 'none', 'stroke-width': 1.5, 'stroke-linecap': 'round', 'stroke-linejoin': 'round' }]]),
  // At 12px a 1.5px cross fills its hexagon at 1x, so it is 1px there.
  rejected: (s) => [line(hexFrame(s).outline), line(MARK[s].cross, s === 12 ? 1 : 1.5)],
  // At 12px the handle blurs into the lid at 1x: the seam alone says it.
  archived: (s) => [line(hexFrame(s).outline), line(hexFrame(s).lid), ...(MARK[s].handle ? [line(MARK[s].handle)] : [])],
};

/**
 * A status's glyph at a size; an unknown status draws not started.
 *
 * @param {string} status
 * @param {number} size 12, 14 or 16; anything else is 14
 * @param {string} id a page-unique id for the mask a solid glyph cuts with
 */
export const statusGlyph = (status, size, id) => (STATUS[status] || STATUS.notstarted)(sizeOf(size), id);

// ---------------------------------------------------------------------------
// The blocked mark: the frame holding a pause, an issue waiting on another
// that is still open. Unlike the blocked status (a solid frame with a bar),
// it is drawn in line, so the two read apart beside each other. Its bars
// are 2px on whole pixels, 2px apart, centred on the frame.

const PAUSE = {
  12: { x: [3, 7], y: 4, height: 4 },
  14: { x: [4, 8], y: 5, height: 4 },
  16: { x: [5, 9], y: 5, height: 6 },
};

/**
 * The blocked mark's master at a size.
 *
 * @param {number} size 12, 14 or 16; anything else is 14
 */
export function blockedGlyph(size) {
  const s = sizeOf(size);
  const { x, y, height } = PAUSE[s];
  return [
    line(hexFrame(s).outline),
    ...x.map((bx) => ['rect', { x: bx, y, width: 2, height, rx: 0.5, fill: 'currentColor', 'data-test': 'blocked-bar' }]),
  ];
}

// ---------------------------------------------------------------------------
// Priorities: plates piled into a pyramid, one per step, 2px on whole pixels,
// and at urgent the pile turns into a solid warning triangle.

// The triangle's base, with its 1px edge, ends on the plates' ground; the
// "!" is a stem and a dot on whole pixels, 1px apart and 1px above the base.
const PILE = {
  12: { plates: [[1, 9, 10], [2.5, 5, 7], [4, 1, 4]], ground: 9.5, tri: 'M6 1.25L11.25 10.5L0.75 10.5Z', stem: [5, 4, 3], dot: 9 },
  14: { plates: [[2, 10, 10], [3.5, 6, 7], [5, 2, 4]], ground: 10.5, tri: 'M7 1.5L13 11.5L1 11.5Z', stem: [6, 4, 4], dot: 10 },
  16: { plates: [[2, 12, 12], [4, 7, 8], [6, 2, 4]], ground: 12.5, tri: 'M8 1.5L15 13.5L1 13.5Z', stem: [7, 5, 5], dot: 12 },
};
const STEPS = { low: 1, medium: 2, high: 3 };

/**
 * A priority's glyph at a size: urgent, high, medium, low, or none for
 * anything else.
 *
 * @param {string} priority
 * @param {number} size 12, 14 or 16; anything else is 14
 * @param {string} id a page-unique id for urgent's mask
 */
export function priorityGlyph(priority, size, id) {
  const s = sizeOf(size);
  const { plates, ground, tri, stem, dot } = PILE[s];
  if (priority === 'urgent') {
    const [x, y, height] = stem;
    return knockout(id, solid(tri), [
      ['rect', { x, y, width: 2, height, rx: 1, stroke: 'none' }],
      ['circle', { cx: s / 2, cy: dot, r: 1, stroke: 'none' }],
    ]);
  }
  const k = STEPS[priority];
  if (!k) return [['path', { d: `M2 ${ground}H${s - 2}`, stroke: 'currentColor', 'stroke-width': 1, 'stroke-linecap': 'round', 'data-test': 'priority-ground' }]];
  return plates.slice(0, k).map(([x, y, width]) => ['rect', { x, y, width, height: 2, rx: 1, fill: 'currentColor', 'data-test': 'priority-plate' }]);
}

// ---------------------------------------------------------------------------
// Marks in rows, the Projects nav entry and the empty states, each at the
// sizes it is drawn at: { [name]: { [size]: parts } }.

const pennant = (pole, flag) => (full) => [line(pole), line(flag, 1, { fill: 'currentColor', 'fill-opacity': full ? 1 : 0.18, 'data-test': 'milestone-flag' })];
export const TIMELINE = 'M3 1.5H8A1.5 1.5 0 0 1 8 4.5H3A1.5 1.5 0 0 1 3 1.5Z M7 6.5H13A1.5 1.5 0 0 1 13 9.5H7A1.5 1.5 0 0 1 7 6.5Z M5 11.5H9A1.5 1.5 0 0 1 9 14.5H5A1.5 1.5 0 0 1 5 11.5Z';

const MARKS = {
  // A parent and the child it branches into; the chip's "2/3" carries the count.
  subissue: {
    12: () => [['circle', { cx: 3.5, cy: 2.75, r: 1.25, stroke: 'currentColor' }], line('M3.5 4V6.5A2 2 0 0 0 5.5 8.5H7.5'), ['circle', { cx: 9, cy: 8.5, r: 1.5, fill: 'currentColor' }]],
    14: () => [['circle', { cx: 4, cy: 3, r: 1.5, stroke: 'currentColor' }], line('M4 4.5V7.5A2.5 2.5 0 0 0 6.5 10H8.5'), ['circle', { cx: 10.5, cy: 10, r: 1.75, fill: 'currentColor' }]],
  },
  // A pennant on its pole: a date the work reaches. Full once reached.
  milestone: {
    12: pennant('M2.5 11V1.5', 'M2.5 2H9.5L7.75 4.5L9.5 7H2.5'),
    14: pennant('M3 12.5V1.5', 'M3 2H11L9 5L11 8H3'),
  },
  lock: {
    12: () => [line('M3.25 5.5H8.75A1.25 1.25 0 0 1 10 6.75V9.75A1.25 1.25 0 0 1 8.75 11H3.25A1.25 1.25 0 0 1 2 9.75V6.75A1.25 1.25 0 0 1 3.25 5.5Z M4 5.5V4A2 2 0 0 1 8 4V5.5 M6 7.75V8.75')],
    14: () => [line('M3.75 6.5H10.25A1.25 1.25 0 0 1 11.5 7.75V11.25A1.25 1.25 0 0 1 10.25 12.5H3.75A1.25 1.25 0 0 1 2.5 11.25V7.75A1.25 1.25 0 0 1 3.75 6.5Z M4.5 6.5V4.5A2.5 2.5 0 0 1 9.5 4.5V6.5 M7 9V10')],
  },
  // Nobody yet: an empty seat.
  unassigned: {
    16: () => [line('M10.5 5.5A2.5 2.5 0 1 1 5.5 5.5A2.5 2.5 0 1 1 10.5 5.5Z M3.5 13.5C3.5 11.1 5.5 9.5 8 9.5S12.5 11.1 12.5 13.5')],
  },
  // An agent whose own icon is unknown: a small head with an antenna.
  agent: {
    14: () => [
      line('M4.5 4.5H9.5A2 2 0 0 1 11.5 6.5V10A2 2 0 0 1 9.5 12H4.5A2 2 0 0 1 2.5 10V6.5A2 2 0 0 1 4.5 4.5Z M7 4.5V2.75'),
      ['circle', { cx: 7, cy: 2, r: 0.9, fill: 'currentColor' }],
      ['circle', { cx: 5.5, cy: 8.25, r: 0.9, fill: 'currentColor' }],
      ['circle', { cx: 8.5, cy: 8.25, r: 0.9, fill: 'currentColor' }],
    ],
  },
  // The team's Projects: work laid out over time.
  projects: { 16: () => [line(TIMELINE)] },
  // Empty states, 48px with a 1.5px line: the open box for "nothing here
  // yet", the timeline for "no projects".
  'no-issues': {
    48: () => [
      line('M6 13.5V34.5L24 45L42 34.5V13.5', 1.5),
      line('M6 13.5L24 3L42 13.5', 1.5, { 'stroke-dasharray': '2 4', opacity: 0.5 }),
      line('M17 24H31 M20 30H28', 1.5),
    ],
  },
  'no-projects': {
    48: () => [line('M9 6H25A4.5 4.5 0 0 1 25 15H9A4.5 4.5 0 0 1 9 6Z M21 19.5H39A4.5 4.5 0 0 1 39 28.5H21A4.5 4.5 0 0 1 21 19.5Z M15 33H27A4.5 4.5 0 0 1 27 42H15A4.5 4.5 0 0 1 15 33Z', 1.5)],
  },
};

export const MARK_NAMES = Object.keys(MARKS);

/**
 * A mark's master: the one drawn for `size`, else its smallest. `full` fills
 * a reached milestone's pennant.
 *
 * @returns {{ size: number, parts: Array }}
 */
export function markGlyph(name, size, { full = false } = {}) {
  const sizes = MARKS[name] || MARKS.subissue;
  const master = sizes[size] ? Number(size) : Number(Object.keys(sizes)[0]);
  return { size: master, parts: sizes[master](full) };
}

// ---------------------------------------------------------------------------

/** Draws a glyph's parts, as children of an `<svg>`. */
export const GlyphParts = (props) => props.parts.map(([tag, attrs, kids], i) => h(tag, { key: i, ...attrs }, kids ? GlyphParts({ parts: kids }) : undefined));
GlyphParts.props = { parts: { type: Array, required: true } };

/** A mask id usable in `url(#…)`, from Vue's `useId()`. */
export const maskId = (uid, what) => `${what}-${String(uid).replace(/[^\w-]/g, '-')}`;
