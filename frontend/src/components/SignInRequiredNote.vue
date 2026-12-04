<!--
  Copyright 2026 Contextual, Inc. https://agentrq.com
  This notice may not be modified or removed.
  SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial
-->

<!--
  Under the note a turn ends with when the agent needs the person to sign in:
  Sign in, which opens the agent's ways to sign in on the machine running it.
  An agent reads a saved key only when it starts, so saving one offers to
  restart it here, rather than sending the person to its terminal to do it.
-->
<script setup>
import { computed, ref } from 'vue'
import * as api from '../api'
import AgentSignIn from './AgentSignIn.vue'
import ModalShell from './ModalShell.vue'
import UnverifiedAgentConsent from './UnverifiedAgentConsent.vue'
import { isUnverifiedAgent } from '../composables/useAgentLaunch'
import { useSessionRestart } from '../composables/useSessionRestart'
import { CHAT_PRIMARY_BUTTON, COMPACT_PRIMARY_BUTTON, ERROR, SECONDARY_BUTTON } from '../utils/formStyles'

const props = defineProps({
  workspaceId: { type: String, required: true },
  agent: { type: String, default: '' },
  disabled: Boolean,
})

const open = ref(false)
const finding = ref(false)
const failed = ref('')
// The workspace's session running this agent, whose machine it signs in on.
const session = ref(null)
// A login installs the agent as a launch does, so an agent with no checksum
// on that machine needs the same consent.
const unverified = ref(false)
const allowUnverified = ref(false)
// '' until a key is saved; then 'saved', 'restarting', and 'restarted'.
const step = ref('')
const { countdown, error: restartError, restart: restartSession } = useSessionRestart()
const name = computed(() => props.agent || 'The agent')

/** The session running the agent the note names: a workspace may run several. */
function runningAgent(sessions) {
  return sessions.find((s) => s.agent === props.agent) ?? sessions.find((s) => !s.agent) ?? null
}

async function show() {
  open.value = true
  finding.value = true
  failed.value = ''
  session.value = null
  unverified.value = false
  allowUnverified.value = false
  step.value = ''
  try {
    session.value = runningAgent(await api.fetchWorkspaceSessions(props.workspaceId))
    if (session.value?.machineId) {
      const listed = await api.fetchAcpAgents(session.value.machineId).catch(() => null)
      unverified.value = isUnverifiedAgent(listed?.agents ?? [], props.agent)
    }
  } catch (err) {
    failed.value = err?.message || 'Could not find the machine running the agent'
  } finally {
    finding.value = false
  }
}

async function restart() {
  step.value = 'restarting'
  const started = await restartSession({ ...session.value, workspaceId: session.value.workspaceId || props.workspaceId })
  if (started) session.value = started
  step.value = started ? 'restarted' : 'saved'
}
</script>

<template>
  <div class="mt-3">
    <button type="button" :class="CHAT_PRIMARY_BUTTON" :disabled="disabled" data-test="sign-in-note-open" @click="show">Sign in</button>
    <ModalShell :show="open" :title="`Sign ${agent || 'the agent'} in`" teleport data-test="sign-in-note-dialog" @close="open = false">
      <div v-if="finding" class="space-y-2" aria-hidden="true">
        <div class="h-11 rounded-xl bg-gray-100 dark:bg-zinc-800 animate-pulse"></div>
        <div class="h-24 rounded-xl bg-gray-100 dark:bg-zinc-800 animate-pulse"></div>
      </div>
      <p v-else-if="failed" class="text-red-600 dark:text-red-400 break-words" data-test="sign-in-note-failed">{{ failed }}</p>
      <p v-else-if="!session?.machineId" data-test="sign-in-note-elsewhere">
        {{ name }} is not running on one of your machines, so it signs in where it runs, as the note says.
      </p>

      <!-- The key is saved: what is left is to restart, and then to send again. -->
      <div v-else-if="step" class="space-y-4" data-test="sign-in-note-next" aria-live="polite">
        <div class="flex items-start gap-3 rounded-xl border px-4 py-3"
             :class="step === 'restarted' ? 'border-emerald-200 dark:border-emerald-500/30 bg-emerald-50 dark:bg-emerald-500/10' : 'border-gray-200 dark:border-zinc-800 bg-gray-50 dark:bg-zinc-950/40'">
          <svg v-if="step !== 'restarting'" class="w-5 h-5 mt-0.5 shrink-0 text-emerald-600 dark:text-emerald-400" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2.5" aria-hidden="true"><path stroke-linecap="round" stroke-linejoin="round" d="M5 13l4 4L19 7" /></svg>
          <span v-else class="mt-1 size-3 shrink-0 rounded-full border-2 border-gray-300 dark:border-zinc-600 border-t-gray-900 dark:border-t-white animate-spin" aria-hidden="true"></span>
          <div class="min-w-0 space-y-1">
            <p class="text-sm font-bold text-gray-900 dark:text-zinc-100" data-test="sign-in-note-next-title">
              <template v-if="step === 'saved'">Key saved on the machine</template>
              <template v-else-if="step === 'restarting'">{{ countdown ? `Restarting ${name} in ${countdown}s…` : `Starting ${name}…` }}</template>
              <template v-else>{{ name }} is starting with the key</template>
            </p>
            <p class="text-xs text-gray-600 dark:text-zinc-400">
              <template v-if="step === 'saved'">{{ name }} reads it when it starts. Restart it now to use it.</template>
              <template v-else-if="step === 'restarting'">The old one stops first, so the new one can take its place.</template>
              <template v-else>Send your message again once it is up, and it will be answered.</template>
            </p>
          </div>
        </div>
        <p v-if="restartError" :class="ERROR" class="break-words" data-test="sign-in-note-restart-error">{{ restartError }}</p>
        <button v-if="step === 'saved'" type="button" :class="[COMPACT_PRIMARY_BUTTON, 'w-full py-3']" data-test="sign-in-note-restart" @click="restart">
          Restart {{ name }} now
        </button>
      </div>

      <div v-else class="space-y-3">
        <UnverifiedAgentConsent v-if="unverified" v-model="allowUnverified" id-prefix="sign-in-note" :agent="agent" />
        <AgentSignIn id-prefix="sign-in-note" open :machine-id="session.machineId" :workspace-id="workspaceId"
                     :agent="agent" :allow-unverified="allowUnverified" @saved="step = 'saved'" />
      </div>
      <template #footer>
        <button type="button" :class="SECONDARY_BUTTON" data-test="sign-in-note-close" @click="open = false">{{ step === 'restarted' ? 'Done' : 'Close' }}</button>
      </template>
    </ModalShell>
  </div>
</template>
