<!--
  Copyright 2026 Contextual, Inc. https://agentrq.com
  This notice may not be modified or removed.
  SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial
-->

<!-- A priority at 14px: three bars filled by how high it is, a dash for
     none, and one mark in red for urgent, the only one meant to pull the
     eye. "Priority: High" is its label and tooltip. -->
<template>
  <svg class="w-3.5 h-3.5 shrink-0" viewBox="0 0 14 14" role="img" :aria-label="label" :data-priority="value" data-test="priority-icon">
    <title>{{ label }}</title>
    <template v-if="value === 'urgent'">
      <rect x="1" y="1" width="12" height="12" rx="2.5" class="fill-red-500" />
      <path d="M7 3.8v4" stroke="white" stroke-width="1.6" stroke-linecap="round" />
      <circle cx="7" cy="10.1" r="0.95" fill="white" />
    </template>
    <template v-else-if="filled">
      <rect v-for="(bar, i) in BARS" :key="i" :x="bar.x" :y="bar.y" width="2.5" :height="bar.h" rx="0.75"
            :class="i < filled ? 'fill-gray-600 dark:fill-zinc-300' : 'fill-gray-300 dark:fill-zinc-600'" data-test="priority-bar" />
    </template>
    <path v-else d="M3 7h1.5M6.25 7h1.5M9.5 7H11" class="stroke-gray-400 dark:stroke-zinc-500" stroke-width="1.5" stroke-linecap="round" />
  </svg>
</template>

<script setup>
import { computed } from 'vue';
import { priorityLabel } from '../../utils/projects';

const props = defineProps({
  // urgent, high, medium, low or none.
  priority: { type: String, default: 'none' },
});

const BARS = [{ x: 1.5, y: 8, h: 4.5 }, { x: 5.75, y: 5, h: 7.5 }, { x: 10, y: 1.5, h: 11 }];
const FILLED = { high: 3, medium: 2, low: 1 };
const value = computed(() => props.priority || 'none');
const filled = computed(() => FILLED[value.value] || 0);
const label = computed(() => `Priority: ${priorityLabel(value.value)}`);
</script>
