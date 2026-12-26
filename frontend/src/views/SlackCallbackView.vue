<!--
  Copyright 2026 Contextual, Inc. https://agentrq.com
  This notice may not be modified or removed.
  SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial
-->

<!-- Where a person arrives back from Slack. It posts Slack's code and state with
     the session cookie, so the connect is finished by the signed-in account it
     was started for, then opens the workspace's Slack tab. -->
<template>
  <div class="grow flex items-center justify-center p-4 bg-zinc-50 dark:bg-zinc-950">
    <div class="w-full max-w-md bg-white dark:bg-zinc-900 border border-gray-200 dark:border-zinc-800 rounded-xl p-6 sm:p-8 space-y-5" data-test="slack-callback" :data-state="message ? 'failed' : 'connecting'" aria-live="polite">
      <div class="flex items-center gap-3">
        <svg v-if="!message" class="w-5 h-5 shrink-0 animate-spin text-gray-400" fill="none" viewBox="0 0 24 24" aria-hidden="true">
          <circle cx="12" cy="12" r="10" stroke="currentColor" stroke-width="3" class="opacity-25" />
          <path d="M22 12a10 10 0 0 0-10-10" stroke="currentColor" stroke-width="3" stroke-linecap="round" />
        </svg>
        <h1 class="text-xl font-black text-gray-900 dark:text-white leading-tight">{{ message ? 'Slack was not connected' : 'Connecting Slack…' }}</h1>
      </div>
      <p v-if="message" data-test="slack-callback-message" class="text-sm text-gray-500 dark:text-zinc-400">{{ message }}</p>
      <router-link v-if="message" :to="back" data-test="slack-callback-back" :class="PRIMARY_BUTTON">Back to AgentRQ</router-link>
    </div>
  </div>
</template>

<script setup>
import { onMounted, ref } from 'vue';
import { useRoute, useRouter } from 'vue-router';

import { connectSlack } from '../api';
import { useToasts } from '../composables/useToasts';
import { PRIMARY_BUTTON } from '../utils/formStyles';

// What the server says of a return that connects nothing. Only these codes
// have a sentence, so a crafted link cannot put its own words here.
const RETURNS = {
  cancelled: 'You cancelled at Slack, so nothing changed. Choose Add to Slack to start again.',
  expired: 'This Slack link has expired or is not valid. Choose Add to Slack to start again.',
};
const FAILED = 'Slack did not finish the connection. Choose Add to Slack to try again.';
// A server that asks an add-on about each request answers so to another account
// too, before it looks at who started.
const NOT_THERE = 'The account you are signed in to does not have this workspace. It may have been deleted, or you may have started with another account.';

const route = useRoute();
const router = useRouter();
const { notifySuccess } = useToasts();
const message = ref('');

const first = (v) => (Array.isArray(v) ? v[0] : v) || '';
const workspace = first(route.query.workspace);
const back = /^\w+$/.test(workspace) ? `/workspaces/${workspace}/settings?tab=slack` : '/';

onMounted(async () => {
  const code = first(route.query.code);
  const state = first(route.query.state);
  if (back === '/' || !code || !state) {
    const why = first(route.query.error);
    message.value = Object.hasOwn(RETURNS, why) ? RETURNS[why] : FAILED;
    return;
  }
  try {
    await connectSlack(workspace, code, state);
    notifySuccess('Slack connected.');
    router.replace(back);
  } catch (e) {
    message.value = e.status === 404 ? NOT_THERE : e.message;
  }
});
</script>
