<!--
  Copyright 2026 Contextual, Inc. https://agentrq.com
  This notice may not be modified or removed.
  SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial
-->

<!--
  Under the note a turn ends with when the agent needs the person to sign in:
  Sign in, which opens the agent's ways to sign in on the machine running it.
-->
<script setup>
import { ref } from 'vue'
import * as api from '../api'
import AgentSignIn from './AgentSignIn.vue'
import ModalShell from './ModalShell.vue'
import UnverifiedAgentConsent from './UnverifiedAgentConsent.vue'
import { isUnverifiedAgent } from '../composables/useAgentLaunch'
import { terminalPath } from '../composables/useTerminalView'
import { CHAT_PRIMARY_BUTTON, SECONDARY_BUTTON } from '../utils/formStyles'

const props = defineProps({
  workspaceId: { type: String, required: true },
  agent: { type: String, default: '' },
  disabled: Boolean,
})

const open = ref(false)
const finding = ref(false)
const failed = ref('')
// The workspace's running agent, whose machine the sign-in runs on.
const session = ref(null)
// A login installs the agent as a launch does, so an agent with no checksum
// on that machine needs the same consent.
const unverified = ref(false)
const allowUnverified = ref(false)

async function show() {
  open.value = true
  finding.value = true
  failed.value = ''
  session.value = null
  unverified.value = false
  allowUnverified.value = false
  try {
    session.value = await api.fetchWorkspaceSession(props.workspaceId)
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
</script>

<template>
  <div class="mt-3">
    <button type="button" :class="CHAT_PRIMARY_BUTTON" :disabled="disabled" data-test="sign-in-note-open" @click="show">Sign in</button>
    <ModalShell :show="open" :title="`Sign ${agent || 'the agent'} in`" teleport data-test="sign-in-note-dialog" @close="open = false">
      <p v-if="finding">Finding the machine running the agent…</p>
      <p v-else-if="failed" class="text-red-600 dark:text-red-400 break-words" data-test="sign-in-note-failed">{{ failed }}</p>
      <p v-else-if="!session?.machineId" data-test="sign-in-note-elsewhere">
        {{ agent || 'The agent' }} is not running on one of your machines, so it signs in where it runs, as the note says.
      </p>
      <template v-else>
        <p data-test="sign-in-note-where">
          It signs in on the machine running it, and reads an API key only when it starts: after saving one,
          restart it from <router-link :to="terminalPath(session)" class="underline font-semibold text-gray-900 dark:text-zinc-100" @click="open = false">its terminal</router-link>.
        </p>
        <UnverifiedAgentConsent v-if="unverified" v-model="allowUnverified" id-prefix="sign-in-note" :agent="agent" />
        <AgentSignIn id-prefix="sign-in-note" open :machine-id="session.machineId" :workspace-id="workspaceId"
                     :agent="agent" :allow-unverified="allowUnverified" />
      </template>
      <template #footer>
        <button type="button" :class="SECONDARY_BUTTON" @click="open = false">Done</button>
      </template>
    </ModalShell>
  </div>
</template>
