<!--
  Copyright 2026 Contextual, Inc. https://agentrq.com
  This notice may not be modified or removed.
  SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial
-->

<!-- An issue's sub-issues done, as a 12px ring filling clockwise from the
     top, beside the "2/3" a row's chip or a card's footer writes. -->
<template>
  <svg class="w-3 h-3 shrink-0" viewBox="0 0 12 12" fill="none" aria-hidden="true" data-test="sub-ring">
    <circle cx="6" cy="6" r="4.75" class="stroke-gray-300 dark:stroke-zinc-600" stroke-width="1.5" />
    <circle v-if="completed" cx="6" cy="6" r="4.75" class="stroke-gray-500 dark:stroke-zinc-300" stroke-width="1.5" stroke-linecap="round"
            :stroke-dasharray="`${arc} 30`" transform="rotate(-90 6 6)" data-test="sub-arc" />
  </svg>
</template>

<script setup>
import { computed } from 'vue';

const props = defineProps({
  completed: { type: Number, default: 0 },
  total: { type: Number, default: 0 },
});
// Of a circumference of 2π·4.75 ≈ 29.8.
const arc = computed(() => (29.8 * Math.min(props.completed, props.total)) / Math.max(1, props.total));
</script>
