// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

// Writes every candidate glyph of the Team Projects icon set as an SVG file,
// one per glyph and size, from the geometry below: `node generate.mjs`.
// The rules the numbers follow are in README.md. Design only: the app does
// not read these files.

import { mkdirSync, writeFileSync, rmSync } from 'node:fs';
import { dirname, join } from 'node:path';
import { fileURLToPath } from 'node:url';

const ROOT = dirname(fileURLToPath(import.meta.url));
// The running mark of "ongoing": it breathes, and stands still for anyone
// who asked for less motion.
const BREATHE = '<style>.run{animation:run 2.4s ease-in-out infinite}@keyframes run{50%{opacity:.45}}@media (prefers-reduced-motion:reduce){.run{animation:none}}</style>';

function svg(size, body, { title = '', box = size } = {}) {
  const t = title ? `<title>${title}</title>` : '';
  return `<svg xmlns="http://www.w3.org/2000/svg" width="${size}" height="${size}" viewBox="0 0 ${box} ${box}" fill="none">${t}${body}</svg>\n`;
}
// A solid shape with `cut` taken out of it, so the page shows through the
// mark whatever it is painted on: a row, a hovered row, a card, dark or light.
function knockout(shape, cut) {
  return `<mask id="k" maskUnits="userSpaceOnUse"><g fill="#fff" stroke="#fff">${shape}</g><g fill="#000" stroke="#000">${cut}</g></mask>`
    + `<g mask="url(#k)" fill="currentColor" stroke="currentColor">${shape}</g>`;
}
const line = (d, w = 1, extra = '') => `<path d="${d}" stroke="currentColor" stroke-width="${w}" stroke-linecap="round" stroke-linejoin="round"${extra}/>`;

// --- Frames -----------------------------------------------------------------
// Each frame for a size: its outline, a solid version of it, the open tray
// (the frame with its top taken off) and the seam of a closed lid.

// Direction A: the pointy-top hexagon of the AgentRQ mark. Its sides are
// vertical lines on half pixels, so they are crisp; its points sit 1px in.
const HEX = {
  12: { x1: 1.5, x2: 10.5, c: 6, top: 1, shoulder: 3.5 },
  14: { x1: 1.5, x2: 12.5, c: 7, top: 1, shoulder: 3.5 },
  16: { x1: 1.5, x2: 14.5, c: 8, top: 1, shoulder: 4.5 },
};
function hexFrame(s) {
  const { x1, x2, c, top, shoulder } = HEX[s];
  const low = s - shoulder;
  const bottom = s - top;
  return {
    outline: `M${c} ${top}L${x2} ${shoulder}V${low}L${c} ${bottom}L${x1} ${low}V${shoulder}Z`,
    tray: `M${x1} ${shoulder}V${low}L${c} ${bottom}L${x2} ${low}V${shoulder}`,
    lid: `M${x1} ${shoulder}H${x2}`,
    lidY: shoulder,
  };
}

// Direction B: a rounded tile, the shape of the app's cards.
const TILE = { 12: { a: 1.5, r: 2.5, lid: 4.5 }, 14: { a: 1.5, r: 3, lid: 4.5 }, 16: { a: 1.5, r: 3.5, lid: 5.5 } };
function tileFrame(s) {
  const { a, r, lid } = TILE[s];
  const b = s - a;
  return {
    outline: `M${a + r} ${a}H${b - r}A${r} ${r} 0 0 1 ${b} ${a + r}V${b - r}A${r} ${r} 0 0 1 ${b - r} ${b}H${a + r}A${r} ${r} 0 0 1 ${a} ${b - r}V${a + r}A${r} ${r} 0 0 1 ${a + r} ${a}Z`,
    tray: `M${a} ${lid}V${b - r}A${r} ${r} 0 0 0 ${a + r} ${b}H${b - r}A${r} ${r} 0 0 0 ${b} ${b - r}V${lid}`,
    lid: `M${a} ${lid}H${b}`,
    lidY: lid,
  };
}

