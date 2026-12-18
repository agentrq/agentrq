<!--
  Copyright 2026 Contextual, Inc. https://agentrq.com
  This notice may not be modified or removed.
  SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial
-->

<!-- A detail page's own actions, at the end of its title row: Edit, when
     `editLabel` is given, then Delete. Each label is the button's tooltip and
     accessible name; `editTest` and `deleteTest` are their data-test names. -->
<template>
  <div class="flex items-center gap-0.5 shrink-0">
    <button v-if="editLabel" type="button" :data-test="editTest" :aria-label="editLabel" :title="editLabel" :disabled="disabled"
      :class="BUTTON" class="hover:text-gray-700 dark:hover:text-zinc-300 hover:bg-gray-100 dark:hover:bg-zinc-800" @click="emit('edit')">
      <svg class="w-4 h-4" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2" aria-hidden="true">
        <path stroke-linecap="round" stroke-linejoin="round" d="M15.232 5.232l3.536 3.536m-2.036-5.036a2.5 2.5 0 113.536 3.536L6.5 21.036H3v-3.572L16.732 3.732z" />
      </svg>
    </button>
    <button type="button" :data-test="deleteTest" :aria-label="deleteLabel" :title="deleteLabel" :disabled="disabled"
      :class="BUTTON" class="hover:text-red-500 dark:hover:text-red-400 hover:bg-red-50 dark:hover:bg-red-500/10" @click="emit('delete')">
      <svg class="w-4 h-4" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2" aria-hidden="true">
        <path stroke-linecap="round" stroke-linejoin="round" d="M19 7l-.867 12.142A2 2 0 0116.138 21H7.862a2 2 0 01-1.995-1.858L5 7m5 4v6m4-6v6m1-10V4a1 1 0 00-1-1h-4a1 1 0 00-1 1v3M4 7h16" />
      </svg>
    </button>
  </div>
</template>

<script setup>
defineProps({
  editLabel: { type: String, default: '' },
  deleteLabel: { type: String, required: true },
  editTest: { type: String, default: '' },
  deleteTest: { type: String, default: '' },
  disabled: Boolean,
})
const emit = defineEmits(['edit', 'delete'])

const BUTTON = 'p-2 rounded-lg text-gray-400 dark:text-zinc-500 transition-colors outline-none focus-visible:ring-2 focus-visible:ring-gray-900/20 dark:focus-visible:ring-white/20 disabled:opacity-50'
</script>
