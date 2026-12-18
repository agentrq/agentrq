<!--
  Copyright 2026 Contextual, Inc. https://agentrq.com
  This notice may not be modified or removed.
  SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial
-->

<script setup>
/**
 * A list page's search, 32px like every control in its toolbar. The page
 * binds `/` to `focus()`; the key is shown inside while there is room and
 * nothing is typed. Esc clears what was typed, then leaves; ↓ asks for the
 * list's first row (`down`).
 */
import { ref } from 'vue'

const query = defineModel({ type: String, default: '' })
defineProps({
  // What it searches, for a screen reader: "Search events".
  label: { type: String, required: true },
})
const emit = defineEmits(['down'])

const input = ref(null)

function onKeydown(e) {
  if (e.key === 'ArrowDown') {
    e.preventDefault()
    emit('down')
    return
  }
  if (e.key !== 'Escape') return
  e.stopPropagation()
  if (query.value) query.value = ''
  else e.target.blur()
}

defineExpose({ focus: () => input.value.focus() })
</script>

<template>
  <label class="relative block min-w-0">
    <svg class="absolute left-2.5 top-1/2 -translate-y-1/2 w-3.5 h-3.5 text-gray-400 dark:text-zinc-500 pointer-events-none" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2" aria-hidden="true"><path stroke-linecap="round" stroke-linejoin="round" d="M21 21l-6-6m2-5a7 7 0 11-14 0 7 7 0 0114 0z" /></svg>
    <input ref="input" v-model="query" type="search" placeholder="Search" :aria-label="label" aria-keyshortcuts="/" data-test="list-search"
      class="peer w-full h-8 pl-8 pr-2 @min-[48rem]:pr-7 rounded-lg bg-white dark:bg-zinc-900 border border-gray-200 dark:border-zinc-800 text-xs text-gray-800 dark:text-zinc-100 placeholder:text-gray-400 dark:placeholder:text-zinc-500 outline-none focus:border-gray-400 dark:focus:border-zinc-600 [&::-webkit-search-cancel-button]:hidden"
      @keydown="onKeydown" />
    <kbd v-if="!query" class="absolute right-2 top-1/2 -translate-y-1/2 hidden @min-[48rem]:flex items-center justify-center w-4 h-4 rounded border border-gray-200 dark:border-zinc-700 text-[10px] text-gray-400 dark:text-zinc-500 font-sans pointer-events-none peer-focus:hidden" aria-hidden="true">/</kbd>
  </label>
</template>
