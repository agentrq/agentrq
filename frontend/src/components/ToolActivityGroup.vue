<!--
  Copyright 2026 Contextual, Inc. https://agentrq.com
  This notice may not be modified or removed.
  SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial
-->

<script setup>
/**
 * The tool calls of one turn in the chat. Folded, one sentence of what it
 * did; open, a row per call, each opening its inspector. While the turn runs,
 * the call running now is a live row under it. A turn with a call that failed,
 * was refused or waits on a person opens by itself.
 */
import { computed, ref } from 'vue'
import ToolCallInspector from './ToolCallInspector.vue'
import { groupTitle, isRunning, isUnsettled, liveLabel, rowLabel, activityKind, filesOf, visibleCalls } from '../composables/useToolActivity'

const props = defineProps({
  // { key, calls, startedAt, endedAt, running }
  group: { type: Object, required: true },
  // The streamed activity, by call id.
  live: { type: Object, default: () => ({}) },
  visibility: { type: String, default: 'all' },
  now: { type: Number, default: () => Date.now() },
})
const emit = defineEmits(['inspect'])

// null until the person folds or opens it: until then it follows its calls.
const chosen = ref(null)
const unsettled = computed(() => props.group.calls.some(isUnsettled))
const open = computed(() => chosen.value ?? unsettled.value)
const title = computed(() => groupTitle(props.group, props.live, props.now))
const rows = computed(() => visibleCalls(props.group.calls, props.visibility))
const current = computed(() => (props.group.running ? props.group.calls.findLast((c) => isRunning(c, props.live[c.id])) : null))
const inspected = ref(null)

function toggle() {
  chosen.value = !open.value
}

function inspect(call) {
  inspected.value = inspected.value === call.id ? null : call.id
  if (inspected.value) emit('inspect', call)
}

const STATUS = {
  failed: ['Failed', 'text-red-600 dark:text-red-500'],
  denied: ['Denied', 'text-red-600 dark:text-red-500'],
  deny: ['Denied', 'text-red-600 dark:text-red-500'],
  cancelled: ['Stopped', 'text-gray-500 dark:text-zinc-400'],
  pending: ['Waiting for you', 'text-amber-600 dark:text-amber-500'],
}
const RUNNING = ['Running', 'text-gray-500 dark:text-zinc-400']
const status = (call) => (isRunning(call, props.live[call.id]) ? RUNNING : STATUS[call.status] ?? null)
const counts = (call) => props.live[call.id]?.diff ? props.live[call.id] : null
</script>

<template>
  <div v-if="visibility !== 'hideAll'" class="w-full min-w-0 ml-1 pl-3 border-l-2 border-gray-200 dark:border-zinc-700" data-test="tool-activity-group">
    <button type="button" @click="toggle" :aria-expanded="open" data-test="tool-activity-toggle"
            class="flex items-center gap-1.5 w-full min-w-0 text-left text-[11px] font-medium text-gray-500 dark:text-zinc-400 hover:text-gray-800 dark:hover:text-zinc-200 transition-colors">
      <svg class="w-3 h-3 shrink-0 transition-transform" :class="open ? 'rotate-90' : ''" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2.5" aria-hidden="true"><path stroke-linecap="round" stroke-linejoin="round" d="M9 5l7 7-7 7" /></svg>
      <span class="truncate" data-test="tool-activity-title">{{ title }}</span>
    </button>

    <div v-if="current && !open" class="mt-1.5 flex items-center gap-2 min-w-0 text-[11px] text-gray-600 dark:text-zinc-300" data-test="tool-activity-live">
      <span class="w-1.5 h-1.5 shrink-0 rounded-full bg-gray-400 dark:bg-zinc-500 animate-pulse" aria-hidden="true"></span>
      <span class="truncate">{{ liveLabel(current, live[current.id]) }}</span>
    </div>

    <ul v-if="open" class="mt-1.5 flex flex-col gap-0.5 min-w-0">
      <li v-for="call in rows" :key="call.id" class="min-w-0" data-test="tool-activity-row">
        <button type="button" @click="inspect(call)" :aria-expanded="inspected === call.id"
                class="flex items-center gap-2 w-full min-w-0 px-1 py-0.5 rounded-sm text-left text-[11px] text-gray-600 dark:text-zinc-300 hover:bg-gray-50 dark:hover:bg-zinc-800/60 transition-colors">
          <svg class="w-3 h-3 shrink-0 text-gray-400 dark:text-zinc-500" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
            <path v-if="activityKind(call, live[call.id]) === 'run'" d="M4 17l6-6-6-6M12 19h8" />
            <g v-else-if="activityKind(call, live[call.id]) === 'search'"><circle cx="11" cy="11" r="7" /><path d="M21 21l-4.3-4.3" /></g>
            <g v-else-if="activityKind(call, live[call.id]) === 'read'"><path d="M14 3H7a2 2 0 00-2 2v14a2 2 0 002 2h10a2 2 0 002-2V8z" /><path d="M14 3v5h5" /></g>
            <path v-else-if="activityKind(call, live[call.id]) === 'edit'" d="M12 20h9M16.5 3.5a2.1 2.1 0 013 3L7 19l-4 1 1-4z" />
            <path v-else d="M14.7 6.3a4 4 0 00-5.4 5.4L3 18l3 3 6.3-6.3a4 4 0 005.4-5.4l-2.5 2.5-2.4-.6-.6-2.4z" />
          </svg>
          <span class="truncate flex-1 min-w-0" :title="filesOf(call, live[call.id])[0]" :class="activityKind(call, live[call.id]) === 'run' ? 'font-mono text-[10px]' : ''">{{ rowLabel(call, live[call.id]) }}</span>
          <span v-if="counts(call)" class="shrink-0 text-[10px] font-semibold" data-test="tool-activity-counts">
            <span class="text-emerald-700 dark:text-emerald-400">+{{ counts(call).added ?? 0 }}</span>
            <span class="ml-1 text-red-700 dark:text-red-400">−{{ counts(call).removed ?? 0 }}</span>
          </span>
          <span v-if="status(call)" class="shrink-0 text-[9px] font-semibold" :class="status(call)[1]" data-test="tool-activity-status">{{ status(call)[0] }}</span>
        </button>
        <ToolCallInspector v-if="inspected === call.id" :call="call" :live="live[call.id] ?? null" />
      </li>
      <li v-if="rows.length < group.calls.length" class="px-1 text-[10px] text-gray-400 dark:text-zinc-500" data-test="tool-activity-hidden">
        {{ group.calls.length - rows.length }} successful hidden
      </li>
    </ul>
  </div>
</template>
