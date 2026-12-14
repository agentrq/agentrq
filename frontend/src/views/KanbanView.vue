<!--
  Copyright 2026 Contextual, Inc. https://agentrq.com
  This notice may not be modified or removed.
  SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial
-->

<!-- Every workspace's tasks on one board. The board is the workspace one: with
     no workspace in the route it lists them all and names each card's. -->
<template>
  <div class="flex flex-col h-full w-full min-h-0">
    <div class="@container w-full px-4 py-2 shrink-0 flex items-start justify-between gap-4">
      <div class="flex flex-col min-w-0">
        <!-- A team workspace's board is titled by its name, as a workspace's
             own board is, with no agent dot: its members' agents are many. -->
        <h1 class="text-lg md:text-2xl font-black text-gray-800 dark:text-zinc-200 truncate leading-tight" :class="{ 'tracking-tight': teamWorkspace }">{{ teamWorkspace || 'Kanban' }}</h1>
        <p v-if="!teamWorkspace" class="text-xs text-gray-500 dark:text-zinc-400 mt-0.5">{{ isTeamMode ? 'Every shared workspace\'s tasks on one board.' : 'Every workspace\'s tasks on one board.' }}</p>
      </div>
      <!-- A team's controls are its other pages', the workspace page's set;
           whose tasks and which workspace stand where New Task does. -->
      <TeamWorkspaceActions v-if="isTeamMode">
        <ToolbarDivider />
        <TeamTaskFilters />
      </TeamWorkspaceActions>
      <div v-else class="flex items-center gap-2 shrink-0">
        <TaskViewSwitcher class="flex" />
        <ToolbarDivider />
        <NewTaskButton />
      </div>
    </div>
    <KanbanBoardView />
  </div>
</template>

<script setup>
import { computed, watch } from 'vue';
import { useRoute, useRouter } from 'vue-router';
import { useViewport } from '../composables/useViewport';
import KanbanBoardView from './KanbanBoardView.vue';
import NewTaskButton from '../components/NewTaskButton.vue';
import TaskViewSwitcher from '../components/TaskViewSwitcher.vue';
import ToolbarDivider from '../components/ToolbarDivider.vue';
import TeamTaskFilters from '../components/TeamTaskFilters.vue';
import TeamWorkspaceActions from '../components/TeamWorkspaceActions.vue';
import { useTeamMode } from '../composables/useTeamMode';

const route = useRoute();
const router = useRouter();
const { isMobile } = useViewport();
const { isTeamMode, link } = useTeamMode();
// The team workspace in ?workspace=, whose board this is.
const teamWorkspace = computed(() => (isTeamMode.value && typeof route.query.workspace === 'string' ? route.query.workspace : ''));

// Desktop and large screens only, like the workspace board: a narrow viewport
// that lands here (a direct link, a resize) gets the task list instead, with
// the card that was open beside the board open in it.
watch(isMobile, (mobile) => {
  const { workspaceId, taskId } = route.params;
  if (mobile) router.replace(link(taskId ? `/tasks/active/${workspaceId}/${taskId}` : '/tasks/active'));
}, { immediate: true });
</script>
