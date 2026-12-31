<!--
  Copyright 2026 Contextual, Inc. https://agentrq.com
  This notice may not be modified or removed.
  SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial
-->

<!-- A workspace at the head of its tree in the sidebar, yours or a team's:
     its name, how many in it are working, and a fold for the rows below. The
     `icon` slot is drawn in its circle, `end` before the fold, `menu` over the
     row on hover. -->
<script setup>
import { COUNT_BADGE } from '../utils/formStyles'

defineProps({
  to: { type: [String, Object], required: true },
  name: { type: String, required: true },
  open: { type: Boolean, default: false },
  /** How many work of how many, said when there is more than one. */
  working: { type: Number, default: 0 },
  of: { type: Number, default: 1 },
  queued: { type: Number, default: 0 },
  /** What the rows below are called, '' for none to fold. */
  rows: { type: String, default: '' },
  folded: { type: Boolean, default: false },
})
const emit = defineEmits(['fold'])
</script>

<template>
  <div class="relative group/row">
    <router-link :to="to" class="flex items-center gap-2 min-h-7 py-1 px-1.5 text-xs transition-all duration-150 rounded-md font-medium"
        :class="open ? 'bg-gray-200 dark:bg-zinc-800 text-black dark:text-white' : 'hover:bg-gray-200 dark:hover:bg-zinc-800 text-gray-800 dark:text-zinc-200'">
      <span class="relative size-5 shrink-0 rounded-full flex items-center justify-center bg-white dark:bg-zinc-800 border border-gray-200 dark:border-zinc-700"><slot name="icon" /></span>
      <span class="flex-1 min-w-0">
        <span class="block truncate leading-4">{{ name }}</span>
        <span v-if="of > 1" data-test="sidebar-working" class="block truncate text-[10.5px] leading-[14px] font-normal"
              :class="working ? 'text-green-700 dark:text-green-400' : 'text-gray-500 dark:text-zinc-500'">{{ working }} of {{ of }} working</span>
      </span>
      <span v-if="queued" data-test="sidebar-queued" :title="`${queued} queued for the agent`"
            :class="[COUNT_BADGE, 'shrink-0 max-md:mr-5 md:group-hover/row:opacity-0']">{{ queued }}</span>
      <!-- The menu's button comes over it on hover, and beside it on a phone. -->
      <span v-if="$slots.end" class="flex shrink-0 transition-opacity" :class="$slots.menu && 'max-md:mr-5 md:group-hover/row:opacity-0'"><slot name="end" /></span>
      <button v-if="rows" type="button" @click.prevent.stop="emit('fold')" :aria-expanded="!folded"
              :aria-label="folded ? `Show ${rows}` : `Hide ${rows}`" :title="folded ? `Show ${rows}` : `Hide ${rows}`"
              class="shrink-0 -my-1 p-[3px] rounded text-gray-400 dark:text-zinc-500 hover:text-gray-900 dark:hover:text-zinc-50">
        <svg class="w-3 h-3 transition-transform" :class="folded ? '-rotate-90' : ''" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2.5"><path stroke-linecap="round" stroke-linejoin="round" d="M19 9l-7 7-7-7" /></svg>
      </button>
    </router-link>
    <slot name="menu" />
  </div>
</template>
