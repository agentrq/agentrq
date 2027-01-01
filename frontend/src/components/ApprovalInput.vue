<!--
  Copyright 2027 Contextual, Inc. https://agentrq.com
  This notice may not be modified or removed.
  SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial
-->
<script setup>
/**
 * What an approval card asks to run: the command, path or address with its line
 * breaks, then every other argument. All of it is text, never Markdown or HTML.
 * A long one is folded, and says how much is hidden.
 */
import { computed, ref } from 'vue'
import { CARD_ROWS, cutInput, foldedOnCard } from '../composables/useToolInput'
import CopiedIcon from './CopiedIcon.vue'
import CodeText from './CodeText'

const props = defineProps({
  // As readToolInput answers it.
  input: { type: Object, required: true },
  copied: Boolean,
})
// `copy` for the button beside the first block, `opened` when a fold is opened.
const emit = defineEmits(['copy', 'opened'])

const open = ref(false)
const cut = computed(() => [cutInput(props.input.main, CARD_ROWS), cutInput(props.input.args, CARD_ROWS)])
const foldable = computed(() => foldedOnCard(props.input))

function toggle() {
  open.value = !open.value
  if (open.value) emit('opened')
}

const blocks = computed(() => [
  { key: 'main', label: props.input.label, text: open.value ? props.input.main : cut.value[0].text },
  { key: 'args', label: props.input.main ? 'Other arguments' : 'Arguments', text: open.value ? props.input.args : cut.value[1].text },
].filter((b) => b.text))
</script>

<template>
  <div class="flex flex-col gap-2 min-w-0">
    <div v-for="(block, i) in blocks" :key="block.key" class="min-w-0">
      <span class="text-[9px] font-semibold text-gray-500 dark:text-zinc-500">{{ block.label }}</span>
      <div class="relative mt-0.5">
        <pre :data-test="`approval-${block.key}`"
             class="text-[10px] p-3 font-mono bg-gray-50 text-gray-800 border border-gray-200 dark:bg-zinc-950 dark:text-zinc-300 dark:border-transparent pr-8 rounded-sm overflow-x-auto whitespace-pre-wrap break-all custom-scrollbar"><CodeText :text="block.text" /></pre>
        <button v-if="i === 0" type="button" @click.stop="emit('copy')" title="Copy"
                class="absolute top-1.5 right-1.5 p-1 rounded bg-white/80 hover:bg-gray-200 text-gray-500 hover:text-gray-900 dark:bg-black/40 dark:hover:bg-black/60 dark:text-zinc-400 dark:hover:text-white transition-colors">
          <svg v-if="!copied" class="w-2.5 h-2.5" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2"><rect x="9" y="9" width="13" height="13" rx="2"/><path d="M5 15H4a2 2 0 01-2-2V4a2 2 0 012-2h9a2 2 0 012 2v1"/></svg>
          <CopiedIcon v-else class="w-2.5 h-2.5 text-gray-900 dark:text-white" />
        </button>
      </div>
    </div>
    <button v-if="foldable" type="button" @click.stop="toggle" data-test="approval-fold" :aria-expanded="open"
            class="self-start text-[10px] font-semibold text-gray-600 dark:text-zinc-400 underline underline-offset-2 hover:text-gray-900 dark:hover:text-white">
      {{ open ? 'Fold' : 'Show all of it' }}
    </button>
  </div>
</template>
