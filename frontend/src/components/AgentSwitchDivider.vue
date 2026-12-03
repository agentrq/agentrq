<!--
  Copyright 2026 Contextual, Inc. https://agentrq.com
  This notice may not be modified or removed.
  SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial
-->

<!--
  PROTOTYPE. A line in the thread where the task changed hands or models:
  "Opus · High → Sonnet · Medium", or "Claude Code → Codex" for a handoff.
  Drawn small and grey, in the app's status labels' type, so it marks the
  thread without reading as a message.
-->
<script setup>
import { computed } from 'vue'
import AgentLogo from './AgentLogo.vue'
import { findAgent, selectionLabel } from '../composables/useAgentPicker'
import { withClock } from '../composables/useTimeFormat'

const props = defineProps({
  event: { type: Object, required: true },
  agents: { type: Array, required: true },
})

const from = computed(() => findAgent(props.agents, props.event.from.agentId))
const to = computed(() => findAgent(props.agents, props.event.to.agentId))
const at = computed(() => new Date(props.event.at).toLocaleTimeString([], withClock({ hour: '2-digit', minute: '2-digit' })))
</script>

<template>
  <div role="separator" :data-switch="event.type" class="flex items-center gap-3 w-full py-1 animate-in fade-in duration-300">
    <span class="h-px flex-1 bg-gray-100 dark:bg-zinc-800"></span>
    <span class="flex items-center gap-1.5 shrink-0 text-[9px] font-bold uppercase tracking-wider text-gray-400 dark:text-zinc-500"
          :title="at">
      <template v-if="event.type === 'handoff'">
        <svg class="w-3 h-3" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2.5"><path stroke-linecap="round" stroke-linejoin="round" d="M7 16H3m0 0l3-3m-3 3l3 3M17 8h4m0 0l-3-3m3 3l-3 3M3 8h10M21 16H11" /></svg>
        <span>Handed off</span>
        <span class="text-gray-300 dark:text-zinc-600">·</span>
        <AgentLogo :name="from?.id" :size="12" />
        <span>{{ from?.name }}</span>
        <svg class="w-3 h-3" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2.5"><path stroke-linecap="round" stroke-linejoin="round" d="M5 12h14m-6-6l6 6-6 6" /></svg>
        <AgentLogo :name="to?.id" :size="12" />
        <span class="text-gray-600 dark:text-zinc-300">{{ to?.name }} · {{ selectionLabel(to, event.to) }}</span>
      </template>
      <template v-else>
        <AgentLogo :name="to?.id" :size="12" />
        <span>{{ selectionLabel(from, event.from) }}</span>
        <svg class="w-3 h-3" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2.5"><path stroke-linecap="round" stroke-linejoin="round" d="M5 12h14m-6-6l6 6-6 6" /></svg>
        <span class="text-gray-600 dark:text-zinc-300">{{ selectionLabel(to, event.to) }}</span>
      </template>
    </span>
    <span class="h-px flex-1 bg-gray-100 dark:bg-zinc-800"></span>
  </div>
</template>
