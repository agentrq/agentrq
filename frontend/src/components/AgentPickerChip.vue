<!--
  Copyright 2026 Contextual, Inc. https://agentrq.com
  This notice may not be modified or removed.
  SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial
-->

<!--
  PROTOTYPE. The picker's trigger: the agent's icon, its model and effort, in
  the composer's toolbar or the New Task form's. It opens AgentPickerPanel in a
  popover rendered into <body>, as AgentModelPicker's menu is, so a scrolling
  container never clips it.

  A pick is handed over once, when the popover closes, so choosing a model and
  then an effort is one switch, not two.
-->
<script setup>
import { computed, nextTick, onBeforeUnmount, onMounted, ref } from 'vue'
import AgentLogo from './AgentLogo.vue'
import AgentPickerPanel from './AgentPickerPanel.vue'
import { findAgent, fromPanel, sameSelection, selectionLabel, toPanel } from '../prototype/taskAgentPicker'
import { useAcpRegistry } from '../composables/useAcpRegistry'
import { useTooltipStore } from '../stores/tooltipStore'

const props = defineProps({
  agents: { type: Array, required: true },
  /** What the chip shows and the popover opens on. */
  selection: { type: Object, default: null },
  running: { type: String, default: '' },
  /** composer: the task's reply box; form: the New Task form's row of controls. */
  variant: { type: String, default: 'composer' },
  disabled: { type: Boolean, default: false },
  /** Asked for, not yet confirmed by the agent. */
  pending: { type: Boolean, default: false },
  /** An agent's own last model and effort, brought back when it is picked. */
  recall: { type: Function, default: null },
})
const emit = defineEmits(['pick', 'add'])

// Asked for when a tip is shown, as SegmentedControl does, so this mounts
// where no store is set up.
const tooltipStore = { show: (...args) => useTooltipStore().show(...args), hide: () => useTooltipStore().hide() }
const open = ref(false)
const trigger = ref(null)
const menu = ref(null)
const panel = ref(null)
const draft = ref(null)
const position = ref({ top: 0, left: 0, maxWidth: null })

const agent = computed(() => findAgent(props.agents, props.selection?.agentId))
const label = computed(() => selectionLabel(agent.value, props.selection))
const title = computed(() => (agent.value ? `${agent.value.name} · ${label.value}` : 'Pick an agent'))

// The launch picker's panel, on this prototype's lists and shape.
const { agents: registry } = useAcpRegistry()
const pick = computed({ get: () => toPanel(draft.value), set: (sel) => { draft.value = fromPanel(sel) } })
const pickedModels = computed(() => findAgent(props.agents, draft.value?.agentId)?.models ?? [])

const GAP = 8
const MARGIN = 8

/**
 * The edges the popover keeps inside: those of the box the chip is typed in
 * (`data-input-box`: the reply box, the New Task form), so on a phone it is
 * no wider than that box and lines up with it, rather than reaching past it.
 */
function bounds() {
  const box = trigger.value?.closest('[data-input-box]')?.getBoundingClientRect()
  return {
    min: Math.max(MARGIN, box?.left ?? 0),
    max: Math.min(window.innerWidth - MARGIN, box?.right ?? Infinity),
  }
}

/** Above the trigger while it fits there, left edges aligned, kept inside its bounds. */
async function place() {
  const anchor = trigger.value?.getBoundingClientRect()
  if (!anchor) return
  const { min, max } = bounds()
  position.value = { ...position.value, maxWidth: max - min }
  await nextTick()
  const box = menu.value?.getBoundingClientRect() ?? { width: 0, height: 0 }
  const above = anchor.top - GAP - box.height >= MARGIN
  const top = above ? anchor.top - GAP - box.height : Math.min(anchor.bottom + GAP, window.innerHeight - box.height - MARGIN)
  const left = Math.min(Math.max(anchor.left, min), Math.max(min, max - box.width))
  position.value = { top: Math.max(MARGIN, top), left, maxWidth: max - min }
}

