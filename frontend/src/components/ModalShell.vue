<!--
  Copyright 2027 Contextual, Inc. https://agentrq.com
  This notice may not be modified or removed.
  SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial
-->

<script setup>
/**
 * Every dialog's frame: the blurred backdrop, a rounded card, the title, a ✕,
 * Escape, and the footer band the buttons sit in, Cancel first and the
 * primary last (on top on a phone). The body is the default slot; `icon`
 * draws the tile beside the title, red with `danger`. `as="form"` makes the
 * card a form, its submit emitted as `submit`. `teleport` draws it on the
 * body, for a dialog opened from inside a clipped or transformed panel;
 * `wide` gives a long read more room, and `large` a form with much to fill
 * in room on a large screen. `panel` is a reference sheet rather
 * than a question: a slim header bar with a small title and the ✕, and a body
 * slot that draws its own padded sections, as the shortcuts list. It sits
 * near the top of the screen, where a list is read, not centred. `full` is a
 * panel as wide as the screen allows, for a diagram opened to read.
 */
import { useId } from 'vue'
import { useEscapeKey } from '../composables/useEscapeKey'
import { ACTIONS } from '../utils/formStyles'

// The card keeps the sharper corner the dialogs had, so its footer band does too.
const FOOTER = ACTIONS.replace('rounded-b-xl', 'rounded-b-sm')

defineOptions({ inheritAttrs: false })

const props = defineProps({
  show: Boolean,
  title: { type: String, default: '' },
  as: { type: String, default: 'div' },
  danger: Boolean,
  teleport: Boolean,
  // A longer read, as a dialog with a second way out: 32rem rather than 28.
  wide: Boolean,
  // A form with much to fill in, as an issue report: 32rem, 48rem on a large screen.
  large: Boolean,
  panel: Boolean,
  full: Boolean,
  // On a phone, held near the top rather than centered, so the keyboard
  // opening under a field never moves it.
  anchored: Boolean,
})
const emit = defineEmits(['close', 'submit'])

const titleId = `modal-title-${useId()}`
const CLOSE = 'p-1.5 -m-1.5 rounded-lg text-gray-400 hover:text-gray-900 hover:bg-gray-100 dark:text-zinc-500 dark:hover:text-white dark:hover:bg-zinc-800 transition-colors outline-none focus-visible:ring-2 focus-visible:ring-gray-900/20 dark:focus-visible:ring-white/25'

useEscapeKey(() => {
  if (!props.show) return false
  emit('close')
})
</script>

<template>
  <Teleport to="body" :disabled="!teleport">
    <div v-if="show" class="modal-shell fixed inset-0 z-[120] flex justify-center p-4 overflow-y-auto" :class="panel ? 'items-start pt-[14vh]' : anchored ? 'items-start sm:items-center pt-[8vh] sm:pt-4' : 'items-center'"
         role="dialog" aria-modal="true" :aria-labelledby="titleId" v-bind="$attrs">
      <div data-test="modal-backdrop" class="fixed inset-0 bg-gray-900/60 backdrop-blur-sm" aria-hidden="true" @click="emit('close')"></div>
      <component :is="as" class="modal-shell-card relative w-full bg-white dark:bg-zinc-900 border border-gray-200 dark:border-zinc-800 rounded-sm shadow-2xl text-left"
                 :class="[full ? 'max-w-6xl' : large ? 'max-w-lg lg:max-w-3xl' : wide ? 'max-w-lg' : 'max-w-md', panel ? 'overflow-hidden' : anchored ? 'sm:my-auto' : 'my-auto']" @submit.prevent="emit('submit')">
        <template v-if="panel">
          <div class="flex items-center justify-between gap-4 px-5 py-4 border-b border-gray-100 dark:border-zinc-800">
            <h2 :id="titleId" class="text-[11px] font-black uppercase tracking-widest text-gray-900 dark:text-zinc-100">{{ title }}</h2>
            <button type="button" data-test="modal-close" aria-label="Close" :class="CLOSE" @click="emit('close')">
              <svg class="w-4 h-4" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2" aria-hidden="true"><path stroke-linecap="round" stroke-linejoin="round" d="M6 18L18 6M6 6l12 12" /></svg>
            </button>
          </div>
          <slot />
        </template>
        <template v-else>
        <button type="button" data-test="modal-close" aria-label="Close" @click="emit('close')"
                class="absolute top-[30px] sm:top-[34px] right-4 sm:right-5 p-1.5 rounded-lg text-gray-400 hover:text-gray-900 hover:bg-gray-100 dark:text-zinc-500 dark:hover:text-white dark:hover:bg-zinc-800 transition-colors outline-none focus-visible:ring-2 focus-visible:ring-gray-900/20 dark:focus-visible:ring-white/25">
          <svg class="w-4 h-4" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2" aria-hidden="true"><path stroke-linecap="round" stroke-linejoin="round" d="M6 18L18 6M6 6l12 12" /></svg>
        </button>
        <div class="px-6 pt-7 pb-6 sm:p-8 sm:pb-7 sm:flex sm:items-start sm:gap-4">
          <div v-if="$slots.icon" data-test="modal-icon"
               class="shrink-0 flex items-center justify-center size-10 rounded-lg border mb-4 sm:mb-0"
               :class="danger
                 ? 'bg-red-50 dark:bg-red-500/10 border-red-100 dark:border-red-500/20 text-red-600 dark:text-red-400'
                 : 'bg-gray-50 dark:bg-zinc-800 border-gray-100 dark:border-zinc-700 text-gray-700 dark:text-zinc-300'">
            <slot name="icon" />
          </div>
          <div class="min-w-0 flex-1">
            <h3 :id="titleId" class="pr-6 text-xl leading-8 font-bold text-gray-900 dark:text-zinc-50 tracking-tight break-words">{{ title }}</h3>
            <div class="mt-2 space-y-4 text-[14px] leading-relaxed text-gray-500 dark:text-zinc-400 font-medium">
              <slot />
            </div>
          </div>
        </div>
        <div v-if="$slots.footer" data-test="modal-actions" :class="FOOTER">
          <slot name="footer" />
        </div>
        </template>
      </component>
    </div>
  </Teleport>
</template>

<style scoped>
/* In only: a closed dialog is gone at once, so nothing waits on it. */
.modal-shell { animation: modal-shell-fade 0.2s ease; }
.modal-shell-card { animation: modal-shell-rise 0.3s cubic-bezier(0.16, 1, 0.3, 1); }
@keyframes modal-shell-fade { from { opacity: 0; } }
@keyframes modal-shell-rise { from { transform: scale(0.96) translateY(12px); } }
@media (prefers-reduced-motion: reduce) {
  .modal-shell, .modal-shell-card { animation: none; }
}
</style>
