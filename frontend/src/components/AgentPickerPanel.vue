<!--
  Copyright 2026 Contextual, Inc. https://agentrq.com
  This notice may not be modified or removed.
  SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial
-->

<!--
  The picker: the agents down the left as their icons, the chosen agent's
  models, and its effort levels. Every column shares one grid: one 40px
  header row with one rule under it, 28px rows from the same top, a check on
  the chosen row of each.

  The lists are the caller's (a launch form's `useLaunchPicker`, or the
  running agent's own report in AgentPickerChip), so this only draws them.
  The rail's + searches every agent the registry and the machine know, those
  already on the rail marked Added; with no rail, the one agent named in the
  header is all there is.
-->
<script setup>
import { computed, nextTick, onMounted, ref, watch } from 'vue'
import AgentLogo from './AgentLogo.vue'
import { CLAUDE_CODE_EFFORTS, safeShape } from '../composables/useAgentLaunch'
import { acpAgent, pickerModelGroups } from '../composables/useAgentPicker'
import { filterModelGroups } from '../composables/useAgentModelPicker'
import { SEARCH_THRESHOLD } from '../composables/usePicker'
import { useTooltipStore } from '../stores/tooltipStore'

const props = defineProps({
  /** The rail: `{ id, kind, name }`, kind `terminal` or `acp`; never empty. */
  agents: { type: Array, required: true },
  /** Drawn only where another agent may be chosen; a running one is named in the header instead. */
  rail: { type: Boolean, default: true },
  /** Every ACP agent there is to add from +. */
  catalogue: { type: Array, default: () => [] },
  /** The chosen agent's models, `{ id, name?, group? }`; none, no column. */
  models: { type: Array, default: () => [] },
  /** Its effort levels, `{ id, name?, description? }`: a launch's, or those a running agent reports; none, no column. */
  efforts: { type: Array, default: () => CLAUDE_CODE_EFFORTS },
  /** The chosen agent's models are still being asked for. */
  loading: { type: Boolean, default: false },
  /** Why the list holds only the default, said under it. */
  note: { type: String, default: '' },
  /**
   * Where the chosen agent stands on the machine, as its model lookup said:
   * 'signInRequired' or 'notInstalled' say so in the models' place, which
   * the launch form's button then acts on; anything else shows the models.
   */
  state: { type: String, default: '' },
  /** The machine the state is about, named in it. */
  machineName: { type: String, default: '' },
  /** Claude Code's auto-compact windows, which only a launch can set; null for none. */
  autocompacts: { type: Array, default: null },
  /** An agent's own last model and effort, brought back when it is picked. */
  recall: { type: Function, default: null },
  /** A launch: an ACP agent takes a model id typed in, as the gateway does. */
  launch: { type: Boolean, default: false },
  /** The kind of agent that cannot be picked, `terminal` or `acp`; '' for none. + adds only ACP agents. */
  offKind: { type: String, default: '' },
  /** In pixels; 0 leaves it to the parent, which sizes the box. */
  height: { type: Number, default: 296 },
})
// A pick only changes the selection: a popover around this closes when the
// person closes it, never on a pick, so nothing is sent before they are done.
const selection = defineModel({ type: Object, required: true })

// The store is reached only once a tip is shown, as SegmentedControl does,
// so a click works where no store is set up.
let tipShown = false
const tips = {
  show: (...args) => {
    tipShown = true
    useTooltipStore().show(...args)
  },
  hide: () => {
    if (tipShown) useTooltipStore().hide()
    tipShown = false
  },
}

const agent = computed(() => props.agents.find((a) => a.id === selection.value.agent) ?? props.agents[0])
const acp = computed(() => agent.value.kind === 'acp')
const off = (a) => a.kind === props.offKind
const OFF_TIP = { acp: 'not while an agent runs in a terminal', terminal: 'not while agents run over ACP' }
const kindTip = (a) => [a.name, a.kind === 'acp' ? 'over ACP' : 'in a terminal', a.running && 'running', off(a) && OFF_TIP[a.kind]].filter(Boolean).join(' · ')

// ── Models ───────────────────────────────────────────────────────────────
const modelQuery = ref('')
const modelSearch = ref(null)
const modelList = ref(null)
const typedModels = computed(() => props.launch && acp.value)
const searchable = computed(() => props.models.length > SEARCH_THRESHOLD || typedModels.value)
const shownGroups = computed(() => filterModelGroups(pickerModelGroups(props.models), modelQuery.value))
// A model id typed that the list does not hold, offered as typed.
const typedModel = computed(() => {
  const q = modelQuery.value.trim()
  if (!typedModels.value || !q || !safeShape('model', q) || props.models.some((m) => m.id === q)) return ''
  return q
})
const modelPlaceholder = computed(() => {
  const n = props.models.length - 1
  return n > 0 ? `Search ${n} ${agent.value.name} models` : `Type a ${agent.value.name} model`
})