// --- Marks inside a frame, per size ----------------------------------------
const MARK = {
  12: { play: [[4.75, 4.25], [4.75, 7.75], [7.75, 6]], bar: [4, 8], check: 'M3.9 6.2L5.4 7.7L8.1 4.6', cross: 'M4.4 4.4L7.6 7.6M7.6 4.4L4.4 7.6', handle: [5, 7, 6.5] },
  14: { play: [[5.5, 5], [5.5, 9], [9, 7]], bar: [4.5, 9.5], check: 'M4.5 7.3L6.3 9.1L9.5 5.4', cross: 'M5.1 5.1L8.9 8.9M8.9 5.1L5.1 8.9', handle: [5.5, 8.5, 7.5] },
  16: { play: [[6.5, 5.75], [6.5, 10.25], [10.5, 8]], bar: [5, 11], check: 'M5.2 8.3L7.2 10.3L10.8 6.2', cross: 'M5.9 5.9L10.1 10.1M10.1 5.9L5.9 10.1', handle: [6.5, 9.5, 8.5] },
};

function statusSet(frameOf) {
  return {
    backlog: (s) => line(frameOf(s).tray),
    notstarted: (s) => line(frameOf(s).outline),
    ongoing: (s) => {
      const p = MARK[s].play.map(([x, y]) => `${x} ${y}`).join('L');
      return BREATHE + line(frameOf(s).outline) + `<path class="run" d="M${p}Z" fill="currentColor" stroke="currentColor" stroke-width="1" stroke-linejoin="round"/>`;
    },
    blocked: (s) => {
      const c = s / 2;
      const [a, b] = MARK[s].bar;
      return knockout(`<path d="${frameOf(s).outline}" stroke-width="1" stroke-linejoin="round"/>`,
        `<path d="M${a} ${c}H${b}" stroke-width="2" stroke-linecap="round"/>`);
    },
    completed: (s) => knockout(`<path d="${frameOf(s).outline}" stroke-width="1" stroke-linejoin="round"/>`,
      `<path d="${MARK[s].check}" fill="none" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round"/>`),
    // At 12px a 1.5px cross fills its hexagon at 1x, so it is drawn at 1px there.
    rejected: (s) => line(frameOf(s).outline) + line(MARK[s].cross, s === 12 ? 1 : 1.5),
    archived: (s) => {
      const f = frameOf(s);
      const [a, b, y] = MARK[s].handle;
      // At 12px the handle blurs into the lid at 1x: the seam alone says it.
      return line(f.outline) + line(f.lid) + (s === 12 ? '' : line(`M${a} ${y}H${b}`));
    },
  };
}

// --- Priorities ----------------------------------------------------------------
// Direction A, "the pile": plates stacked into a pyramid, one per step, and
// at urgent the pile becomes a solid warning triangle. Plates are 2px bars
// on whole pixels.
const PILE = {
  12: { plates: [[1, 9, 10], [2.5, 5, 7], [4, 1, 4]], ground: 9.5, tri: [[6, 1.25], [11.25, 10.5], [0.75, 10.5]], stem: [5.25, 3.75, 3], dot: 8.75 },
  14: { plates: [[2, 10, 10], [3.5, 6, 7], [5, 2, 4]], ground: 10.5, tri: [[7, 1.5], [13, 12], [1, 12]], stem: [6, 4.75, 3.25], dot: 10 },
  16: { plates: [[2, 12, 12], [4, 7, 8], [6, 2, 4]], ground: 12.5, tri: [[8, 1.5], [15, 13.5], [1, 13.5]], stem: [7, 5.25, 4], dot: 11.5 },
};
const STEPS = { low: 1, medium: 2, high: 3 };
function urgentTriangle(s) {
  const { tri, stem, dot } = PILE[s];
  const [sx, sy, sh] = stem;
  return knockout(`<path d="M${tri.map((p) => p.join(' ')).join('L')}Z" stroke-width="1" stroke-linejoin="round"/>`,
    `<rect x="${sx}" y="${sy}" width="2" height="${sh}" rx="1" stroke="none"/><circle cx="${s / 2}" cy="${dot}" r="1" stroke="none"/>`);
}
const pileSet = {
  none: (s) => `<path d="M2 ${PILE[s].ground}H${s - 2}" stroke="currentColor" stroke-width="1" stroke-linecap="round"/>`,
  ...Object.fromEntries(Object.entries(STEPS).map(([name, k]) => [name, (s) => PILE[s].plates.slice(0, k)
    .map(([x, y, w]) => `<rect x="${x}" y="${y}" width="${w}" height="2" rx="1" fill="currentColor"/>`).join('')])),
  urgent: urgentTriangle,
};

