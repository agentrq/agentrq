// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * Whether tasks open on the board or the list: the last one picked in the task
 * view switcher, kept in this browser only. The sidebar's task links follow it,
 * on a large screen: a narrower one has no board.
 */

import { computed, ref } from 'vue';
import { useViewport } from './useViewport';

export const TASK_VIEW_KEY = 'agentrq:tasks:view';

function read(storage) {
  try {
    return storage?.getItem(TASK_VIEW_KEY) === 'kanban';
  } catch {
    return false;
  }
}

const prefersBoard = ref(read(globalThis.localStorage));

export function useTaskView(storage = globalThis.localStorage) {
  function rememberBoard(on) {
    prefersBoard.value = !!on;
    try {
      if (on) storage?.setItem(TASK_VIEW_KEY, 'kanban');
      else storage?.removeItem(TASK_VIEW_KEY);
    } catch {
      // Private mode or blocked storage: the choice holds until a reload.
    }
  }
  return { prefersBoard, rememberBoard };
}

/** The Tasks page as `useTasksPage` picks it, for a navigation guard, which is no component. */
export const tasksHome = () => (prefersBoard.value && window.innerWidth >= 1024 ? '/kanban' : '/tasks/active');

/**
 * Where the sidebar's task links open: the board when it was the last pick,
 * on a screen large enough for it (useViewport's isDesktop); else the list.
 */
export function useTasksPage() {
  const { isDesktop } = useViewport();
  const opensBoard = computed(() => prefersBoard.value && isDesktop.value);
  const tasksPage = computed(() => (opensBoard.value ? '/kanban' : '/tasks/active'));
  return { opensBoard, tasksPage };
}
