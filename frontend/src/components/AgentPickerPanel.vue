<!--
  Copyright 2026 Contextual, Inc. https://agentrq.com
  This notice may not be modified or removed.
  SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial
-->

<!--
  PROTOTYPE. The picker itself: agents down the left as their icons, the
  chosen agent's models, and its effort levels. The composer's chip opens it
  in a popover; Start agent draws it in place. One layout for both, so the
  two read as the same control.

  Every column shares one grid: headers 40px tall with one rule across the
  top, rows 28px from the same top, and text 14px in from each column's edge.
-->
<script setup>
import { computed, nextTick, onMounted, ref, watch } from 'vue'
import AgentLogo from './AgentLogo.vue'
import { MORE_AGENTS, findAgent, pickerModelGroups } from '../composables/useAgentPicker'
import { filterModelGroups } from '../composables/useAgentModelPicker'
import { SEARCH_THRESHOLD } from '../composables/usePicker'
import { useTooltipStore } from '../stores/tooltipStore'

const props = defineProps({
  agents: { type: Array, required: true },
  /** The agent that runs now, marked with the live dot. */
  running: { type: String, default: '' },
  /** Show Claude Code's auto-compact choice, which only a launch can set. */
  launch: { type: Boolean, default: false },
  height: { type: Number, default: 296 },
  /** An agent's own last model and effort here, brought back when it is picked. */
  recall: { type: Function, default: null },
})
const selection = defineModel({ type: Object, required: true })
const emit = defineEmits(['done', 'add'])

// Asked for when a tip is shown, as SegmentedControl does, so this mounts
// where no store is set up.
const tooltipStore = { show: (...args) => useTooltipStore().show(...args), hide: () => useTooltipStore().hide() }
const adding = ref(false)
const query = ref('')
const search = ref(null)

const agent = computed(() => findAgent(props.agents, selection.value.agentId))
const kindLabel = computed(() => (agent.value?.kind === 'terminal' ? 'Terminal' : 'ACP'))

const modelQuery = ref('')
const modelSearch = ref(null)
const modelList = ref(null)
const searchable = computed(() => (agent.value?.models.length ?? 0) > SEARCH_THRESHOLD)
const modelCount = computed(() => (agent.value?.models.length ?? 1) - 1)
const shownGroups = computed(() => filterModelGroups(pickerModelGroups(agent.value?.models), modelQuery.value))

function pickFirstMatch() {
  const first = shownGroups.value[0]?.models[0]
  if (first) pickModel(first)
}

/** The chosen model in view, and the search ready to type into, as the agent changes. */
async function settle() {
  modelQuery.value = ''
  await nextTick()
  const on = modelList.value?.querySelector('[aria-checked="true"]')
  if (on && modelList.value) modelList.value.scrollTop = on.offsetTop - modelList.value.clientHeight / 2 + on.clientHeight / 2
  if (searchable.value) modelSearch.value?.focus({ preventScroll: true })
}

onMounted(settle)
watch(() => selection.value.agentId, settle)
defineExpose({ settle })

const candidates = computed(() => {
  const q = query.value.trim().toLowerCase()
  return MORE_AGENTS.filter((a) => !props.agents.some((b) => b.id === a.id))
    .filter((a) => !q || a.name.toLowerCase().includes(q) || a.id.includes(q))
})

function tip(event, a) {
  tooltipStore.show(event, `${a.name} · ${a.kind === 'terminal' ? 'in a terminal' : 'over ACP'}`, 'right')
}

/** An agent from the rail: its own default model, and the effort kept where it has that level. */
function pickAgent(a) {
  tooltipStore.hide()
  adding.value = false
  if (a.id === selection.value.agentId) return
  const own = props.recall?.(a.id) ?? null
  const kept = (list, id) => (list?.some((x) => x.id === id) ? id : '')
  const effort = own ? kept(a.efforts, own.effort) : kept(a.efforts, selection.value.effort)
  selection.value = { agentId: a.id, modelId: kept(a.models, own?.modelId), effort, autocompact: kept(a.autocompacts, own?.autocompact) }
}

function pickModel(m) {
  selection.value = { ...selection.value, modelId: m.id }
}

function pickEffort(e) {
  selection.value = { ...selection.value, effort: e.id }
  emit('done')
}

function setAutocompact(value) {
  selection.value = { ...selection.value, autocompact: value }
}

async function openAdd() {
  tooltipStore.hide()
  adding.value = !adding.value
  query.value = ''
  if (adding.value) {
    await nextTick()
    search.value?.focus()
  }
}

function add(a) {
  emit('add', a)
  adding.value = false
  pickAgent(a)
}

watch(() => selection.value.agentId, () => { adding.value = false })

