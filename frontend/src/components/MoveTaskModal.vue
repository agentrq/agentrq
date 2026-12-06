<!--
  Copyright 2026 Contextual, Inc. https://agentrq.com
  This notice may not be modified or removed.
  SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial
-->

<script setup>
import { ref, computed, watch } from 'vue';
import { useWorkspaceStore } from '../stores/workspaceStore';
import { useFormat } from '../composables/useFormat';
import { forkWorkspace } from '../api';
import { canFork, forkShortName, kebabName, MAX_WORKSPACE_NAME, workspaceTree } from '../composables/useWorkspaceForks';
import ForkIcon from './ForkIcon.vue';
import ModalShell from './ModalShell.vue';
import SegmentedControl from './SegmentedControl.vue';
import { ERROR, FIELD, LABEL, PRIMARY_BUTTON, SECONDARY_BUTTON } from '../utils/formStyles';

const props = defineProps({
  show: Boolean,
  taskTitle: { type: String, default: '' },
  currentWorkspaceId: { type: [String, Number], default: null }
});

const emit = defineEmits(['close', 'confirm']);

const LIST = 'rounded-sm border border-gray-200 dark:border-zinc-700 divide-y divide-gray-100 dark:divide-zinc-800';
const HEADING_ROW = 'py-2 text-[11px] font-medium text-gray-400 dark:text-zinc-500 bg-gray-50/60 dark:bg-zinc-800/40';
const ROW = 'w-full text-left py-2.5 text-[12px] font-medium transition-colors duration-150 outline-none focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-gray-900/30 dark:focus-visible:ring-white/30';
const FORK_ROW = 'pl-7 pr-3 flex items-center gap-2 min-w-0';
const ROW_SELECTED = 'bg-black dark:bg-white text-white dark:text-black';
const ROW_IDLE = 'bg-white dark:bg-zinc-900 text-gray-900 dark:text-zinc-100 hover:bg-gray-50 dark:hover:bg-zinc-800';

/** The destination that is not there yet: a fork made for this move. */
const NEW_FORK = '__new_fork__';

/** One list at a time: the current workspace's family, or every other workspace. */
const TABS = [
  { value: 'family', label: 'This workspace', test: 'move-tab-family' },
  { value: 'others', label: 'Other workspaces', test: 'move-tab-others' },
];

const { toKebabCase, liveKebabCase } = useFormat();
const workspaceStore = useWorkspaceStore();
const destinationWorkspaceId = ref('');
const newForkName = ref('');
const forking = ref(false);
const forkError = ref('');
const query = ref('');
const tab = ref('family');

// Named as the workspace form names a workspace: kebab-case as it is typed.
watch(newForkName, (value) => {
  const formatted = liveKebabCase(value);
  if (formatted !== value) newForkName.value = formatted;
});

const isCurrent = (w) => String(w.id) === String(props.currentWorkspaceId);
const current = computed(() => workspaceStore.getWorkspace(props.currentWorkspaceId));
const canForkHere = computed(() => canFork(current.value));

/** Every workspace that could be a destination, forks under their parent as the sidebar draws them. */
const tree = computed(() =>
  workspaceTree(
    workspaceStore.workspaces
      .filter(w => !w.archivedAt)
      .slice()
      .sort((a, b) => a.name.localeCompare(b.name, undefined, { numeric: true, sensitivity: 'base' }))
  )
);

/**
 * The group the current workspace belongs to: its own when it is a parent,
 * its parent's when it is a fork. The current workspace is not somewhere to
 * move to, but it stays as a heading, so its forks read as its forks.
 */
const familyGroup = computed(() =>
  tree.value.find(g => isCurrent(g.workspace) || g.forks.some(isCurrent)) ?? null
);

/**
 * One group as rows: its parent, then its forks. The current workspace is a
 * heading rather than a destination, so the dialog still shows where it is.
 */