function pickModel(id) {
  selection.value = { ...selection.value, model: id }
  modelQuery.value = ''
}

function pickFirstModel() {
  const first = shownGroups.value[0]?.models[0]
  if (first) pickModel(first.id)
  else if (typedModel.value) pickModel(typedModel.value)
}

/** The chosen model scrolled into view inside the list, never the page. */
async function showChosen() {
  modelQuery.value = ''
  await nextTick()
  const on = modelList.value?.querySelector('[aria-checked="true"]')
  if (on) modelList.value.scrollTop = on.offsetTop - modelList.value.clientHeight / 2 + on.clientHeight / 2
}

onMounted(() => showChosen())
// Another agent, picked here or restored by the form, brings its chosen model into view.
watch(() => selection.value.agent, () => showChosen())

// ── Agents ───────────────────────────────────────────────────────────────
const adding = ref(false)
const agentQuery = ref('')
const agentSearch = ref(null)
const onRail = (id) => props.agents.some((a) => a.id === id)
// Those on the rail too, marked, so a search never seems to miss one.
const candidates = computed(() => {
  const q = agentQuery.value.trim().toLowerCase()
  return props.catalogue
    .filter((a) => !q || [a.id, a.name, a.description].some((s) => (s ?? '').toLowerCase().includes(q)))
    .map((a) => ({ ...acpAgent(a), added: onRail(a.id) }))
})
// An agent id nothing lists, still sent as typed: one only some machine knows.
const typedAgent = computed(() => {
  const q = agentQuery.value.trim()
  if (!q || !safeShape('agent', q) || onRail(q) || props.catalogue.some((a) => a.id === q)) return ''
  return q
})

/** An agent from the rail or +: its own last choices here, else its defaults with the effort kept. */
async function pickAgent(a) {
  tips.hide()
  adding.value = false
  if (a.id === selection.value.agent) return
  const own = props.recall?.(a.id) ?? null
  selection.value = {
    agent: a.id,
    model: own?.model ?? '',
    effort: own ? own.effort : selection.value.effort,
    autocompact: a.kind === 'acp' ? '' : own?.autocompact ?? '',
  }
  // A list long enough to search, or an ACP agent's, which takes an id
  // typed in, is ready to type into.
  await nextTick()
  if (searchable.value) modelSearch.value.focus({ preventScroll: true })
}

function pickFirstAgent() {
  const first = candidates.value[0]
  if (first) pickAgent(first)
  else if (typedAgent.value) pickAgent({ id: typedAgent.value, kind: 'acp' })
}

async function toggleAdding() {
  tips.hide()
  adding.value = !adding.value
  agentQuery.value = ''
  if (adding.value) {
    await nextTick()
    agentSearch.value.focus()
  }
}

// ── Effort ───────────────────────────────────────────────────────────────
function pickEffort(id) {
  selection.value = { ...selection.value, effort: id }
}

function pickAutocompact(id) {
  selection.value = { ...selection.value, autocompact: id }
}

const ROW = 'min-h-7 shrink-0 px-2 py-1.5 rounded-md flex items-center gap-2 text-left text-[11px] leading-4 font-semibold transition-colors outline-none focus-visible:ring-1 focus-visible:ring-inset focus-visible:ring-gray-400 dark:focus-visible:ring-zinc-500'
const ROW_ON = 'bg-gray-100 dark:bg-zinc-800 text-gray-900 dark:text-white'
const ROW_OFF = 'text-gray-600 dark:text-zinc-400 hover:bg-gray-50 dark:hover:bg-zinc-800/60 hover:text-gray-900 dark:hover:text-zinc-100'
const HEAD = 'h-10 shrink-0 px-3.5 flex items-center gap-2 border-b border-gray-100 dark:border-zinc-800 text-[10px] font-bold uppercase tracking-wider'
const SEARCH = 'min-w-0 flex-1 bg-transparent normal-case tracking-normal text-[11px] font-semibold text-gray-900 dark:text-zinc-100 placeholder-gray-400 dark:placeholder-zinc-500 outline-none'
const QUIET = 'px-2 py-1.5 text-[11px] text-gray-400 dark:text-zinc-500'

