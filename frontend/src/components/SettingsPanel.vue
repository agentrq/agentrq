<!--
  Copyright 2026 Contextual, Inc. https://agentrq.com
  This notice may not be modified or removed.
  SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial
-->

<script setup>
/**
 * One page of settings: a single bordered panel whose fields scroll, with
 * Cancel and Save always at its bottom edge. Inside it nothing has a box of its
 * own; SettingsCategory sets the groups apart. The buttons and what is said
 * beside them go in the `actions` slot; a submit button there, or Enter in a
 * field, emits `submit`. `intro` adds to the panel's heading.
 */
import { useId } from 'vue'
import StickyActions from './StickyActions.vue'

defineProps({
  title: { type: String, required: true },
  help: { type: String, default: '' },
})
defineEmits(['submit'])
const titleId = `settings-${useId()}`

/**
 * Pressing a button or a link of the bar keeps the focus where it is until the click. Leaving a
 * field can show its error, which moves the page, and the click would miss.
 */
function keepFocus(event) {
  if (event.target.closest('button, a')) event.preventDefault()
}
</script>

<template>
  <!-- Relative, or what is there for screen readers alone makes the whole page scroll. -->
  <section :aria-labelledby="titleId" data-test="settings-panel"
    class="relative flex-1 min-w-0 min-h-0 overflow-y-auto scroll-pb-32 bg-white dark:bg-zinc-900 border border-gray-100 dark:border-zinc-800 rounded-sm shadow-sm outline-none">
    <form novalidate class="p-4 sm:p-8 flex flex-col min-h-full" @submit.prevent="$emit('submit')">
      <header class="pb-4 border-b border-line">
        <h2 :id="titleId" class="text-base/7 font-semibold text-ink">{{ title }}</h2>
        <p v-if="help" class="text-sm/6 text-quiet text-pretty">{{ help }}</p>
        <slot name="intro" />
      </header>
      <div class="@container/settings pb-6"><slot /></div>
      <StickyActions v-if="$slots.actions" @mousedown="keepFocus"><slot name="actions" /></StickyActions>
    </form>
  </section>
</template>
