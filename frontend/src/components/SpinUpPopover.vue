<!--
  Copyright 2026 Contextual, Inc. https://agentrq.com
  This notice may not be modified or removed.
  SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial
-->

<!--
  Spin up's one question: which machine, and what to run. Everything else —
  the fork's name, where the task goes — follows from the task. On a wide
  screen it opens in the middle, like a dialog, rather than beside a button
  that may sit in a corner; on a phone it stays beside the button. It opens on
  the parent's last launch, so the common case is one more click.

  What to run is picked with the picker every launch form uses
  (`useLaunchPicker` over AgentPickerPanel), so an agent, its model, effort,
  auto-compact window and mode are chosen here as they are anywhere else.
-->
<script setup>
import { computed, ref } from 'vue'
import { BUTTON_ROW, CANCEL_BUTTON, PRIMARY_BUTTON } from '../utils/formStyles'
import { useRouter } from 'vue-router'
import AgentPickerPanel from './AgentPickerPanel.vue'
import AgentModeRow from './AgentModeRow.vue'
import AgentSignInDialog from './AgentSignInDialog.vue'
import UnverifiedAgentConsent from './UnverifiedAgentConsent.vue'
import LaunchTargetInput from './LaunchTargetInput.vue'
import { MACHINE_ICON } from '../composables/useTeamMode'
import { terminalPath } from '../composables/useTerminalView'
import { spinUpName } from '../composables/useSpinUp'
import { useLaunchPicker } from '../composables/useAgentPicker'
import { useWorkspaceStore } from '../stores/workspaceStore'
import { useViewport } from '../composables/useViewport'

const props = defineProps({
  // The object `useSpinUp()` returns; the view that owns the button owns it.
  spin: { type: Object, required: true },
})

const emit = defineEmits(['done'])

const router = useRouter()
const workspaceStore = useWorkspaceStore()

const task = computed(() => props.spin.state.task)
// The picker the launch forms use, over the spin up's own kind and
// parameters. Its models are the parent's to answer for: the fork's folder is
// made from the parent's, and the fork does not exist yet.
const {
  selection,
  agents: rail,
  agent: picked,
  models,
  autocompacts,
  loading: modelsLoading,
  modelsNote,
  state: agentState,
  recall,
  modes,
  mode,
} = useLaunchPicker(props.spin, () => props.spin.state.workspace?.id)

// An agent that is not signed in would only ask for it in the fork's
// terminal: the button signs it in instead, and the sign-in ends on Spin up.
// The dialog is drawn over the page, so the popover steps aside meanwhile.
const needsSignIn = computed(() => agentState.value === 'signInRequired')
const signingIn = ref(false)

const { isMobile } = useViewport()
// As wide as the agent picker needs for its rail, models and effort, as the
// composer's is, and on a phone no wider than the screen.
const width = 440
const style = computed(() => {
  if (!isMobile.value) {
    return { top: '50%', left: '50%', transform: 'translate(-50%, -50%)', width: `${width}px`, maxHeight: 'calc(100vh - 32px)' }
  }
  const vw = window.innerWidth
  const vh = window.innerHeight
  const { x, y, top } = props.spin.state
  const w = Math.min(width, vw - 16)
  const left = Math.max(8, Math.min(x - w + 24, vw - w - 8))
  const box = { left: `${left}px`, width: `${w}px` }
  // Capped to the screen so the rest scrolls inside it, and on whichever
  // side of the button has more room: uncapped, it ran off a phone's bottom.
  const below = vh - y - 16
  const above = top - 16
  if (below >= above) return { ...box, top: `${y + 8}px`, maxHeight: `${below}px` }
  return { ...box, bottom: `${vh - top + 8}px`, maxHeight: `${above}px` }
})

// A run names its step from the moment it starts, so a running label always has one.
const runLabel = computed(() => {
  if (!props.spin.running.value) return 'Spin up'
  return { fork: 'Forking…', move: 'Moving…', launch: 'Starting…' }[props.spin.step.value]
})

async function start() {
  const result = await props.spin.run()
  if (!result) return
  // The fork exists either way, so the sidebar should show it either way.
  workspaceStore.fetchWorkspaces()
  emit('done', result)
  if (result.session) {
    const to = terminalPath(result.session)
    if (to) router.push(to)
  }
}
</script>

