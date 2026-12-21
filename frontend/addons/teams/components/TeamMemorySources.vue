<!--
  Copyright 2026 Contextual, Inc. https://agentrq.com
  This notice may not be modified or removed.
  SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial
-->
<!-- Whose memory a workspace's memory page reads, in a team workspace: yours,
     or a teammate's, read-only, the way their agent wrote it; and whether
     your agent's index lists theirs. Teams' memory source (index.js). -->
<template>
  <div v-if="teammates.length" data-test="memory-sources" role="tablist" aria-label="Whose memory" class="ml-1 flex flex-wrap gap-1.5">
    <button v-for="s in sources" :key="s.workspaceId" type="button" role="tab" data-test="memory-source"
            :aria-selected="source === s.workspaceId" @click="pick(s.workspaceId)"
            :class="[s.workspaceId ? 'pl-1' : 'pl-2.5', source === s.workspaceId
              ? 'bg-gray-900 dark:bg-white text-white dark:text-zinc-900 border-gray-900 dark:border-white'
              : 'bg-white dark:bg-zinc-900 text-gray-600 dark:text-zinc-300 border-gray-200 dark:border-zinc-700 hover:border-gray-300 dark:hover:border-zinc-600']"
            class="flex items-center gap-1.5 max-w-full pr-2.5 py-1 rounded-lg border text-[11px] font-bold transition-colors">
      <OwnerAvatar v-if="s.workspaceId" :owner="s" size="sm" />
      <span class="truncate">{{ s.label }}</span>
    </button>
  </div>

  <!-- The same choice as the Sharing tab's: whether your agent's index
       lists this teammate's memory. Reading it here is not affected. -->
  <div v-if="selected" data-test="memory-source-include" class="ml-1 flex items-center gap-3">
    <ToggleSwitch data-test="memory-source-switch" :model-value="selected.included" :aria-label="`Your agent reads ${selected.label}'s memory`" :disabled="pending" @update:model-value="toggleIncluded" />
    <p class="text-[11px] text-gray-500 dark:text-zinc-400 font-medium">
      {{ selected.included ? `Your agent reads ${selected.label}'s memory.` : `Your agent leaves ${selected.label}'s memory out.` }}
    </p>
  </div>
</template>

<script setup>
import { computed, onMounted, ref, watch } from 'vue';
import { listTeammateMemories, setTeammateMemory } from '../api';
import { useToasts } from '../../../src/composables/useToasts';
import { onWebMCPChange } from '../../../src/composables/useWebMCPChanges';
import OwnerAvatar from '../../../src/components/OwnerAvatar.vue';
import ToggleSwitch from '../../../src/components/ToggleSwitch.vue';

const props = defineProps({
  workspaceId: { type: String, required: true },
  // The teammate's workspace being read, or '' for this workspace's own.
  source: { type: String, default: '' },
});
const emit = defineEmits(['update:source']);

const teammates = ref([]);
const sources = computed(() => [
  { workspaceId: '', label: 'Yours' },
  ...teammates.value.map((t) => ({ ...t, label: t.name || 'A member' })),
]);
const selected = computed(() => sources.value.find((s) => s.workspaceId && s.workspaceId === props.source));
const pending = ref(false);
const { notifyError } = useToasts();

const pick = (workspaceId) => emit('update:source', workspaceId);

/** Includes the selected teammate in your agent's index, or leaves them out:
 *  every row of theirs at once, and back if the server refuses. */
async function toggleIncluded() {
  const { userId } = selected.value;
  const want = !selected.value.included;
  const set = (v) => { for (const t of teammates.value) if (t.userId === userId) t.included = v; };
  set(want);
  pending.value = true;
  try {
    await setTeammateMemory(props.workspaceId, userId, want);
  } catch (err) {
    set(!want);
    notifyError(err.message);
  } finally {
    pending.value = false;
  }
}

// Quiet: without a team, or when the list fails, the page is just yours,
// and so is a teammate's page once they are no longer listed.
async function loadTeammates() {
  try {
    teammates.value = (await listTeammateMemories(props.workspaceId))?.teammates || [];
  } catch {
    teammates.value = [];
  }
  if (props.source && !selected.value) pick('');
}

function reset() {
  teammates.value = [];
  loadTeammates();
}

onMounted(reset);
watch(() => props.workspaceId, reset);
onWebMCPChange(loadTeammates);
</script>
