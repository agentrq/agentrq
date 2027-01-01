<!--
  Copyright 2027 Contextual, Inc. https://agentrq.com
  This notice may not be modified or removed.
  SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial
-->

<!-- The open tasks of every workspace, searched by title or ID, to pick one
     that another task has to wait on, or is to wait on it. A picked row leaves the list, so its
     click stops here: the menu around it would take it for one outside. -->
<template>
  <div @keydown="onKeydown">
    <input ref="search" v-model="query" type="text" data-test="blocker-search" placeholder="Search tasks by title or ID" aria-label="Search tasks" autocomplete="off"
           class="w-full px-2 py-1.5 text-xs bg-gray-50 dark:bg-zinc-800/60 border border-gray-200 dark:border-zinc-700 rounded-md text-gray-900 dark:text-zinc-100 placeholder-gray-400 dark:placeholder-zinc-500 outline-none focus:border-gray-400 dark:focus:border-zinc-500" />
    <ul role="listbox" aria-label="Tasks" class="mt-1 max-h-56 overflow-y-auto custom-scrollbar">
      <li v-for="(t, i) in found" :key="t.id" role="option" :aria-selected="i === active" data-test="blocker-option" :data-value="t.id"
          @click.stop="pick(t)" @mousemove="active = i"
          :class="i === active ? 'bg-gray-100 dark:bg-zinc-800' : ''"
          class="flex items-center gap-2 px-2 py-1.5 rounded-md text-xs cursor-pointer select-none">
        <span class="w-1.5 h-1.5 rounded-full shrink-0" :class="taskDotClass(t.status)" :title="t.status"></span>
        <span class="flex-1 min-w-0 truncate font-medium text-gray-800 dark:text-zinc-100" @mouseenter="titleIfCut($event, t.title)">{{ t.title }}</span>
        <span class="shrink-0 max-w-[40%] truncate text-[10px] text-gray-400 dark:text-zinc-500">{{ taskWorkspaceName(t, workspaceStore.workspaces) }}</span>
      </li>
      <li v-if="!found.length" role="none" data-test="blocker-none" class="px-2 py-1.5 text-xs text-gray-400 dark:text-zinc-500">{{ searching ? 'Searching…' : 'No open task found' }}</li>
    </ul>
  </div>
</template>

<script setup>
import { computed, onMounted, ref, watch } from 'vue';
import { fetchGlobalTasks, getTask } from '../api';
import { titleIfCut } from '../composables/useAnchoredMenu';
import { searchCachedTasks } from '../composables/useCachedReads';
import { sharedCache } from '../composables/useCachedTasks';
import { findBlockers, OPEN_READS, WAITING_READS } from '../composables/useTaskBlockers';
import { resolveTaskById, taskWorkspaceName } from '../composables/useTaskFinder';
import { stepIndex } from '../composables/usePicker';
import { taskDotClass } from '../composables/useTaskStatusStyle';
import { useWorkspaceStore } from '../stores/workspaceStore';

const props = defineProps({
  // Ids not to offer: the task itself, and those it waits on already.
  exclude: { type: Array, default: () => [] },
  // Offers the tasks that have not started, to make the one picked wait.
  toWait: { type: Boolean, default: false },
});
const emit = defineEmits(['pick']);

const workspaceStore = useWorkspaceStore();
const search = ref(null);
const query = ref('');
const recent = ref([]);
const found = ref([]);
const active = ref(0);
const loading = ref(true);
// The query the rows answer: until a newer one's are in, Enter picks none.
const answered = ref('');
const searching = computed(() => loading.value || answered.value !== query.value);

async function lookUp(id) {
  const hit = await resolveTaskById(id, workspaceStore.workspaces.map((w) => w.id), getTask);
  return hit && { ...hit.task, workspaceId: hit.workspaceId };
}

let asked = 0;
async function run() {
  const mine = ++asked;
  const q = query.value;
  const tasks = await findBlockers(q, {
    recent: recent.value,
    exclude: props.exclude,
    toWait: props.toWait,
    // All of them: the ones not offered are dropped after.
    searchSaved: (text) => searchCachedTasks(sharedCache(), text, { limit: Infinity }),
    lookUp,
  });
  // A slower search for an older query never overwrites a newer one's answer.
  if (mine !== asked) return;
  // The same search again keeps the row the person is on.
  const on = q === answered.value && found.value[active.value]?.id;
  found.value = tasks;
  active.value = Math.max(0, tasks.findIndex((t) => t.id === on));
  answered.value = q;
}

watch([query, () => props.exclude.join()], run);

onMounted(async () => {
  search.value.focus({ preventScroll: true });
  // One that fails is left out: what this device has saved can still be searched.
  const reads = await Promise.allSettled((props.toWait ? WAITING_READS : OPEN_READS).map((status) => fetchGlobalTasks({ status, limit: 50 })));
  recent.value = reads.flatMap((r) => r.value?.tasks || []);
  loading.value = false;
  run();
});

function pick(task) {
  query.value = '';
  search.value.focus();
  emit('pick', { id: task.id, workspaceId: task.workspaceId, title: task.title, status: task.status });
}

function onKeydown(e) {
  // An input method's own keys: its Enter accepts a word.
  if (e.isComposing) return;
  if (e.key === 'ArrowDown' || e.key === 'ArrowUp') {
    e.preventDefault();
    active.value = stepIndex(active.value, e.key === 'ArrowDown' ? 1 : -1, found.value.length);
  } else if (e.key === 'Enter') {
    // Never the form's own submit.
    e.preventDefault();
    if (!searching.value && found.value[active.value]) pick(found.value[active.value]);
  }
}
</script>