const LOCK_ICON = 'M7 11V8a5 5 0 0110 0v3M6 11h12v9H6z'
const DOWNLOAD_ICON = 'M12 4v11m0 0l-4-4m4 4l4-4M5 20h14'
/** What the models' place says instead of them, or null to show them. */
const standing = computed(() => {
  const on = props.machineName ? ` on ${props.machineName}` : ''
  if (props.state === 'signInRequired') {
    return { icon: LOCK_ICON, title: `Not signed in${on}`, help: `Sign in to list its models and start it.` }
  }
  if (props.state === 'notInstalled') {
    return { icon: DOWNLOAD_ICON, title: `Not installed${on} yet`, help: `Starting it installs it first; the terminal shows the download.` }
  }
  return null
})
// Terminal or ACP, beside the agent's name; on a phone the rail's badge says it.
const KIND = 'hidden @3xs:inline shrink-0 text-gray-400 dark:text-zinc-500'
const RAIL_ON = 'bg-white dark:bg-zinc-800 ring-1 ring-gray-200 dark:ring-zinc-700'
const RAIL_OFF = 'hover:bg-gray-200/60 dark:hover:bg-zinc-800/70'
const SEARCH_ICON = 'M21 21l-4.3-4.3M18 11a7 7 0 11-14 0 7 7 0 0114 0z'
const CHECK_ICON = 'M5 13l4 4L19 7'
// Beside the name of an agent + lists that is already on the rail.
const ADDED = 'shrink-0 h-4 px-1.5 rounded-full flex items-center gap-1 bg-gray-100 dark:bg-zinc-800 text-[9px] font-bold uppercase tracking-wider text-gray-500 dark:text-zinc-400'
</script>

