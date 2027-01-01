<!--
  Copyright 2027 Contextual, Inc. https://agentrq.com
  This notice may not be modified or removed.
  SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial
-->

<!--
  Starting an agent for the workspace you are looking at.

  The same launch as the machine page's, from the other end, so it uses the
  same rules (`useWorkspaceAgentLaunch`) and the same picker
  (`useLaunchPicker`) — somebody who has used one should recognise the other.

  It offers itself only when there is an online machine to run on. With no
  machines it renders nothing rather than a button that cannot work, and the
  page around it offers to set one up (`no-machine`), or names the machine to
  start again (`offline-machine`). It follows the machines live, so a machine
  coming back turns into the button without a reload.
-->
<script setup>
import { computed, onMounted, onUnmounted, ref, watch } from 'vue'
import { CANCEL_BUTTON, PRIMARY_BUTTON } from '../utils/formStyles'
import { useRouter } from 'vue-router'
import { useWorkspaceAgentLaunch } from '../composables/useWorkspaceAgentLaunch'
import AgentPickerPanel from './AgentPickerPanel.vue'
import AgentModeRow from './AgentModeRow.vue'
import SegmentedControl from './SegmentedControl.vue'
import UnverifiedAgentConsent from './UnverifiedAgentConsent.vue'
import AgentSignInDialog from './AgentSignInDialog.vue'
import { MACHINE_ICON } from '../utils/icons'
import { terminalPath } from '../composables/useTerminalView'
import { launchFolderNote } from '../composables/useAgentLaunch'
import { useLaunchPicker } from '../composables/useAgentPicker'
import { useWorkspaceStore } from '../stores/workspaceStore'
import { useEventBus } from '../useEventBus'
import { useStreamReconnect } from '../composables/useStreamReconnect'

// It sits in the workspace's empty state, folded until asked for.
const props = defineProps({
  workspace: { type: Object, default: null },
  // A phone's page of its own: no card around the form, so the picker gets the
  // screen's width, as the new-task picker does.
  bare: { type: Boolean, default: false },
})

const emit = defineEmits(['started', 'availability', 'no-machine', 'offline-machine', 'confirm-machine', 'open'])

const router = useRouter()
const workspace = computed(() => props.workspace)
// A fork's folder is made from its parent's on the first launch, so the parent
// is what says where it will run, and whether it can.
const workspaceStore = useWorkspaceStore()
const parent = computed(() =>
  props.workspace?.forkOfId ? workspaceStore.getWorkspace(props.workspace.forkOfId) ?? null : null
)
const folderNote = computed(() => launchFolderNote(props.workspace, parent.value))
const launcher = useWorkspaceAgentLaunch({ workspace, parent })

const {
  available,
  selected,
  error,
  launching,
  machineId,
  params,
  offered,
  noMachine,
  offlineMachine,
  toConfirm,
  blockers,
  canLaunch,
  canQuickLaunch,
  acpAgents,
  unverifiedAgent,
} = launcher

// The picker the machine page uses, over this launch's own kind and parameters.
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
  label: pickedLabel,
  modes,
  mode,
} = useLaunchPicker(launcher, () => props.workspace?.id)

// Several machines are a choice made beside the buttons; one is named in the corner.
const machineOptions = computed(() => available.value.map((m) => ({ value: m.id, label: m.name, test: `start-agent-machine-${m.id}` })))

const open = ref(false)
const started = ref(null)

// Machine events ride the account's stream, not the workspace's.
const { connect, disconnect, onEvent, isConnected } = useEventBus(undefined, { buffer: false })
useStreamReconnect(isConnected, launcher.load)
onMounted(() => {
  launcher.load()
  onEvent(launcher.handleEvent)
  connect()
})
onUnmounted(disconnect)

// The page outside needs this: when there is a machine to run on, starting an
// agent is what the page leads with.
watch(offered, (value) => emit('availability', value), { immediate: true })
// And when there is nowhere to run at all, the page offers to set a machine up.
watch(noMachine, (value) => emit('no-machine', value), { immediate: true })
// Unless one of them is only down: then the page names it, to start it again.
watch(offlineMachine, (value) => emit('offline-machine', value), { immediate: true })
// Or waits to be confirmed: then the page leads to it.
watch(toConfirm, (value) => emit('confirm-machine', value), { immediate: true })
// So the page can fold its own introduction away while the form is open: the
// form's heading says the same thing, and the room is better spent on it.
watch(
  () => open.value && offered.value,
  (value) => emit('open', value),
  { immediate: true }
)

/** The machine that will run it, when there is no choice to make. */
const onlyMachine = computed(() => (available.value.length === 1 ? available.value[0] : null))

/** The button starts what it names: the picked agent. */
const primaryLabel = computed(() => (launching.value || started.value ? 'Starting…' : `Start ${picked.value.name}`))

// An agent that is not signed in would be refused: the button signs it in
// instead, and the sign-in ends on Start.
const needsSignIn = computed(() => agentState.value === 'signInRequired')
const signingIn = ref(false)
function signedIn() {
  launcher.recheck?.()
}

const quickLabel = computed(() => {
  if (launching.value || started.value) return 'Starting…'
  return canQuickLaunch.value ? `Start ${picked.value.name}` : 'Start an agent'
})

/**
 * In the workspace, starting an agent should take one click. The folded
 * button starts what it names, the workspace's last launch or else the
 * browser's, when nothing is left to decide (`canQuickLaunch`); with a
 * machine to pick, a blocker to read or the agent list still on its way, it
 * opens the form that asks instead.
 */
function quickStart() {
  if (canQuickLaunch.value) start()
  else open.value = true
}