async function toggle() {
  tooltipStore.hide()
  if (open.value) return close()
  draft.value = { ...props.selection }
  open.value = true
  await place()
}

function close() {
  if (!open.value) return
  open.value = false
  if (draft.value && !sameSelection(draft.value, props.selection)) emit('pick', draft.value)
}

function onDocumentPointer(event) {
  if (!open.value) return
  if (trigger.value?.contains(event.target) || menu.value?.contains(event.target)) return
  close()
}

function onKeydown(event) {
  if (open.value && event.key === 'Escape') {
    event.preventDefault()
    draft.value = null
    open.value = false
    trigger.value?.focus()
  }
}

onMounted(() => {
  document.addEventListener('mousedown', onDocumentPointer)
  document.addEventListener('keydown', onKeydown)
  window.addEventListener('resize', place)
})
onBeforeUnmount(() => {
  document.removeEventListener('mousedown', onDocumentPointer)
  document.removeEventListener('keydown', onKeydown)
  window.removeEventListener('resize', place)
})

defineExpose({ toggle, close })

// Wider on the left beside a label and chevron; on a phone, where only the
// icon shows, the same padding each side, so the chip is a square around it.
const CHIP = {
  composer: 'h-6 pl-1.5 pr-1 max-sm:pl-[5px] max-sm:pr-[5px] gap-1.5 rounded-sm bg-gray-100 dark:bg-zinc-700/50 text-[10px]',
  form: 'h-7 pl-2 pr-1.5 max-sm:pl-1.5 max-sm:pr-1.5 gap-1.5 rounded-md bg-gray-100 dark:bg-zinc-800 border border-gray-200 dark:border-zinc-700 text-[10px]',
}
</script>

<template>
  <button ref="trigger" type="button" data-test="agent-picker-chip" :disabled="disabled"
          :aria-expanded="open" aria-haspopup="dialog" :aria-label="`Agent: ${title}`"
          @click.stop="toggle"
          @mouseenter="!open && tooltipStore.show($event, title, 'top')" @mouseleave="tooltipStore.hide()"
          :class="[CHIP[variant] ?? CHIP.composer, open ? 'text-gray-900 dark:text-zinc-50 bg-gray-200 dark:bg-zinc-700' : 'text-gray-600 dark:text-zinc-300 hover:text-gray-900 dark:hover:text-zinc-50 hover:bg-gray-200 dark:hover:bg-zinc-700']"
          class="flex items-center min-w-0 max-w-[220px] font-semibold transition-colors disabled:opacity-30">
    <AgentLogo v-if="agent" :name="agent.id" :size="14" />
    <!-- On a phone the agent's icon alone, so Send keeps its row: the model
         and effort are read in the picker it opens. -->
    <span class="truncate max-sm:hidden" data-test="agent-picker-chip-label">{{ label }}</span>
    <span v-if="pending" class="shrink-0 opacity-60" aria-label="waiting for the agent">…</span>
    <svg class="w-3 h-3 shrink-0 opacity-60 transition-transform max-sm:hidden" :class="open && 'rotate-180'" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2.5"><path stroke-linecap="round" stroke-linejoin="round" d="M19 9l-7 7-7-7" /></svg>
  </button>

  <Teleport to="body">
    <div v-if="open" ref="menu" role="dialog" aria-label="Agent, model and effort"
         class="fixed z-50 w-[468px] bg-white dark:bg-zinc-900 border border-gray-200 dark:border-zinc-800 rounded-xl shadow-2xl overflow-hidden animate-in fade-in slide-in-from-bottom-1 duration-150"
         :style="{ top: `${position.top}px`, left: `${position.left}px`, maxWidth: position.maxWidth ? `${position.maxWidth}px` : null }" @click.stop>
      <AgentPickerPanel ref="panel" v-model="pick" :agents="agents" :catalogue="registry" :models="pickedModels" :running="running" :recall="recall" @done="close" @add="emit('add', $event)" />
    </div>
  </Teleport>
</template>
