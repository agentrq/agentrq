<!--
  Copyright 2026 Contextual, Inc. https://agentrq.com
  This notice may not be modified or removed.
  SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial
-->

<script setup>
/**
 * A count and its icon, for a list row too narrow for a column per count:
 * "2 ⚡" says two triggers where a phone has no Triggers header. The words
 * are in the tooltip and read to a screen reader in place of the icon.
 * The icons are the app's own: Events, Workflows and Workspaces as in the
 * sidebar, so each one already means something.
 */
import { computed } from 'vue'
import { plural } from '../utils/hooks'
import { WORKSPACE_ICON } from '../composables/useTeamMode'

const props = defineProps({
  count: { type: Number, required: true },
  /** What is counted: trigger, workflow, step, workspace or route (a hook's event sent to one of the account's, drawn as Events). */
  kind: { type: String, required: true },
})

const ICONS = {
  trigger: 'M3.75 13.5l10.5-11.25L12 10.5h8.25L9.75 21.75 12 13.5H3.75z',
  workflow: 'M7.217 10.907a2.25 2.25 0 100 2.186m0-2.186c.18.324.283.696.283 1.093s-.103.769-.283 1.093m0-2.186l9.566-5.314m-9.566 7.5l9.566 5.314m0 0a2.25 2.25 0 103.935 2.186 2.25 2.25 0 00-3.935-2.186zm0-12.814a2.25 2.25 0 103.933-2.185 2.25 2.25 0 00-3.933 2.185z',
  step: 'M3.75 12h16.5m-16.5 3.75h16.5M3.75 19.5h16.5M5.625 4.5h12.75a1.875 1.875 0 010 3.75H5.625a1.875 1.875 0 010-3.75z',
  workspace: WORKSPACE_ICON,
  route: 'M9.348 14.651a3.75 3.75 0 010-5.303m5.304-.002a3.75 3.75 0 010 5.304m-7.425 2.122a6.75 6.75 0 010-9.546m9.546.001a6.75 6.75 0 010 9.545m-11.667 2.121a9.75 9.75 0 010-13.788m13.788.001a9.75 9.75 0 010 13.787M12 12h.008v.008H12V12z',
}

const words = computed(() => plural(props.count, props.kind))
</script>

<template>
  <span class="inline-flex items-center gap-0.5 text-[12px] tabular-nums text-gray-500 dark:text-zinc-400" :title="words" data-test="count-chip" :data-kind="kind">
    <span aria-hidden="true" class="[text-box:trim-both_cap_alphabetic]">{{ count }}</span>
    <svg class="w-3.5 h-3.5 shrink-0" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="1.5" aria-hidden="true"><path stroke-linecap="round" stroke-linejoin="round" :d="ICONS[kind]" /></svg>
    <span class="sr-only">{{ words }}</span>
  </span>
</template>