// Direction B, "the pips": three dots climbing to the right, filled one per
// step, the rest left as small dots; urgent is the same warning triangle.
const PIPS = {
  12: { at: [[3, 9], [6, 6], [9, 3]], r: 1.5, rest: 0.85 },
  14: { at: [[3.5, 10.5], [7, 7], [10.5, 3.5]], r: 1.75, rest: 1 },
  16: { at: [[4, 12], [8, 8], [12, 4]], r: 2, rest: 1.1 },
};
const pip = (s, k) => PIPS[s].at.map(([x, y], i) => `<circle cx="${x}" cy="${y}" r="${i < k ? PIPS[s].r : PIPS[s].rest}" fill="currentColor"${i < k ? '' : ' opacity=".45"'}/>`).join('');
const pipSet = {
  none: (s) => pip(s, 0),
  ...Object.fromEntries(Object.entries(STEPS).map(([name, k]) => [name, (s) => pip(s, k)])),
  urgent: urgentTriangle,
};

// --- Project icons: 14px grid, 1px lines, drawn once and padded to 16 -------
const PROJECT = {
  stack: 'M7 1.5L12.5 4.25L7 7L1.5 4.25Z M1.5 7L7 9.75L12.5 7 M1.5 9.75L7 12.5L12.5 9.75',
  desktop: 'M3 2.5H11A1.5 1.5 0 0 1 12.5 4V8A1.5 1.5 0 0 1 11 9.5H3A1.5 1.5 0 0 1 1.5 8V4A1.5 1.5 0 0 1 3 2.5Z M7 9.5V12.5 M4.5 12.5H9.5',
  exchange: 'M2.5 4.5H11.5 M9 2L11.5 4.5L9 7 M11.5 9.5H2.5 M5 7L2.5 9.5L5 12',
  book: 'M7 3.5C5.75 2.75 4 2.5 1.5 2.5V11C4 11 5.75 11.25 7 12C8.25 11.25 10 11 12.5 11V2.5C10 2.5 8.25 2.75 7 3.5Z M7 3.5V12',
  sync: 'M2.5 6.5A4.5 4.5 0 0 1 10.75 4.25 M11.5 1.5V4.5H8.5 M11.5 7.5A4.5 4.5 0 0 1 3.25 9.75 M2.5 12.5V9.5H5.5',
  machine: 'M2.5 1.5H11.5A1 1 0 0 1 12.5 2.5V5.5A1 1 0 0 1 11.5 6.5H2.5A1 1 0 0 1 1.5 5.5V2.5A1 1 0 0 1 2.5 1.5Z M2.5 7.5H11.5A1 1 0 0 1 12.5 8.5V11.5A1 1 0 0 1 11.5 12.5H2.5A1 1 0 0 1 1.5 11.5V8.5A1 1 0 0 1 2.5 7.5Z M4 4H4.01 M4 10H4.01 M8.5 4H10.5 M8.5 10H10.5',
  bolt: 'M8 1.5L3 8H6.75L6 12.5L11 6H7.25Z',
  globe: 'M12.5 7A5.5 5.5 0 1 1 1.5 7A5.5 5.5 0 1 1 12.5 7Z M7 1.5C5.6 3 4.75 4.9 4.75 7S5.6 11 7 12.5C8.4 11 9.25 9.1 9.25 7S8.4 3 7 1.5Z M1.5 7H12.5',
  target: 'M12.5 7A5.5 5.5 0 1 1 1.5 7A5.5 5.5 0 1 1 12.5 7Z M9.5 7A2.5 2.5 0 1 1 4.5 7A2.5 2.5 0 1 1 9.5 7Z M7 7H7.01',
  flask: 'M5.5 1.5H8.5 M6 1.5V5.25L2.6 11.1A1 1 0 0 0 3.45 12.5H10.55A1 1 0 0 0 11.4 11.1L8 5.25V1.5 M3.9 9H10.1',
  bug: 'M10 8.5A3 3.5 0 0 1 4 8.5V7A3 3 0 0 1 10 7Z M5.25 4.5A1.75 1.75 0 0 1 8.75 4.5 M7 6V12 M4 7.5H1.5 M10 7.5H12.5 M4.25 10.5L2.25 12 M9.75 10.5L11.75 12 M4.5 4.25L2.75 2.5 M9.5 4.25L11.25 2.5',
  spark: 'M7 1.5C7.35 4.55 9.45 6.65 12.5 7C9.45 7.35 7.35 9.45 7 12.5C6.65 9.45 4.55 7.35 1.5 7C4.55 6.65 6.65 4.55 7 1.5Z',
  terminal: 'M3 2.5H11A1.5 1.5 0 0 1 12.5 4V10A1.5 1.5 0 0 1 11 11.5H3A1.5 1.5 0 0 1 1.5 10V4A1.5 1.5 0 0 1 3 2.5Z M4.5 5.5L6.5 7L4.5 8.5 M8 8.5H10',
  chat: 'M3 2.5H11A1.5 1.5 0 0 1 12.5 4V8.5A1.5 1.5 0 0 1 11 10H6.5L3.5 12.5V10H3A1.5 1.5 0 0 1 1.5 8.5V4A1.5 1.5 0 0 1 3 2.5Z',
};
const projectGlyph = (d) => `<path d="${d}" stroke="currentColor" stroke-width="1" stroke-linecap="round" stroke-linejoin="round"/>`;

