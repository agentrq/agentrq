<!--
  Copyright 2026 Contextual, Inc. https://agentrq.com
  This notice may not be modified or removed.
  SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial
-->

<script setup>
/**
 * One group of a flat list: its name in sentence case and a plain count,
 * a button that folds it, then its rows. `hint` says, quietly beside the
 * name, what puts a row in it; the `icon` slot draws the group's mark before
 * its name, and the `end` slot holds the group's own button, at the row's end.
 * A long name (a workspace's) is cut short, whole in its tooltip.
 */
import { useId } from 'vue'

defineProps({
  label: { type: String, required: true },
  count: { type: Number, required: true },
  hint: { type: String, default: '' },
})
const folded = defineModel('folded', { type: Boolean, default: false })
const id = useId()
</script>

<template>
  <section :aria-labelledby="id" data-test="list-group">
    <div class="flex items-center gap-2 min-w-0">
      <button :id="id" type="button" data-test="list-group-toggle" :aria-expanded="folded ? 'false' : 'true'"
        class="flex items-center gap-2 h-8 px-2 min-w-0 rounded-md text-xs text-gray-800 dark:text-zinc-200 hover:bg-gray-50 dark:hover:bg-zinc-800/40 outline-none focus-visible:bg-gray-100 dark:focus-visible:bg-zinc-800/60"
        @click="folded = !folded">
        <svg class="w-3 h-3 shrink-0 text-gray-400 dark:text-zinc-500 transition-transform motion-reduce:transition-none" :class="folded ? '-rotate-90' : ''" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2.5" aria-hidden="true"><path stroke-linecap="round" stroke-linejoin="round" d="M19 9l-7 7-7-7" /></svg>
        <slot name="icon" />
        <span class="min-w-0 truncate font-semibold [text-box:trim-both_cap_alphabetic] py-1 -my-1" :title="label" data-test="list-group-name">{{ label }}</span>
        <span class="shrink-0 text-gray-400 dark:text-zinc-500 tabular-nums [text-box:trim-both_cap_alphabetic]" data-test="list-group-count">{{ count }}</span>
      </button>
      <span v-if="hint" :title="hint" class="min-w-0 truncate text-[11px] text-gray-400 dark:text-zinc-500 [text-box:trim-both_cap_alphabetic] py-1 -my-1" data-test="list-group-hint">{{ hint }}</span>
      <div v-if="$slots.end" class="ml-auto shrink-0 flex items-center gap-2 pr-2"><slot name="end" /></div>
    </div>
    <div v-if="!folded" class="mt-0.5">
      <slot />
    </div>
  </section>
</template>
