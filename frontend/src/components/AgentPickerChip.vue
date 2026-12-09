<!--
  Copyright 2026 Contextual, Inc. https://agentrq.com
  This notice may not be modified or removed.
  SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial
-->

<!--
  The running agent's model and effort, as one chip: in a task's reply box and
  the New Task form. It opens the picker on that agent alone (no other agent
  is offered while one runs), and asks it to switch as AgentModelPicker and
  AgentEffortPicker do: "…" until the agent's own report confirms the change,
  and back to what is true if it never does.

  A pick is sent when the person closes the popover (a click outside, or the
  chip again), never on the pick itself, so a model and an effort chosen
  together are one visit, not two. Nothing shows unless the agent offers a
  choice it will act on: Claude Code in a terminal takes its model at launch.

  In the form, a native ACP agent's session mode is picked too: a row under
  the columns, with the picked mode's description, from the modes the agent
  reports (only those that still ask before a tool runs). A running task
  switches its mode with /mode instead.

  In the form a pick is the new task's alone: it goes into `choice` and is sent
  with the task, never to the running agent, whose other tasks it would move.
  There the rail offers every agent, running or not, named by the id it was
  started as: a running one with what it reports, any other on its default.
  Claude Code in a terminal reports nothing, so it offers its terminal's
  models and levels, which the server types in as it hands the task over. A
  task never moves between a terminal and ACP: while only one kind runs, the
  other is not offered.

  In a task's reply box with `handoff`, the rail is offered too. The task's own
  agent is switched as above; another agent is only staged, in `staged`, for
  the reply box to hand the task to on Send.