<template>
  <div class="@container flex min-w-0 min-h-0 overflow-hidden" :style="height ? { height: `${height}px` } : null" data-test="agent-picker">
    <!-- The rail: the chosen agent on a flat tile, marked by the bar the
         task list marks the open task with. -->
    <div v-if="rail" role="radiogroup" aria-label="Agent"
         class="w-11 shrink-0 flex flex-col gap-1 p-1 bg-gray-50 dark:bg-zinc-950/60 border-r border-gray-100 dark:border-zinc-800 overflow-y-auto [scrollbar-width:none] [&::-webkit-scrollbar]:hidden">
      <button v-for="a in agents" :key="a.id" type="button" role="radio" :aria-checked="a.id === selection.agent"
              :aria-label="kindTip(a)" :data-agent="a.id" :aria-disabled="off(a)"
              @click="off(a) || pickAgent(a)" @mouseenter="tips.show($event, kindTip(a), 'right')" @mouseleave="tips.hide()"
              class="relative w-full aspect-square shrink-0 rounded-md flex items-center justify-center transition-colors outline-none focus-visible:ring-1 focus-visible:ring-gray-400"
              :class="[a.id === selection.agent && !adding ? RAIL_ON : RAIL_OFF, off(a) && 'opacity-40 cursor-not-allowed']">
        <span v-if="a.id === selection.agent && !adding" class="absolute -left-1 top-1/2 -translate-y-1/2 h-5 w-[3px] rounded-r-full bg-gray-900 dark:bg-white"></span>
        <AgentLogo :name="`${a.id} ${a.name}`" :size="20" :terminal="a.kind === 'terminal'"
                   :ring="a.id === selection.agent && !adding ? 'ring-white dark:ring-zinc-800' : 'ring-gray-50 dark:ring-zinc-950'" />
        <!-- Running here: a task handed to it starts at once. -->
        <span v-if="a.running" data-test="agent-running" class="absolute top-1 right-1 w-1.5 h-1.5 rounded-full bg-green-500 ring-2 ring-gray-50 dark:ring-zinc-950"></span>
      </button>
      <button v-if="offKind !== 'acp'" type="button" aria-label="Add an agent" :aria-expanded="adding" data-agent="add" @click="toggleAdding"
              @mouseenter="tips.show($event, 'Add an agent', 'right')" @mouseleave="tips.hide()"
              class="relative w-full aspect-square shrink-0 rounded-md flex items-center justify-center transition-colors outline-none focus-visible:ring-1 focus-visible:ring-gray-400"
              :class="adding ? [RAIL_ON, 'text-gray-900 dark:text-white'] : [RAIL_OFF, 'text-gray-400 dark:text-zinc-500 hover:text-gray-900 dark:hover:text-zinc-100']">
        <span v-if="adding" class="absolute -left-1 top-1/2 -translate-y-1/2 h-5 w-[3px] rounded-r-full bg-gray-900 dark:bg-white"></span>
        <svg class="w-4 h-4" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2" aria-hidden="true"><path stroke-linecap="round" stroke-linejoin="round" d="M12 5v14M5 12h14" /></svg>
      </button>
    </div>

    <!-- Adding: every other agent, searched, across both columns. -->
    <div v-if="adding" class="flex-1 min-w-0 flex flex-col bg-white dark:bg-zinc-900" data-test="agent-picker-add">
      <label :class="[HEAD, 'cursor-text']">
        <svg class="w-3.5 h-3.5 shrink-0 text-gray-400 dark:text-zinc-500" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2" aria-hidden="true"><path stroke-linecap="round" :d="SEARCH_ICON" /></svg>
        <input ref="agentSearch" v-model="agentQuery" type="text" placeholder="Search agents" aria-label="Search agents" autocomplete="off" spellcheck="false"
               :class="SEARCH" @keydown.enter.prevent="pickFirstAgent" @keydown.esc.stop.prevent="toggleAdding" />
      </label>
      <div class="flex-1 min-h-0 overflow-y-auto overscroll-contain p-1.5 flex flex-col gap-px custom-scrollbar">
        <button v-for="a in candidates" :key="a.id" type="button" :data-add="a.id" @click="pickAgent(a)" :class="[ROW, ROW_OFF, 'gap-2.5']">
          <AgentLogo :name="`${a.id} ${a.name}`" :size="16" />
          <span class="min-w-0 truncate">{{ a.name }}</span>
          <span v-if="a.added" data-test="agent-added" :class="ADDED">
            <svg class="w-2.5 h-2.5" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="3" aria-hidden="true"><path stroke-linecap="round" stroke-linejoin="round" :d="CHECK_ICON" /></svg>
            Added
          </span>
          <span class="ml-auto shrink-0 font-mono text-[10px] font-normal text-gray-400 dark:text-zinc-500">{{ a.id }}</span>
        </button>
        <button v-if="typedAgent" type="button" data-add-typed @click="pickAgent({ id: typedAgent, kind: 'acp' })" :class="[ROW, ROW_OFF, 'gap-2.5']">
          <AgentLogo :name="typedAgent" :size="16" />
          <span class="min-w-0 truncate">Use <span class="font-mono">{{ typedAgent }}</span></span>
        </button>
        <p v-else-if="!candidates.length" :class="QUIET">No match</p>
      </div>
    </div>

    <template v-else>
      <!-- The chosen agent's models: searched past the app's threshold, in
           the agent's own groups (by provider, for a router's), and wrapped
           rather than cut, since a suffix is often what tells two apart. In
           a wide column a long list lays each group out in two or three
           columns, scanned across rather than scrolled down; a short one
           stays one column, read straight down. -->
      <div v-if="models.length || standing" class="@container/models flex-1 min-w-0 flex flex-col bg-white dark:bg-zinc-900">
        <label v-if="searchable" :class="[HEAD, 'cursor-text']">
          <svg class="w-3.5 h-3.5 shrink-0 text-gray-400 dark:text-zinc-500" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2" aria-hidden="true"><path stroke-linecap="round" :d="SEARCH_ICON" /></svg>
          <input ref="modelSearch" v-model="modelQuery" type="text" :placeholder="modelPlaceholder" :aria-label="modelPlaceholder"
                 autocomplete="off" spellcheck="false" :class="SEARCH" @keydown.enter.prevent="pickFirstModel" />
          <span :class="KIND">{{ acp ? 'ACP' : 'Terminal' }}</span>
        </label>
        <div v-else :class="HEAD">
          <AgentLogo v-if="!rail" :name="`${agent.id} ${agent.name}`" :size="16" />
          <span class="min-w-0 truncate text-gray-900 dark:text-zinc-100">{{ agent.name }}</span>
          <span :class="[KIND, 'ml-auto']">{{ acp ? 'ACP' : 'Terminal' }}</span>
        </div>
        <div ref="modelList" role="radiogroup" aria-label="Model" class="relative flex-1 min-h-0 overflow-y-auto overscroll-contain p-1.5 flex flex-col gap-px custom-scrollbar">
          <!-- Where the agent stands, in the models' own place: nothing
               else moves when the answer arrives. -->
          <div v-if="standing" role="status" data-test="agent-picker-state" :data-state="state" class="px-2 py-2 space-y-1">
            <p class="flex items-start gap-1.5 text-[11px] font-semibold text-gray-900 dark:text-zinc-100">
              <svg class="w-3.5 h-3.5 mt-px shrink-0" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2" aria-hidden="true"><path stroke-linecap="round" stroke-linejoin="round" :d="standing.icon" /></svg>
              {{ standing.title }}
            </p>
            <p class="pl-5 text-[11px] text-gray-500 dark:text-zinc-400">{{ standing.help }}</p>
          </div>
          <template v-for="g in standing ? [] : shownGroups" :key="g.name">
            <p v-if="g.name" class="px-2 pt-2.5 pb-1 text-[9px] font-bold uppercase tracking-wider text-gray-400 dark:text-zinc-500">{{ g.name }}</p>
            <div class="grid gap-px" :class="models.length > SEARCH_THRESHOLD && '@lg/models:grid-cols-2 @3xl/models:grid-cols-3'">
              <button v-for="m in g.models" :key="m.id" type="button" role="radio" :aria-checked="m.id === selection.model"
                      :data-model="m.id || 'default'" @click="pickModel(m.id)" :class="[ROW, m.id === selection.model ? ROW_ON : ROW_OFF]">
                <span class="grow min-w-0 wrap-anywhere">{{ m.name || m.id }}</span>
                <svg v-if="m.id === selection.model" class="w-3.5 h-3.5 shrink-0" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2.5" aria-hidden="true"><path stroke-linecap="round" stroke-linejoin="round" :d="CHECK_ICON" /></svg>
              </button>
            </div>
          </template>
          <button v-if="typedModel" type="button" data-model-typed @click="pickModel(typedModel)" :class="[ROW, ROW_OFF]">
            <span class="grow min-w-0 wrap-anywhere">Use <span class="font-mono">{{ typedModel }}</span></span>
          </button>
          <p v-else-if="!shownGroups.length && !standing" :class="QUIET">No match</p>
          <p v-if="loading" :class="QUIET" data-test="agent-picker-loading">Loading {{ agent.name }}'s models…</p>
          <p v-else-if="note && !modelQuery" :class="QUIET" data-test="agent-picker-note">{{ note }}</p>
        </div>
      </div>

      <!-- Its effort levels, on the same rows; the whole width when the
           agent offers efforts and no model choice. -->
      <div v-if="efforts.length" class="shrink-0 flex flex-col bg-gray-50/60 dark:bg-zinc-950/30"
           :class="models.length ? 'w-[128px] @md:w-[148px] border-l border-gray-100 dark:border-zinc-800' : 'flex-1'">
        <div :class="HEAD">
          <span class="text-gray-900 dark:text-zinc-100">Effort</span>
        </div>
        <div role="radiogroup" aria-label="Effort" class="min-h-0 overflow-y-auto p-1.5 flex flex-col gap-px">
          <button v-for="e in efforts" :key="e.id" type="button" role="radio" :aria-checked="e.id === selection.effort" :title="e.description"
                  :data-effort="e.id || 'default'" @click="pickEffort(e.id)" :class="[ROW, e.id === selection.effort ? ROW_ON : ROW_OFF]">
            <span class="min-w-0 truncate">{{ e.name || e.id }}</span>
            <svg v-if="e.id === selection.effort" class="ml-auto w-3.5 h-3.5 shrink-0" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2.5" aria-hidden="true"><path stroke-linecap="round" stroke-linejoin="round" :d="CHECK_ICON" /></svg>
          </button>
        </div>
        <!-- Claude Code's compaction window is set as it starts, so only a
             launch offers it. Headed as the model list's groups are. -->
        <label v-if="autocompacts" class="shrink-0 block p-1.5 border-t border-gray-100 dark:border-zinc-800">
          <span class="block px-2 pt-1 pb-1 text-[9px] font-bold uppercase tracking-wider text-gray-400 dark:text-zinc-500">Auto-compact</span>
          <select :value="selection.autocompact" @change="pickAutocompact($event.target.value)" data-test="agent-picker-autocompact"
                  class="w-full h-7 px-1.5 @md:px-2 rounded-md bg-transparent hover:bg-gray-100 dark:hover:bg-zinc-800 text-[10px] @md:text-[11px] font-semibold text-gray-900 dark:text-zinc-100 outline-none cursor-pointer">
            <option v-for="c in autocompacts" :key="c.id" :value="c.id">{{ c.title ?? c.name }}</option>
          </select>
        </label>
      </div>
    </template>
  </div>
</template>
