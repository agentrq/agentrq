<!--
  Copyright 2026 Contextual, Inc. https://agentrq.com
  This notice may not be modified or removed.
  SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial
-->

<script setup>
/**
 * The workspace switcher, opened with `W`.
 *
 * Deliberately the same box as the task finder — same overlay, same row
 * geometry, same ↑↓/↵/Esc keys — because it answers the same shape of question
 * and a second idiom for "search a list and jump to one" would be a second
 * thing to learn. The matching lives in `useWorkspaceSwitcher`.
 *
 * What it does *not* share is the loading: the workspace list is already in the
 * store (the sidebar renders from it), so this box has nothing to fetch and no
 * loading state to show.
 */
import { computed, nextTick, ref, watch } from 'vue';
import { useRouter } from 'vue-router';

import {
  isCurrentWorkspace,
  switcherRows,
  workspaceRoute,
} from '../composables/useWorkspaceSwitcher';
import { workspaceDot } from '../composables/useWorkspaceOverview';
import { useWorkspaceStore } from '../stores/workspaceStore';
import ForkIcon from './ForkIcon.vue';

const props = defineProps({
  show: Boolean,
  /** The workspace on screen, so its row can be marked rather than hidden. */
  currentWorkspaceId: { type: String, default: '' },
  /**
   * Picking where a new task goes, for `N` away from any workspace: a pick
   * opens its task form, and archived ones, which take no tasks, are left out.
   */
  forNewTask: Boolean,
  /** Each workspace's task counts by id, the sidebar's, so its dot is the sidebar's. */
  overview: { type: Map, default: () => new Map() },
});
const emit = defineEmits(['close']);

const router = useRouter();
const workspaceStore = useWorkspaceStore();

const query = ref('');
const highlighted = ref(0);
const inputRef = ref(null);

const workspaces = computed(() =>
  props.forNewTask ? workspaceStore.workspaces.filter((w) => !w.archivedAt) : workspaceStore.workspaces
);

/**
 * Ten rather than the finder's eight: these rows are one line instead of two,
 * so ten still fits the panel without scrolling, and a switcher that shows the
 * whole list for most accounts never needs a query at all. Forks sit under
 * their parent, as in the sidebar.
 */
const results = computed(() => switcherRows(workspaces.value, query.value, 10));

// A new query highlights its first match, not the parent shown above a fork.
const firstMatch = () => Math.max(0, results.value.findIndex((row) => row.match));

const hasWorkspaces = computed(() => workspaces.value.length > 0);

watch(
  () => props.show,
  async (open) => {
    if (!open) return;
    query.value = '';
    highlighted.value = firstMatch();
    await nextTick();
    inputRef.value?.focus();
  }
);

// A shorter list can leave the highlight past the end, which would make Enter
// do nothing on a visible list.
watch(results, (rows) => {
  if (highlighted.value >= rows.length) highlighted.value = 0;
});
watch(query, () => {
  highlighted.value = firstMatch();
});

function move(delta) {
  const count = results.value.length;
  if (count === 0) return;
  highlighted.value = (highlighted.value + delta + count) % count;
}

function open(workspace) {
  emit('close');
  router.push(workspaceRoute(workspace, props.forNewTask ? 'tasks/new' : ''));
}

function submit() {
  const hit = results.value[highlighted.value];
  if (hit) open(hit.workspace);
}

const isCurrent = (workspace) => isCurrentWorkspace(workspace, props.currentWorkspaceId);
const dotOf = (ws) => workspaceDot(props.overview.get(ws.id)?.counts, ws.agentConnected === true, ws.agentAsking === true);

</script>

