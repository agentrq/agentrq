<!--
  Copyright 2027 Contextual, Inc. https://agentrq.com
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
 * `sticky` keeps the name in view while the group's rows scroll under it.
 * `quietFold` leaves out the arrow before the name: one shows after the count, only while
 * the group is folded. `bare` shows the rows alone, where the page's own title
 * already names them. `caps` is the look of a task list: small grey capitals and the count in a pill.
 */
import { useId } from 'vue'
import { COUNT_BADGE } from '../utils/formStyles'

defineProps({
  label: { type: String, required: true },
  count: { type: Number, required: true },
  hint: { type: String, default: '' },
  sticky: { type: Boolean, default: false },
  quietFold: { type: Boolean, default: false },
  bare: { type: Boolean, default: false },
  caps: { type: Boolean, default: false },
})
const folded = defineModel('folded', { type: Boolean, default: false })
const id = useId()
</script>

<template>
  <section :aria-labelledby="bare ? undefined : id" :aria-label="bare ? label : undefined" data-test="list-group">
    <div v-if="!bare" class="flex items-center gap-2 min-w-0" :class="sticky && 'sticky top-0 z-10 page-surface'">
      <button :id="id" type="button" data-test="list-group-toggle" :aria-expanded="folded ? 'false' : 'true'"
        class="flex items-center gap-2 h-8 px-2 min-w-0 rounded-md text-xs text-gray-800 dark:text-zinc-200 hover:bg-gray-50 dark:hover:bg-zinc-800/40 outline-none focus-visible:bg-gray-100 dark:focus-visible:bg-zinc-800/60"
        @click="folded = !folded">
        <svg v-if="!quietFold" class="w-3 h-3 shrink-0 text-gray-400 dark:text-zinc-500 transition-transform motion-reduce:transition-none" :class="folded ? '-rotate-90' : ''" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2.5" aria-hidden="true"><path stroke-linecap="round" stroke-linejoin="round" d="M19 9l-7 7-7-7" /></svg>
        <slot name="icon" />
        <span class="min-w-0 truncate font-semibold [text-box:trim-both_cap_alphabetic] py-1 -my-1" :class="caps && 'text-[10px] uppercase tracking-widest text-gray-500 dark:text-zinc-400'" :title="label" data-test="list-group-name">{{ label }}</span>
        <span :class="caps ? [COUNT_BADGE, 'shrink-0'] : 'shrink-0 text-gray-400 dark:text-zinc-500 tabular-nums [text-box:trim-both_cap_alphabetic]'" data-test="list-group-count">{{ count }}</span>
        <svg v-if="quietFold && folded" class="w-3 h-3 shrink-0 -rotate-90 text-gray-400 dark:text-zinc-500" data-test="list-group-folded" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2.5" aria-hidden="true"><path stroke-linecap="round" stroke-linejoin="round" d="M19 9l-7 7-7-7" /></svg>
      </button>
      <span v-if="hint" :title="hint" class="min-w-0 truncate text-[11px] text-gray-400 dark:text-zinc-500 [text-box:trim-both_cap_alphabetic] py-1 -my-1" data-test="list-group-hint">{{ hint }}</span>
      <div v-if="$slots.end" class="ml-auto shrink-0 flex items-center gap-2 pr-2"><slot name="end" /></div>
    </div>
    <div v-if="bare || !folded" class="mt-0.5">
      <slot />
    </div>
  </section>
</template>
