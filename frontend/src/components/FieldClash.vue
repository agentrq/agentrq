<!--
  Copyright 2026 Contextual, Inc. https://agentrq.com
  This notice may not be modified or removed.
  SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial
-->

<script setup>
/**
 * Under a field that was changed both on this page and elsewhere: both values,
 * and the choice between them. Nothing is written until it is made.
 */
import { COMPACT_SECONDARY_BUTTON, HELP } from '../utils/formStyles'

defineProps({
  saved: { type: String, required: true },
  mine: { type: String, required: true },
  // Which field, where the block does not sit under it.
  name: { type: String, default: '' },
  // A whole document rather than a line: monospaced, and more of it shown.
  code: Boolean,
})
defineEmits(['keep-mine', 'use-saved'])

const VALUE = 'mt-0.5 overflow-y-auto custom-scrollbar whitespace-pre-wrap break-words text-xs font-medium text-gray-900 dark:text-zinc-100'
</script>

<template>
  <div role="status" tabindex="-1"
       class="mt-2 space-y-2 rounded-sm border-l-2 border-amber-500 pl-3 py-1 outline-none focus-visible:ring-2 focus-visible:ring-gray-900/20 dark:focus-visible:ring-white/25">
    <p class="text-xs font-bold text-gray-900 dark:text-zinc-100">{{ name ? `${name} also` : 'Also' }} changed somewhere else. Choose which to keep.</p>
    <dl class="grid grid-cols-1 sm:grid-cols-2 gap-2">
      <div class="min-w-0">
        <dt :class="HELP">Saved now</dt>
        <dd :class="[VALUE, code ? 'max-h-64 font-mono' : 'max-h-24']">{{ saved || 'Empty' }}</dd>
      </div>
      <div class="min-w-0">
        <dt :class="HELP">Yours, not saved</dt>
        <dd :class="[VALUE, code ? 'max-h-64 font-mono' : 'max-h-24']">{{ mine || 'Empty' }}</dd>
      </div>
    </dl>
    <div class="flex flex-wrap gap-2">
      <button type="button" :class="COMPACT_SECONDARY_BUTTON" @click="$emit('keep-mine')">Keep mine</button>
      <button type="button" :class="COMPACT_SECONDARY_BUTTON" @click="$emit('use-saved')">Use the saved one</button>
    </div>
  </div>
</template>
