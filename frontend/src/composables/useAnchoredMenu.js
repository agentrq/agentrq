// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

import { onBeforeUnmount, watch } from 'vue';

import { popoverPosition, POPOVER_MARGIN } from './useAgentModelPicker';

/** A menu asked to open above scrolls there while this much of it fits. */
const ENOUGH_ABOVE = 300;

/**
 * The top and bottom of what a menu may cover. iOS opens its keyboard over the
 * page and shrinks only the visual viewport; under a pinch zoom that is a part
 * of the page instead, and the window counts.
 */
function visibleArea() {
  const seen = window.visualViewport;
  const from = seen?.scale === 1 ? seen.offsetTop : 0;
  const height = seen?.scale === 1 ? seen.height : window.innerHeight;
  // Never under the phone's own status bar.
  const inset = parseFloat(getComputedStyle(document.documentElement).getPropertyValue('--inset-top')) || 0;
  return { top: Math.max(from, inset), bottom: from + height };
}

/**
 * A dropdown fixed beside its trigger, inside the window: one laid out in the
 * page widens it past the window's edge, or is clipped by a scrolling pane.
 * Placed again on scroll, resize and an ancestor's animation; `away` runs once
 * the trigger is scrolled out of sight. `inBox` keeps it between the edges of
 * the box its trigger is in (`data-input-box`), as the model picker is.
 */
export function useAnchoredMenu({ open, trigger, menu, away, align = () => 'left', side = 'below', inBox = false }) {
  function place() {
    const el = menu.value;
    const anchor = trigger.value?.getBoundingClientRect();
    if (!el || !anchor) return;
    const s = el.style;
    s.position = 'fixed';
    s.minWidth = `${anchor.width}px`;
    // Measured at its natural height: a list scrolled inside it keeps its place.
    const scrolled = [el, ...el.querySelectorAll('*')].filter((n) => n.scrollTop).map((n) => [n, n.scrollTop]);
    s.maxHeight = '';
    const edges = inBox && trigger.value.closest('[data-input-box]')?.getBoundingClientRect();
    const min = Math.max(POPOVER_MARGIN, edges ? edges.left : 0);
    const max = Math.min(window.innerWidth - POPOVER_MARGIN, edges ? edges.right : Infinity);
    if (edges) s.maxWidth = `${max - min}px`;
    const box = el.getBoundingClientRect();
    const area = visibleArea();
    const height = area.bottom - area.top;
    const within = (y) => Math.min(Math.max(y - area.top, 0), height);
    const tall = side === 'above' ? Math.min(box.height, ENOUGH_ABOVE) : box.height;
    const at = popoverPosition(
      { left: anchor.left, right: anchor.right, top: within(anchor.top), bottom: within(anchor.bottom) },
      { width: box.width, height: tall }, { width: window.innerWidth, height }, { side, align: align() },
    );
    const left = edges ? Math.max(min, Math.min(anchor.left, max - box.width)) : at.left;
    // Held by the edge at its trigger: rows that load later grow it away from it.
    const up = at.placement === 'above';
    const y = area.top + at.top + (up ? Math.min(tall, at.maxHeight) : 0);
    const put = (x, edge) => {
      s.left = `${x}px`;
      s.top = up ? 'auto' : `${edge}px`;
      s.bottom = up ? `${window.innerHeight - edge}px` : 'auto';
    };
    s.maxHeight = `${at.maxHeight}px`;
    put(left, y);
    // Under a transformed ancestor `fixed` is relative to it: moved by the miss.
    const landed = el.getBoundingClientRect();
    const landedY = up ? landed.bottom : landed.top;
    if (landed.left !== left || landedY !== y) put(2 * left - landed.left, 2 * y - landedY);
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
    // A phone's keyboard, opening or closing, tells only this one.
    window.visualViewport?.[method]('resize', place);
    window.visualViewport?.[method]('scroll', place);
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
