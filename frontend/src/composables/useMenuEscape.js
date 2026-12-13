// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

import { onBeforeUnmount, watch } from 'vue';

/**
 * Escape closes an open menu wherever the focus is (after a click it is on
 * the trigger, outside the menu), and only the menu: taken first, and stopped.
 *
 * @param {() => boolean} isOpen
 * @param {() => void} close
 */
export function useMenuEscape(isOpen, close) {
  const onKeydown = (e) => {
    if (e.key !== 'Escape') return;
    e.preventDefault();
    e.stopPropagation();
    close();
  };
  const listen = (on) => window[on ? 'addEventListener' : 'removeEventListener']('keydown', onKeydown, true);
  watch(isOpen, listen, { immediate: true });
  onBeforeUnmount(() => listen(false));
}
