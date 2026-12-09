<!--
  Copyright 2026 Contextual, Inc. https://agentrq.com
  This notice may not be modified or removed.
  SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial
-->

<!--
  A native ACP agent's session modes (Cursor's Agent, Plan and Ask), as a row
  under an agent picker: the New Task chip's, and a launch form's. The picked
  mode's description is said beneath, so what a mode does is read before it is
  picked, on a phone too. The modes are the server's, which lists only those
  that still ask before a tool runs.
-->
<script setup>
import { computed } from 'vue'
import SegmentedControl from './SegmentedControl.vue'

const props = defineProps({
  /** The modes offered: { id, name?, description? }. */
  modes: { type: Array, required: true },
})
/** The id of the mode picked, or the one the agent opens in. */
const picked = defineModel({ type: String, default: '' })

const options = computed(() => props.modes.map((m) => ({ value: m.id, label: m.name || m.id, test: `agent-picker-mode-${m.id}` })))
const note = computed(() => props.modes.find((m) => m.id === picked.value)?.description || '')
</script>

<template>
  <div data-test="agent-picker-modes" class="px-3.5 py-2.5 border-t border-gray-100 dark:border-zinc-800 flex flex-col gap-1.5">
    <div class="flex items-center gap-3">
      <span class="text-[10px] font-bold uppercase tracking-wider text-gray-900 dark:text-zinc-100">Mode</span>
      <SegmentedControl block aria-label="Mode" :options="options" v-model="picked" />
    </div>
    <p v-if="note" data-test="agent-picker-mode-note" class="text-[10px] leading-4 text-gray-500 dark:text-zinc-400">{{ note }}</p>
  </div>
</template>
