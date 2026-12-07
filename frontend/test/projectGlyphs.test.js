// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

// Team Projects' own icon set, built on the AgentRQ hexagon: every glyph at
// every size it has a master for, and the marks in rows, nav and empty pages.

import { describe, it, expect, afterEach } from 'vitest';
import { createApp, h } from 'vue';
import ProjectMark from '../src/components/projects/ProjectMark.vue';
import {
  BREATHE, GlyphParts, MARK_NAMES, SIZES, TIMELINE, markGlyph, maskId, priorityGlyph, statusGlyph,
} from '../src/utils/projectGlyphs';
import { PROJECT_ICONS, PROJECT_STATUSES, PRIORITIES, projectIconKey, projectIconOf } from '../src/utils/projects';

const mounted = [];
function mount(render) {
  const el = document.createElement('div');
  document.body.appendChild(el);
  const app = createApp({ render });
  app.mount(el);
  mounted.push(app);
  return { el, $: (s) => el.querySelector(s), $$: (s) => [...el.querySelectorAll(s)] };
}
afterEach(() => {
  while (mounted.length) mounted.pop().unmount();
  document.body.innerHTML = '';
});

// Every path, rect and circle attribute of a glyph, flattened.
const flat = (parts) => parts.flatMap(([tag, attrs, kids]) => [[tag, attrs], ...(kids ? flat(kids) : [])]);
const numbers = (d) => d.match(/-?\d+(\.\d+)?/g).map(Number);

describe('statusGlyph', () => {
  const statuses = PROJECT_STATUSES.map((s) => s.value);

  it.each(SIZES)('draws every status at %ipx, each its own shape, inside the box', (size) => {
    const drawn = statuses.map((s) => JSON.stringify(statusGlyph(s, size, 'k')));
    expect(new Set(drawn).size).toBe(statuses.length);
    for (const s of statuses) {
      for (const [, attrs] of flat(statusGlyph(s, size, 'k'))) {
        if (attrs.d) for (const n of numbers(attrs.d)) expect(n).toBeLessThanOrEqual(size);
      }
    }
  });

  it.each(SIZES)('puts the hexagon\'s vertical sides on half pixels at %ipx, so they stay crisp', (size) => {
    const [[, { d }]] = statusGlyph('notstarted', size);
    const xs = [...d.matchAll(/L([\d.]+) [\d.]+V/g)].map((m) => Number(m[1]));
    expect(xs).toHaveLength(2);
    for (const x of xs) expect(x % 1).toBe(0.5);
    expect(d).toMatch(new RegExp(`^M${size / 2} 1L`));
  });

  it('draws different masters per size, not one scaled', () => {
    const shapes = SIZES.map((s) => JSON.stringify(statusGlyph('completed', s, 'k')));
    expect(new Set(shapes).size).toBe(3);
  });

  it('is solid with a mask only for blocked and completed, cutting the mark with the given id', () => {
    for (const s of statuses) {
      const parts = statusGlyph(s, 14, 'm1');
      const solid = ['blocked', 'completed'].includes(s);
      expect(parts[0][0] === 'mask').toBe(solid);
      if (solid) {
        expect(parts[0][1].id).toBe('m1');
        expect(parts[1][1].mask).toBe('url(#m1)');
        expect(parts[1][1].fill).toBe('currentColor');
      }
    }
  });

  it('draws the 12px cross at 1px and the larger ones at 1.5px', () => {
    expect(statusGlyph('rejected', 12)[1][1]['stroke-width']).toBe(1);
    expect(statusGlyph('rejected', 14)[1][1]['stroke-width']).toBe(1.5);
    expect(statusGlyph('rejected', 16)[1][1]['stroke-width']).toBe(1.5);
  });

  it('closes archived with a lid, and a handle where there is room for one', () => {
    expect(statusGlyph('archived', 12)).toHaveLength(2);
    expect(statusGlyph('archived', 14)).toHaveLength(3);
    expect(statusGlyph('archived', 16)).toHaveLength(3);
  });

  it('lets only ongoing\'s ▶ move, and only where motion is welcome', () => {
    expect(BREATHE.startsWith('motion-safe:')).toBe(true);
    for (const size of SIZES) {
      const run = flat(statusGlyph('ongoing', size)).filter(([, a]) => a.class);
      expect(run).toHaveLength(1);
      expect(run[0][1].class).toBe(BREATHE);
    }
    for (const s of statuses.filter((x) => x !== 'ongoing')) {
      expect(JSON.stringify(statusGlyph(s, 14, 'k'))).not.toContain('animate');
    }
  });

  it('draws an unknown status as not started, and an unknown size at 14', () => {
    expect(statusGlyph('paused', 14)).toEqual(statusGlyph('notstarted', 14));
    expect(statusGlyph('notstarted', 13)).toEqual(statusGlyph('notstarted', 14));
    expect(statusGlyph('notstarted')).toEqual(statusGlyph('notstarted', 14));
  });
});

