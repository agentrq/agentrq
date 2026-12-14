<!--
  Copyright 2026 Contextual, Inc. https://agentrq.com
  This notice may not be modified or removed.
  SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial
-->

<!-- An icon-only button in a page's title row: 32px, the height of every
     control there (TaskViewSwitcher, ItemPicker, PageActionButton). `icon`
     names one of TOOLBAR_ICONS; `label` is its tooltip and accessible name.
     `pressed` marks the page on screen or an open toggle; `tone` colours an
     agent's state: live (green), waiting (yellow), off (grey). -->
<template>
  <button type="button" :title="label" :aria-label="label" :aria-pressed="pressed === null ? null : pressed"
          class="h-8 w-8 shrink-0 flex items-center justify-center border rounded-lg shadow-sm transition-all hover:text-black dark:hover:text-white hover:bg-gray-100 dark:hover:bg-zinc-800"
          :class="toneClass">
    <svg class="w-3.5 h-3.5" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2" aria-hidden="true"><path stroke-linecap="round" stroke-linejoin="round" :d="TOOLBAR_ICONS[icon]" /></svg>
  </button>
</template>

<script setup>
import { computed } from 'vue'
import { TOOLBAR_ICONS } from '../utils/toolbarIcons'

const props = defineProps({
  icon: { type: String, required: true, validator: (name) => name in TOOLBAR_ICONS },
  label: { type: String, required: true },
  // null: not a toggle, so no aria-pressed at all.
  pressed: { type: Boolean, default: null },
  tone: { type: String, default: '', validator: (t) => ['', 'live', 'waiting', 'off'].includes(t) },
})

const TONES = {
  live: 'text-emerald-600 dark:text-emerald-400 bg-white dark:bg-zinc-900 border-gray-100 dark:border-zinc-800',
  waiting: 'text-yellow-500 dark:text-yellow-400 bg-white dark:bg-zinc-900 border-yellow-300 dark:border-yellow-500/50',
  off: 'text-gray-400 dark:text-zinc-500 bg-white dark:bg-zinc-900 border-gray-100 dark:border-zinc-800',
}
const toneClass = computed(() => {
  if (props.pressed) return 'bg-gray-100 dark:bg-zinc-800 text-black dark:text-white border-black dark:border-white'
  return TONES[props.tone] ?? 'text-gray-500 dark:text-zinc-400 bg-white dark:bg-zinc-900 border-gray-100 dark:border-zinc-800'
})
</script>