-->
<script setup>
import { computed, nextTick, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import AgentLogo from './AgentLogo.vue'
import AgentPickerPanel from './AgentPickerPanel.vue'
import SegmentedControl from './SegmentedControl.vue'
import { DEFAULT_MODEL, attachedAgents, pickerModelGroups, taskRailAgents } from '../composables/useAgentPicker'
import { useAcpRegistry } from '../composables/useAcpRegistry'
import { usedAcpAgents } from '../composables/useAgentLaunch'
import { useAgentModelPicker } from '../composables/useAgentModelPicker'
import { useAgentEffortPicker } from '../composables/useAgentEffortPicker'
import { CLAUDE_CODE_TERMINAL, eitherOption, useClaudeCodeOptions } from '../composables/useClaudeCodeOptions'
import { terminalPath } from '../composables/useTerminalView'
import { useToasts } from '../composables/useToasts'
import { useTooltipStore } from '../stores/tooltipStore'
import { setAgentEffort, setAgentModel } from '../api'

const props = defineProps({
  /** The workspace whose agent is asked: read live, never copied. */
  workspace: { type: Object, default: null },
  /** composer: a task's reply box; form: the New Task form's row of controls. */
  variant: { type: String, default: 'composer' },
  /** The agent the task names (its chosenAgent), when it names one. */
  taskAgent: { type: String, default: '' },
  /** composer: another agent may be picked, staging a handoff to it. */
  handoff: { type: Boolean, default: false },
})
/** form: the { agent, model, effort, mode } picked for the new task, null until one is. */
const choice = defineModel('choice', { type: Object, default: null })
/** handoff: the { agent, model, effort } the task is to be handed to, null for none. */
const staged = defineModel('staged', { type: Object, default: null })
const forTask = computed(() => props.variant === 'form')
const railed = computed(() => forTask.value || props.handoff)

// The task's own agent among those attached, by the id it was started as or
// the name it gave: the chip shows and switches that one, never another
// agent's models.
const taskEntry = computed(() =>
  props.taskAgent ? (props.workspace?.agents ?? []).find((a) => a.agent === props.taskAgent || a.name === props.taskAgent) ?? null : null,
)
// The workspace as seen from that agent: what it offers in place of the
// workspace's pick.
const scoped = computed(() => {
  const entry = taskEntry.value
  if (!entry) return props.workspace
  return { ...props.workspace, agentClient: entry, agentModels: entry.models, agentEffort: entry.effort }
})
const switchTo = () => taskEntry.value?.agent

const agentModels = useAgentModelPicker({ workspace: () => scoped.value, selectModel: (id) => setAgentModel(props.workspace.id, id, switchTo()) })
const agentEfforts = useAgentEffortPicker({ workspace: () => scoped.value, selectEffort: (id) => setAgentEffort(props.workspace.id, id, switchTo()) })
// Claude Code in a terminal reports nothing and is switched by typing into it,
// so it is offered only where no agent switches itself.
const claude = useClaudeCodeOptions({ workspace: () => scoped.value })
const viaTerminal = computed(() => !agentModels.available.value && !agentEfforts.available.value && claude.available.value)
const models = eitherOption(viaTerminal, claude.models, agentModels)
const efforts = {
  ...eitherOption(viaTerminal, claude.efforts, agentEfforts),
  efforts: computed(() => (viaTerminal.value ? claude.efforts.efforts.value : agentEfforts.efforts.value)),
}
const { addToast } = useToasts()

// ── The form: every agent ───────────────────────────────────────────────
const attached = computed(() => attachedAgents(props.workspace))
const entryFor = (id) => attached.value.find((a) => a.agent === id) ?? null
const registry = useAcpRegistry().agents
const usedAgents = usedAcpAgents()
const draft = ref(null)
/** The agent the task is on now, by the id it was started as. */
const currentId = computed(() => taskEntry.value?.agent || props.taskAgent || attached.value[0]?.agent || '')
/** Whether picking id stages a handoff: another agent than the task's. */
const other = (id) => props.handoff && id !== currentId.value
const rail = computed(() => taskRailAgents(attached.value, registry.value,
  { used: usedAgents, picked: [currentId.value, choice.value?.agent, staged.value?.agent, draft.value?.agent] }))
/** Claude Code running in this workspace's terminal, which reports nothing of its own. */
const inTerminal = (id) => id === CLAUDE_CODE_TERMINAL.id && claude.available.value
/** What an agent offers the task: a running one's own report, else its default. */
const modelsFor = (id) => (inTerminal(id) ? claude.modelList.value : entryFor(id)?.models?.models?.filter((m) => m?.id) ?? [DEFAULT_MODEL])
const effortsFor = (id) => (inTerminal(id) ? claude.efforts.efforts.value : entryFor(id)?.effort?.efforts ?? [])
/** A running ACP agent's session modes, worth a choice only when there are two. */
const modesFor = (id) => {
  const list = (entryFor(id)?.mode?.modes ?? []).filter((m) => m?.id)
  return list.length > 1 ? list : []
}
/** In the form, the kind of agent a task cannot be given: the other one, while only one kind runs. */
const offKind = computed(() => {
  if (!forTask.value) return ''
  const kinds = new Set(rail.value.filter((a) => a.running).map((a) => a.kind))
  if (kinds.size !== 1) return ''
  return kinds.has('terminal') ? 'acp' : 'terminal'
})
/**
 * Said under the picks: in the form, that a stopped agent holds the task; in a
 * handoff, what Send will do with it.
 */
const stoppedNote = computed(() => {
  if (!railed.value) return ''
  const id = draft.value.agent
  if (props.handoff ? !other(id) : entryFor(id)) return ''
  // Read only while open, and whatever is picked is on the rail.
  const { name } = rail.value.find((a) => a.id === id)
  if (!props.handoff) return `${name} isn't running here. The task waits for it, and starts on its default model.`
  return entryFor(id)
    ? `Send hands this task to ${name}, which starts it over and reads the thread.`
    : `${name} isn't running here: Send starts it and hands it this task, on its default model.`
})
/** The task's agent as the chip shows it: its pick, else the agent running. */
const formAgentId = computed(() => choice.value?.agent || attached.value[0]?.agent || '')

const available = computed(() => (railed.value ? !!props.workspace : models.available.value || efforts.available.value))
const pending = computed(() => models.isPending.value || efforts.isPending.value)
const sending = computed(() => models.sending.value || efforts.sending.value)

/** The running agent, as the picker names it: the only one on offer here. */
const agent = computed(() => {
  if (forTask.value) return rail.value.find((a) => a.id === formAgentId.value) ?? { id: '', kind: 'acp', name: 'Agent' }
  if (staged.value) return rail.value.find((a) => a.id === staged.value.agent)
  if (viaTerminal.value) return CLAUDE_CODE_TERMINAL
  const client = scoped.value.agentClient ?? {}
  return { id: client.name || 'agent', kind: 'acp', name: client.title || client.name || 'Agent' }
})
const modelList = computed(() => {
  // Drawn only while open, for the agent on.
  if (forTask.value || other(draft.value.agent)) return modelsFor(draft.value.agent)
  if (!models.available.value) return []
  return viaTerminal.value ? claude.modelList.value : scoped.value.agentModels.models.filter((m) => m?.id)
})
const effortList = computed(() => {
  if (forTask.value || other(draft.value.agent)) return effortsFor(draft.value.agent)
  return efforts.available.value ? efforts.efforts.value : []
})
// The new task's only: a row of its own under the columns, the picked mode's
// description beneath, so what a mode does is read before it is picked, on a
// phone too.
const modeList = computed(() => (forTask.value ? modesFor(draft.value.agent) : []))
const modeOptions = computed(() => modeList.value.map((m) => ({ value: m.id, label: m.name || m.id, test: `agent-picker-mode-${m.id}` })))
/** The mode picked in the popover, else the one the agent's new sessions open in. */
const draftMode = computed(() => draft.value?.mode || entryFor(draft.value?.agent)?.mode?.currentMode || '')
const draftModeNote = computed(() => modeList.value.find((m) => m.id === draftMode.value)?.description || '')
function pickMode(id) {
  draft.value = { ...draft.value, mode: id }
}
// In the form, the new task's pick; else what its agent is on, as running.
const formPick = computed(() => {
  if (choice.value?.agent) return choice.value
  if (inTerminal(formAgentId.value)) return { agent: formAgentId.value, model: claude.models.selectedId.value, effort: claude.efforts.selectedId.value }
  const entry = entryFor(formAgentId.value)
  return { agent: formAgentId.value, model: entry?.models?.currentModel ?? '', effort: entry?.effort?.currentEffort ?? '', mode: entry?.mode?.currentMode ?? '' }
})
// A pick no agent runs yet: the new task's, or the one staged for a handoff.
const pick = computed(() => (forTask.value ? formPick.value : staged.value))
const modelId = computed(() => (pick.value ? pick.value.model : models.selectedId.value))
const effortId = computed(() => (pick.value ? pick.value.effort : efforts.selectedId.value))
const nameIn = (list, id) => list.find((item) => item.id === id)?.name || id
const modelName = computed(() => (pick.value ? nameIn(modelsFor(pick.value.agent), pick.value.model) : models.selectedName.value))
const effortName = computed(() => (pick.value ? nameIn(effortsFor(pick.value.agent), pick.value.effort) : efforts.selectedName.value))
// Named in the form only, where it is the new task's to pick.
const modeName = computed(() => {
  const list = forTask.value ? modesFor(pick.value.agent) : []
  return list.length ? nameIn(list, pick.value.mode) || 'Mode' : ''
})
// As tall as its longer column, 40px of header and 29px a row, its group
// headings counted, and in the form as its rail, 40px a tile with + one more;
// a long list stops at the launch picker's height and scrolls.
const panelHeight = computed(() => {
  const groups = pickerModelGroups(modelList.value).filter((g) => g.name).length
  const columns = 52 + 29 * Math.max(modelList.value.length + groups, effortList.value.length)
  return Math.min(296, Math.max(columns, railed.value ? 44 + 40 * rail.value.length : 0))
})
const label = computed(() => {
  if (pick.value) {
    const offersEffort = effortsFor(pick.value.agent).length > 0
    return [modelName.value || DEFAULT_MODEL.name, offersEffort && (effortName.value || 'Effort'), modeName.value].filter(Boolean).join(' · ')
  }
  return [models.available.value && (modelName.value || 'Model'), efforts.available.value && (effortName.value || 'Effort')]
    .filter(Boolean)
    .join(' · ')
})
// An agent that offers no choice is named by itself.
const title = computed(() => [agent.value.name, label.value].filter(Boolean).join(' · '))
/** Picking a running agent brings what it runs now: the task's own as switched here, another as it reports. */
function recall(id) {
  if (id === currentId.value) return { model: models.selectedId.value, effort: efforts.selectedId.value }
  const entry = entryFor(id)
  return entry && { model: entry.models?.currentModel ?? '', effort: entry.effort?.currentEffort ?? '' }
}

const open = ref(false)
const trigger = ref(null)
const menu = ref(null)
const position = ref({ top: 0, left: 0, maxWidth: null })
// Hidden until placed: drawn first where it has no place yet, it would be
// seen travelling from the screen's corner to the chip.
const placed = ref(false)

// The store is reached only once a tip is shown, so a click works where no
// store is set up, as in the picker itself.
// A mouse's only: iOS takes a tap that shows one for a hover, and opens nothing.
let tipShown = false
function showTip(event) {
  if (open.value || event.pointerType !== 'mouse') return
  tipShown = true
  useTooltipStore().show(event, title.value, 'top')
}
function hideTip() {
  if (tipShown) useTooltipStore().hide()
  tipShown = false
}

const GAP = 8
const MARGIN = 8

/**
 * The edges the popover keeps inside: those of the box the chip is typed in
 * (`data-input-box`: the reply box, the New Task form), so on a phone it is no
 * wider than that box and lines up with it, rather than reaching past it.
 */
function bounds() {
  const box = trigger.value.closest('[data-input-box]')?.getBoundingClientRect()
  return { min: Math.max(MARGIN, box?.left ?? 0), max: Math.min(window.innerWidth - MARGIN, box?.right ?? Infinity) }
}

/** Above the chip while it fits there, left edges aligned, kept inside its bounds. */
async function place() {
  if (!open.value) return
  const anchor = trigger.value.getBoundingClientRect()
  const { min, max } = bounds()
  position.value = { ...position.value, maxWidth: max - min }
  await nextTick()
  const box = menu.value.getBoundingClientRect()
  const above = anchor.top - GAP - box.height >= MARGIN
  const top = above ? anchor.top - GAP - box.height : Math.min(anchor.bottom + GAP, window.innerHeight - box.height - MARGIN)
  const left = Math.min(Math.max(anchor.left, min), Math.max(min, max - box.width))
  position.value = { top: Math.max(MARGIN, top), left, maxWidth: max - min }
}

// What the popover opened on, so only what the person changed is asked for:
// a report that lands while it is open is not undone on close.
let opened = null

async function toggle() {
  hideTip()
  if (open.value) return close()
  opened = {
    agent: (props.handoff ? staged.value?.agent || currentId.value : agent.value.id) || rail.value[0].id,
    model: modelId.value, effort: effortId.value, mode: pick.value?.mode ?? '', autocompact: '',
  }
  draft.value = { ...opened }
  placed.value = false
  open.value = true
  await place()
  placed.value = true
}

/**
 * Closes, asking the agent for what changed: its model first, then its effort.
 * The form keeps what changed for the new task instead, and another agent
 * picked in a reply box is staged for the handoff.
 */
function close() {
  open.value = false
  const { agent: id, model, effort, mode } = draft.value
  if (forTask.value || other(id)) {
    if (id === opened.agent && model === opened.model && effort === opened.effort && (mode || '') === opened.mode) return
    // Another agent's model, effort or mode means nothing to this one.
    const own = (list, item) => (list.some((entry) => entry.id === item) ? item : '')
    const picked = { agent: id, model: own(modelsFor(id), model), effort: own(effortsFor(id), effort) }
    const ownMode = own(modesFor(id), mode)
    if (forTask.value) choice.value = ownMode ? { ...picked, mode: ownMode } : picked
    else staged.value = picked
    return
  }
  // Back on its own agent: the handoff is dropped, and only a change from
  // what that agent runs is asked for.
  const base = staged.value ? { model: models.selectedId.value, effort: efforts.selectedId.value } : opened
  staged.value = null
  if (model !== base.model) models.choose(model)
  if (effort !== base.effort) efforts.choose(effort)
}

function onDocumentPointer(event) {
  if (!open.value || trigger.value.contains(event.target) || menu.value.contains(event.target)) return
  close()
}

// Escape closes without asking for anything.
function onKeydown(event) {
  if (!open.value || event.key !== 'Escape') return
  event.preventDefault()
  open.value = false
  trigger.value.focus()
}

// A refusal, or an agent that never answered, is said: the picker has already
// gone back to what is true.
watch(models.error, (message) => message && addToast(message, 'error'))
watch(efforts.error, (message) => message && addToast(message, 'error'))

// The wait is bounded by a clock, not the request: the agent's report arrives,
// or does not, long after the request resolved.
let tick
onMounted(() => {
  tick = setInterval(() => {
    models.expirePending()
    efforts.expirePending()
  }, 1000)
  document.addEventListener('mousedown', onDocumentPointer)
  document.addEventListener('keydown', onKeydown)
  window.addEventListener('resize', place)
  // A phone's keyboard closing as the chip is tapped moves the reply box down
  // under a popover already placed, and resizes only the visual viewport.
  window.visualViewport?.addEventListener('resize', place)
})
onBeforeUnmount(() => {
  clearInterval(tick)
  document.removeEventListener('mousedown', onDocumentPointer)
  document.removeEventListener('keydown', onKeydown)
  window.removeEventListener('resize', place)
  window.visualViewport?.removeEventListener('resize', place)
})

// Wider on the left beside a label and chevron; on a phone, where only the
// icon shows, the same padding each side, so the chip is a square around it.
const CHIP = {
  composer: 'h-6 pl-1.5 pr-1 max-sm:pl-[5px] max-sm:pr-[5px] gap-1.5 rounded-sm bg-gray-100 dark:bg-zinc-700/50',
  form: 'h-7 pl-2 pr-1.5 max-sm:pl-1.5 max-sm:pr-1.5 gap-1.5 rounded-md bg-gray-100 dark:bg-zinc-800 border border-gray-200 dark:border-zinc-700',
}
</script>

<template>
  <template v-if="available">
    <button ref="trigger" type="button" data-test="agent-picker-chip" :disabled="sending"
            :aria-expanded="open" aria-haspopup="dialog" :aria-label="`Agent: ${title}`"
            @click.stop="toggle" @pointerenter="showTip" @pointerleave="hideTip"
            :class="[CHIP[variant], open ? 'text-gray-900 dark:text-zinc-50 bg-gray-200 dark:bg-zinc-700' : 'text-gray-600 dark:text-zinc-300 hover:text-gray-900 dark:hover:text-zinc-50 hover:bg-gray-200 dark:hover:bg-zinc-700']"
            class="relative flex items-center min-w-0 max-w-[220px] text-[10px] font-semibold transition-colors disabled:opacity-40">
      <!-- A finger's target, larger than the square drawn around the icon. -->
      <span class="absolute -inset-x-1 -inset-y-2 sm:hidden" aria-hidden="true"></span>
      <AgentLogo :name="`${agent.id} ${agent.name}`" :size="14" />
      <!-- On a phone the agent's icon alone, so Send keeps its row: the model
           and effort are read in the picker it opens. -->
      <span class="truncate max-sm:hidden" data-test="agent-picker-chip-label">{{ label || agent.name }}</span>
      <!-- Asked for, not yet confirmed: said at every width. -->
      <span v-if="pending" class="shrink-0 opacity-60" aria-label="waiting for the agent">…</span>
      <svg class="w-3 h-3 shrink-0 opacity-60 transition-transform max-sm:hidden" :class="open && 'rotate-180'" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2.5" aria-hidden="true"><path stroke-linecap="round" stroke-linejoin="round" d="M19 9l-7 7-7-7" /></svg>
    </button>

    <!-- In <body>, as AgentModelPicker's menu is, so no scrolling container clips it. -->
    <Teleport to="body">
      <div v-if="open" ref="menu" role="dialog" :aria-label="modeList.length ? 'Model, effort and mode' : 'Model and effort'"
           class="fixed z-50 w-[420px] bg-white dark:bg-zinc-900 border border-gray-200 dark:border-zinc-800 rounded-xl shadow-2xl overflow-hidden"
           :class="!placed && 'invisible'"
           :style="{ top: `${position.top}px`, left: `${position.left}px`, maxWidth: `${position.maxWidth}px` }" @click.stop>
        <AgentPickerPanel v-if="railed || modelList.length || effortList.length" v-model="draft" :agents="railed ? rail : [agent]" :rail="railed" :catalogue="railed ? registry : []" :off-kind="offKind"
                          :models="modelList" :efforts="effortList" :note="stoppedNote" :height="panelHeight" :recall="handoff ? recall : null" />
        <div v-if="modeList.length" data-test="agent-picker-modes"
             class="px-3.5 py-2.5 border-t border-gray-100 dark:border-zinc-800 flex flex-col gap-1.5">
          <div class="flex items-center gap-3">
            <span class="text-[10px] font-bold uppercase tracking-wider text-gray-900 dark:text-zinc-100">Mode</span>
            <SegmentedControl block aria-label="Mode" :options="modeOptions" :model-value="draftMode" @update:model-value="pickMode" />
          </div>
          <p v-if="draftModeNote" data-test="agent-picker-mode-note" class="text-[10px] leading-4 text-gray-500 dark:text-zinc-400">{{ draftModeNote }}</p>
        </div>
        <!-- What typing into Claude Code means, said before it is done. -->
        <p v-if="viaTerminal && !forTask && !other(draft.agent)" data-test="agent-picker-chip-terminal-note"
           class="px-3.5 py-2.5 border-t border-gray-100 dark:border-zinc-800 text-[10px] leading-4 text-gray-500 dark:text-zinc-400">
          Typed into Claude Code's terminal as /model or /effort, which it also saves as its default. Mid-turn it may ask you to
          confirm there:
          <router-link :to="terminalPath(claude.session.value)" class="font-semibold underline text-gray-700 dark:text-zinc-200"
                       data-test="agent-picker-chip-terminal" @click="open = false">open its terminal</router-link>.
        </p>
      </div>
    </Teleport>
  </template>
</template>
