<!--
  Copyright 2027 Contextual, Inc. https://agentrq.com
  This notice may not be modified or removed.
  SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial
-->

<!-- One side of a task's links to other tasks, as a group of its Links panel:
     those it waits on, or those that need it. -->
<template>
  <div class="min-w-0">
    <span class="text-[9px] font-semibold uppercase tracking-wider text-gray-400 dark:text-zinc-500">{{ label }}</span>
    <ul v-if="tasks.length" class="mt-1 flex gap-1.5 min-w-0" :class="pinned ? 'flex-col' : 'flex-wrap'">
      <li v-for="t in tasks" :key="t.id" :data-test="chip" class="flex items-center gap-1.5 min-w-0 max-w-full px-1.5 py-0.5 rounded border border-gray-200 dark:border-zinc-700 text-[11px] text-gray-700 dark:text-zinc-300">
        <RouterLink :to="taskRoute(t)" class="flex-1 flex items-center gap-1.5 min-w-0 hover:text-gray-900 dark:hover:text-white" @click="emit('follow')">
          <span class="w-1.5 h-1.5 rounded-full shrink-0" :class="taskDotClass(t.status)" :title="t.status"></span>
          <span class="truncate" :class="t.status === 'completed' ? 'line-through text-gray-400 dark:text-zinc-500' : ''" @mouseenter="titleIfCut($event, t.title)">{{ t.title }}</span>
        </RouterLink>
        <button v-if="removable(t)" type="button" :data-test="`${name}-remove`" :aria-label="removeLabel(t)" :disabled="saving" @click="emit('remove', t)"
                class="shrink-0 p-1.5 -m-1.5 pointer-coarse:p-2 pointer-coarse:-m-2 text-gray-400 dark:text-zinc-500 hover:text-red-500 disabled:opacity-50">
          <svg class="w-3 h-3" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2.5" aria-hidden="true"><path stroke-linecap="round" d="M6 18L18 6M6 6l12 12" /></svg>
        </button>
      </li>
    </ul>
    <div v-if="canAdd" v-click-outside="() => { picking = false }" class="mt-1" @keydown.esc="closeOnEscape">
      <button ref="opener" type="button" :data-test="`${name}-add`" :aria-expanded="picking" :disabled="saving" @click="picking = !picking"
              class="flex items-center gap-1 -ml-1.5 px-1.5 py-0.5 pointer-coarse:py-1.5 rounded text-[11px] font-medium text-gray-500 dark:text-zinc-400 hover:text-gray-900 dark:hover:text-zinc-50 hover:bg-gray-100 dark:hover:bg-zinc-800 disabled:opacity-50 transition-colors">
        <svg class="w-3 h-3 shrink-0" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2" aria-hidden="true"><path stroke-linecap="round" stroke-linejoin="round" d="M12 5v14m-7-7h14" /></svg>
        Add a task
      </button>
      <div v-if="picking" ref="menu" data-test="blocker-menu" class="fixed top-0 left-0 z-50 w-72 max-w-[calc(100vw-1rem)] overflow-y-auto p-1.5 bg-white dark:bg-zinc-900 border border-gray-200 dark:border-zinc-700 rounded-xl shadow-xl">
        <BlockerPicker :exclude="exclude" :to-wait="toWait" @pick="(t) => emit('add', t)" />
      </div>
    </div>
  </div>
</template>

<script setup>
import { ref, watch } from 'vue';
import { titleIfCut, useAnchoredMenu } from '../composables/useAnchoredMenu';
import { taskRoute } from '../composables/useTaskFinder';
import { taskDotClass } from '../composables/useTaskStatusStyle';
import BlockerPicker from './BlockerPicker.vue';

const props = defineProps({
  // What its buttons are called in tests, and each of its tasks.
  name: { type: String, required: true },
  chip: { type: String, required: true },
  label: { type: String, required: true },
  // [{ id, workspaceId, title, status }]
  tasks: { type: Array, required: true },
  pinned: { type: Boolean, default: false },
  saving: { type: Boolean, default: false },
  canAdd: { type: Boolean, default: false },
  removable: { type: Function, required: true },
  removeLabel: { type: Function, required: true },
  // BlockerPicker's.
  exclude: { type: Array, required: true },
  toWait: { type: Boolean, default: false },
});
const emit = defineEmits(['add', 'remove', 'follow']);

const picking = ref(false);
const opener = ref(null);
const menu = ref(null);

const { place } = useAnchoredMenu({ open: picking, trigger: opener, menu, away: () => { picking.value = false; } });
// A task added or gone moves the button the menu hangs from.
watch(() => props.tasks, place, { flush: 'post' });
watch(() => props.canAdd, (can) => { if (!can) picking.value = false; });

// One Escape closes the menu, not the page's own panel with it.
function closeOnEscape(e) {
  if (!picking.value || e.isComposing) return;
  e.stopPropagation();
  picking.value = false;
  opener.value.focus();
}
</script>
