<!--
  Copyright 2026 Contextual, Inc. https://agentrq.com
  This notice may not be modified or removed.
  SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial
-->

<!--
  The agent picker folded to one line while its agent signs in: the agent,
  its model and effort, and a button to choose another, which unfolds it.
-->
<script setup>
import { computed } from 'vue'
import AgentLogo from './AgentLogo.vue'
import { COMPACT_SECONDARY_BUTTON } from '../utils/formStyles'

const props = defineProps({
  // The rail's agents, { id, name }, and the picker's selection.
  agents: { type: Array, default: () => [] },
  selection: { type: Object, required: true },
})
defineEmits(['change'])

const agent = computed(() => props.agents.find((a) => a.id === props.selection.agent) ?? { id: props.selection.agent, name: props.selection.agent })
const detail = computed(() => [props.selection.model || 'Default model', props.selection.effort ? `${props.selection.effort} effort` : ''].filter(Boolean).join(' · '))
</script>

<template>
  <div class="flex flex-wrap items-center gap-3 rounded-lg border border-gray-200 dark:border-zinc-800 px-3 py-2.5" data-test="agent-picker-summary">
    <AgentLogo :name="`${agent.id} ${agent.name}`" :size="20" />
    <p class="flex-1 min-w-0 text-xs">
      <span class="font-bold text-gray-900 dark:text-zinc-100">{{ agent.name }}</span>
      <span class="text-gray-500 dark:text-zinc-400"> · {{ detail }}</span>
    </p>
    <button type="button" :class="[COMPACT_SECONDARY_BUTTON, 'max-sm:w-full max-sm:py-3']" data-test="agent-picker-summary-change" @click="$emit('change')">
      Choose another agent
    </button>
  </div>
</template>