function groupRows(g) {
  const parent = { kind: isCurrent(g.workspace) ? 'heading' : 'workspace', workspace: g.workspace, label: g.workspace.name };
  const forks = g.forks.map(f => ({ kind: isCurrent(f) ? 'heading' : 'fork', fork: true, workspace: f, label: forkShortName(f, g.workspace) }));
  return [parent, ...forks];
}

const selectable = (rows) => rows.some(r => r.kind !== 'heading');

/** Offered first: the current workspace's parent and forks, and a new fork of it. */
const familyRows = computed(() => {
  const rows = familyGroup.value ? groupRows(familyGroup.value) : [];
  if (canForkHere.value) rows.push({ kind: 'new' });
  return selectable(rows) ? rows : [];
});

/** Every other workspace, for the search and the scroll. */
const otherGroups = computed(() => tree.value.filter(g => g !== familyGroup.value));

/**
 * The other workspaces that match the search. A parent that matches keeps its
 * forks; a fork that matches keeps its parent above it.
 */
const otherRows = computed(() => {
  const q = query.value.trim().toLowerCase();
  const matches = (w) => w.name.toLowerCase().includes(q);
  return otherGroups.value.flatMap((g) => {
    if (!q || matches(g.workspace)) return groupRows(g);
    const forks = g.forks.filter(matches);
    return forks.length ? groupRows({ ...g, forks }) : [];
  });
});

const hasDestinations = computed(() => familyRows.value.length > 0 || otherGroups.value.length > 0);

/** The switch, only when there are both lists to switch between. */
const hasTabs = computed(() => familyRows.value.length > 0 && otherGroups.value.length > 0);
/**
 * Where the dialog opens: the family when it has a workspace to move to, the
 * others when all it offers is a new fork.
 */
const firstTab = () => (familyRows.value.some(r => r.kind === 'workspace' || r.kind === 'fork') ? 'family' : 'others');
const showFamily = computed(() => familyRows.value.length > 0 && (!hasTabs.value || tab.value === 'family'));
const showOthers = computed(() => otherGroups.value.length > 0 && (!hasTabs.value || tab.value === 'others'));

const rowValue = (r) => (r.kind === 'new' ? NEW_FORK : r.workspace.id);
const isSelected = (r) => String(destinationWorkspaceId.value) === String(rowValue(r));

watch(() => props.show, (visible) => {
  if (visible) {
    if (workspaceStore.workspaces.length === 0) {
      workspaceStore.fetchWorkspaces();
    }
    destinationWorkspaceId.value = '';
    query.value = '';
    tab.value = firstTab();
    newForkName.value = kebabName(props.taskTitle);
    forkError.value = '';
  }
});

function closeModal() {
  emit('close');
}

async function confirmMove() {
  if (!destinationWorkspaceId.value || forking.value) return;
  if (destinationWorkspaceId.value !== NEW_FORK) {
    emit('confirm', destinationWorkspaceId.value);
    return;
  }
  // Forks first and moves second, as Spin up does. A fork that was made and
  // then not moved into is still a fork, and the sidebar shows it.
  forking.value = true;
  forkError.value = '';
  try {
    const res = await forkWorkspace(props.currentWorkspaceId, { name: kebabName(newForkName.value) });
    await workspaceStore.fetchWorkspaces();
    emit('confirm', res.workspace.id);
  } catch (err) {
    forkError.value = err.message;
  } finally {
    forking.value = false;
  }
}
</script>

