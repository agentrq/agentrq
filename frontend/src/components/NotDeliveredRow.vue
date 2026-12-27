<!--
  Copyright 2026 Contextual, Inc. https://agentrq.com
  This notice may not be modified or removed.
  SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial
-->
<!-- Under a message a Stop kept from the agent. -->
<template>
  <div data-test="not-delivered" class="flex items-center gap-2 mt-3 pt-3 border-t border-dashed border-gray-300 dark:border-zinc-600 justify-end">
    <span class="text-[10px] font-medium text-gray-500 dark:text-zinc-400">{{ working ? 'Not delivered · send it when the agent finishes' : 'Not delivered' }}</span>
    <button v-if="canSend" type="button" @click="$emit('send')" :disabled="busy || working" :class="CHAT_PRIMARY_BUTTON">Send</button>
  </div>
</template>

<script setup>
import { CHAT_PRIMARY_BUTTON } from '../utils/formStyles';

defineProps({
  working: Boolean,
  canSend: Boolean,
  busy: Boolean,
});
defineEmits(['send']);
</script>
