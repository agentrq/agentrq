<!--
  Copyright 2026 Contextual, Inc. https://agentrq.com
  This notice may not be modified or removed.
  SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial
-->

<!-- A project's or an issue's status at 14px, by the name the API sends, in
     the colours a task's status already has: grey not yet started, green
     under way and done, red blocked or turned down. The shape tells them
     apart too, and the name is its label and tooltip, so it never reads by
     colour alone. -->
<template>
  <svg class="w-3.5 h-3.5 shrink-0" viewBox="0 0 14 14" fill="none" :class="tone" role="img" :aria-label="label" :data-status="status" data-test="status-icon">
    <title>{{ label }}</title>
    <circle v-if="status === 'backlog'" cx="7" cy="7" r="5.5" stroke="currentColor" stroke-width="1.5" stroke-dasharray="1.6 1.75" />
    <template v-else-if="status === 'ongoing'">
      <circle cx="7" cy="7" r="5.5" stroke="currentColor" stroke-width="1.5" />
      <path d="M7 3.5a3.5 3.5 0 010 7z" fill="currentColor" />
    </template>
    <template v-else-if="status === 'blocked'">
      <circle cx="7" cy="7" r="5.5" stroke="currentColor" stroke-width="1.5" />
      <path d="M5.6 5v4M8.4 5v4" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" />
    </template>
    <template v-else-if="status === 'completed'">
      <circle cx="7" cy="7" r="6.25" fill="currentColor" />
      <path d="M4.4 7.2l1.8 1.8 3.4-3.6" stroke="white" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round" class="dark:stroke-zinc-900" />
    </template>
    <template v-else-if="status === 'rejected'">
      <circle cx="7" cy="7" r="6.25" fill="currentColor" />
      <path d="M5 5l4 4M9 5l-4 4" stroke="white" stroke-width="1.5" stroke-linecap="round" class="dark:stroke-zinc-900" />
    </template>
    <template v-else-if="status === 'archived'">
      <rect x="1.5" y="2.5" width="11" height="3" rx="0.75" stroke="currentColor" stroke-width="1.3" />
      <path d="M2.5 5.5v5a1 1 0 001 1h7a1 1 0 001-1v-5M5.5 8h3" stroke="currentColor" stroke-width="1.3" stroke-linecap="round" />
    </template>
    <!-- Not started, and a status this build does not know yet. -->
    <circle v-else cx="7" cy="7" r="5.5" stroke="currentColor" stroke-width="1.5" />
  </svg>
</template>

<script setup>
import { computed } from 'vue';
import { projectStatusLabel } from '../../utils/projects';

const props = defineProps({
  // An issue's or a project's status by name: backlog, notstarted, ongoing,
  // blocked, completed, rejected, and archived for a project.
  status: { type: String, required: true },
});

const GREY = 'text-gray-400 dark:text-zinc-500';
const TONES = {
  ongoing: 'text-green-500',
  completed: 'text-green-500',
  blocked: 'text-red-500',
  rejected: 'text-red-400 dark:text-red-500/80',
};
const tone = computed(() => TONES[props.status] || GREY);
const label = computed(() => projectStatusLabel(props.status));
</script>
