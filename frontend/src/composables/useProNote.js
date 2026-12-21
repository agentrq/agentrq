// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

import { nextTick, onBeforeUnmount, onMounted, ref } from 'vue';

import { useMenuEscape } from './useMenuEscape';

/**
 * A Pro entry's note (src/proEntries.js), opened from its trigger as a menu
 * is: the trigger (a button, so Enter and Space click it) opens and closes
 * it, and focus moves into the note, on its link. Escape closes it and hands
 * focus back to the trigger; a click elsewhere, a scroll outside it, a
 * resize, focus moving out of it, or following its link closes it where
 * focus is.
 *
 * `placed()` runs once the note is drawn, before the focus moves into it:
 * a note fixed to the screen takes its place from the trigger there.
 */
export function useProNote({ placed } = {}) {
  const open = ref(false);
  const trigger = ref(null);
  const note = ref(null);

  function close(refocus = false) {
    if (!open.value) return;
    open.value = false;
    if (refocus) trigger.value.focus();
  }

  async function toggle() {
    if (open.value) return close();
    open.value = true;
    await nextTick();
    placed?.();
    note.value?.querySelector('a')?.focus();
  }

  const inside = (node) => node instanceof Node && (trigger.value?.contains(node) || note.value?.contains(node));

  const onClick = (e) => { if (!inside(e.target)) close(); };
  const onScroll = (e) => { if (!inside(e.target)) close(); };
  const onResize = () => close();
  // Focus moving out, as Tab past its link does, closes it; focus going
  // nowhere, as a click on the page, leaves that to the click.
  const onFocusout = (e) => { if (e.relatedTarget && !inside(e.relatedTarget)) close(); };

  useMenuEscape(open, () => close(true));
  onMounted(() => {
    document.addEventListener('click', onClick);
    window.addEventListener('scroll', onScroll, true);
    window.addEventListener('resize', onResize);
  });
  onBeforeUnmount(() => {
    document.removeEventListener('click', onClick);
    window.removeEventListener('scroll', onScroll, true);
    window.removeEventListener('resize', onResize);
  });

  return { open, trigger, note, toggle, close, onFocusout };
}
