<!--
  Copyright 2026 Contextual, Inc. https://agentrq.com
  This notice may not be modified or removed.
  SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial
-->

<script setup>
/**
 * The app's segmented pills (Agent | Human, ON | OFF), built on radio
 * buttons so the arrow keys move between them and a screen reader reads a
 * group. Name it with a legend, or an `aria-labelledby` on the group. The
 * default slot draws a pill's content, `{ option, on }`, for an icon beside
 * or instead of its label; `stretch` shares the full width between the pills.
 * With `:model-value` and `@update:model-value`, the parent decides.
 */
import { nextTick, useId, useTemplateRef } from 'vue'
import { CHAT_TOGGLE_TRACK, chatSegmentClass } from '../utils/formStyles'
import { useTooltipStore } from '../stores/tooltipStore'

const picked = defineModel({ type: [String, Number, Boolean], default: '' })
defineProps({
  // { value, label, test?, tip?, id? }; `test` becomes the pill's data-test,
  // `tip` the tooltip shown on pointing at it, and `id` its radio's id.
  options: { type: Array, required: true },
  uppercase: Boolean,
  // Inside the task chat: its smaller toggle, as Agent | Human there.
  chat: Boolean,
  stretch: Boolean,
  // Where a pill's tip opens.
  tipPlacement: { type: String, default: 'bottom' },
})

const name = `segment-${useId()}`
const group = useTemplateRef('group')
// Not v-model: a parent that refuses a pick leaves the clicked radio checked
// with nothing to re-render it, and a second click on it fires no change.
async function pick(option) {
  picked.value = option.value
  await nextTick()
  for (const input of group.value?.querySelectorAll('input') ?? []) input.checked = input.value === String(picked.value)
}
// The store is reached only for a pill with a tip, so a plain one needs no Pinia.
function showTip(event, option, placement) {
  if (option.tip) useTooltipStore().show(event, option.tip, placement)
}
function hideTip(option) {
  if (option.tip) useTooltipStore().hide()
}
</script>

<template>
  <div v-if="chat" ref="group" role="radiogroup" :class="[CHAT_TOGGLE_TRACK, stretch && 'w-full flex-nowrap']">
    <label v-for="option in options" :key="String(option.value)" :data-test="option.test" @mouseenter="showTip($event, option, tipPlacement)" @mouseleave="hideTip(option)" @click="hideTip(option)"
      :class="[chatSegmentClass(option.value === picked), stretch && 'flex-1']">
      <input type="radio" :id="option.id" :name="name" :value="String(option.value)" :checked="option.value === picked" class="sr-only" @change="pick(option)" @keydown.enter.prevent />
      <slot :option="option" :on="option.value === picked">{{ option.label }}</slot>
    </label>
  </div>
  <div v-else ref="group" role="radiogroup" class="flex max-w-full p-1 bg-gray-100 dark:bg-zinc-950 border border-gray-200 dark:border-zinc-800 rounded-lg"
    :class="stretch ? 'w-full' : 'w-fit'">
    <label v-for="option in options" :key="String(option.value)" :data-test="option.test" @mouseenter="showTip($event, option, tipPlacement)" @mouseleave="hideTip(option)" @click="hideTip(option)"
      class="inline-flex min-w-0 items-center justify-center gap-1 px-5 py-1.5 rounded-md text-[10px] font-semibold border cursor-pointer select-none transition-all has-[:focus-visible]:ring-2 has-[:focus-visible]:ring-gray-900/20 dark:has-[:focus-visible]:ring-white/20"
      :class="[uppercase && 'uppercase', stretch && 'flex-1', option.value === picked
        ? 'bg-white dark:bg-zinc-800 text-gray-900 dark:text-white shadow-sm border-gray-200 dark:border-zinc-700'
        : 'text-gray-500 dark:text-zinc-500 border-transparent hover:text-gray-800 dark:hover:text-zinc-300']">
      <input type="radio" :id="option.id" :name="name" :value="String(option.value)" :checked="option.value === picked" class="sr-only" @change="pick(option)" @keydown.enter.prevent />
      <slot :option="option" :on="option.value === picked">{{ option.label }}</slot>
    </label>
  </div>
</template>
