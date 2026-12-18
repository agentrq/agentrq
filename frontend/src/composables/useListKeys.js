// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * The keys of a flat list: ↑ ↓ (or j k) walk its rows, each marked
 * `data-row`, Home and End jump to the first and the last, and Esc leaves
 * the row. Enter is the row's own: a row is a link.
 */

const MOVES = { ArrowDown: 1, j: 1, ArrowUp: -1, k: -1 };

/** For the list's keydown, on the element holding its rows. */
export function onListKeydown(e) {
  if (e.altKey || e.ctrlKey || e.metaKey) return;
  const rows = [...e.currentTarget.querySelectorAll('[data-row]')];
  const at = rows.indexOf(document.activeElement);
  if (e.key === 'Escape') {
    if (at >= 0) rows[at].blur();
    return;
  }
  let next = -1;
  if (e.key in MOVES) next = at < 0 ? 0 : Math.min(rows.length - 1, Math.max(0, at + MOVES[e.key]));
  else if (e.key === 'Home' && at >= 0) next = 0;
  else if (e.key === 'End' && at >= 0) next = rows.length - 1;
  if (next < 0 || !rows[next]) return;
  e.preventDefault();
  rows[next].focus();
}

/** Focuses the first row under root, if it has one: ↓ from the search. */
export function focusFirstRow(root) {
  root?.querySelector('[data-row]')?.focus();
}
