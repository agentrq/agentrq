<!--
  Copyright 2026 Contextual, Inc. https://agentrq.com
  This notice may not be modified or removed.
  SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial
-->

<script setup>
/**
 * Why a workspace's agent is offline, where it is because a machine waits to
 * be confirmed: a phone has no start panel on screen to say it.
 */
import { computed, ref, watch } from 'vue'
import * as api from '../api'
import ComposerNotice from './ComposerNotice.vue'
import { heldMachine, launchableMachines } from '../composables/useWorkspaceAgentLaunch'
import { isSessionLive } from '../composables/useMachineFormat'
import { pageAccount } from '../utils/pageAccount'

const props = defineProps({
  workspace: { type: Object, default: null },
  /** Say nothing unless a machine waits. */
  onlyHeld: { type: Boolean, default: false },
})

const held = ref(null)
const mine = computed(() => !pageAccount())
const offline = computed(() =>
  props.workspace?.id && !props.workspace.agentConnected && !props.workspace.archivedAt ? props.workspace.id : ''
)

// The machine its agent is on, or any when there is none to start it on.
async function look(id) {
  held.value = null
  if (!id) return
  try {
    const [{ machines = [] }, { sessions = [] }] = await Promise.all([api.fetchMachines(), api.fetchWorkspaceSessions(id)])
    if (id !== offline.value) return
    const running = sessions.filter((s) => isSessionLive(s.status)).map((s) => s.machineId)
    held.value =
      heldMachine(machines.filter((m) => running.includes(m.id))) ??
      (launchableMachines(machines).length ? null : heldMachine(machines))
  } catch {
    // What it says without knowing is still true.
  }
}
watch(offline, look, { immediate: true })
</script>

<template>
  <ComposerNotice v-if="held" tone="red" pulse data-test="agent-held">
    <template v-if="mine">
      Agent Offline. {{ held.name || held.hostname }} waits to be confirmed.
      <router-link :to="`/machines/${held.id}`" class="underline">Confirm the machine</router-link>
    </template>
    <template v-else>Agent Offline. The person whose account this is has to confirm a machine first.</template>
  </ComposerNotice>
  <ComposerNotice v-else-if="!onlyHeld" tone="red" pulse>Agent Offline. Messages cannot be delivered.</ComposerNotice>
</template>
