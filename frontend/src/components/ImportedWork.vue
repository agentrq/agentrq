<!--
  Copyright 2027 Contextual, Inc. https://agentrq.com
  This notice may not be modified or removed.
  SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial
-->

<!-- What an import has run here, by title, each opening to the full text its
     agent gets. The text is whatever the file says, so it is never rendered,
     and characters nobody would see are written out. -->
<template>
  <ul class="space-y-0.5 max-h-72 overflow-y-auto" :class="!texts && 'list-disc pl-4'">
    <li v-for="(title, i) in titles" :key="i">
      <!-- A server from before it sends no texts. -->
      <template v-if="!texts">{{ showUnseen(title) }}</template>
      <details v-else @toggle="open[i] = $event.target.open">
        <summary class="cursor-pointer">{{ showUnseen(title) }}<span v-if="notes?.[i]" class="text-gray-500 dark:text-zinc-400"> ({{ showUnseen(notes[i]) }})</span></summary>
        <pre v-if="open[i]" data-test="import-text" class="my-1 p-2 rounded-md bg-gray-100 dark:bg-zinc-800 font-mono whitespace-pre-wrap break-words">{{ showUnseen(texts[i]) || 'It has no text.' }}</pre>
      </details>
    </li>
  </ul>
</template>

<script setup>
import { reactive } from 'vue'
import { showUnseen } from '../utils/plainText'

defineProps({
  titles: { type: Array, required: true },
  texts: { type: Array, default: null },
  // What to say beside each title, such as when it runs.
  notes: { type: Array, default: null },
})

// Those opened: a file may have megabytes of text.
const open = reactive({})
</script>
