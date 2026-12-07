<!--
  Copyright 2026 Contextual, Inc. https://agentrq.com
  This notice may not be modified or removed.
  SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial
-->

<!-- Completed out of all but the rejected, as a thin bar: grey on grey in
     light, #aec477 on zinc in dark, never a traffic-light colour, which would
     read as a verdict. In a row, "18 / 38" in a fixed slot beside it, so bars
     line up whatever the counts; `bare` drops the count (a phone's row);
     `summary` is a project's overview: the share, "18 of 38 issues
     completed (4 rejected not counted)", and the bar under it. -->
<template>
  <div v-if="summary" class="min-w-0" data-test="progress-summary">
    <div class="flex items-baseline gap-2 mb-2">
      <span class="text-2xl font-black tabular-nums text-gray-900 dark:text-zinc-100" data-test="progress-percent">{{ pct }}%</span>
      <span class="text-xs text-gray-500 dark:text-zinc-400" data-test="progress-line">{{ line }}</span>
    </div>
    <span v-bind="meter" class="relative block h-1 rounded-full bg-gray-200 dark:bg-zinc-700 overflow-hidden">
      <span class="absolute inset-y-0 left-0 rounded-full bg-gray-500 dark:bg-[#aec477]" :style="{ width: `${pct}%` }" data-test="progress-fill"></span>
    </span>
  </div>
  <span v-else class="flex items-center gap-2 min-w-0" data-test="progress" :title="tip">
    <span v-bind="meter" class="relative flex-1 min-w-0 h-1 rounded-full bg-gray-200 dark:bg-zinc-700 overflow-hidden">
      <span class="absolute inset-y-0 left-0 rounded-full bg-gray-500 dark:bg-[#aec477]" :style="{ width: `${pct}%` }" data-test="progress-fill"></span>
    </span>
    <span v-if="!bare" aria-hidden="true" data-test="progress-count"
          class="shrink-0 text-[11px] tabular-nums text-gray-500 dark:text-zinc-400 [text-box:trim-both_cap_alphabetic]"
          :class="countClass">{{ done }}<span class="text-gray-300 dark:text-zinc-600"> / </span>{{ total }}</span>
  </span>
</template>

<script setup>
import { computed } from 'vue';

const props = defineProps({
  // Completed, and all but the rejected (progressOf gives both).
  done: { type: Number, default: 0 },
  total: { type: Number, default: 0 },
  // The rejected, left out of both: named so the numbers add up.
  rejected: { type: Number, default: 0 },
  // What is counted, for the summary's line.
  noun: { type: String, default: 'issues' },
  bare: Boolean,
  summary: Boolean,
  // The count's slot, so counts of different widths still line the bars up.
  countClass: { type: String, default: 'w-11 text-right' },
});

const pct = computed(() => (props.total > 0 ? Math.min(100, Math.round((props.done / props.total) * 100)) : 0));
const note = computed(() => (props.rejected > 0 ? ` (${props.rejected} rejected not counted)` : ''));
const tip = computed(() => `${props.done} of ${props.total} completed${note.value}`);
const line = computed(() => `${props.done} of ${props.total} ${props.noun} completed${note.value}`);
const meter = computed(() => ({
  role: 'progressbar',
  'aria-valuemin': 0,
  'aria-valuemax': 100,
  'aria-valuenow': pct.value,
  'aria-valuetext': tip.value,
}));
</script>
