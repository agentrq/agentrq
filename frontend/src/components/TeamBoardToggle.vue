<!--
  Copyright 2026 Contextual, Inc. https://agentrq.com
  This notice may not be modified or removed.
  SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial
-->

<!-- Team mode's switch between the task list and the board, as a workspace
     page's is: pressed on the board, and keeping ?member= and ?workspace=.
     Large screens only: by the window, as the page measured by its own width
     is under 64rem beside an open sidebar on a laptop. -->
<template>
  <button data-test="team-board-toggle" @click="toggle" :aria-pressed="board"
          :title="board ? 'List view' : 'Kanban board'" :aria-label="board ? 'List view' : 'Kanban board'"
          class="h-9.5 w-9.5 hover:text-black dark:hover:text-white hover:bg-gray-100 dark:hover:bg-zinc-800 border rounded-lg transition-all shadow-sm hidden lg:flex items-center justify-center shrink-0"
          :class="board ? 'bg-gray-100 dark:bg-zinc-800 text-black dark:text-white border-black dark:border-white' : 'text-gray-500 dark:text-zinc-400 bg-white dark:bg-zinc-900 border-gray-100 dark:border-zinc-800'">
    <svg class="w-4 h-4" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2"><path stroke-linecap="round" stroke-linejoin="round" d="M4 5a1 1 0 011-1h3a1 1 0 011 1v14a1 1 0 01-1 1H5a1 1 0 01-1-1V5zM15 5a1 1 0 011-1h3a1 1 0 011 1v9a1 1 0 01-1 1h-3a1 1 0 01-1-1V5z" /></svg>
  </button>
</template>

<script setup>
import { computed } from 'vue';
import { useRoute, useRouter } from 'vue-router';
import { mePath, useTeamMode } from '../composables/useTeamMode';

const route = useRoute();
const router = useRouter();
const { link } = useTeamMode();

const board = computed(() => mePath(route.path).startsWith('/kanban'));

function toggle() {
  const query = {};
  for (const key of ['member', 'workspace']) {
    const value = route.query[key];
    if (value && typeof value === 'string') query[key] = value;
  }
  router.push(link({ path: board.value ? '/tasks/active' : '/kanban', query }));
}
</script>
