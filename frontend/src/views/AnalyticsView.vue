<!--
  Copyright 2026 Contextual, Inc. https://agentrq.com
  This notice may not be modified or removed.
  SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial
-->

<!-- A workspace's analytics, summed across every workspace of the account. -->
<template>
  <div class="h-full flex flex-col w-full">
    <div class="px-4 py-2 mb-6 shrink-0">
      <h1 class="text-lg md:text-2xl font-black text-gray-800 dark:text-zinc-200 tracking-tight leading-tight">Analytics</h1>
    </div>
    <div class="flex-1 min-h-0 overflow-y-auto px-4 pb-10 custom-scrollbar">
      <AccountStats />
    </div>
  </div>
</template>

<script setup>
import AccountStats from '../components/AccountStats.vue';
</script>
