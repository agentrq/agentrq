<!--
  Copyright 2026 Contextual, Inc. https://agentrq.com
  This notice may not be modified or removed.
  SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial
-->

<script setup>
/**
 * One tool call opened under its row: the command or input it was given, the
 * files it touched, what it said, and the diff of what it changed, which says
 * more than the edit's input and takes its place. Output and diffs come only
 * live, on the stream, and only from an agent that streams them; a page
 * opened later says so of a call that came from one.
 */
import { computed } from 'vue'
import DiffView from './DiffView.vue'
import { activityKind, changeOf, commandOf, isRunning, plainOutput, shortPath } from '../composables/useToolActivity'

const props = defineProps({
  call: { type: Object, required: true },
  // What the stream said of it; null when nothing came while the page was open.
  live: { type: Object, default: null },
})

const kind = computed(() => activityKind(props.call, props.live))
// A deletion or a move has no diff to lose.
const hadDiff = computed(() => kind.value === 'edit' && changeOf(props.call, props.live) === 'edit')
const command = computed(() => (kind.value === 'run' ? commandOf(props.call) : ''))
const input = computed(() => {
  try {
    return JSON.stringify(JSON.parse(props.call.inputPreview), null, 2)
  } catch {
    return props.call.inputPreview ?? ''
  }
})
const output = computed(() => plainOutput(props.live?.output || props.call.output))
const finished = computed(() => props.call.status !== 'pending' && !isRunning(props.call, props.live))
// Only a call a native agent ran unasked is stored running, completed or
// failed, so only it surely streamed; one put to a person keeps its verdict
// and may be from an agent on MCP, which streams nothing.
const streamed = computed(() => !!props.live || STREAMED.has(props.call.status))
// Each file by the end of its path, and the whole of it on hover.
const locations = computed(() => (props.live?.locations ?? []).map((l) => {
  const at = l.line ? `:${l.line}` : ''
  return { full: l.path + at, shown: shortPath(l.path) + at }
}))

const STREAMED = new Set(['running', 'completed', 'failed'])
const LABEL = 'text-[9px] font-semibold text-gray-500 dark:text-zinc-500'
const BLOCK = 'mt-0.5 text-[10px] font-mono bg-gray-50 text-gray-800 border border-gray-200 dark:bg-zinc-950 dark:text-zinc-300 dark:border-transparent p-2 rounded-sm overflow-x-auto whitespace-pre-wrap break-all max-h-72 overflow-y-auto custom-scrollbar'
const NOTE = 'text-[10px] text-gray-400 dark:text-zinc-500'
</script>

<template>
  <div class="flex flex-col gap-2.5 min-w-0 px-2 pt-1 pb-2" data-test="tool-inspector">
    <div v-if="locations.length" class="flex flex-wrap gap-1">
      <span v-for="loc in locations" :key="loc.full" data-test="tool-location" :title="loc.full"
            class="max-w-full truncate text-[10px] font-mono px-1.5 py-0.5 rounded-sm border border-gray-200 dark:border-zinc-700 text-gray-700 dark:text-zinc-300 bg-white dark:bg-zinc-900">{{ loc.shown }}</span>
    </div>
    <div v-if="command">
      <span :class="LABEL">Command</span>
      <pre :class="BLOCK" data-test="tool-command">$ {{ command }}</pre>
    </div>
    <div v-else-if="input && !live?.diff">
      <span :class="LABEL">Input</span>
      <pre :class="BLOCK" data-test="tool-input">{{ input }}</pre>
    </div>
    <div v-if="live?.diff">
      <span :class="LABEL">Changes</span>
      <DiffView class="mt-0.5" :diff="live.diff" :added="live.added ?? 0" :removed="live.removed ?? 0" />
    </div>
    <p v-else-if="hadDiff && finished && streamed" :class="NOTE" data-test="tool-diff-gone">The diff is shown only while the page is open, and is not kept.</p>
    <div v-if="output">
      <span :class="LABEL">Output</span>
      <pre :class="BLOCK" data-test="tool-output">{{ output }}</pre>
    </div>
    <p v-else-if="finished && !live && streamed" :class="NOTE" data-test="tool-output-gone">Output is shown only while the page is open, and is not kept.</p>
    <p v-else-if="finished && live" :class="NOTE" data-test="tool-no-output">No output.</p>
  </div>
</template>
