// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

import { onBeforeUpdate, onUpdated } from 'vue';

/**
 * Keeps the focus on an item that a re-render moved. When a live update moves
 * a row to another group, or a card to another column, Vue builds it anew
 * there and the focus it had drops to the page; this puts it back on the same
 * item, without scrolling. Items carry `data-focus-key`; the first link or
 * button in one takes the focus.
 *
 * @param {import('vue').Ref<HTMLElement | null>} root
 */
export function useFocusFollows(root) {
  let key;
  onBeforeUpdate(() => {
    const el = document.activeElement;
    key = root.value.contains(el) ? el.closest('[data-focus-key]')?.dataset.focusKey : undefined;
  });
  onUpdated(() => {
    if (!key || root.value.contains(document.activeElement)) return;
    const box = [...root.value.querySelectorAll('[data-focus-key]')].find((el) => el.dataset.focusKey === key);
    if (!box) return;
    (box.matches('a, button') ? box : box.querySelector('a, button')).focus({ preventScroll: true });
  });
}
