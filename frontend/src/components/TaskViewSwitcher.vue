<!--
  Copyright 2026 Contextual, Inc. https://agentrq.com
  This notice may not be modified or removed.
  SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial
-->

<!-- The task lists by status and the board, one switcher wherever tasks are
     shown: the lists, the boards, a workspace's page, a team's analytics and
     skills. The current one pressed; ?member= and ?workspace= kept. With a
     workspace-id, that workspace's lists (?filter=) and board. The pick of
     board or list is remembered in this browser (useTaskView). No Scheduled:
     the sidebar and the board's Scheduled column reach those. The board on
     large screens only, by the window: the page measured by its own width is
     under 64rem beside an open sidebar on a laptop. -->
<template>
  <div data-test="task-view-switcher"
       class="p-0.5 bg-gray-100 dark:bg-zinc-800 rounded-md border border-gray-200 dark:border-zinc-700/50 overflow-x-auto no-scrollbar"
       :class="compact && 'h-8'">
    <button v-for="v in views" :key="v.id" :data-test="`task-view-${v.id}`"
            @click="go(v)"
            @mouseenter="tooltipStore.show($event, v.label, 'bottom')"
            @mouseleave="tooltipStore.hide()"
            :aria-label="v.label" :aria-pressed="v.id === current"
            :class="[v.largeOnly ? 'hidden lg:flex' : 'flex', compact ? 'h-7 px-2' : 'p-2', v.id === current ? 'bg-white dark:bg-zinc-700 text-black dark:text-white shadow-sm' : 'text-gray-500 dark:text-zinc-400 hover:text-gray-700 dark:hover:text-zinc-300']"
            class="items-center justify-center rounded-sm transition-all duration-200 whitespace-nowrap">
      <svg :class="compact ? 'w-3.5 h-3.5' : 'w-4 h-4'" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2"><path stroke-linecap="round" stroke-linejoin="round" :d="v.icon" /></svg>
    </button>
  </div>
</template>

<script setup>
import { computed } from 'vue';
import { useRoute, useRouter } from 'vue-router';
import { mePath, useTeamMode } from '../composables/useTeamMode';
import { useTaskView } from '../composables/useTaskView';
import { useTooltipStore } from '../stores/tooltipStore';

// compact: the smaller one in a page's title row (a workspace, a team's
// analytics and skills). workspaceId: that workspace's lists and board.
const props = defineProps({ compact: Boolean, workspaceId: { type: String, default: '' } });
const emit = defineEmits(['navigate']);

const route = useRoute();
const router = useRouter();
const { isTeamMode, link } = useTeamMode();
const tooltipStore = useTooltipStore();
const { rememberBoard } = useTaskView();

const VIEWS = [
  { id: 'active', label: 'Active', path: '/tasks/active', icon: 'M4 6a2 2 0 012-2h2a2 2 0 012 2v2a2 2 0 01-2 2H6a2 2 0 01-2-2V6zM14 6a2 2 0 012-2h2a2 2 0 012 2v2a2 2 0 01-2 2h-2a2 2 0 01-2-2V6zM4 16a2 2 0 012-2h2a2 2 0 012 2v2a2 2 0 01-2 2H6a2 2 0 01-2-2v-2zM14 16a2 2 0 012-2h2a2 2 0 012 2v2a2 2 0 01-2 2h-2a2 2 0 01-2-2v-2z' },
  { id: 'notstarted', label: 'Not Started', path: '/tasks/notstarted', icon: 'M9 5H7a2 2 0 00-2 2v12a2 2 0 002 2h10a2 2 0 002-2V7a2 2 0 00-2-2h-2M9 5a2 2 0 002 2h2a2 2 0 002-2M9 5a2 2 0 012-2h2a2 2 0 012 2' },
  { id: 'pending', label: 'Pending on Me', path: '/tasks/pending', icon: 'M10 9v6m4-6v6m7-3a9 9 0 11-18 0 9 9 0 0118 0z' },
  { id: 'ongoing', label: 'Ongoing', path: '/tasks/ongoing', icon: 'M13 10V3L4 14h7v7l9-11h-7z' },
  { id: 'completed', label: 'Completed', path: '/tasks/completed', icon: 'M9 12l2 2 4-4m6 2a9 9 0 11-18 0 9 9 0 0118 0z' },
  { id: 'kanban', label: 'Kanban board', path: '/kanban', largeOnly: true, icon: 'M4 5a1 1 0 011-1h3a1 1 0 011 1v14a1 1 0 01-1 1H5a1 1 0 01-1-1V5zM15 5a1 1 0 011-1h3a1 1 0 011 1v9a1 1 0 01-1 1h-3a1 1 0 01-1-1V5z' },
];

// "Pending on Me" is about you, so a team has no such list.
const views = computed(() => (isTeamMode.value ? VIEWS.filter((v) => v.id !== 'pending') : VIEWS));

const current = computed(() => {
  const path = mePath(route.path);
  if (props.workspaceId) return /\/board(\/chat\/[^/]+)?$/.test(path) ? 'kanban' : route.query.filter || 'active';
  if (path.startsWith('/kanban')) return 'kanban';
  return path.match(/^\/tasks\/([^/]+)/)?.[1] ?? '';
});

function target(view) {
  if (props.workspaceId) {
    const page = `/workspaces/${props.workspaceId}`;
    return view.id === 'kanban' ? { path: `${page}/board` } : { path: page, query: { ...route.query, filter: view.id } };
  }
  const query = {};
  for (const key of ['member', 'workspace']) {
    const value = route.query[key];
    if (value && typeof value === 'string') query[key] = value;
  }
  return { path: view.path, query };
}

function go(view) {
  tooltipStore.hide();
  rememberBoard(view.id === 'kanban');
  emit('navigate');
  router.push(link(target(view)));
}
</script>
