<!--
  Copyright 2026 Contextual, Inc. https://agentrq.com
  This notice may not be modified or removed.
  SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial
-->

<!-- The tasks this one waits on, changed here until it starts, and the tasks
     that need it. Nothing at all once neither can be. -->
<template>
  <div v-if="blockedBy.length || blocks.length || editable" data-test="task-blockers" class="flex flex-col gap-1.5 min-w-0">
    <div v-if="blockedBy.length || editable" data-test="task-blocked-by" class="flex flex-wrap items-center gap-1.5 min-w-0">
      <span v-if="blockedBy.length" class="flex items-center gap-1 shrink-0 text-[10px] font-semibold text-gray-500 dark:text-zinc-400">
        <svg class="w-3 h-3 shrink-0" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2" aria-hidden="true"><path stroke-linecap="round" stroke-linejoin="round" :d="WAITING_ICON" /></svg>
        {{ waitingLabel(task) || 'Waited on' }}
      </span>
      <span v-for="t in blockedBy" :key="t.id" data-test="blocker-chip" :class="CHIP">
        <RouterLink :to="taskRoute(t)" class="flex items-center gap-1.5 min-w-0 hover:text-gray-900 dark:hover:text-white">
          <span class="w-1.5 h-1.5 rounded-full shrink-0" :class="taskDotClass(t.status)" :title="t.status"></span>
          <span class="truncate" :class="t.status === 'completed' ? 'line-through text-gray-400 dark:text-zinc-500' : ''" @mouseenter="titleIfCut($event, t.title)">{{ t.title }}</span>
        </RouterLink>
        <button v-if="editable" type="button" data-test="blocker-remove" :aria-label="`Stop waiting on ${t.title}`" :disabled="saving"
                @click="save({ removeTaskIds: [t.id] })" class="shrink-0 text-gray-400 dark:text-zinc-500 hover:text-red-500 disabled:opacity-50">
          <svg class="w-3 h-3" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2.5"><path stroke-linecap="round" d="M6 18L18 6M6 6l12 12" /></svg>
        </button>
      </span>
      <div v-if="editable && blockedBy.length < MAX_BLOCKERS" class="relative" v-click-outside="() => { picking = false }" @keydown.esc="closeOnEscape">
        <button ref="opener" type="button" data-test="blocker-add" :aria-expanded="picking" :disabled="saving" @click="picking = !picking" :class="blockedBy.length ? '' : '-ml-1.5'"
                class="flex items-center gap-1 px-1.5 py-0.5 rounded text-[11px] font-medium text-gray-500 dark:text-zinc-400 hover:text-gray-900 dark:hover:text-zinc-50 hover:bg-gray-100 dark:hover:bg-zinc-800 disabled:opacity-50 transition-colors">
          <svg class="w-3 h-3 shrink-0" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2" aria-hidden="true"><path stroke-linecap="round" stroke-linejoin="round" :d="blockedBy.length ? 'M12 5v14m-7-7h14' : WAITING_ICON" /></svg>
          {{ blockedBy.length ? 'Add' : 'Wait for a task' }}
        </button>
        <div v-if="picking" class="absolute left-0 top-full mt-1 z-50 w-72 max-w-[calc(100vw-2rem)] p-1.5 bg-white dark:bg-zinc-900 border border-gray-200 dark:border-zinc-700 rounded-xl shadow-xl">
          <BlockerPicker :exclude="exclude" @pick="(t) => save({ addTaskIds: [t.id] })" />
        </div>
      </div>
    </div>

    <div v-if="blocks.length" data-test="task-blocks" class="flex flex-wrap items-center gap-1.5 min-w-0">
      <span class="shrink-0 text-[10px] font-semibold text-gray-500 dark:text-zinc-400">Needed by</span>
      <RouterLink v-for="t in blocks" :key="t.id" :to="taskRoute(t)" data-test="needed-by-chip" :class="CHIP" class="hover:text-gray-900 dark:hover:text-white">
        <span class="w-1.5 h-1.5 rounded-full shrink-0" :class="taskDotClass(t.status)" :title="t.status"></span>
        <span class="truncate" @mouseenter="titleIfCut($event, t.title)">{{ t.title }}</span>
      </RouterLink>
    </div>
  </div>
</template>

<script setup>
import { computed, ref } from 'vue';
import { updateTaskBlockers } from '../api';
import { useToasts } from '../composables/useToasts';
import { titleIfCut } from '../composables/useAnchoredMenu';
import { MAX_BLOCKERS, mayWait, repeats, waitingLabel } from '../composables/useTaskBlockers';
import { taskRoute } from '../composables/useTaskFinder';
import { taskDotClass } from '../composables/useTaskStatusStyle';
import { WAITING_ICON } from '../utils/icons';
import BlockerPicker from './BlockerPicker.vue';

const props = defineProps({
  task: { type: Object, required: true },
  workspaceId: { type: String, required: true },
  // [{ id, workspaceId, title, status }]
  blockedBy: { type: Array, default: () => [] },
  blocks: { type: Array, default: () => [] },
  readOnly: { type: Boolean, default: false },
});
// The server's answer to a change: { task, blockedBy, blocks }.
const emit = defineEmits(['changed']);

const CHIP = 'flex items-center gap-1.5 min-w-0 max-w-64 px-1.5 py-0.5 rounded border border-gray-200 dark:border-zinc-700 text-[11px] text-gray-700 dark:text-zinc-300';

const { notifyError } = useToasts();
const picking = ref(false);
const saving = ref(false);
const opener = ref(null);

const editable = computed(() => !props.readOnly && mayWait(props.task) && !repeats(props.task));
const exclude = computed(() => [props.task.id, ...props.blockedBy.map((t) => t.id)]);

async function save(change) {
  if (saving.value) return;
  saving.value = true;
  try {
    emit('changed', await updateTaskBlockers(props.workspaceId, props.task.id, change));
  } catch (err) {
    notifyError(err.message);
  } finally {
    saving.value = false;
  }
}

// One Escape closes the menu, not the page's own panel with it.
function closeOnEscape(e) {
  if (!picking.value) return;
  e.stopPropagation();
  picking.value = false;
  opener.value.focus();
}
</script>
