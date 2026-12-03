<!--
  Copyright 2026 Contextual, Inc. https://agentrq.com
  This notice may not be modified or removed.
  SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial
-->

<!--
  Starting an agent for the workspace you are looking at.

  The same launch as the machine page's, from the other end, so it uses the
  same rules (`useWorkspaceAgentLaunch`) and the same visual language as the
  form there — somebody who has used one should recognise the other.

  It offers itself only when there is an online machine to run on. With no
  machines the setup guide is still the honest answer, and this renders
  nothing rather than a button that cannot work.
-->
<script setup>
import { computed, onMounted, ref, watch } from 'vue'
import { CANCEL_BUTTON, PRIMARY_BUTTON } from '../utils/formStyles'
import { useRouter } from 'vue-router'
import { useWorkspaceAgentLaunch } from '../composables/useWorkspaceAgentLaunch'
import { MACHINE_ICON } from '../composables/useTeamMode'
import { terminalPath } from '../composables/useTerminalView'
import { launchFolderNote } from '../composables/useAgentLaunch'
import { useWorkspaceStore } from '../stores/workspaceStore'
// PROTOTYPE: the one agent picker (design: Pano 0mz71gOQbjY, section 9).
import AgentPickerPanel from './AgentPickerPanel.vue'
import UnverifiedAgentConsent from './UnverifiedAgentConsent.vue'
import SegmentedControl from './SegmentedControl.vue'
import { PICKER_AGENTS, findAgent, sameSelection, selectionLabel } from '../composables/useAgentPicker'

const props = defineProps({
  workspace: { type: Object, default: null },
  // 'hero' is the workspace's empty state, where this is one action beside
  // another and stays folded until asked for. 'card' is the setup page, where
  // a form is what the whole page is made of and folding it would just add a
  // click.
  variant: { type: String, default: 'hero' },
})

const emit = defineEmits(['started', 'availability', 'no-machine', 'open'])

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
  kind,
  params,
  offered,
  noMachine,
  blockers,
  canLaunch,
  canQuickLaunch,
  acpAgents,
  acpModels,
  claudeModels,
  pickAcpAgent,
  unverifiedAgent,
} = launcher

const open = ref(props.variant === 'card')
const started = ref(null)

// PROTOTYPE: the picker's choice and the launch's kind and fields, kept in
// step both ways. The launcher restores the last launch after this is set up,
// and the button must name, and start, that one.
const pickerAgents = ref([...PICKER_AGENTS])
function pickOfLaunch() {
  const p = params.value ?? {}
  return kind.value === 'acp-gateway'
    ? { agentId: p.agent || 'codex-acp', modelId: p.model ?? '', effort: p.effort ?? '', autocompact: '' }
    : { agentId: 'claude-code', modelId: p.model ?? '', effort: p.effort ?? '', autocompact: p.autocompact ?? '' }
}
const pick = ref(pickOfLaunch())
watch([kind, params], () => {
  const next = pickOfLaunch()
  if (sameSelection(next, pick.value)) return
  const agent = findAgent(pickerAgents.value, next.agentId)
  if (agent && !pickerAgents.value.includes(agent)) pickerAgents.value.push(agent)
  pick.value = next
}, { deep: true })
watch(pick, (sel) => {
  if (sameSelection(sel, pickOfLaunch())) return
  if (sel.agentId === 'claude-code') {
    kind.value = 'claude-code'
    params.value = { ...params.value, model: sel.modelId, effort: sel.effort, autocompact: sel.autocompact }
  } else {
    kind.value = 'acp-gateway'
    params.value = { ...params.value, agent: sel.agentId, model: sel.modelId, effort: sel.effort }
  }
}, { deep: true })
// The machine's own answers wherever it has given them: Claude Code's models
// as its Claude reported them (the fixed list until then), and the chosen ACP
// agent's as the gateway did.
const shownAgents = computed(() => pickerAgents.value.map((a) => {
  if (a.id === 'claude-code') return { ...a, models: claudeModels.value }
  if (a.id !== pick.value.agentId || a.kind !== 'acp' || !acpModels.value.length) return a
  const reported = acpModels.value.filter((m) => m?.id).map((m) => ({ id: m.id, name: m.name || m.id, group: m.group }))
  return { ...a, models: [{ id: '', name: 'Default' }, ...reported] }
}))
const pickedAgent = computed(() => findAgent(shownAgents.value, pick.value.agentId))
// The folded line's words for it, as main has them: "default model" when
// nothing is picked.
const pickLabel = computed(() => selectionLabel(pickedAgent.value, pick.value).replace(/^Default model/, 'default model'))
const machineOptions = computed(() => available.value.map((m) => ({ value: m.id, label: m.name, test: `start-agent-machine-${m.name}` })))
function addPickerAgent(a) {
  if (!pickerAgents.value.some((b) => b.id === a.id)) pickerAgents.value.push(a)
}