// --- Small marks in rows -------------------------------------------------------
const MARKS = {
  // A parent and the child it branches into; the chip's "2/3" carries the count.
  subissue: {
    12: '<circle cx="3.5" cy="2.75" r="1.25" stroke="currentColor"/>' + line('M3.5 4V6.5A2 2 0 0 0 5.5 8.5H7.5') + '<circle cx="9" cy="8.5" r="1.5" fill="currentColor"/>',
    14: '<circle cx="4" cy="3" r="1.5" stroke="currentColor"/>' + line('M4 4.5V7.5A2.5 2.5 0 0 0 6.5 10H8.5') + '<circle cx="10.5" cy="10" r="1.75" fill="currentColor"/>',
  },
  // A pennant on its pole: where a date is.
  milestone: {
    12: line('M2.5 11V1.5') + line('M2.5 2H9.5L7.75 4.5L9.5 7H2.5', 1, ' fill="currentColor" fill-opacity=".18"'),
    14: line('M3 12.5V1.5') + line('M3 2H11L9 5L11 8H3', 1, ' fill="currentColor" fill-opacity=".18"'),
  },
  // A board card whose status follows its task.
  lock: {
    12: line('M3.25 5.5H8.75A1.25 1.25 0 0 1 10 6.75V9.75A1.25 1.25 0 0 1 8.75 11H3.25A1.25 1.25 0 0 1 2 9.75V6.75A1.25 1.25 0 0 1 3.25 5.5Z M4 5.5V4A2 2 0 0 1 8 4V5.5 M6 7.75V8.75'),
    14: line('M3.75 6.5H10.25A1.25 1.25 0 0 1 11.5 7.75V11.25A1.25 1.25 0 0 1 10.25 12.5H3.75A1.25 1.25 0 0 1 2.5 11.25V7.75A1.25 1.25 0 0 1 3.75 6.5Z M4.5 6.5V4.5A2.5 2.5 0 0 1 9.5 4.5V6.5 M7 9V10'),
  },
  // Nobody yet: an empty seat, not a dashed circle.
  unassigned: {
    16: line('M10.5 5.5A2.5 2.5 0 1 1 5.5 5.5A2.5 2.5 0 1 1 10.5 5.5Z M3.5 13.5C3.5 11.1 5.5 9.5 8 9.5S12.5 11.1 12.5 13.5'),
  },
  // An agent whose own icon is unknown: a small head with an antenna.
  agent: {
    14: line('M4.5 4.5H9.5A2 2 0 0 1 11.5 6.5V10A2 2 0 0 1 9.5 12H4.5A2 2 0 0 1 2.5 10V6.5A2 2 0 0 1 4.5 4.5Z M7 4.5V2.75') + '<circle cx="7" cy="2" r=".9" fill="currentColor"/><circle cx="5.5" cy="8.25" r=".9" fill="currentColor"/><circle cx="8.5" cy="8.25" r=".9" fill="currentColor"/>',
  },
};

