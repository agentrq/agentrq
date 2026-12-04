<!--
  Copyright 2026 Contextual, Inc. https://agentrq.com
  This notice may not be modified or removed.
  SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial
-->

<!--
  The link a workspace's agent asked the person to sign in at before any task
  existed, as its device code or login page: open it, enter the code, then
  I've signed in, or Cancel. The agent waits on the answer, so the card sits
  above the work. A code in the agent's message is pulled out to read and copy.
-->
<script setup>
import { computed, onBeforeUnmount, ref } from 'vue'
import { expiresIn, signInCode, signInShown, useAgentSignInCard } from '../composables/useAgentSignIn'
import { safeHref } from '../composables/useExtensionView'
import { writeClipboard } from '../composables/useMarkdownLinks'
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

// The clock the expiry counts down by, a tick every 15 seconds.
const now = ref(Date.now())
const tick = setInterval(() => (now.value = Date.now()), 15000)
onBeforeUnmount(() => clearInterval(tick))

const shown = computed(() => signInShown(props.signIn, now.value))
// The agent wrote the link: only a web one is followed.
const href = computed(() => safeHref(props.signIn?.url))
const code = computed(() => signInCode(props.signIn?.message))
const expiry = computed(() => expiresIn(props.signIn?.expiresAt, now.value))
// What was last put on the clipboard: 'code' or 'link'.
const copied = ref('')

async function copy(what, text) {
  try {
    await writeClipboard(text, { bridge: window.agentrq?.clipboard, clipboard: navigator.clipboard })
    copied.value = what
  } catch {
    copied.value = ''
  }
}

const TAP = 'max-sm:py-3 max-sm:flex-1'
</script>

<template>
  <div v-if="shown" role="status" data-test="agent-sign-in-card"
       class="min-w-0 rounded-xl border border-amber-200 dark:border-amber-500/30 bg-amber-50 dark:bg-amber-500/10 p-4 space-y-3">
    <div class="flex items-start gap-3">
      <span class="grid place-items-center size-8 shrink-0 rounded-lg bg-white dark:bg-zinc-900 border border-amber-200 dark:border-amber-500/30 text-amber-700 dark:text-amber-300" aria-hidden="true">
        <svg class="w-4 h-4" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2"><path stroke-linecap="round" stroke-linejoin="round" d="M15 7a2 2 0 012 2m4 0a6 6 0 01-7.743 5.743L11 17H9v2H7v2H4a1 1 0 01-1-1v-2.586a1 1 0 01.293-.707l5.964-5.964A6 6 0 1121 9z" /></svg>
      </span>
      <div class="min-w-0 flex-1 space-y-0.5">
        <div class="flex flex-wrap items-baseline justify-between gap-x-3">
          <p class="text-sm font-bold text-gray-900 dark:text-zinc-100">The agent is waiting for you to sign in</p>
          <p v-if="expiry" class="text-[10px] font-semibold text-amber-800 dark:text-amber-300" data-test="agent-sign-in-expiry">{{ expiry }}</p>
        </div>
        <p class="text-xs text-gray-700 dark:text-zinc-300 break-words whitespace-pre-wrap" data-test="agent-sign-in-message">{{ signIn.message }}</p>
      </div>
    </div>

    <!-- The code, large enough to read across a room, and copied in a tap. -->
    <div v-if="code" class="flex items-center gap-2 rounded-lg border border-amber-200 dark:border-amber-500/30 bg-white dark:bg-zinc-900 pl-4 pr-1.5 py-1.5" data-test="agent-sign-in-code">
      <span class="text-[10px] font-black uppercase tracking-widest text-gray-400 dark:text-zinc-500">Code</span>
      <span class="flex-1 min-w-0 text-center text-xl sm:text-2xl font-mono font-bold tracking-[0.2em] text-gray-900 dark:text-zinc-100 select-all break-all">{{ code }}</span>
      <button type="button" :class="COMPACT_SECONDARY_BUTTON" data-test="agent-sign-in-copy-code" @click="copy('code', code)">
        {{ copied === 'code' ? 'Copied' : 'Copy' }}
      </button>
    </div>

    <div class="flex items-center gap-2 min-w-0">
      <p class="flex-1 min-w-0 text-[11px] font-mono text-gray-500 dark:text-zinc-400 truncate" :title="signIn.url">{{ signIn.url }}</p>
      <button v-if="href" type="button" class="shrink-0 text-[10px] font-semibold underline text-gray-600 dark:text-zinc-300" data-test="agent-sign-in-copy-link" @click="copy('link', signIn.url)">
        {{ copied === 'link' ? 'Link copied' : 'Copy link' }}
      </button>
    </div>

    <p v-if="error" class="break-words" :class="ERROR" data-test="agent-sign-in-error">{{ error }}</p>

    <div class="flex flex-wrap items-center gap-2">
      <a v-if="href" :href="href" target="_blank" rel="noopener noreferrer" :class="[COMPACT_PRIMARY_BUTTON, TAP, 'max-sm:basis-full']" data-test="agent-sign-in-open">
        Open sign-in page ↗
      </a>
      <button type="button" :class="[COMPACT_SECONDARY_BUTTON, TAP]" :disabled="!!sending" data-test="agent-sign-in-done" @click="answer('accept')">
        {{ sending === 'accept' ? 'Telling the agent…' : 'I\'ve signed in' }}
      </button>
      <button type="button" :disabled="!!sending" data-test="agent-sign-in-cancel" @click="answer('cancel')"
              class="px-3 py-2 max-sm:py-3 text-[10px] font-semibold text-gray-500 dark:text-zinc-400 hover:text-gray-900 dark:hover:text-zinc-100 disabled:opacity-30">
        {{ sending === 'cancel' ? 'Cancelling…' : 'Cancel' }}
      </button>
    </div>
  </div>
</template>
