<!--
  Copyright 2026 Contextual, Inc. https://agentrq.com
  This notice may not be modified or removed.
  SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial
-->

<!-- A Pro entry's note (src/proEntries.js): what the feature is, and the mail
     link that asks about AgentRQ Pro. Its panel is the entry's own. -->
<template>
  <p :id="id" data-test="pro-note-text" class="px-2 pt-1.5 pb-2 text-xs leading-5 text-gray-600 dark:text-zinc-300">{{ entry.note }}</p>
  <a :href="proMailto(entry)" data-test="pro-ask" @click="$emit('follow')"
     class="w-full flex items-center gap-2 px-2 py-1.5 rounded-md text-left text-xs font-medium text-gray-900 dark:text-white hover:bg-gray-100 dark:hover:bg-zinc-800 transition-colors outline-none focus-visible:ring-1 focus-visible:ring-inset focus-visible:ring-gray-400 dark:focus-visible:ring-zinc-500">
    <svg class="w-3.5 h-3.5 shrink-0" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2"><path stroke-linecap="round" stroke-linejoin="round" d="M3 8l7.89 5.26a2 2 0 002.22 0L21 8M5 19h14a2 2 0 002-2V7a2 2 0 00-2-2H5a2 2 0 00-2 2v10a2 2 0 002 2z" /></svg>
    {{ PRO_ASK_LABEL }}
  </a>
</template>

<script setup>
import { PRO_ASK_LABEL, proMailto } from '../proEntries';

defineProps({
  entry: { type: Object, required: true },
  // The note's id, which its panel is described by.
  id: { type: String, required: true },
});
defineEmits(['follow']);
</script>