const ROW = 'h-7 shrink-0 px-2 rounded-md flex items-center gap-2 text-left text-[11px] font-semibold transition-colors outline-none focus-visible:ring-1 focus-visible:ring-inset focus-visible:ring-gray-400 dark:focus-visible:ring-zinc-500'
// The same row, grown by whole lines for a long name, so one line is still 28px.
const ROW_WRAP = 'min-h-7 shrink-0 px-2 py-1.5 rounded-md flex items-center gap-2 text-left text-[11px] leading-4 font-semibold transition-colors outline-none focus-visible:ring-1 focus-visible:ring-inset focus-visible:ring-gray-400 dark:focus-visible:ring-zinc-500'
const ROW_ON = 'bg-gray-100 dark:bg-zinc-800 text-gray-900 dark:text-white'
const ROW_OFF = 'text-gray-600 dark:text-zinc-400 hover:bg-gray-50 dark:hover:bg-zinc-800/60 hover:text-gray-900 dark:hover:text-zinc-100'
const HEAD = 'h-10 shrink-0 px-3.5 flex items-center gap-2 border-b border-gray-100 dark:border-zinc-800 text-[10px] font-bold uppercase tracking-wider'
const RAIL_ON = 'bg-white dark:bg-zinc-800 ring-1 ring-gray-200 dark:ring-zinc-700'
const RAIL_OFF = 'hover:bg-gray-200/60 dark:hover:bg-zinc-800/70'
</script>