// The Projects entry in the team's navigation: work laid out over time.
const NAV = {
  'projects-a': line('M3 1.5H8A1.5 1.5 0 0 1 8 4.5H3A1.5 1.5 0 0 1 3 1.5Z M7 6.5H13A1.5 1.5 0 0 1 13 9.5H7A1.5 1.5 0 0 1 7 6.5Z M5 11.5H9A1.5 1.5 0 0 1 9 14.5H5A1.5 1.5 0 0 1 5 11.5Z'),
  'projects-b': line('M3 1.5H8A1.5 1.5 0 0 1 8 4.5H3A1.5 1.5 0 0 1 3 1.5Z M7 6.5H13A1.5 1.5 0 0 1 13 9.5H7A1.5 1.5 0 0 1 7 6.5Z M5 11.5H9A1.5 1.5 0 0 1 9 14.5H5A1.5 1.5 0 0 1 5 11.5Z M11.5 11.5L13 13L11.5 14.5L10 13Z'),
};

// Empty states, 48px, a 1.5px line: an open box for "nothing here yet", the
// project timeline for "no projects".
const EMPTY = {
  'no-issues': line('M6 13.5V34.5L24 45L42 34.5V13.5', 1.5) + line('M6 13.5L24 3L42 13.5', 1.5, ' stroke-dasharray="2 4" opacity=".5"') + line('M17 24H31 M20 30H28', 1.5),
  'no-projects': line('M9 6H25A4.5 4.5 0 0 1 25 15H9A4.5 4.5 0 0 1 9 6Z M21 19.5H39A4.5 4.5 0 0 1 39 28.5H21A4.5 4.5 0 0 1 21 19.5Z M15 33H27A4.5 4.5 0 0 1 27 42H15A4.5 4.5 0 0 1 15 33Z', 1.5),
};

// --- Write ---------------------------------------------------------------------
const manifest = { directions: {}, project: {}, marks: {}, nav: {}, empty: {} };
function put(rel, content) {
  const file = join(ROOT, rel);
  mkdirSync(dirname(file), { recursive: true });
  writeFileSync(file, content);
  return rel;
}
const label = (s) => s.charAt(0).toUpperCase() + s.slice(1);

for (const d of ['a-hex', 'b-tile']) rmSync(join(ROOT, d), { recursive: true, force: true });
rmSync(join(ROOT, 'shared'), { recursive: true, force: true });

const DIRECTIONS = { 'a-hex': [statusSet(hexFrame), pileSet], 'b-tile': [statusSet(tileFrame), pipSet] };
for (const [dir, [statuses, priorities]] of Object.entries(DIRECTIONS)) {
  const entry = { status: {}, priority: {} };
  for (const [name, draw] of Object.entries(statuses)) {
    for (const s of [12, 14, 16]) entry.status[`${name}-${s}`] = put(`${dir}/status/${name}-${s}.svg`, svg(s, draw(s), { title: label(name) }));
  }
  for (const [name, draw] of Object.entries(priorities)) {
    for (const s of [12, 14, 16]) entry.priority[`${name}-${s}`] = put(`${dir}/priority/${name}-${s}.svg`, svg(s, draw(s), { title: `Priority: ${label(name)}` }));
  }
  manifest.directions[dir] = entry;
}
for (const [name, d] of Object.entries(PROJECT)) {
  manifest.project[`${name}-14`] = put(`shared/project/${name}-14.svg`, svg(14, projectGlyph(d)));
  manifest.project[`${name}-16`] = put(`shared/project/${name}-16.svg`, svg(16, `<g transform="translate(1 1)">${projectGlyph(d)}</g>`));
}
for (const [name, sizes] of Object.entries(MARKS)) {
  for (const [s, body] of Object.entries(sizes)) manifest.marks[`${name}-${s}`] = put(`shared/marks/${name}-${s}.svg`, svg(+s, body));
}
for (const [name, body] of Object.entries(NAV)) manifest.nav[name] = put(`shared/nav/${name}-16.svg`, svg(16, body));
for (const [name, body] of Object.entries(EMPTY)) manifest.empty[name] = put(`shared/empty/${name}-48.svg`, svg(48, body));

writeFileSync(join(ROOT, 'manifest.json'), `${JSON.stringify(manifest, null, 2)}\n`);
console.log(`wrote ${Object.values(manifest.directions).reduce((k, e) => k + Object.keys(e.status).length + Object.keys(e.priority).length, 0)
  + Object.keys(manifest.project).length + Object.keys(manifest.marks).length + Object.keys(manifest.nav).length + Object.keys(manifest.empty).length} files`);
