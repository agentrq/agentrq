<!--
  Copyright 2026 Contextual, Inc. https://agentrq.com
  This notice may not be modified or removed.
  SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial
-->

<!--
  The link a workspace's agent asked the person to sign in at before any task
  existed, as its device code or login page: open it, then Done, or Cancel.
  The agent waits on the answer, so the card sits above the work.
-->
<script setup>
import { computed } from 'vue'
import { signInShown, useAgentSignInCard } from '../composables/useAgentSignIn'
import { safeHref } from '../composables/useExtensionView'
import { useWorkspaceStore } from '../stores/workspaceStore'
import { COMPACT_PRIMARY_BUTTON, COMPACT_SECONDARY_BUTTON, ERROR } from '../utils/formStyles'

const props = defineProps({
  workspaceId: { type: String, required: true },
  signIn: { type: Object, default: null },
})

const workspaceStore = useWorkspaceStore()
const { sending, error, answer } = useAgentSignInCard({
  getWorkspaceId: () => props.workspaceId,
  getSignIn: () => props.signIn,
  clear: () => workspaceStore.updateAgentSignIn(props.workspaceId, null),
})

const shown = computed(() => signInShown(props.signIn))
// The agent wrote the link: only a web one is followed.
const href = computed(() => safeHref(props.signIn?.url))
</script>

<template>
  <div v-if="shown" role="status" data-test="agent-sign-in-card"
       class="min-w-0 rounded-xl border border-amber-200 dark:border-amber-500/30 bg-amber-50 dark:bg-amber-500/10 px-4 py-3 flex flex-col sm:flex-row sm:items-center gap-3">
    <div class="min-w-0 flex-1 space-y-0.5">
      <p class="text-xs font-bold text-gray-900 dark:text-zinc-100">The agent needs you to sign in</p>
      <p class="text-[11px] text-gray-700 dark:text-zinc-300 break-words whitespace-pre-wrap" data-test="agent-sign-in-message">{{ signIn.message }}</p>
      <p class="text-[11px] font-mono text-gray-500 dark:text-zinc-400 break-all">{{ signIn.url }}</p>
      <p v-if="error" class="break-words" :class="ERROR" data-test="agent-sign-in-error">{{ error }}</p>
    </div>
    <div class="flex flex-wrap items-center gap-2 shrink-0">
      <a v-if="href" :href="href" target="_blank" rel="noopener noreferrer" :class="COMPACT_PRIMARY_BUTTON" data-test="agent-sign-in-open">Open</a>
      <button type="button" :class="COMPACT_SECONDARY_BUTTON" :disabled="!!sending" data-test="agent-sign-in-done" @click="answer('accept')">
        {{ sending === 'accept' ? 'Sending…' : 'Done' }}
      </button>
      <button type="button" :disabled="!!sending" data-test="agent-sign-in-cancel" @click="answer('cancel')"
              class="px-2 py-2 text-[10px] font-semibold text-gray-500 dark:text-zinc-400 hover:text-gray-900 dark:hover:text-zinc-100 disabled:opacity-30">
        {{ sending === 'cancel' ? 'Cancelling…' : 'Cancel' }}
      </button>
    </div>
  </div>
</template>
