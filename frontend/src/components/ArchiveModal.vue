<!--
  Copyright 2026 Contextual, Inc. https://agentrq.com
  This notice may not be modified or removed.
  SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial
-->

<script setup>
defineProps({
  show: Boolean,
  workspaceName: {
    type: String,
    default: ''
  }
})

import { useFormat } from '../composables/useFormat';
import { DANGER_BUTTON, SECONDARY_BUTTON } from '../utils/formStyles';
import ModalShell from './ModalShell.vue';

const { toKebabCase } = useFormat();

const emit = defineEmits(['close', 'confirm'])

const closeModal = () => {
  emit('close')
}

const confirmArchive = () => {
  emit('confirm')
}
</script>

<template>
  <ModalShell :show="show" title="Archive Workspace" danger @close="closeModal">
    <template #icon><svg class="h-5 w-5" fill="none" viewBox="0 0 24 24" stroke="currentColor" aria-hidden="true"><path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M5 8h14M5 8a2 2 0 110-4h14a2 2 0 110 4M5 8v10a2 2 0 002 2h10a2 2 0 002-2V8m-9 4h4" /></svg></template>
    <p>
      Are you sure you want to archive <span class="text-black dark:text-white font-semibold">{{ toKebabCase(workspaceName) }}</span>?
      It will be hidden from the active workspaces list, but you can still access it via direct link.
      Event triggers and workflow steps that create tasks in it are deleted, and unarchiving does not restore them.
    </p>
    <template #footer>
      <button type="button" @click="closeModal" :class="SECONDARY_BUTTON">Cancel</button>
      <button type="button" @click="confirmArchive" :class="DANGER_BUTTON">Archive</button>
    </template>
  </ModalShell>
</template>