onMounted(launcher.load)

// The page outside needs this: when there is a machine to run on, starting an
// agent is the primary action and the setup guide becomes the secondary one.
// Two primary buttons side by side ask somebody to choose before they know the
// difference.
watch(offered, (value) => emit('availability', value), { immediate: true })
// And when there is nowhere to run at all, setting up a machine is what the
// setup page should lead with.
watch(noMachine, (value) => emit('no-machine', value), { immediate: true })
// So the page can fold its own introduction away while the form is open: the
// form's heading says the same thing, and the room is better spent on it.
watch(
  () => open.value && offered.value,
  (value) => emit('open', value),
  { immediate: true }
)

/** The machine that will run it, when there is no choice to make. */
const onlyMachine = computed(() => (available.value.length === 1 ? available.value[0] : null))

const primaryLabel = computed(() => {
  if (launching.value) return 'Starting…'
  return started.value ? 'Starting…' : 'Start an agent'
})

/** What the folded button would start: the agent's own name where it has one. */
const agentLabel = computed(() => {
  if (kind.value !== 'acp-gateway') return 'Claude Code'
  const id = (params.value?.agent ?? '').trim()
  return pickedAgent.value?.name || acpAgents.value.find((a) => a.id === id)?.name || id
})


const quickLabel = computed(() => {
  if (launching.value || started.value) return 'Starting…'
  return canQuickLaunch.value ? `Start ${agentLabel.value}` : 'Start an agent'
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
  <!-- One width for the open form, the machine page's too (#1425): wide
       enough to pair Agent with Model, narrow enough that no field becomes a
       bar across the screen. -->
  <div
    v-if="offered"
    :class="variant === 'card' || open ? 'w-full max-w-2xl' : 'w-full max-w-[420px]'"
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
          on {{ selected?.name }} · {{ pickLabel }} ·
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

    <!-- PROTOTYPE: the composer's picker, drawn in place. The machine is a
         choice only when there is more than one online; with one, its name
         is all there is to say. -->
    <div
      v-if="open"
      class="border border-gray-100 dark:border-zinc-800 rounded-xl bg-white dark:bg-zinc-900 text-left animate-in fade-in slide-in-from-bottom-2 duration-300"
      data-test="start-agent-form"
    >
      <div class="h-12 px-5 flex items-center gap-2">
        <h2 class="text-sm font-bold text-gray-800 dark:text-zinc-200">Start an agent</h2>
        <span v-if="onlyMachine" class="ml-auto flex items-center gap-1.5 text-[11px] font-semibold text-gray-400 dark:text-zinc-500" data-test="start-agent-only-machine">
          <svg class="w-3.5 h-3.5" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2"><path stroke-linecap="round" stroke-linejoin="round" :d="MACHINE_ICON" /></svg>
          {{ onlyMachine.name }}
        </span>
      </div>
      <!-- A fork's folder is not a choice, but it is not the parent's either:
           said, only on a fork, so a start there is no surprise. -->
      <p v-if="workspace?.forkOfId && !workspace?.workingDirectory" data-test="fork-folder-note" class="px-5 -mt-1 mb-3 text-[11px] text-gray-500 dark:text-zinc-400">Runs in a folder of its own — {{ folderNote }}</p>
      <div class="mx-5 border border-gray-200 dark:border-zinc-800 rounded-lg overflow-hidden">
        <AgentPickerPanel v-model="pick" :agents="shownAgents" launch :height="296" @add="addPickerAgent" />
      </div>
      <!-- Kept from the form this replaces: consent to an install with no
           checksum, asked of that one agent. -->
      <UnverifiedAgentConsent v-if="unverifiedAgent" v-model="params.allowUnverified" class="mx-5 mt-3" id-prefix="start-agent" :agent="params.agent" />
      <div class="px-5 pt-3 space-y-1" v-if="blockers.length || error">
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
      </div>

      <!-- Set apart and to the right, as on the machine page; Cancel sits
           before Start so the primary action ends the row. -->
      <div class="flex items-center justify-end gap-2 px-5 py-4">
        <SegmentedControl v-if="available.length > 1" :options="machineOptions" v-model="machineId" class="mr-auto" data-test="start-agent-machine" />
        <button
          v-if="variant === 'hero'"
          type="button"
          @click="open = false"
          :class="CANCEL_BUTTON"
        >
          Cancel
        </button>
        <button
          type="button"
          data-test="start-agent-start"
          :disabled="!canLaunch"
          @click="start"
          :class="PRIMARY_BUTTON"
        >
          {{ launching || started ? 'Starting…' : `Start ${pickedAgent?.name ?? 'an agent'}` }}
        </button>
      </div>
    </div>
  </div>
</template>
