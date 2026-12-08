// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

import { onBeforeUnmount, watch } from 'vue';

import { popoverPosition } from './useAgentModelPicker';

/**
 * A dropdown fixed beside its trigger, inside the window: one laid out in the
 * page widens it past the window's edge, or is clipped by a scrolling pane.
 * Placed again on scroll, resize and an ancestor's animation; `away` runs once
 * the trigger is scrolled out of sight.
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
    // Under a transformed ancestor `fixed` is relative to it: moved by the miss.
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
    if (inSight(trigger.value)) return place();
    // The focus, in its search, would be dropped to the page with it.
    const focused = menu.value?.contains(document.activeElement);
    away();
    if (focused) trigger.value.focus({ preventScroll: true });
  }

  const listen = (on) => {
    const method = on ? 'addEventListener' : 'removeEventListener';
    window[method]('resize', place);
    window[method]('scroll', onScroll, true);
    // A dialog rising in moves the trigger after the menu was placed.
    window[method]('animationend', place, true);
  };

  watch(open, (now) => {
    listen(now);
    if (now) place();
  }, { flush: 'post' });
  onBeforeUnmount(() => listen(false));

  return { place };
}

/**
 * Whether any of an element shows: inside the window and every ancestor that
 * clips it, up to the first fixed one, which nothing above it clips.
 */
export function inSight(el) {
  let { top, bottom, left, right } = el.getBoundingClientRect();
  top = Math.max(top, 0);
  left = Math.max(left, 0);
  bottom = Math.min(bottom, window.innerHeight);
  right = Math.min(right, window.innerWidth);
  for (let p = el.parentElement; p && bottom > top && right > left; p = p.parentElement) {
    const st = getComputedStyle(p);
    if (st.overflowX !== 'visible' || st.overflowY !== 'visible') {
      const r = p.getBoundingClientRect();
      top = Math.max(top, r.top);
      left = Math.max(left, r.left);
      bottom = Math.min(bottom, r.bottom);
      right = Math.min(right, r.right);
    }
    if (st.position === 'fixed') break;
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
