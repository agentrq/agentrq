<!--
  Copyright 2027 Contextual, Inc. https://agentrq.com
  This notice may not be modified or removed.
  SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial
-->

<script setup>
const props = defineProps({
  show: Boolean,
  title: {
    type: String,
    default: 'Delete Task'
  },
  taskTitle: {
    type: String,
    default: ''
  },
  message: {
    type: String,
    default: ''
  },
  confirmLabel: {
    type: String,
    default: 'Delete'
  },
  // When set, the confirm button waits until this is typed: for what cannot
  // be undone and takes others' work with it, like deleting a team.
  confirmText: {
    type: String,
    default: ''
  },
  // A gentler way out offered beside the delete, as "Archive instead".
  alternativeLabel: {
    type: String,
    default: ''
  }
})

import { ref, watch } from 'vue';
import { useFormat } from '../composables/useFormat';
import { CANCEL_BUTTON, DANGER_BUTTON, FIELD, SECONDARY_BUTTON } from '../utils/formStyles';
import ModalShell from './ModalShell.vue';
const { toKebabCase } = useFormat();

const emit = defineEmits(['close', 'confirm', 'alternative'])
const typed = ref('')
const cancel = ref(null)
// For who opens it from the keyboard: the question takes the focus, at its harmless answer.
defineExpose({ focus: () => cancel.value.focus() })
// Empty each time it opens, so a name typed once is not still there.
watch(() => props.show, () => { typed.value = '' })

const closeModal = () => {
  emit('close')
}

const confirmDelete = () => {
  if (props.confirmText && typed.value !== props.confirmText) return
  emit('confirm')
}
</script>

<template>
  <!-- A third button needs the wider dialog, or its words break in two. -->
  <ModalShell :show="show" :title="title" danger :wide="!!alternativeLabel" @close="closeModal">
    <!-- A bin, unless what is confirmed is not a delete: a restart or a stop
         brings its own icon. -->
    <template #icon><slot name="icon"><svg class="h-5 w-5" fill="none" viewBox="0 0 24 24" stroke="currentColor" aria-hidden="true"><path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M19 7l-.867 12.142A2 2 0 0116.138 21H7.862a2 2 0 01-1.995-1.858L5 7m5 4v6m4-6v6m1-10V4a1 1 0 00-1-1h-4a1 1 0 00-1 1v3M4 7h16" /></svg></slot></template>
    <!-- What is deleted, when a sentence is not enough to say it. -->
    <slot>
      <p v-if="message">{{ message }}</p>
      <p v-else>
        Are you sure you want to delete <span class="text-black dark:text-white font-semibold">{{ toKebabCase(taskTitle) }}</span>? This action cannot be undone.
      </p>
    </slot>
    <label v-if="confirmText" class="block">
      <span class="block text-[12px] text-gray-500 dark:text-zinc-400 font-medium mb-1.5">Type <span class="font-semibold text-gray-900 dark:text-white">{{ confirmText }}</span> to confirm.</span>
      <input v-model="typed" data-test="confirm-text" type="text" autocomplete="off" spellcheck="false" :aria-label="`Type ${confirmText} to confirm`"
             :class="FIELD" />
    </label>
    <template #footer>
      <button ref="cancel" type="button" @click="closeModal" :class="CANCEL_BUTTON">Cancel</button>
      <button v-if="alternativeLabel" type="button" data-test="delete-alternative" @click="emit('alternative')" :class="SECONDARY_BUTTON" class="whitespace-nowrap">{{ alternativeLabel }}</button>
      <button type="button" @click="confirmDelete" :disabled="!!confirmText && typed !== confirmText" :class="DANGER_BUTTON" class="whitespace-nowrap">
        {{ confirmLabel }}
      </button>
    </template>
  </ModalShell>
</template>
