<!--
  Copyright 2026 Contextual, Inc. https://agentrq.com
  This notice may not be modified or removed.
  SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial
-->

<!--
  The line above a task's reply box while the agent the task names is not
  running here: the task waits for that agent rather than go to another, so
  the page says so, offers to start it, and says when it is starting.
-->
<script setup>
import { computed } from 'vue'
import AgentLogo from './AgentLogo.vue'
import { useTaskAgentStart } from '../composables/useTaskAgentStart'
import { COMPACT_PRIMARY_BUTTON } from '../utils/formStyles'

const props = defineProps({
  workspace: { type: Object, default: null },
  task: { type: Object, default: null },
})
// Only a task still to be worked on waits: not a template, nor one done.
const OPEN = new Set(['notstarted', 'ongoing', 'blocked'])
const agent = computed(() => {
  const t = props.task
  return t && t.assignee !== 'human' && OPEN.has(t.status) ? t.chosenAgent || '' : ''
})
const { state, reason, name, start } = useTaskAgentStart({ workspace: () => props.workspace, agent: () => agent.value })
</script>

<template>
  <div v-if="state" data-test="task-agent-waiting" :data-state="state"
       class="mb-3 min-h-12 flex items-center gap-2 px-3 py-2 rounded-lg bg-gray-50 dark:bg-zinc-800/60 border border-gray-100 dark:border-zinc-800">
    <AgentLogo :name="`${agent} ${name}`" :size="14" />
    <p class="min-w-0 flex-1 text-[11px] font-medium text-gray-700 dark:text-zinc-300 leading-relaxed">
      <template v-if="state === 'starting'">Starting {{ name }}…</template>
      <template v-else-if="state === 'ask'">{{ reason }}</template>
      <template v-else>Waiting for {{ name }}, which isn't running here.</template>
    </p>
    <button v-if="state !== 'starting'" type="button" data-test="task-agent-start" :class="COMPACT_PRIMARY_BUTTON" @click="start">
      {{ state === 'ask' ? 'Try again' : `Start ${name}` }}
    </button>
  </div>
</template>
