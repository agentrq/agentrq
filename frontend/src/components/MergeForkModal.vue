<!--
  Copyright 2026 Contextual, Inc. https://agentrq.com
  This notice may not be modified or removed.
  SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial
-->

<!-- Confirming a merge: what stops, what moves, what is removed, and the folder
     that is left behind. Laid out like the Move Task dialog. -->
<script setup>
import { computed, ref, watch } from 'vue';
import ForkIcon from './ForkIcon.vue';
import ModalShell from './ModalShell.vue';
import { PRIMARY_BUTTON, SECONDARY_BUTTON } from '../utils/formStyles';
import { mergeConfirmMessage } from '../composables/useWorkspaceForks';

const props = defineProps({
  fork: { type: Object, default: null },
  parentName: { type: String, default: '' },
  busy: Boolean
});

const emit = defineEmits(['close', 'confirm']);
const deleteFolder = ref(false);
// Each merge starts with the folder kept; deleting it is never carried over.
watch(() => props.fork, () => { deleteFolder.value = false; });
const hasFolder = computed(() => !!props.fork?.workingDirectory);
const message = computed(() => mergeConfirmMessage(props.fork, props.parentName, deleteFolder.value));
</script>

<template>
  <ModalShell :show="!!fork" :title="`Merge into ${parentName}`" data-test="merge-modal" @close="emit('close')">
    <template #icon><ForkIcon class="h-5 w-5 rotate-180" /></template>
    <p data-test="merge-message" class="break-words">{{ message }}</p>
    <label v-if="hasFolder" class="flex items-start gap-2.5 cursor-pointer">
      <input v-model="deleteFolder" data-test="merge-delete-folder" type="checkbox" :disabled="busy"
             class="mt-0.5 shrink-0 rounded-sm border-gray-300 dark:border-zinc-600" />
      <span class="text-[13px] leading-snug font-semibold text-gray-700 dark:text-zinc-300">Delete the fork's folder on the machine</span>
    </label>
    <template #footer>
      <button type="button" @click="emit('close')" :class="SECONDARY_BUTTON">Cancel</button>
      <button type="button" @click="emit('confirm', hasFolder && deleteFolder)" :disabled="busy" :class="PRIMARY_BUTTON">
        {{ busy ? 'Merging…' : 'Merge' }}
      </button>
    </template>
  </ModalShell>
</template>
