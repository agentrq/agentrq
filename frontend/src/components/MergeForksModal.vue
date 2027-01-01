<!--
  Copyright 2027 Contextual, Inc. https://agentrq.com
  This notice may not be modified or removed.
  SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial
-->

<!-- Confirming the merge of a workspace's inactive forks, each one named. The
     folders are kept unless the box is ticked, as in the Merge dialog. -->
<script setup>
import { computed, ref, watch } from 'vue';
import ForkIcon from './ForkIcon.vue';
import ModalShell from './ModalShell.vue';
import { CANCEL_BUTTON, PRIMARY_BUTTON } from '../utils/formStyles';
import { forkShortName, mergeForksConfirmMessage } from '../composables/useWorkspaceForks';

const props = defineProps({
  // { parent, forks }, or null while closed.
  merging: { type: Object, default: null },
  busy: Boolean
});

const emit = defineEmits(['close', 'confirm']);
const deleteFolders = ref(false);
watch(() => props.merging, () => { deleteFolders.value = false; });
const forks = computed(() => props.merging?.forks ?? []);
const parent = computed(() => props.merging?.parent ?? null);
const hasFolder = computed(() => forks.value.some((f) => f.workingDirectory));
const message = computed(() => mergeForksConfirmMessage(forks.value, parent.value?.name, deleteFolders.value));
</script>

<template>
  <ModalShell :show="!!merging" :title="`Merge forks into ${parent?.name}`" data-test="merge-forks-modal" @close="emit('close')">
    <template #icon><ForkIcon class="h-5 w-5 rotate-180" /></template>
    <p data-test="merge-forks-message" class="break-words">{{ message }}</p>
    <ul data-test="merge-forks-list" class="max-h-40 overflow-y-auto rounded-sm border border-gray-200 dark:border-zinc-700 divide-y divide-gray-100 dark:divide-zinc-800">
      <li v-for="fork in forks" :key="fork.id" :title="fork.name" class="px-3 py-1.5 text-[13px] font-semibold text-gray-700 dark:text-zinc-300 truncate">{{ forkShortName(fork, parent) }}</li>
    </ul>
    <label v-if="hasFolder" class="flex items-start gap-2.5 cursor-pointer">
      <input v-model="deleteFolders" data-test="merge-forks-delete-folders" type="checkbox" :disabled="busy"
             class="mt-0.5 shrink-0 rounded-sm border-gray-300 dark:border-zinc-600" />
      <span class="text-[13px] leading-snug font-semibold text-gray-700 dark:text-zinc-300">Delete the forks' folders on the machine</span>
    </label>
    <template #footer>
      <button type="button" @click="emit('close')" :class="CANCEL_BUTTON">Cancel</button>
      <button type="button" @click="emit('confirm', hasFolder && deleteFolders)" :disabled="busy" :class="PRIMARY_BUTTON">
        {{ busy ? 'Merging…' : 'Merge' }}
      </button>
    </template>
  </ModalShell>
</template>