<template>
  <Transition name="fade">
    <div v-if="show" class="fixed inset-0 z-[150]" role="dialog" aria-modal="true" :aria-label="forNewTask ? 'New task in workspace' : 'Switch workspace'">
      <div class="fixed inset-0 bg-gray-900/60 backdrop-blur-sm" @click="emit('close')"></div>

      <div class="relative mx-auto mt-[12vh] w-[92%] max-w-xl">
        <div class="bg-white dark:bg-zinc-900 border border-gray-200 dark:border-zinc-800 rounded-xl shadow-2xl overflow-hidden">
          <!-- Query -->
          <div class="flex items-center gap-3 px-4 py-3 border-b border-gray-100 dark:border-zinc-800">
            <svg class="w-4 h-4 shrink-0 text-gray-400 dark:text-zinc-500" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2">
              <path stroke-linecap="round" stroke-linejoin="round" d="M3 7v10a2 2 0 002 2h14a2 2 0 002-2V9a2 2 0 00-2-2h-6l-2-2H5a2 2 0 00-2 2z" />
            </svg>
            <input ref="inputRef" v-model="query" type="text" autocomplete="off" spellcheck="false"
                   :placeholder="forNewTask ? 'New task in which workspace?' : 'Search workspaces by name'"
                   class="grow bg-transparent text-[14px] text-gray-900 dark:text-zinc-100 placeholder:text-gray-400 dark:placeholder:text-zinc-600 focus:outline-none"
                   @keydown.down.prevent="move(1)"
                   @keydown.up.prevent="move(-1)"
                   @keydown.enter.prevent="submit"
                   @keydown.esc.prevent="emit('close')" />
            <kbd class="shrink-0 inline-flex items-center h-5 px-1.5 leading-none text-[9px] font-black uppercase tracking-widest text-gray-400 dark:text-zinc-500 border border-gray-200 dark:border-zinc-700 rounded"><span class="[text-box:trim-both_cap_alphabetic]">Esc</span></kbd>
          </div>

          <!-- Results -->
          <ul v-if="results.length" class="max-h-80 overflow-y-auto py-1">
            <li v-for="({ workspace: ws, fork, match, label, rail }, i) in results" :key="ws.id" class="relative">
              <!-- Forks hang under the original on the workspaces page's line:
                   down from its dot, an elbow into each fork, carried on past
                   all but the last. -->
              <span v-if="rail === 'parent' || rail === 'more'" class="absolute left-[18px] bottom-0 border-l-2 border-gray-300 dark:border-zinc-700" :class="rail === 'parent' ? 'top-[calc(50%+5px)]' : 'top-0'" data-test="switcher-rail"></span>
              <span v-if="fork" class="absolute left-[18px] top-0 h-1/2 w-4 border-l-2 border-b-2 rounded-bl-sm border-gray-300 dark:border-zinc-700" data-test="switcher-elbow"></span>
              <button type="button" @click="open(ws)" @mouseenter="highlighted = i"
                      class="w-full text-left pr-4 py-2.5 flex items-center gap-3 transition-colors"
                      :class="[fork ? 'pl-10' : 'pl-4', i === highlighted ? 'bg-gray-50 dark:bg-zinc-800' : 'hover:bg-gray-50/60 dark:hover:bg-zinc-800/60']"
                      :data-test="fork ? 'switcher-nested-fork' : undefined">
                <!-- The sidebar's dot: a task waiting on you, blocked or
                     running (it blinks), otherwise the agent's state. What is
                     working is most of why you switch workspace. -->
                <span class="shrink-0 w-1.5 h-1.5 rounded-full" :class="dotOf(ws).dot" :title="dotOf(ws).label" data-test="switcher-dot"></span>
                <!-- A fork under the original: the sidebar's fork mark and short name. -->
                <ForkIcon v-if="fork" class="w-3 h-3 shrink-0 -ml-1.5 text-gray-400 dark:text-zinc-500" />
                <span class="grow min-w-0 truncate text-[13px] font-medium"
                      :class="match ? 'text-gray-900 dark:text-zinc-100' : 'text-gray-500 dark:text-zinc-400'">{{ label }}</span>
                <!-- A fork whose parent is not listed keeps the parent's name. -->
                <span v-if="ws.forkOfId && !fork" class="shrink-0 flex items-center gap-1 text-[10px] text-gray-400 dark:text-zinc-500 min-w-0 max-w-[40%]" data-test="switcher-fork">
                  <ForkIcon class="w-3 h-3 shrink-0" />
                  <span class="truncate">{{ ws.forkOf?.name ?? 'fork' }}</span>
                </span>
                <span v-if="ws.archivedAt" class="shrink-0 text-[9px] font-black uppercase tracking-widest text-amber-600/70 dark:text-amber-500/70">Archived</span>
                <span v-else-if="isCurrent(ws)" class="shrink-0 text-[9px] font-black uppercase tracking-widest text-gray-400 dark:text-zinc-500">Current</span>
              </button>
            </li>
          </ul>

          <!-- Empty states -->
          <div v-else class="px-4 py-6 text-center">
            <p v-if="!hasWorkspaces" class="text-[12px] text-gray-500 dark:text-zinc-400">
              No workspaces yet.
              <span class="block mt-1 text-gray-400 dark:text-zinc-500">Create one from the overview to switch between them.</span>
            </p>
            <p v-else class="text-[12px] text-gray-500 dark:text-zinc-400">
              No workspace matches &ldquo;{{ query }}&rdquo;.
              <span class="block mt-1 text-gray-400 dark:text-zinc-500">Names are matched anywhere, so a fragment like &ldquo;api&rdquo; finds &ldquo;payments-api&rdquo;.</span>
            </p>
          </div>

          <!-- Footer -->
          <div class="flex items-center justify-between gap-4 px-4 py-2 border-t border-gray-100 dark:border-zinc-800 bg-gray-50/50 dark:bg-zinc-800/30">
            <span class="flex items-center gap-4 shrink-0">
              <span class="text-[9px] font-black uppercase tracking-widest text-gray-400 dark:text-zinc-500">↑↓ Navigate</span>
              <span class="text-[9px] font-black uppercase tracking-widest text-gray-400 dark:text-zinc-500">↵ {{ forNewTask ? 'New task' : 'Switch' }}</span>
            </span>
            <span v-if="hasWorkspaces" class="text-[9px] text-right text-gray-400 dark:text-zinc-500 truncate">
              {{ workspaces.length }} workspace{{ workspaces.length === 1 ? '' : 's' }}
            </span>
          </div>
        </div>
      </div>
    </div>
  </Transition>
</template>

<style scoped>
.fade-enter-active, .fade-leave-active { transition: opacity 0.18s ease; }
.fade-enter-from, .fade-leave-to { opacity: 0; }
</style>
