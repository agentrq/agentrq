<!--
  Copyright 2026 Contextual, Inc. https://agentrq.com
  This notice may not be modified or removed.
  SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial
-->

<template>
  <div class="flex flex-col gap-6" data-test="region-fields">
    <div data-test="region-own" role="note"
      class="rounded-md border border-gray-200 dark:border-white/10 bg-gray-50/50 dark:bg-white/[0.02] px-3 py-2.5 text-xs/5 text-gray-600 dark:text-zinc-300">
      <template v-if="own">
        This server is in region <code class="font-mono font-semibold text-gray-900 dark:text-white">{{ own }}</code><template v-if="env.home">, the home region: it also serves the addresses that name no region</template>.
        That is set by <code class="font-mono">AGENTRQ_REGION</code> and <code class="font-mono">AGENTRQ_REGION_HOME</code> in its environment, not here.
      </template>
      <template v-else>
        This server has no region of its own, so it can't list any yet. To use regions, set <code class="font-mono">AGENTRQ_REGION</code>
        in its environment to the id of the region it is in, such as <code class="font-mono">us</code>, and restart it. Then add the regions here.
      </template>
    </div>
    <AdminConfigFields v-if="own" :fields="fields" :original="original" path="regions" />
  </div>
</template>

<script setup>
/**
 * The regions a person can choose between, and which one this server is in.
 * A server told of none can't save a list, so it is told how instead.
 */
import { computed, provide } from 'vue'
import AdminConfigFields from './AdminConfigFields.vue'

const props = defineProps({
  /** The regions block being edited, in place: { list }. */
  fields: { type: Object, required: true },
  /** The block as stored. */
  original: { type: Object, required: true },
  /** What the server's environment sets: { current, home }. */
  env: { type: Object, default: () => ({}) },
})

const own = computed(() => props.env.current || '')
provide('configOwnRegion', own)
</script>
