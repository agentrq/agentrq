<!--
  Copyright 2026 Contextual, Inc. https://agentrq.com
  This notice may not be modified or removed.
  SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial
-->

<!-- A new invitation's link, to share by hand: the only way in when no email
     carried it. The server hands it over once, so this is the only time it
     is shown. -->
<template>
  <ModalShell :show="!!link" title="Invitation link" teleport data-test="invite-link-modal" @close="emit('close')">
    <p data-test="invite-link-text">
      <template v-if="emailSent">We emailed <span class="font-semibold text-gray-900 dark:text-white break-all">{{ email }}</span>. You can also share this link.</template>
      <template v-else>No email was sent. Share this link with <span class="font-semibold text-gray-900 dark:text-white break-all">{{ email }}</span>.</template>
      It works once, for that email, for 7 days.
    </p>
    <CopyField :value="link" label="Invitation link" copy-label="Copy link" input-test="invite-link" button-test="invite-copy" />
    <template #footer>
      <button type="button" @click="emit('close')" :class="SECONDARY_BUTTON">Done</button>
    </template>
  </ModalShell>
</template>

<script setup>
import CopyField from '../../../src/components/CopyField.vue';
import ModalShell from '../../../src/components/ModalShell.vue';
import { SECONDARY_BUTTON } from '../../../src/utils/formStyles';

defineProps({
  link: { type: String, default: '' },
  email: { type: String, default: '' },
  emailSent: { type: Boolean, default: false },
});
const emit = defineEmits(['close']);
</script>
