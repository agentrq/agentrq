// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

import { computed } from 'vue';
import { useRoute } from 'vue-router';
import { pageModeAt, pageModes } from '../pageModes';

function location(to) {
  if (typeof to !== 'string') return { ...to, query: { ...(to.query || {}) } };
  const [path, search = ''] = to.split('?');
  return { path, query: Object.fromEntries(new URLSearchParams(search)) };
}

/**
 * The page mode on screen (see pageModes.js): null out of every mode, where
 * a page is your own work's. The mode's reads are bound to its key. `route`
 * is the shell's (useAddressRoute), which is drawn before the first page.
 */
export function usePageMode(route = useRoute()) {
  // Each mode's setup, now: a page's setup is the only time it may run.
  const used = Object.fromEntries(pageModes().map((m) => [m.name, m.use ? m.use() : {}]));
  const at = computed(() => pageModeAt(route.path));
  const mode = computed(() => at.value.mode);
  const modeKey = computed(() => at.value.key);
  const inMode = computed(() => mode.value !== null);
  const readOnly = computed(() => !!mode.value?.readOnly);
  const filters = computed(() => mode.value?.filters?.(route.query) || {});
  const title = computed(() => mode.value?.title?.(route.query) || '');

  return {
    mode,
    modeKey,
    inMode,
    readOnly,
    filters,
    title,
    /** `to` in the mode on screen. */
    link: (to) => (mode.value ? mode.value.to(to, modeKey.value) : location(to)),
    /** A live event for this page, as core's pages name it; null for one of another. */
    event: (ev) => (mode.value ? mode.value.event(ev, modeKey.value) : ev),
    /** Whether a live task is in the page's filters. */
    inFilter: (task) => !mode.value?.inFilter || mode.value.inFilter(task, route.query),
    /** Whether an answer means the mode's key can no longer be shown. */
    lost: (err) => !!mode.value?.lost(err),
    /** Out of a key that is lost. */
    leave: () => used[mode.value?.name]?.leave?.(),
    listTasks: (params) => mode.value.listTasks(modeKey.value, params, route.query),
    getTask: (taskId) => mode.value.getTask(modeKey.value, taskId),
    fileUrl: (att) => mode.value.fileUrl(att),
    workspaces: () => mode.value?.workspaces(modeKey.value) || [],
    loadedWorkspaces: () => !!mode.value?.loadedWorkspaces(modeKey.value),
    loadWorkspaces: () => mode.value.loadWorkspaces(modeKey.value),
    cardWorkspace: (task) => mode.value.cardWorkspace(modeKey.value, task),
  };
}
