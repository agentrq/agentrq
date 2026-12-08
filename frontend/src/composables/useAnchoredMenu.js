// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

import { onBeforeUnmount, watch } from 'vue';

import { popoverPosition } from './useAgentModelPicker';

/**
 * A dropdown kept inside the window, beside its trigger.
 *
 * A menu laid out `absolute` beside its trigger is part of the page: one that
 * runs past the window's edge widens the page, which grows a scrollbar and
 * shifts, and one inside a scrolling panel is clipped by it. Fixed, it is
 * neither. Placed by `popoverPosition`: below by preference, on its trigger's
 * left edge (or right, with `align`), moved in from any edge it would cross,
 * above when below is short, and as tall as the room it gets; the list inside
 * scrolls. Placed again as anything scrolls or the window resizes, so it
 * stays with its trigger; once the trigger is scrolled out of sight, `away`
 * runs, to close it without moving the focus, rather than leave it pinned to
 * the window's edge over something else.
 *
 * Written straight to the element's style, in the same frame it opens: never
 * drawn once in the wrong place. A transformed ancestor makes `fixed`
 * relative to it, not the window, so the menu is measured where it landed
 * and moved by the difference.
 */
export function useAnchoredMenu({ open, trigger, menu, away, align = () => 'left' }) {
  function place() {
    const el = menu.value;
    const anchor = trigger.value?.getBoundingClientRect();
    if (!el || !anchor) return;
    const s = el.style;
    s.position = 'fixed';
    s.minWidth = `${anchor.width}px`;
    // Measured at its natural height: a list scrolled inside it keeps its place.
    const scrolled = [...el.querySelectorAll('*')].filter((n) => n.scrollTop).map((n) => [n, n.scrollTop]);
    s.maxHeight = '';
    const box = el.getBoundingClientRect();
    const at = popoverPosition(anchor, box, { width: window.innerWidth, height: window.innerHeight }, { side: 'below', align: align() });
    s.left = `${at.left}px`;
    s.top = `${at.top}px`;
    s.maxHeight = `${at.maxHeight}px`;
    const landed = el.getBoundingClientRect();
    if (landed.left !== at.left || landed.top !== at.top) {
      s.left = `${2 * at.left - landed.left}px`;
      s.top = `${2 * at.top - landed.top}px`;
    }
    for (const [n, top] of scrolled) n.scrollTop = top;
  }

  // A scroll inside the menu moves nothing; one that takes the trigger out of
  // sight lets the menu go.
  function onScroll(e) {
    if (menu.value?.contains(e.target)) return;
    if (inSight(trigger.value)) place();
    else away();
  }

  const listen = (on) => {
    const method = on ? 'addEventListener' : 'removeEventListener';
    window[method]('resize', place);
    window[method]('scroll', onScroll, true);
  };

  watch(open, (now) => {
    listen(now);
    if (now) place();
  }, { flush: 'post' });
  onBeforeUnmount(() => listen(false));

  return { place };
}

/**
 * Whether any of an element shows: inside the window and inside every
 * ancestor that clips what overflows it.
 */
export function inSight(el) {
  let { top, bottom, left, right } = el.getBoundingClientRect();
  top = Math.max(top, 0);
  left = Math.max(left, 0);
  bottom = Math.min(bottom, window.innerHeight);
  right = Math.min(right, window.innerWidth);
  for (let p = el.parentElement; p && bottom > top && right > left; p = p.parentElement) {
    const st = getComputedStyle(p);
    if (st.overflowX === 'visible' && st.overflowY === 'visible') continue;
    const r = p.getBoundingClientRect();
    top = Math.max(top, r.top);
    left = Math.max(left, r.left);
    bottom = Math.min(bottom, r.bottom);
    right = Math.min(right, r.right);
  }
  return bottom > top && right > left;
}

/**
 * Scroll a menu's own list to show one of its items, and nothing else: an
 * element's `scrollIntoView` scrolls every scrolling ancestor too, the page
 * with them.
 */
export function keepInList(list, item) {
  if (!list || !item) return;
  const box = item.getBoundingClientRect();
  const top = box.top - list.getBoundingClientRect().top + list.scrollTop;
  const bottom = top + box.height;
  if (top < list.scrollTop) list.scrollTop = top;
  else if (bottom > list.scrollTop + list.clientHeight) list.scrollTop = bottom - list.clientHeight;
}

/**
 * On hover, a label cut short with an ellipsis shows its whole text as its
 * title; one that fits has none, so nothing is said twice.
 */
export function titleIfCut(event, text) {
  const el = event.currentTarget;
  if (el.scrollWidth > el.clientWidth) el.title = text;
  else el.removeAttribute('title');
}
