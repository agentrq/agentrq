<!--
  Copyright 2026 Contextual, Inc. https://agentrq.com
  This notice may not be modified or removed.
  SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial
-->

<script setup>
// Events and Hooks: one page, two tabs. A hook only exists to fire events.
// The switch is the toolbar's first control, 32px as the rest of the row.
import { useRouter } from 'vue-router'
import SegmentedControl from './SegmentedControl.vue'

defineProps({ active: { type: String, required: true } })

const router = useRouter()
const TABS = [
  { value: 'events', label: 'Events', test: 'tab-events', to: '/events' },
  { value: 'hooks', label: 'Hooks', test: 'tab-hooks', to: '/events/hooks' },
]

function go(key) {
  router.push(TABS.find((t) => t.value === key).to)
}
</script>

<template>
  <SegmentedControl :model-value="active" :options="TABS" aria-label="Events or hooks" data-test="events-tabs"
    class="shrink-0 !h-8 !py-[3px] [&_label]:!py-0" @update:model-value="go" />
</template>
