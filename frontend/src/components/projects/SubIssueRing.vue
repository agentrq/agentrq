<!--
  Copyright 2026 Contextual, Inc. https://agentrq.com
  This notice may not be modified or removed.
  SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial
-->

<!-- An issue's sub-issues, as a 12px parent branching into a child, beside
     the "2/3" a row's chip or a card's footer writes: the count is in the
     words, so the mark only says what they count. -->
<template>
  <ProjectMark name="subissue" :size="12" class="w-3 h-3" :data-completed="completed" :data-total="total" data-test="sub-ring" />
</template>

<script setup>
import ProjectMark from './ProjectMark.vue';

defineProps({
  completed: { type: Number, default: 0 },
  total: { type: Number, default: 0 },
});
</script>
