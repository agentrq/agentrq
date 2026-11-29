<!--
  Copyright 2026 Contextual, Inc. https://agentrq.com
  This notice may not be modified or removed.
  SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial
-->

<!-- A new invitation's link, to share by hand: the only way in when no email
     carried it. The server hands it over once, so this is the only time it
     is shown. -->
<template>
  <Teleport to="body">
    <div v-if="link" class="fixed inset-0 z-[120] flex items-center justify-center p-4" role="dialog" aria-modal="true" aria-labelledby="invite-link-title" data-test="invite-link-modal">
      <div class="absolute inset-0 bg-gray-900/60 backdrop-blur-sm" @click="$emit('close')"></div>
      <div class="relative w-full max-w-md bg-white dark:bg-zinc-900 border border-gray-100 dark:border-zinc-800 rounded-sm shadow-2xl p-6 sm:p-8 space-y-4">
        <h3 id="invite-link-title" class="text-xl leading-8 font-bold text-gray-900 dark:text-zinc-50 tracking-tight">Invitation link</h3>
        <p class="text-[14px] leading-relaxed text-gray-500 dark:text-zinc-400 font-medium" data-test="invite-link-text">
          <template v-if="emailSent">We emailed <span class="font-semibold text-gray-900 dark:text-white break-all">{{ email }}</span>. You can also share this link.</template>
          <template v-else>No email was sent. Share this link with <span class="font-semibold text-gray-900 dark:text-white break-all">{{ email }}</span>.</template>
          It works once, for that email, for 7 days.
        </p>
        <CopyField :value="link" label="Invitation link" copy-label="Copy link" input-test="invite-link" button-test="invite-copy" />
        <div class="flex justify-end">
          <button type="button" @click="$emit('close')"
                  class="rounded-sm border border-gray-200 dark:border-zinc-700 px-6 py-2.5 bg-white dark:bg-zinc-900 text-[10px] font-semibold text-gray-700 dark:text-zinc-300 hover:bg-gray-50 dark:hover:bg-zinc-800">
            Done
          </button>
        </div>
      </div>
    </div>
  </Teleport>
</template>

<script setup>
import CopyField from './CopyField.vue';
import { useEscapeKey } from '../composables/useEscapeKey';

const props = defineProps({
  link: { type: String, default: '' },
  email: { type: String, default: '' },
  emailSent: { type: Boolean, default: false },
});
const emit = defineEmits(['close']);

useEscapeKey(() => {
  if (!props.link) return false;
  emit('close');
});
</script>
