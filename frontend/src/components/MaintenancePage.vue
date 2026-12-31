<!--
  Copyright 2026 Contextual, Inc. https://agentrq.com
  This notice may not be modified or removed.
  SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial
-->

<template>
  <div class="fixed inset-0 z-[200] flex items-center justify-center overflow-y-auto p-4 bg-zinc-50 dark:bg-zinc-950">
    <div data-test="maintenance" role="alert" :class="[FORM_CARD, 'w-full max-w-md p-8 text-center']">
      <h1 class="text-lg font-black text-gray-900 dark:text-zinc-100">AgentRQ is in maintenance</h1>
      <p v-if="maintenance?.message" data-test="maintenance-message" class="mt-2 text-sm text-gray-600 dark:text-zinc-300 whitespace-pre-line wrap-anywhere">{{ maintenance.message }}</p>
      <p v-if="ends" data-test="maintenance-ends" class="mt-2 text-sm text-gray-600 dark:text-zinc-300">Expected to end: {{ ends }}</p>
      <p class="mt-4 text-xs text-gray-500 dark:text-zinc-400">
        Nothing is lost, and you stay signed in. This page goes on by itself once it is over.
      </p>
    </div>
  </div>
</template>

<script setup>
/** Over every page of the users' app while maintenance lasts. */
import { computed, onMounted, onUnmounted } from 'vue'
import { fetchMaintenance } from '../api'
import { withClock } from '../composables/useTimeFormat'
import { FORM_CARD } from '../utils/formStyles'
import { followMaintenance, maintenance } from '../utils/maintenance'

const ends = computed(() => {
  const at = maintenance.value?.endsAt && new Date(maintenance.value.endsAt)
  // One that has passed says nothing: it takes longer.
  if (!at || at <= new Date()) return ''
  return at.toLocaleString([], withClock({ weekday: 'short', month: 'short', day: 'numeric', hour: 'numeric', minute: '2-digit' }))
})

let stop = () => {}
onMounted(() => { stop = followMaintenance(fetchMaintenance) })
onUnmounted(() => stop())
</script>
