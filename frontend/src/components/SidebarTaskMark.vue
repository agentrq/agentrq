<!--
  Copyright 2027 Contextual, Inc. https://agentrq.com
  This notice may not be modified or removed.
  SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial
-->

<!--
  How a sidebar row's task stands, in the task dot's colours: a turning arc
  while its agent works, a ring with a dot when it is blocked, waits on the
  person or has lost its agent, a check once it is completed, a plain ring
  before it is started, and a dashed ring when there is no task.
-->
<script setup>
defineProps({
  /** 'ongoing' | 'stalled' | 'blocked' | 'pending' | 'notstarted' | 'completed' | 'cron' | 'idle' */
  tone: { type: String, required: true },
})

const LABEL = {
  ongoing: 'Task ongoing',
  stalled: 'Task ongoing, agent offline',
  blocked: 'Blocked',
  pending: 'Waiting on you',
  notstarted: 'Not started',
  completed: 'Completed',
  cron: 'Scheduled',
  idle: 'No current task',
}
const COLOR = {
  ongoing: 'text-green-500',
  stalled: 'text-red-500 animate-pulse',
  blocked: 'text-red-500',
  pending: 'text-yellow-500 dark:text-yellow-400',
  notstarted: 'text-gray-400 dark:text-zinc-500',
  completed: 'text-green-500',
  cron: 'text-cyan-500 dark:text-cyan-400',
  idle: 'text-gray-400 dark:text-zinc-600',
}
</script>

<template>
  <svg class="size-3.5" :class="COLOR[tone]" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.75" role="img" :aria-label="LABEL[tone]" :data-tone="tone" data-test="sidebar-mark">
    <template v-if="tone === 'ongoing'">
      <circle cx="8" cy="8" r="6" class="opacity-25" />
      <path d="M8 2a6 6 0 0 1 6 6" stroke-linecap="round" class="origin-center animate-spin motion-reduce:animate-none" />
    </template>
    <circle v-else-if="tone === 'idle'" cx="8" cy="8" r="6" stroke-width="1.5" stroke-dasharray="2.2 2.51" />
    <circle v-else-if="tone === 'notstarted'" cx="8" cy="8" r="6" stroke-width="1.5" />
    <template v-else-if="tone === 'completed'">
      <circle cx="8" cy="8" r="6" class="opacity-40" />
      <path d="M5.5 8.2l1.8 1.8 3.4-3.8" stroke-linecap="round" stroke-linejoin="round" />
    </template>
    <template v-else-if="tone === 'cron'">
      <circle cx="8" cy="8" r="6" stroke-width="1.5" />
      <path d="M8 4.8V8l2 1.4" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round" />
    </template>
    <template v-else>
      <circle cx="8" cy="8" r="6" class="opacity-40" />
      <circle cx="8" cy="8" r="2.5" fill="currentColor" stroke="none" />
    </template>
  </svg>
</template>
