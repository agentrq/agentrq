<!--
  Copyright 2026 Contextual, Inc. https://agentrq.com
  This notice may not be modified or removed.
  SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial
-->

<!-- A milestone: a diamond, filled once every issue in it is completed. -->
<template>
  <svg class="w-3.5 h-3.5 shrink-0" viewBox="0 0 14 14" aria-hidden="true">
    <path d="M7 1.5L12.5 7 7 12.5 1.5 7z" stroke-width="1.4" stroke-linejoin="round"
          :class="done ? 'fill-gray-500 stroke-gray-500 dark:fill-[#aec477] dark:stroke-[#aec477]' : 'fill-none stroke-gray-400 dark:stroke-zinc-500'" />
  </svg>
</template>

<script setup>
defineProps({ done: Boolean });
</script>
