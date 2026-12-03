<!--
  Copyright 2026 Contextual, Inc. https://agentrq.com
  This notice may not be modified or removed.
  SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial
-->

<!--
  An agent's own icon at any size, from the same files as AgentIcon
  (assets/agent-icons, as agentrq.com serves them).

  `terminal` marks Claude Code running in a terminal with a small badge, so it
  reads apart from Claude over ACP, which has the same icon. `running` puts the
  green dot the app uses for anything live on its corner.
-->
<script setup>
import { computed } from 'vue'
import { agentIconFor } from '../composables/useAgentIcon'

const props = defineProps({
  /** The agent's id or name: matched by the words in it, as AgentIcon does. */
  name: { type: String, default: '' },
  size: { type: Number, default: 16 },
  terminal: { type: Boolean, default: false },
  running: { type: Boolean, default: false },
  /** The colour around the badge and dot: the surface the logo sits on. */
  ring: { type: String, default: 'ring-white dark:ring-zinc-900' },
})

const icon = computed(() => agentIconFor(props.name))
// Drawn black on a transparent ground, so they vanish on the dark theme.
const mono = computed(() => /(codex-cli|opencode|cursor)[^/]*\.png/.test(icon.value?.src ?? ''))
// A square glyph fills its box and looks a size larger than the round ones
// beside it in the rail, so it is drawn smaller.
const square = computed(() => /(^|[^a-z])(kilo|opencode)([^a-z]|$)/i.test(props.name))
const glyphStyle = computed(() => (square.value ? { transform: 'scale(0.78)' } : null))
const initial = computed(() => (props.name || '?').trim().charAt(0).toUpperCase())
const badge = computed(() => Math.max(9, Math.round(props.size * 0.6)))
</script>

<template>
  <span class="relative inline-flex shrink-0" :style="{ width: `${size}px`, height: `${size}px` }" aria-hidden="true">
    <span v-if="icon?.svg" class="inline-flex w-full h-full text-gray-700 dark:text-zinc-300 [&>svg]:w-full [&>svg]:h-full" :style="glyphStyle" v-html="icon.svg"></span>
    <img v-else-if="icon" :src="icon.src" alt="" class="w-full h-full object-contain" :class="mono && 'opacity-80 dark:invert'" :style="glyphStyle" />
    <span v-else class="w-full h-full rounded-[4px] bg-gray-200 dark:bg-zinc-700 text-gray-600 dark:text-zinc-300 font-bold flex items-center justify-center"
          :style="{ fontSize: `${Math.round(size * 0.55)}px` }">{{ initial }}</span>
    <span v-if="terminal"
          class="absolute -right-1 -bottom-1 rounded-[3px] bg-gray-900 dark:bg-zinc-100 text-white dark:text-zinc-900 flex items-center justify-center ring-2"
          :class="ring" :style="{ width: `${badge}px`, height: `${badge}px` }">
      <svg class="w-[70%] h-[70%]" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="3.5" stroke-linecap="round" stroke-linejoin="round"><path d="M5 17l6-5-6-5M13 19h7" /></svg>
    </span>
    <span v-if="running" class="absolute -right-0.5 -top-0.5 w-[7px] h-[7px] rounded-full bg-green-500 ring-2" :class="ring"></span>
  </span>
</template>
