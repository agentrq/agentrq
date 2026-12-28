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
import { computed, onMounted, onUnmounted, ref, watch } from 'vue'
import * as api from '../api'
import { useEventBus } from '../useEventBus'
import { useStreamReconnect } from '../composables/useStreamReconnect'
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

// Only the last read asked for is shown: an older one may answer after it.
let asked = 0

// The machine its agent is on, or any when there is none to start it on.
async function look(id) {
  const read = ++asked
  if (!id) {
    held.value = null
    return
  }
  try {
    const [{ machines = [] }, sessions] = await Promise.all([api.fetchMachines(), api.fetchWorkspaceSessions(id)])
    if (read !== asked) return
    const running = sessions.filter((s) => isSessionLive(s.status)).map((s) => s.machineId)
    held.value =
      heldMachine(machines.filter((m) => running.includes(m.id))) ??
      (launchableMachines(machines).length ? null : heldMachine(machines))
  } catch {
    // What it says without knowing is still true.
  }
}
watch(
  offline,
  (id) => {
    held.value = null
    look(id)
  },
  { immediate: true }
)

// A held machine says nothing of itself to a page, so any word of this one is
// that something changed: it was confirmed, say from another device. Of any
// other, only that it waits now.
const { connect, disconnect, onEvent, isConnected } = useEventBus(undefined, { buffer: false })
// Read again once the server is back, so a read that failed is not the last.
useStreamReconnect(isConnected, () => look(offline.value))
onMounted(() => {
  onEvent((event) => {
    if (event?.type !== 'machine.updated') return
    if (event.payload?.needsConfirmation || event.payload?.id === held.value?.id) look(offline.value)
  })
  connect()
})
onUnmounted(disconnect)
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
