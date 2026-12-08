// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

// A dropdown kept inside the window: it floats, so opening it never widens
// the page (the horizontal scrollbar reported on an assignee picker near the
// right edge), and it is placed inside the window, edge by edge.

import { describe, it, expect, afterEach, vi } from 'vitest';
import { createApp, h, nextTick, ref } from 'vue';
import { keepInList, titleIfCut, useAnchoredMenu } from '../src/composables/useAnchoredMenu';
import { popoverPosition, POPOVER_GAP, POPOVER_MARGIN } from '../src/composables/useAgentModelPicker';

const realRect = Element.prototype.getBoundingClientRect;
const realSize = { width: window.innerWidth, height: window.innerHeight };

/**
 * A browser's layout, as far as placing reads it: the trigger where the test
 * puts it, and the menu as wide as its own width or its min-width, wherever
 * its style puts it, shifted by `offset` for a transformed ancestor.
 */
function layout({ triggerBox, menuWidth = 208, menuHeight = 120, offset = { x: 0, y: 0 } }) {
  Element.prototype.getBoundingClientRect = function getBoundingClientRect() {
    if (this.dataset.test === 'trigger') return triggerBox;
    if (this.dataset.test !== 'menu') return realRect.call(this);
    const width = Math.max(menuWidth, parseFloat(this.style.minWidth) || 0);
    const height = Math.min(menuHeight, parseFloat(this.style.maxHeight) || Infinity);
    const left = (parseFloat(this.style.left) || 0) + offset.x;
    const top = (parseFloat(this.style.top) || 0) + offset.y;
    return { left, top, right: left + width, bottom: top + height, width, height };
  };
}

const box = (left, top, width = 100, height = 28) => ({ left, top, width, height, right: left + width, bottom: top + height });

function windowOf(width, height) {
  Object.defineProperty(window, 'innerWidth', { configurable: true, value: width });
  Object.defineProperty(window, 'innerHeight', { configurable: true, value: height });
}

const apps = [];
function mountMenu(align) {
  const open = ref(false);
  const trigger = ref(null);
  const menu = ref(null);
  let api;
  const el = document.createElement('div');
  document.body.appendChild(el);
  const app = createApp({
    setup() {
      api = useAnchoredMenu(align ? { open, trigger, menu, align: () => align } : { open, trigger, menu });
      return () => h('div', [
        h('button', { ref: trigger, 'data-test': 'trigger' }),
        open.value ? h('div', { ref: menu, 'data-test': 'menu' }) : null,
      ]);
    },
  });
  app.mount(el);
  apps.push(app);
  const menuEl = () => el.querySelector('[data-test=menu]');
  return { open, menuEl, api, app };
}

afterEach(() => {
  while (apps.length) apps.pop().unmount();
  Element.prototype.getBoundingClientRect = realRect;
  windowOf(realSize.width, realSize.height);
  document.body.innerHTML = '';
});

const at = (el) => ({ left: parseFloat(el.style.left), top: parseFloat(el.style.top) });

