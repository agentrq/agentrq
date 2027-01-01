<!--
  Copyright 2027 Contextual, Inc. https://agentrq.com
  This notice may not be modified or removed.
  SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial
-->

<!-- Who a task is on: a robot for the agent, a person for the human. -->
<script setup>
defineProps({ human: { type: Boolean, default: false } })
</script>

<template>
  <svg fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
    <path v-if="human" d="M16 7a4 4 0 11-8 0 4 4 0 018 0zM12 14a7 7 0 00-7 7h14a7 7 0 00-7-7z" />
    <template v-else><path d="M12 8V4H8M2 14h2M20 14h2M15 13v2M9 13v2" /><rect width="16" height="12" x="4" y="8" rx="2" /></template>
  </svg>
</template>
