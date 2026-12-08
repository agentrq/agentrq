// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

// A dropdown kept inside the window: it floats, so opening it never widens
// the page (the horizontal scrollbar reported on an assignee picker near the
// right edge), and it is placed inside the window, edge by edge.

import { describe, it, expect, afterEach, vi } from 'vitest';
import { createApp, h, nextTick, ref } from 'vue';
import { inSight, keepInList, titleIfCut, useAnchoredMenu } from '../src/composables/useAnchoredMenu';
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
function mountMenu(align, { list = false } = {}) {
  const open = ref(false);
  const trigger = ref(null);
  const menu = ref(null);
  const away = vi.fn(() => { open.value = false; });
  let api;
  const el = document.createElement('div');
  document.body.appendChild(el);
  const app = createApp({
    setup() {
      api = useAnchoredMenu(align ? { open, trigger, menu, away, align: () => align } : { open, trigger, menu, away });
      return () => h('div', [
        h('button', { ref: trigger, 'data-test': 'trigger' }),
        open.value ? h('div', { ref: menu, 'data-test': 'menu' }, list ? [h('ul', { 'data-test': 'list' })] : []) : null,
      ]);
    },
  });
  app.mount(el);
  apps.push(app);
  const menuEl = () => el.querySelector('[data-test=menu]');
  return { open, menuEl, api, app, away, el };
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
    expect(spy).toHaveBeenCalledWith('scroll', expect.any(Function), true);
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
    expect(spy).toHaveBeenCalledWith('resize', m.api.place);
    expect(spy).toHaveBeenCalledWith('scroll', expect.any(Function), true);
    spy.mockRestore();
  });
  it('keeps a list scrolled inside it where it was, and is not placed again by that scroll', async () => {
    // A short menu at the bottom of a phone: placing it lifts its height cap
    // for a moment, which would send its list back to the top.
    windowOf(390, 400);
    layout({ triggerBox: box(20, 340), menuHeight: 300 });
    const m = mountMenu(undefined, { list: true });
    m.open.value = true;
    await nextTick();
    const list = m.el.querySelector('[data-test=list]');
    list.scrollTop = 120;
    m.menuEl().style.top = '7px'; // Marked: placing again would move it.
    list.dispatchEvent(new Event('scroll'));
    expect(m.menuEl().style.top).toBe('7px');
    m.api.place();
    expect(list.scrollTop).toBe(120);
    expect(m.away).not.toHaveBeenCalled();
  });

  it('lets go once its trigger is scrolled out of sight, rather than float over the page', async () => {
    windowOf(1200, 800);
    const triggerBox = box(300, 100);
    layout({ triggerBox });
    const m = mountMenu();
    m.open.value = true;
    await nextTick();
    Object.assign(triggerBox, box(300, -40));
    document.body.dispatchEvent(new Event('scroll'));
    expect(m.away).toHaveBeenCalledTimes(1);
    await nextTick();
    expect(m.menuEl()).toBeNull();
  });

  it('gives the focus back to its trigger when it lets go with the focus inside it', async () => {
    windowOf(1200, 800);
    const triggerBox = box(300, 100);
    layout({ triggerBox });
    const m = mountMenu(undefined, { list: true });
    m.open.value = true;
    await nextTick();
    const search = document.createElement('input');
    m.menuEl().appendChild(search);
    search.focus();
    Object.assign(triggerBox, box(300, -40));
    document.dispatchEvent(new Event('scroll'));
    await nextTick();
    expect(document.activeElement).toBe(m.el.querySelector('[data-test=trigger]'));
  });

  it('is placed again once an ancestor\'s animation ends', async () => {
    windowOf(1200, 800);
    const triggerBox = box(300, 100);
    layout({ triggerBox });
    const m = mountMenu();
    m.open.value = true;
    await nextTick();
    Object.assign(triggerBox, box(300, 112)); // A dialog rising into place.
    document.body.dispatchEvent(new Event('animationend'));
    expect(at(m.menuEl()).top).toBe(140 + POPOVER_GAP);
  });
});

describe('inSight', () => {
  it('is in sight only where the window and every clipping ancestor show it', () => {
    windowOf(1200, 800);
    const pane = document.createElement('div');
    const inner = document.createElement('div');
    const el = document.createElement('span');
    pane.appendChild(inner);
    inner.appendChild(el);
    document.body.appendChild(pane);
    pane.style.overflowY = 'auto';
    pane.style.overflowX = 'hidden';
    const boxes = new Map([[pane, box(0, 100, 400, 200)], [el, box(10, 150)]]);
    Element.prototype.getBoundingClientRect = function getBoundingClientRect() {
      return boxes.get(this) || realRect.call(this);
    };
    expect(inSight(el)).toBe(true);
    boxes.set(el, box(10, 320)); // Below the pane's bottom, still in the window.
    expect(inSight(el)).toBe(false);
    boxes.set(el, box(10, 900)); // Below the window.
    expect(inSight(el)).toBe(false);
    boxes.set(el, box(-200, 150)); // Off the window's left.
    expect(inSight(el)).toBe(false);
  });

  it('is not clipped by anything above a fixed ancestor, a dialog over the page', () => {
    windowOf(1200, 800);
    const pane = document.createElement('div');
    const dialog = document.createElement('div');
    const el = document.createElement('span');
    pane.appendChild(dialog);
    dialog.appendChild(el);
    document.body.appendChild(pane);
    pane.style.overflowY = 'auto';
    pane.style.overflowX = 'hidden';
    dialog.style.position = 'fixed';
    const boxes = new Map([[pane, box(0, 100, 400, 200)], [dialog, box(0, 0, 1200, 800)], [el, box(10, 40)]]);
    Element.prototype.getBoundingClientRect = function getBoundingClientRect() {
      return boxes.get(this) || realRect.call(this);
    };
    expect(inSight(el)).toBe(true);
    dialog.style.overflowY = 'auto';
    dialog.style.overflowX = 'hidden';
    boxes.set(dialog, box(0, 80, 1200, 700)); // Its own clipping still counts.
    expect(inSight(el)).toBe(false);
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
    try {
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
    } finally {
      delete Element.prototype.scrollIntoView;
    }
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