<template>
  <div class="flex min-w-0 overflow-hidden" :style="{ height: `${height}px` }" data-test="agent-picker">
    <!-- The rail: one icon per agent, the chosen one marked by the bar the
         task list uses for the open task, on a flat tile: an edge, no shadow. -->
    <div role="radiogroup" aria-label="Agent"
         class="w-11 shrink-0 flex flex-col gap-1 p-1 bg-gray-50 dark:bg-zinc-950/60 border-r border-gray-100 dark:border-zinc-800 overflow-y-auto [scrollbar-width:none] [&::-webkit-scrollbar]:hidden">
      <button v-for="a in agents" :key="a.id" type="button" role="radio" :aria-checked="a.id === selection.agentId"
              :aria-label="`${a.name}, ${a.kind === 'terminal' ? 'in a terminal' : 'over ACP'}`" :data-agent="a.id"
              @click="pickAgent(a)" @mouseenter="tip($event, a)" @mouseleave="tooltipStore.hide()"
              class="relative w-full aspect-square shrink-0 rounded-md flex items-center justify-center transition-colors outline-none focus-visible:ring-1 focus-visible:ring-gray-400"
              :class="a.id === selection.agentId && !adding ? RAIL_ON : RAIL_OFF">
        <span v-if="a.id === selection.agentId && !adding" class="absolute -left-1 top-1/2 -translate-y-1/2 h-5 w-[3px] rounded-r-full bg-gray-900 dark:bg-white"></span>
        <AgentLogo :name="a.id" :size="20" :terminal="a.kind === 'terminal'" :running="a.id === running"
                   :ring="a.id === selection.agentId && !adding ? 'ring-white dark:ring-zinc-800' : 'ring-gray-50 dark:ring-zinc-950'" />
      </button>
      <button type="button" aria-label="Add an agent" data-agent="add" @click="openAdd"
              @mouseenter="tooltipStore.show($event, 'Add an agent', 'right')" @mouseleave="tooltipStore.hide()"
              class="relative w-full aspect-square shrink-0 rounded-md flex items-center justify-center transition-colors"
              :class="adding ? [RAIL_ON, 'text-gray-900 dark:text-white'] : [RAIL_OFF, 'text-gray-400 dark:text-zinc-500 hover:text-gray-900 dark:hover:text-zinc-100']">
        <span v-if="adding" class="absolute -left-1 top-1/2 -translate-y-1/2 h-5 w-[3px] rounded-r-full bg-gray-900 dark:bg-white"></span>
        <svg class="w-4 h-4" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2"><path stroke-linecap="round" stroke-linejoin="round" d="M12 5v14M5 12h14" /></svg>
      </button>
    </div>

    <!-- Adding: the registry, searched, across both columns. -->
    <div v-if="adding" class="flex-1 min-w-0 flex flex-col bg-white dark:bg-zinc-900">
      <label :class="[HEAD, 'normal-case tracking-normal font-semibold']">
        <svg class="w-3.5 h-3.5 shrink-0 text-gray-400 dark:text-zinc-500" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2"><circle cx="11" cy="11" r="7" /><path stroke-linecap="round" d="M21 21l-4.3-4.3" /></svg>
        <input ref="search" v-model="query" type="text" placeholder="Search agents" aria-label="Search agents" autocomplete="off" spellcheck="false"
               class="w-full bg-transparent text-[11px] font-semibold text-gray-900 dark:text-zinc-100 placeholder-gray-400 dark:placeholder-zinc-500 outline-none" />
      </label>
      <div class="flex-1 min-h-0 overflow-y-auto p-1.5 flex flex-col gap-px">
        <button v-for="a in candidates" :key="a.id" type="button" @click="add(a)" :class="[ROW, ROW_OFF, 'gap-2.5']">
          <AgentLogo :name="a.id" :size="16" />
          <span class="truncate">{{ a.name }}</span>
          <span class="ml-auto shrink-0 font-mono text-[10px] font-normal text-gray-400 dark:text-zinc-500">{{ a.id }}</span>
        </button>
        <p v-if="!candidates.length" class="px-2 py-1.5 text-[11px] text-gray-400 dark:text-zinc-500">No match</p>
      </div>
    </div>

    <template v-else-if="agent">
      <!-- Models of the chosen agent: searched past the app's threshold, in
           the agent's own groups (by provider, for a router's list), and
           wrapped rather than cut, since a suffix is often what tells two
           models apart. -->
      <div class="flex-1 min-w-0 flex flex-col bg-white dark:bg-zinc-900">
        <label v-if="searchable" :class="[HEAD, 'cursor-text']">
          <svg class="w-3.5 h-3.5 shrink-0 text-gray-400 dark:text-zinc-500" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2"><circle cx="11" cy="11" r="7" /><path stroke-linecap="round" d="M21 21l-4.3-4.3" /></svg>
          <input ref="modelSearch" v-model="modelQuery" type="text" :placeholder="`Search ${modelCount} ${agent.name} models`" :aria-label="`Search ${agent.name} models`"
                 autocomplete="off" spellcheck="false" @keydown.enter.prevent="pickFirstMatch"
                 class="min-w-0 flex-1 bg-transparent normal-case tracking-normal text-[11px] font-semibold text-gray-900 dark:text-zinc-100 placeholder-gray-400 dark:placeholder-zinc-500 outline-none" />
          <span class="shrink-0 text-gray-400 dark:text-zinc-500">{{ kindLabel }}</span>
        </label>
        <div v-else :class="HEAD">
          <span class="truncate text-gray-900 dark:text-zinc-100">{{ agent.name }}</span>
          <span class="ml-auto shrink-0 text-gray-400 dark:text-zinc-500">{{ kindLabel }}</span>
        </div>
        <div ref="modelList" role="radiogroup" aria-label="Model" class="flex-1 min-h-0 overflow-y-auto overscroll-contain p-1.5 flex flex-col gap-px custom-scrollbar">
          <template v-for="g in shownGroups" :key="g.name || '_'">
            <p v-if="g.name" class="px-2 pt-2.5 pb-1 text-[9px] font-bold uppercase tracking-wider text-gray-400 dark:text-zinc-500">{{ g.name }}</p>
            <button v-for="m in g.models" :key="m.id" type="button" role="radio" :aria-checked="m.id === (selection.modelId ?? '')"
                    :data-model="m.id || 'default'" @click="pickModel(m)"
                    :class="[ROW_WRAP, m.id === (selection.modelId ?? '') ? ROW_ON : ROW_OFF]">
              <span class="grow min-w-0 wrap-anywhere">{{ m.name }}</span>
              <svg v-if="m.id === (selection.modelId ?? '')" class="w-3.5 h-3.5 shrink-0" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2.5"><path stroke-linecap="round" stroke-linejoin="round" d="M5 13l4 4L19 7" /></svg>
            </button>
          </template>
          <p v-if="!shownGroups.length" class="px-2 py-1.5 text-[11px] text-gray-400 dark:text-zinc-500">No match</p>
        </div>
      </div>

      <!-- Its effort levels, on the same rows. -->
      <div class="w-[148px] shrink-0 flex flex-col border-l border-gray-100 dark:border-zinc-800 bg-gray-50/60 dark:bg-zinc-950/30">
        <div :class="HEAD">
          <span class="text-gray-900 dark:text-zinc-100">Effort</span>
        </div>
        <div role="radiogroup" aria-label="Effort" class="flex-1 min-h-0 overflow-y-auto p-1.5 flex flex-col gap-px">
          <button v-for="e in agent.efforts" :key="e.id" type="button" role="radio" :aria-checked="e.id === (selection.effort ?? '')"
                  :data-effort="e.id || 'default'" @click="pickEffort(e)"
                  :class="[ROW, e.id === (selection.effort ?? '') ? ROW_ON : ROW_OFF]">
            <span class="truncate">{{ e.name }}</span>
            <svg v-if="e.id === (selection.effort ?? '')" class="ml-auto w-3.5 h-3.5 shrink-0" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2.5"><path stroke-linecap="round" stroke-linejoin="round" d="M5 13l4 4L19 7" /></svg>
          </button>
        </div>
        <!-- Claude Code's compaction window is set when it starts, so only a launch offers it. -->
        <!-- Headed as the model list's groups are: beside its value the name wraps in this column. -->
        <label v-if="launch && agent.autocompacts" class="shrink-0 block p-1.5 border-t border-gray-100 dark:border-zinc-800">
          <span class="block px-2 pt-1 pb-1 text-[9px] font-bold uppercase tracking-wider text-gray-400 dark:text-zinc-500">Auto-compact</span>
          <select :value="selection.autocompact ?? ''" @change="setAutocompact($event.target.value)" data-test="agent-picker-autocompact"
                  class="w-full h-7 px-2 rounded-md bg-transparent hover:bg-gray-100 dark:hover:bg-zinc-800 text-[11px] font-semibold text-gray-900 dark:text-zinc-100 outline-none cursor-pointer">
            <option v-for="c in agent.autocompacts" :key="c.id" :value="c.id">{{ c.title ?? c.name }}</option>
          </select>
        </label>
      </div>
    </template>
  </div>
</template>
