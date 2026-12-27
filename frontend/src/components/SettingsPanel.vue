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
 * field, emits `submit`. A page without them, or with a bar of its own, is no
 * form. `intro` adds to the panel's heading.
 */
import { useId } from 'vue'
import HelpText from './HelpText.vue'
import StickyActions from './StickyActions.vue'

defineProps({
  title: { type: String, required: true },
  // Its name in the config, as `smtp`; always shown.
  name: { type: String, default: '' },
  help: { type: String, default: '' },
  // The rest of the help, behind "More".
  more: { type: String, default: '' },
})
defineEmits(['submit'])
const titleId = `settings-${useId()}`

/**
 * Pressing a button or a link keeps the focus where it is until the click. Leaving a
 * field can show its error, which moves what is below it, and the click would miss.
 */
function keepFocus(event) {
  const button = event.target.closest('button, a')
  if (button) event.preventDefault()
  return button
}

/** Among the settings the button takes the focus with its click, as any button does. */
function delayFocus(event) {
  keepFocus(event)?.addEventListener('click', ({ currentTarget }) => currentTarget.focus(), { capture: true, once: true })
}
</script>

<template>
  <!-- Relative, or what is there for screen readers alone makes the whole page scroll. A field
       gone to stops above the bar, which is tallest on a phone. -->
  <section :aria-labelledby="titleId" data-test="settings-panel"
    class="relative flex-1 min-w-0 min-h-0 overflow-y-auto scroll-pb-64 sm:scroll-pb-32 bg-white dark:bg-zinc-900 border border-gray-100 dark:border-zinc-800 rounded-sm shadow-sm outline-none">
    <component :is="$slots.actions ? 'form' : 'div'" :novalidate="$slots.actions && ''" class="p-4 sm:p-8 flex flex-col min-h-full" @submit.self.prevent="$emit('submit')">
      <header class="pb-4 border-b border-line">
        <h2 :id="titleId" class="text-base/7 font-semibold text-ink">{{ title }}</h2>
        <p v-if="name" data-test="setting-name" class="font-mono text-[10px]/4 text-quiet">{{ name }}</p>
        <HelpText v-if="help" :key="help" data-test="panel-help" class="text-sm/6" :help="help" :more="more" :label="title" />
        <slot name="intro" />
      </header>
      <div class="@container/settings flex-1 flex flex-col" :class="$slots.actions && 'pb-6'" @mousedown="delayFocus"><slot /></div>
      <StickyActions v-if="$slots.actions" @mousedown="keepFocus"><slot name="actions" /></StickyActions>
    </component>
  </section>
</template>
