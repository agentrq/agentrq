<!--
  Copyright 2026 Contextual, Inc. https://agentrq.com
  This notice may not be modified or removed.
  SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial
-->

<script setup>
/**
 * One entry of a list of settings: a line with its name that opens in place to
 * its fields. Closed, the fields stay in the page, hidden, so what is typed or
 * uploading in them goes on. `note` is a quiet word at the end of the line. The
 * `title` slot takes the place of the name, and `beside` stands after the line,
 * for a switch that works without opening it; `after` under it, open or closed.
 */
import { useId } from 'vue'

defineProps({
  name: { type: String, required: true },
  note: { type: String, default: '' },
  // The line's heading, as the page's others go.
  heading: { type: String, default: 'h4' },
})
const open = defineModel('open', { type: Boolean, default: false })
const bodyId = `entry-${useId()}`

/** Opens for a link to a field in it, which waits for it: see goToField. */
function reveal(event) {
  if (open.value) return
  open.value = true
  event.preventDefault()
}
</script>

<template>
  <div data-test="settings-entry" @reveal="reveal" class="border-t border-line first:border-t-0">
    <div class="flex items-center gap-3">
      <component :is="heading" class="min-w-0 flex-1">
        <button type="button" data-test="settings-entry-toggle" :aria-expanded="open" :aria-controls="bodyId" @click="open = !open"
          class="group w-full min-h-11 py-2.5 flex items-center gap-3 rounded-md text-left outline-none hover:bg-gray-50 dark:hover:bg-white/5 focus-visible:ring-2 focus-visible:ring-gray-900/20 dark:focus-visible:ring-white/25">
          <svg class="size-4 shrink-0 text-quiet transition-transform motion-reduce:transition-none group-aria-expanded:rotate-90" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" aria-hidden="true"><path stroke-linecap="round" stroke-linejoin="round" d="m9 6 6 6-6 6" /></svg>
          <slot name="title"><span data-test="settings-entry-name" class="min-w-0 flex-1 truncate text-sm/6 font-medium text-ink" :title="name">{{ name }}</span></slot>
          <span v-if="note" data-test="settings-entry-note" class="max-w-[40%] pr-2 truncate font-mono text-xs text-quiet">{{ note }}</span>
        </button>
      </component>
      <slot name="beside" />
    </div>
    <slot name="after" />
    <div v-show="open" :id="bodyId" class="pb-4 @min-[40rem]/settings:pl-7"><slot /></div>
  </div>
</template>