describe('priorityGlyph', () => {
  const priorities = PRIORITIES.map((p) => p.value);

  it.each(SIZES)('draws every priority at %ipx, each its own shape', (size) => {
    const drawn = priorities.map((p) => JSON.stringify(priorityGlyph(p, size, 'k')));
    expect(new Set(drawn).size).toBe(priorities.length);
  });

  it.each(SIZES)('lays the plates 2px tall on whole pixels at %ipx, widest at the bottom', (size) => {
    const plates = priorityGlyph('high', size);
    expect(plates).toHaveLength(3);
    for (const [tag, { x, y, height }] of plates) {
      expect(tag).toBe('rect');
      expect(height).toBe(2);
      expect(Number.isInteger(y)).toBe(true);
      expect(x).toBeGreaterThanOrEqual(0);
    }
    const widths = plates.map(([, a]) => a.width);
    expect([...widths].sort((a, b) => b - a)).toEqual(widths);
    expect(priorityGlyph('medium', size)).toEqual(plates.slice(0, 2));
    expect(priorityGlyph('low', size)).toEqual(plates.slice(0, 1));
  });

  it.each(SIZES)('cuts "!" out of urgent\'s triangle on its centre line at %ipx', (size) => {
    const [mask, shape] = priorityGlyph('urgent', size, 'u');
    expect(mask[1].id).toBe('u');
    expect(shape[1].mask).toBe('url(#u)');
    const [[, stem], [, dot]] = mask[2][1][2];
    expect(stem.x + stem.width / 2).toBe(size / 2);
    expect(dot.cx).toBe(size / 2);
  });

  it.each(SIZES)('keeps urgent\'s "!" and base on whole pixels at %ipx, the base on the plates\' ground', (size) => {
    const [mask, shape] = priorityGlyph('urgent', size, 'u');
    const [[, stem], [, dot]] = mask[2][1][2];
    expect([stem.y, stem.height, dot.cy - dot.r, dot.cy + dot.r].every(Number.isInteger)).toBe(true);
    // 1px of the triangle between the stem and the dot, and under the dot.
    expect(dot.cy - dot.r).toBe(stem.y + stem.height + 1);
    const base = Number(shape[2][0][1].d.match(/L[\d.]+ ([\d.]+)Z$/)[1]) + 0.5;
    expect(dot.cy + dot.r + 1).toBe(base);
    const [, bottom] = priorityGlyph('low', size)[0];
    expect(base).toBe(bottom.y + bottom.height);
  });

  it('draws a ground line for none and anything it does not know', () => {
    for (const p of ['none', '', undefined, 'whatever']) {
      const [[tag, attrs]] = priorityGlyph(p, 14);
      expect(tag).toBe('path');
      expect(attrs['data-test']).toBe('priority-ground');
    }
    expect(priorityGlyph('high', 9)).toEqual(priorityGlyph('high', 14));
  });
});