<template>
  <ModalShell :show="show" title="Move Task" @close="closeModal">
    <template #icon><svg class="h-5 w-5" fill="none" viewBox="0 0 24 24" stroke="currentColor" aria-hidden="true"><path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M17 8l4 4m0 0l-4 4m4-4H3" /></svg></template>
    <p>
      Move <span class="text-black dark:text-white font-semibold">{{ toKebabCase(taskTitle) }}</span> to another workspace you own.
    </p>
    <div>
      <template v-if="hasDestinations">
        <SegmentedControl v-if="hasTabs" v-model="tab" :options="TABS" stretch aria-label="Destinations" class="mb-3" data-test="move-tabs" />
        <div v-if="showFamily" data-test="move-family">
          <div :class="[LIST, 'max-h-56 overflow-y-auto']">
            <template v-for="r in familyRows" :key="r.kind === 'new' ? 'new' : r.workspace.id">
              <div v-if="r.kind === 'heading'" :class="[HEADING_ROW, r.fork ? FORK_ROW : 'px-3']">
                <ForkIcon v-if="r.fork" class="w-3 h-3 shrink-0 opacity-60" />
                <span class="truncate">{{ r.label }} <span class="text-[10px]">(this workspace)</span></span>
              </div>
              <button v-else-if="r.kind === 'new'" type="button" data-test="move-new-fork"
                      @click="destinationWorkspaceId = NEW_FORK"
                      :class="[ROW, 'px-3 font-semibold flex items-center gap-2', isSelected(r) ? ROW_SELECTED : 'bg-white dark:bg-zinc-900 text-gray-700 dark:text-zinc-300 hover:bg-gray-50 dark:hover:bg-zinc-800']">
                <ForkIcon class="w-3 h-3 shrink-0" />
                New fork of this workspace…
              </button>
              <button v-else type="button" :data-test="r.kind === 'fork' ? 'move-fork' : null"
                      @click="destinationWorkspaceId = r.workspace.id"
                      :class="[ROW, r.fork ? FORK_ROW : 'px-3', isSelected(r) ? ROW_SELECTED : ROW_IDLE]">
                <ForkIcon v-if="r.fork" class="w-3 h-3 shrink-0 opacity-60" />
                <span class="truncate">{{ r.label }}</span>
              </button>
            </template>
          </div>
          <div v-if="destinationWorkspaceId === NEW_FORK" class="mt-3">
            <label for="move-fork-name" :class="LABEL">Fork name</label>
            <input id="move-fork-name" v-model="newForkName" type="text" :maxlength="MAX_WORKSPACE_NAME"
                   spellcheck="false" autocapitalize="off" autocorrect="off"
                   :class="['mt-1.5', FIELD]" />
          </div>
        </div>
        <div v-if="showOthers" data-test="move-others">
          <input v-model="query" type="text" data-test="move-search" placeholder="Search workspaces" aria-label="Search workspaces"
                 autocomplete="off" spellcheck="false" autocapitalize="off" autocorrect="off"
                 :class="['mb-2', FIELD]" />
          <div v-if="otherRows.length" :class="[LIST, 'max-h-56 overflow-y-auto']">
            <template v-for="r in otherRows" :key="r.workspace.id">
              <button type="button" :data-test="r.kind === 'fork' ? 'move-fork' : null"
                      @click="destinationWorkspaceId = r.workspace.id"
                      :class="[ROW, r.fork ? FORK_ROW : 'px-3', isSelected(r) ? ROW_SELECTED : ROW_IDLE]">
                <ForkIcon v-if="r.fork" class="w-3 h-3 shrink-0 opacity-60" />
                <span class="truncate">{{ r.label }}</span>
              </button>
            </template>
          </div>
          <p v-else class="text-[11px] text-gray-500 dark:text-zinc-500">No workspace matches “{{ query.trim() }}”.</p>
        </div>
      </template>
      <p v-else class="mt-2 text-[11px] text-gray-500 dark:text-zinc-500">
        No other workspaces available to move this task to.
      </p>
      <p v-if="forkError" :class="['mt-2', ERROR]">{{ forkError }}</p>
    </div>
    <template #footer>
      <button type="button" @click="closeModal" :class="SECONDARY_BUTTON">Cancel</button>
      <button type="button" @click="confirmMove" :disabled="!destinationWorkspaceId || forking || (destinationWorkspaceId === NEW_FORK && !kebabName(newForkName))"
              :class="PRIMARY_BUTTON">
        {{ forking ? 'Forking…' : destinationWorkspaceId === NEW_FORK ? 'Fork and move' : 'Move' }}
      </button>
    </template>
  </ModalShell>
</template>