<template>
  <Teleport to="body">
    <div v-if="task && !signingIn" class="fixed inset-0 z-[140]" :class="isMobile ? '' : 'bg-black/20 dark:bg-black/40'" data-test="spin-up-backdrop" @click="spin.close()" @contextmenu.prevent="spin.close()"></div>
    <div v-if="task" v-show="!signingIn" role="dialog" aria-labelledby="spin-up-title" data-test="spin-up"
         class="fixed z-[150] p-4 overflow-y-auto bg-white dark:bg-zinc-900 border border-gray-100 dark:border-zinc-800 rounded-xl shadow-2xl space-y-3 text-left"
         :style="style" @click.stop @keydown.esc="spin.close()">
      <div class="min-w-0">
        <h2 id="spin-up-title" class="text-sm font-bold text-gray-800 dark:text-zinc-200">Spin up</h2>
        <p class="text-[11px] text-gray-500 dark:text-zinc-400 mt-0.5 break-words">
          Forks {{ spin.state.workspace?.name }} as
          <span class="font-semibold text-gray-900 dark:text-zinc-100">{{ spinUpName(task) }}</span>,
          moves this task into it and starts an agent there.
        </p>
      </div>

      <div v-if="spin.available.value.length > 1">
        <p id="spin-up-machine-label" class="block text-[10px] font-black uppercase tracking-widest text-gray-400 dark:text-zinc-500 mb-1">Machine</p>
        <LaunchTargetInput id="spin-up-machine" :model-value="spin.machineId.value" @update:model-value="spin.machineId.value = $event"
                           :items="spin.available.value" :icon="MACHINE_ICON" id-prefix="spin-up-machine-option" size="compact"
                           labelled-by="spin-up-machine-label" list-label="Machines" placeholder="Pick a machine" data-test="spin-up-machine" />
      </div>
      <p v-else-if="spin.available.value.length === 1" class="text-[11px] text-gray-500 dark:text-zinc-400">
        On {{ spin.available.value[0].name }}, your only machine that is online.
      </p>

      <!-- The launch forms' picker, drawn in place. -->
      <div class="border border-gray-200 dark:border-zinc-800 rounded-lg overflow-hidden">
        <AgentPickerPanel
          v-model="selection"
          :agents="rail"
          :catalogue="spin.acpAgents.value"
          :models="models"
          :loading="modelsLoading"
          :note="modelsNote"
          :state="agentState"
          :machine-name="spin.selected.value?.name ?? ''"
          :autocompacts="autocompacts"
          :recall="recall"
          launch
        />
        <AgentModeRow v-if="modes.length" v-model="mode" :modes="modes" />
      </div>
      <UnverifiedAgentConsent v-if="spin.unverifiedAgent.value" v-model="spin.params.value.allowUnverified" id-prefix="spin-up" :agent="spin.params.value.agent" />

      <ul v-if="spin.blockers.value.length" class="space-y-1">
        <li v-for="b in spin.blockers.value" :key="b.reason" class="text-[11px] text-gray-500 dark:text-zinc-400">
          {{ b.reason }}
          <router-link v-if="b.fix" :to="b.fix.to" class="underline hover:text-gray-700 dark:hover:text-zinc-200" @click="spin.close()">{{ b.fix.label }}</router-link>
        </li>
      </ul>

      <p v-if="spin.error.value" data-test="spin-up-error" class="text-[11px] text-red-600 dark:text-red-400 font-medium break-words">{{ spin.error.value }}</p>
      <router-link v-if="spin.forked.value" :to="`/workspaces/${spin.forked.value.id}`" @click="spin.close()"
                   class="block text-[11px] font-semibold underline text-gray-700 dark:text-zinc-200">Open {{ spin.forked.value.name }}</router-link>

      <div data-test="spin-up-actions" :class="BUTTON_ROW">
        <button type="button" @click="spin.close()"
                :class="CANCEL_BUTTON">
          Cancel
        </button>
        <button v-if="needsSignIn" type="button" data-test="spin-up-sign-in" @click="signingIn = true"
                :class="PRIMARY_BUTTON">
          Sign in
        </button>
        <button v-else type="button" data-test="spin-up-run" :disabled="!spin.canRun.value" @click="start"
                :class="PRIMARY_BUTTON">
          {{ runLabel }}
        </button>
      </div>
    </div>
    <!-- On the machine picked. A machine is picked only once Spin up has
         opened on a workspace, so the workspace is always there. -->
    <AgentSignInDialog
      v-if="spin.selected.value"
      :show="signingIn"
      :agent="picked"
      :machine="spin.selected.value"
      :workspace-id="spin.state.workspace.id"
      :allow-unverified="!!spin.params.value.allowUnverified"
      start-label="Spin up"
      @signed-in="spin.recheck()"
      @start="start"
      @close="signingIn = false"
    />
  </Teleport>
</template>
