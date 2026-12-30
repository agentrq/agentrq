<!--
  Copyright 2026 Contextual, Inc. https://agentrq.com
  This notice may not be modified or removed.
  SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial
-->
<script setup>
/**
 * What the agent's terminal showed, as plain text: never Markdown or HTML,
 * since an agent's screen can hold what anyone wrote.
 */
import { computed, ref } from 'vue'
import { withClock } from '../composables/useTimeFormat'
import TerminalQuestionText from './TerminalQuestionText.vue'

const props = defineProps({
  asking: Boolean,
  question: { type: String, default: '' },
  screen: { type: String, default: '' },
  screenAt: { type: String, default: null },
  // Where the terminal is; empty while there is none to open.
  to: { type: String, default: '' },
  agent: { type: String, default: 'Claude Code' },
})

const when = computed(() => (props.screenAt
  ? new Date(props.screenAt).toLocaleTimeString([], withClock({ hour: '2-digit', minute: '2-digit' }))
  : ''))

// One line until the person opens it; the next question keeps their choice.
const questionShown = ref(false)
</script>

<template>
  <div v-if="asking" data-testid="terminal-question"
       class="px-3 py-2 border-b border-yellow-200 dark:border-yellow-900 bg-yellow-50 dark:bg-yellow-950/30 text-[11px] font-medium text-yellow-700 dark:text-yellow-400">
    <div class="flex items-center gap-2">
      <span class="w-1.5 h-1.5 shrink-0 rounded-full bg-yellow-500 animate-pulse" aria-hidden="true"></span>
      <!-- A phone keeps it on one line: the link beside it names the terminal. -->
      <span class="min-w-0 truncate">{{ agent }} is waiting for you<span :class="to ? 'hidden @min-[28rem]:inline' : ''"> in its terminal</span></span>
      <RouterLink v-if="to" :to="to" data-testid="terminal-question-open"
                  class="shrink-0 underline underline-offset-2">Open terminal</RouterLink>
      <button v-if="question" type="button" data-testid="terminal-question-toggle" :aria-expanded="questionShown"
              class="shrink-0 underline underline-offset-2" @click="questionShown = !questionShown">{{ questionShown ? 'Hide' : 'Show' }}</button>
    </div>
    <TerminalQuestionText v-if="question && questionShown" :text="question" data-testid="terminal-question-text" class="mt-1.5" />
  </div>
  <details v-else-if="screen" data-testid="terminal-last-screen"
           class="px-3 py-2 border-b border-gray-100 dark:border-zinc-800 text-[11px] font-medium text-gray-500 dark:text-zinc-400">
    <summary class="cursor-pointer select-none">Last screen of the stopped agent<template v-if="when"> · {{ when }}</template></summary>
    <pre data-testid="terminal-last-screen-text"
         class="mt-1.5 max-h-64 overflow-auto custom-scrollbar rounded-sm bg-white dark:bg-zinc-950 border border-gray-100 dark:border-zinc-800 p-2 text-[11px] leading-snug font-mono whitespace-pre-wrap break-words text-gray-800 dark:text-zinc-200 text-left">{{ screen }}</pre>
  </details>
</template>