describe('useAnchoredMenu', () => {
  it('floats under its trigger, on its left edge, at least as wide as it', async () => {
    windowOf(1200, 800);
    layout({ triggerBox: box(300, 100, 240) });
    const m = mountMenu();
    m.open.value = true;
    await nextTick();
    const el = m.menuEl();
    expect(el.style.position).toBe('fixed');
    expect(el.style.minWidth).toBe('240px');
    expect(at(el)).toEqual({ left: 300, top: 128 + POPOVER_GAP });
  });

  it('shares its trigger\'s right edge rather than run past the window\'s', async () => {
    // The reported case: the assignee in the properties column by the right edge.
    windowOf(1160, 760);
    layout({ triggerBox: box(946, 140, 187) });
    const m = mountMenu();
    m.open.value = true;
    await nextTick();
    expect(at(m.menuEl()).left).toBe(946 + 187 - 208);
  });

  it('moves in from the right edge instead of running past it', async () => {
    // The reported bug: a picker near the right edge of a narrow window.
    windowOf(390, 800);
    layout({ triggerBox: box(330, 100, 52) });
    const m = mountMenu();
    m.open.value = true;
    await nextTick();
    const { left } = at(m.menuEl());
    expect(left).toBe(390 - 208 - POPOVER_MARGIN);
    expect(left + 208).toBeLessThanOrEqual(390 - POPOVER_MARGIN);
  });

  it('shares its trigger\'s right edge when asked', async () => {
    windowOf(1200, 800);
    layout({ triggerBox: box(700, 100, 100) });
    const m = mountMenu('right');
    m.open.value = true;
    await nextTick();
    expect(at(m.menuEl()).left).toBe(800 - 208);
  });

  it('opens upward near the bottom, and limits its height to the room there', async () => {
    windowOf(1200, 400);
    layout({ triggerBox: box(300, 340), menuHeight: 300 });
    const m = mountMenu();
    m.open.value = true;
    await nextTick();
    const el = m.menuEl();
    expect(at(el).top).toBe(340 - POPOVER_GAP - 300);
    expect(parseFloat(el.style.maxHeight)).toBe(340 - POPOVER_GAP - POPOVER_MARGIN);
  });

  it('lands where it was meant to under a transformed ancestor', async () => {
    // `fixed` is then relative to the ancestor: measured and moved back.
    windowOf(1200, 800);
    layout({ triggerBox: box(300, 100), offset: { x: 40, y: 30 } });
    const m = mountMenu();
    m.open.value = true;
    await nextTick();
    expect(at(m.menuEl())).toEqual({ left: 300 - 40, top: 128 + POPOVER_GAP - 30 });
  });

  it('follows its trigger as the page scrolls or the window resizes, and stops once closed', async () => {
    windowOf(1200, 800);
    const triggerBox = box(300, 100);
    layout({ triggerBox });
    const m = mountMenu();
    m.open.value = true;
    await nextTick();
    Object.assign(triggerBox, box(300, 60));
    document.body.dispatchEvent(new Event('scroll'));
    expect(at(m.menuEl()).top).toBe(88 + POPOVER_GAP);
    windowOf(400, 800);
    window.dispatchEvent(new Event('resize'));
    expect(at(m.menuEl()).left).toBe(400 - 208 - POPOVER_MARGIN);

    const spy = vi.spyOn(window, 'removeEventListener');
    m.open.value = false;
    await nextTick();
    expect(spy).toHaveBeenCalledWith('scroll', m.api.place, true);
    expect(spy).toHaveBeenCalledWith('resize', m.api.place);
    m.api.place(); // Closed: nothing to place.
    spy.mockRestore();
  });

  it('lets go of the window when unmounted open', async () => {
    layout({ triggerBox: box(10, 10) });
    const m = mountMenu();
    m.open.value = true;
    await nextTick();
    const spy = vi.spyOn(window, 'removeEventListener');
    apps.pop().unmount();
    expect(spy).toHaveBeenCalledWith('scroll', m.api.place, true);
    spy.mockRestore();
  });
});

describe('popoverPosition, for a dropdown', () => {
  const viewport = { width: 1200, height: 800 };
  const below = { side: 'below', align: 'left' };

  it('opens below while the list fits there', () => {
    expect(popoverPosition(box(300, 100), { width: 208, height: 300 }, viewport, below)).toMatchObject({ top: 128 + POPOVER_GAP, left: 300, placement: 'below' });
  });

  it('stays below when above has no more room', () => {
    // A tall list in a short window: the side with more room wins, below on a tie.
    expect(popoverPosition(box(300, 386), { width: 208, height: 600 }, viewport, below).placement).toBe('below');
  });

  it('flips above when the list fits only there', () => {
    expect(popoverPosition(box(300, 700), { width: 208, height: 300 }, viewport, below).placement).toBe('above');
  });
});

describe('keepInList', () => {
  function list(scrollTop = 0) {
    const ul = document.createElement('ul');
    ul.getBoundingClientRect = () => box(0, 100, 200, 64);
    Object.defineProperty(ul, 'clientHeight', { value: 64 });
    ul.scrollTop = scrollTop;
    return ul;
  }
  const item = (top) => ({ getBoundingClientRect: () => box(0, top, 200, 32) });

  it('scrolls the list, and only the list, to show an item', () => {
    const page = vi.fn();
    Element.prototype.scrollIntoView = page;
    const ul = list();
    keepInList(ul, item(196)); // Rows 3 down: its bottom at 128 in the list.
    expect(ul.scrollTop).toBe(128 - 64);
    keepInList(ul, item(100 - 32)); // One row above what shows.
    expect(ul.scrollTop).toBe(64 - 32);
    keepInList(ul, item(100)); // In sight: left alone.
    expect(ul.scrollTop).toBe(32);
    keepInList(ul, null);
    keepInList(null, item(0));
    expect(page).not.toHaveBeenCalled();
    delete Element.prototype.scrollIntoView;
  });
});

describe('titleIfCut', () => {
  it('names a label cut short, and only one cut short', () => {
    const span = document.createElement('span');
    Object.defineProperty(span, 'clientWidth', { configurable: true, value: 100 });
    Object.defineProperty(span, 'scrollWidth', { configurable: true, value: 180 });
    titleIfCut({ currentTarget: span }, 'Maximiliana Wolkenstein-Abernathy');
    expect(span.title).toBe('Maximiliana Wolkenstein-Abernathy');
    Object.defineProperty(span, 'scrollWidth', { configurable: true, value: 100 });
    titleIfCut({ currentTarget: span }, 'Ada');
    expect(span.hasAttribute('title')).toBe(false);
  });
});
