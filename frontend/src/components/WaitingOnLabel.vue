<!--
  Copyright 2026 Contextual, Inc. https://agentrq.com
  This notice may not be modified or removed.
  SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial
-->

<!-- "Waiting on 2" on a task's row or card, while other tasks hold it back. -->
<template>
  <div v-if="label" data-test="task-waiting-on" :title="`No agent is given it until ${task.waitingOn === 1 ? 'the task' : `the ${task.waitingOn} tasks`} it waits on ${task.waitingOn === 1 ? 'is' : 'are'} completed`"
       class="flex items-center gap-1 text-[10px] font-medium text-gray-500 dark:text-zinc-400">
    <svg class="w-3 h-3 shrink-0" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2" aria-hidden="true"><path stroke-linecap="round" stroke-linejoin="round" :d="WAITING_ICON" /></svg>
    <span>{{ label }}</span>
  </div>
</template>

<script setup>
import { computed } from 'vue';
import { waitingLabel } from '../composables/useTaskBlockers';
import { WAITING_ICON } from '../utils/icons';

const props = defineProps({ task: { type: Object, required: true } });
const label = computed(() => waitingLabel(props.task));
</script>