async function start() {
  const session = await launcher.launch()
  if (!session) return
  started.value = session
  emit('started', session)
  // Straight to the terminal: the daemon has been *asked*, and what happens
  // next — the folder missing, the agent booting, the first question it wants
  // answering — is visible there and nowhere else. Leaving somebody on an
  // empty workspace page with a toast would hide the only thing worth
  // watching. The path is `terminalPath`'s to build, shared with the machine
  // page so the two launches cannot drift.
  const to = terminalPath(session)
  if (to) router.push(to)
}
</script>

<template>
  <!-- Open, wide enough for the picker's three columns, and no wider: it
       sits alone in the page's middle. -->
  <div
    v-if="offered"
    :class="open ? 'w-full max-w-2xl' : 'w-full max-w-[420px]'"
  >
    <!-- Folded: one click starts what it names, when nothing is left to
         decide. Otherwise the same button opens the form that asks. -->
    <template v-if="!open">
      <button
        type="button"
        data-test="start-agent-quick"
        :disabled="launching || !!started"
        @click="quickStart"
        :class="['w-full', PRIMARY_BUTTON]"
      >
        {{ quickLabel }}
      </button>
      <p class="mt-2 text-[11px] text-gray-500 dark:text-zinc-400 font-medium text-center">
        <template v-if="canQuickLaunch">
          on {{ selected?.name }} · {{ pickedLabel }} ·
          <button
            type="button"
            data-test="start-agent-change"
            @click="open = true"
            class="underline hover:text-gray-800 dark:hover:text-zinc-200"
          >Change</button>
        </template>
        <template v-else-if="onlyMachine">on {{ onlyMachine.name }}</template>
      </p>
      <p v-if="error" class="mt-2 text-[11px] text-red-600 dark:text-red-400 font-medium text-center">{{ error }}</p>
    </template>

    <!-- The machine page's picker, drawn in place. No folder field: an agent
         runs in the workspace's folder, and only a fork, whose folder is not
         its parent's, says where. -->
    <div
      v-if="open"
      :class="bare ? '' : 'border border-gray-100 dark:border-zinc-800 rounded-xl p-5 bg-white dark:bg-zinc-900'"
      class="space-y-4 text-left animate-in fade-in slide-in-from-bottom-2 duration-300"
      data-test="start-agent-form"
    >
      <div class="flex items-baseline gap-3">
        <h2 class="text-sm font-bold text-gray-800 dark:text-zinc-200">Start an agent</h2>
        <!-- One machine is not a choice: its name is all there is to say. -->
        <span v-if="onlyMachine" data-test="start-agent-only-machine"
              class="ml-auto min-w-0 flex items-center gap-1.5 text-[11px] font-semibold text-gray-400 dark:text-zinc-500">
          <svg class="w-3.5 h-3.5 shrink-0 self-center" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2" aria-hidden="true"><path stroke-linecap="round" stroke-linejoin="round" :d="MACHINE_ICON" /></svg>
          <span class="truncate">{{ onlyMachine.name }}</span>
        </span>
      </div>
      <p v-if="workspace?.forkOfId && !workspace?.workingDirectory" data-test="fork-folder-note" class="-mt-3 text-[11px] text-gray-500 dark:text-zinc-400 break-words">
        Runs in a folder of its own — {{ folderNote }}
      </p>

      <div class="border border-gray-200 dark:border-zinc-800 rounded-lg overflow-hidden">
        <AgentPickerPanel
          v-model="selection"
          :agents="rail"
          :catalogue="acpAgents"
          :models="models"
          :loading="modelsLoading"
          :note="modelsNote"
          :state="agentState"
          :machine-name="selected?.name ?? ''"
          :autocompacts="autocompacts"
          :recall="recall"
          launch
        />
        <AgentModeRow v-if="modes.length" v-model="mode" :modes="modes" />
      </div>
      <UnverifiedAgentConsent v-if="unverifiedAgent" v-model="params.allowUnverified" id-prefix="start-agent" :agent="params.agent" />

      <!-- Said before the button rather than after it is pressed. -->
      <ul v-if="blockers.length" class="space-y-1">
        <li
          v-for="b in blockers"
          :key="b.reason"
          class="text-[11px] text-gray-500 dark:text-zinc-400"
        >
          {{ b.reason }}
          <router-link v-if="b.fix" :to="b.fix.to" class="underline hover:text-gray-700 dark:hover:text-zinc-200">{{
            b.fix.label
          }}</router-link>
        </li>
      </ul>

      <p v-if="error" class="text-[11px] text-red-600 dark:text-red-400 font-medium">{{ error }}</p>

      <!-- Several machines are picked beside the buttons; Cancel sits before
           Start so the primary action ends the row. -->
      <div class="flex flex-wrap items-center justify-end gap-2">
        <SegmentedControl v-if="available.length > 1" v-model="machineId" :options="machineOptions" class="mr-auto" data-test="start-agent-machine" />
        <button
          type="button"
          @click="open = false"
          :class="CANCEL_BUTTON"
        >
          Cancel
        </button>
        <button
          v-if="needsSignIn"
          type="button"
          data-test="start-agent-sign-in"
          @click="signingIn = true"
          :class="PRIMARY_BUTTON"
        >
          Sign in
        </button>
        <button
          v-else
          type="button"
          data-test="start-agent-start"
          :disabled="!canLaunch"
          @click="start"
          :class="PRIMARY_BUTTON"
        >
          {{ primaryLabel }}
        </button>
      </div>
      <AgentSignInDialog
        v-if="selected"
        :show="signingIn"
        :agent="picked"
        :machine="selected"
        :workspace-id="workspace?.id ?? ''"
        :allow-unverified="!!params.allowUnverified"
        :start-label="`Start ${picked.name}`"
        @signed-in="signedIn"
        @start="start"
        @close="signingIn = false"
      />
    </div>
  </div>
</template>
