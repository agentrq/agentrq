<!--
  Copyright 2026 Contextual, Inc. https://agentrq.com
  This notice may not be modified or removed.
  SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial
-->
<!-- Team mode: a teammate's task, read-only. Its status, and the one thing
     to do with it: clone it to a workspace of yours. -->
<template>
  <span data-test="team-task-status" class="px-2 @min-[48rem]:px-4 text-[8px] font-black text-gray-700 dark:text-zinc-200 bg-gray-100 dark:bg-zinc-800 rounded-lg flex items-center gap-1.5 uppercase tracking-tighter h-7">
    <span class="w-1.5 h-1.5 rounded-full" :class="taskDotClass(task.status)"></span>
    <span class="hidden @min-[48rem]:inline">{{ task.status }}</span>
  </span>
  <!-- An icon only, the size and colour of the status beside it, named by
       its tooltip. -->
  <button type="button" data-test="clone-task" aria-label="Clone this task to your workspace" @click="cloning = true"
          @mouseenter="tooltipStore.show($event, 'Clone this task to your workspace', 'bottom')"
          @mouseleave="tooltipStore.hide()"
          class="h-7 w-7 shrink-0 flex items-center justify-center rounded-lg text-gray-700 dark:text-zinc-200 bg-gray-100 dark:bg-zinc-800 hover:bg-gray-200 dark:hover:bg-zinc-700 transition-colors">
    <ForkIcon data-test="clone-icon" class="w-3.5 h-3.5" />
  </button>
  <CloneTaskModal :show="cloning" :team-id="modeKey" :task="task" :workspace="workspace"
                  @close="cloning = false" />
</template>

<script setup>
import { ref } from 'vue';
import CloneTaskModal from './CloneTaskModal.vue';
import ForkIcon from '../../../src/components/ForkIcon.vue';
import { taskDotClass } from '../../../src/composables/useTaskStatusStyle';
import { useTooltipStore } from '../../../src/stores/tooltipStore';

defineProps({
  // The team.
  modeKey: { type: String, default: '' },
  task: { type: Object, required: true },
  // The task's workspace as the team sees it: { name, sharedName }.
  workspace: { type: Object, default: null },
});
const tooltipStore = useTooltipStore();
const cloning = ref(false);
</script>