describe('markGlyph', () => {
  const masters = {
    subissue: [12, 14], milestone: [12, 14], lock: [12, 14], unassigned: [16], agent: [14],
    projects: [16], 'no-issues': [48], 'no-projects': [48],
  };

  it('has every mark the rows, the nav and the empty pages draw', () => {
    expect(MARK_NAMES).toEqual(Object.keys(masters));
  });

  it.each(Object.entries(masters).flatMap(([name, sizes]) => sizes.map((s) => [name, s])))('draws %s at its %ipx master, inside the box', (name, size) => {
    const glyph = markGlyph(name, size);
    expect(glyph.size).toBe(size);
    expect(glyph.parts.length).toBeGreaterThan(0);
    for (const [, attrs] of flat(glyph.parts)) {
      if (attrs.d) for (const n of numbers(attrs.d)) expect(n).toBeLessThanOrEqual(size);
    }
  });

  it('falls back to a mark\'s smallest master, and an unknown mark to the sub-issue', () => {
    expect(markGlyph('milestone', 24).size).toBe(12);
    expect(markGlyph('agent', 12).size).toBe(14);
    expect(markGlyph('rocket', 12)).toEqual(markGlyph('subissue', 12));
  });

  it('fills a reached milestone\'s pennant', () => {
    const flag = (full) => markGlyph('milestone', 14, { full }).parts[1][1]['fill-opacity'];
    expect(flag(false)).toBe(0.18);
    expect(flag(true)).toBe(1);
  });

  it('draws the Projects nav as the timeline', () => {
    expect(markGlyph('projects', 16).parts[0][1].d).toBe(TIMELINE);
  });
});

describe('GlyphParts and maskId', () => {
  it('draws parts and their children as SVG elements', () => {
    const { $, $$ } = mount(() => h('svg', {}, [h(GlyphParts, { parts: statusGlyph('completed', 14, 'g1') })]));
    expect($('mask').id).toBe('g1');
    expect($('mask').namespaceURI).toBe('http://www.w3.org/2000/svg');
    expect($$('mask g')).toHaveLength(2);
    expect($('g[mask]').getAttribute('mask')).toBe('url(#g1)');
  });

  it('makes an id usable in url(#…) from any id Vue gives', () => {
    expect(maskId('v:0-1', 'status')).toBe('status-v-0-1');
    expect(maskId(7, 'p')).toBe('p-7');
  });
});

describe('ProjectMark', () => {
  it('draws its master at its own size, hidden from screen readers', () => {
    const { $ } = mount(() => h(ProjectMark, { name: 'lock', size: 12, class: 'w-3 h-3' }));
    const svg = $('svg');
    expect(svg.getAttribute('data-mark')).toBe('lock');
    expect(svg.getAttribute('viewBox')).toBe('0 0 12 12');
    expect(svg.getAttribute('width')).toBe('12');
    expect(svg.getAttribute('aria-hidden')).toBe('true');
    expect(svg.getAttribute('class')).toContain('w-3 h-3');
  });

  it('draws 14px by default, and a full pennant when asked', () => {
    const { $ } = mount(() => h(ProjectMark, { name: 'milestone', full: true }));
    expect($('svg').getAttribute('viewBox')).toBe('0 0 14 14');
    expect($('[data-test=milestone-flag]').getAttribute('fill-opacity')).toBe('1');
  });
});

describe('projectIconOf', () => {
  it('draws each key stored today, cube as the stack, and the stack for anything else', () => {
    for (const key of ['desktop', 'exchange', 'book', 'sync', 'machine', 'bolt', 'globe']) expect(projectIconOf(key).value).toBe(key);
    expect(projectIconOf('cube').value).toBe('stack');
    expect(projectIconOf('rocket').value).toBe('stack');
    expect(projectIconOf(undefined).value).toBe('stack');
    expect(projectIconKey('cube')).toBe('stack');
    expect(projectIconKey('rocket')).toBe('rocket');
    expect(projectIconKey('globe')).toBe('globe');
    expect(PROJECT_ICONS[0].value).toBe('stack');
    expect(PROJECT_ICONS).toHaveLength(14);
    expect(new Set(PROJECT_ICONS.map((i) => i.path)).size).toBe(14);
  });
});
