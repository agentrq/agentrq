<!--
  Copyright 2026 Contextual, Inc. https://agentrq.com
  This notice may not be modified or removed.
  SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial
-->

<!-- The account's workflows, one flat row each, by name: where a run starts
     and how big it is in slots of fixed width at the row's end. Those still
     missing a start event or a step are grouped last.
     Keys: / search, C new workflow, ↑ ↓ rows, Enter opens, Esc leaves. -->
<script setup>
import { computed, onMounted, reactive, ref } from 'vue'
import { useRouter } from 'vue-router'
import { deleteWorkflow, fetchEvents, fetchWorkflows } from '../api'
import { useToasts } from '../composables/useToasts'
import { onWebMCPChange } from '../composables/useWebMCPChanges'
import { useShortcuts } from '../composables/useKeyboardShortcuts'
import { focusFirstRow, onListKeydown } from '../composables/useListKeys'
import { shortAgo } from '../composables/useCardTiming'
import { withClock } from '../composables/useTimeFormat'
import { plural } from '../utils/hooks'
import CountChip from '../components/CountChip.vue'
import DeleteModal from '../components/DeleteModal.vue'
import ListGroup from '../components/ListGroup.vue'
import ListSearch from '../components/ListSearch.vue'
import LoadingState from '../components/LoadingState.vue'
import NewWorkflowModal from '../components/NewWorkflowModal.vue'
import PageActionButton from '../components/PageActionButton.vue'

const router = useRouter()
const { notifyError, notifySuccess } = useToasts()

const workflows = ref([])
const events = ref([])
const loading = ref(true)
const failed = ref('')
const q = ref('')
const creating = ref(false)
const deleting = ref(null)
// Which groups are folded, by key.
const folded = reactive({})
const search = ref(null)
const rows = ref(null)

async function load({ quiet = false } = {}) {
  if (!quiet) loading.value = true
  try {
    const [wfs, evs] = await Promise.all([fetchWorkflows(), fetchEvents()])
    workflows.value = wfs.workflows ?? []
    events.value = evs.events ?? []
    failed.value = ''
  } catch (e) {
    // A list on screen stays; a first read that failed says so, with Try again.
    if (quiet && !failed.value) notifyError(e.message)
    else failed.value = e.message
  } finally {
    loading.value = false
  }
}

const eventNames = computed(() => Object.fromEntries(events.value.map((ev) => [ev.id, ev.name])))
const isSetUp = (wf) => !!wf.startEventId && wf.stepCount > 0

const shown = computed(() => {
  const needle = q.value.trim().toLowerCase()
  return workflows.value
    .filter((wf) => !needle || wf.name.includes(needle) || wf.description.toLowerCase().includes(needle))
    .sort((a, b) => a.name.localeCompare(b.name))
})
const groups = computed(() => [
  { key: 'set-up', label: 'Set up', rows: shown.value.filter(isSetUp) },
  { key: 'not-set-up', label: 'Not set up yet', hint: 'Needs a start event and a step', rows: shown.value.filter((wf) => !isSetUp(wf)) },
].filter((g) => g.rows.length))

const firstLine = (text) => text.split('\n')[0]
const updatedTip = (iso) => `Updated ${new Date(iso).toLocaleString(undefined, withClock({ month: 'short', day: 'numeric', year: 'numeric', hour: 'numeric', minute: '2-digit' }))}`

// What a delete takes with it: its steps; the tasks its runs made stay.
function deleteMessage(wf) {
  const steps = wf.stepCount === 1 ? ' Its step goes with it.' : wf.stepCount > 1 ? ` Its ${wf.stepCount} steps go with it.` : ''
  return `Delete the workflow ${wf.name}?${steps} The tasks its runs made stay.`
}

function openNew() {
  creating.value = true
}

function onCreated(wf) {
  creating.value = false
  notifySuccess(`Created ${wf.name}`)
  // A workflow with no step does nothing: its editor is the next thing to see.
  router.push(`/workflows/${wf.id}`)
}

async function remove() {
  const wf = deleting.value
  deleting.value = null
  try {
    await deleteWorkflow(wf.id)
    workflows.value = workflows.value.filter((w) => w.id !== wf.id)
    notifySuccess(`Deleted ${wf.name}`)
  } catch (e) {
    notifyError(e.message)
  }
}

useShortcuts({
  'search-list': () => search.value?.focus(),
  'new-in-list': openNew,
})

onMounted(load)
onWebMCPChange(() => load({ quiet: true }))
</script>

<template>
  <div class="@container flex flex-col h-full w-full overflow-y-auto custom-scrollbar">
    <div class="w-full px-4 py-2 mb-4 shrink-0 flex flex-row items-start justify-between gap-4">
      <div class="flex flex-col min-w-0 flex-1">
        <h1 class="text-lg md:text-2xl font-black text-gray-800 dark:text-zinc-200 truncate leading-tight">Workflows</h1>
        <p class="text-xs text-gray-500 dark:text-zinc-400 mt-0.5 truncate">Events and workspaces chained into one named pipeline.</p>
      </div>
      <PageActionButton data-test="workflow-new" aria-label="New workflow" aria-keyshortcuts="c" title="New workflow (C)"
        class="@max-[40rem]:w-8 @max-[40rem]:px-0 @max-[40rem]:justify-center" @click="openNew">
        <span class="@max-[40rem]:hidden">New workflow</span>
      </PageActionButton>
    </div>

    <div v-if="!loading && !failed && workflows.length" class="px-4 mb-4 flex items-center gap-2 min-w-0">
      <ListSearch ref="search" v-model="q" label="Search workflows" class="ml-auto w-36 @min-[48rem]:w-56" @down="focusFirstRow(rows)" />
    </div>

    <LoadingState v-if="loading" class="py-16" />

    <div v-else-if="failed" class="px-4 py-16 flex flex-col items-center text-center" data-test="workflows-failed">
      <p class="text-sm font-semibold text-gray-800 dark:text-zinc-200">The workflows didn't load</p>
      <p class="mt-1 text-xs text-gray-500 dark:text-zinc-400">{{ failed }}</p>
      <button type="button" class="mt-4 text-xs font-semibold text-gray-900 dark:text-zinc-100 underline underline-offset-2" data-test="workflows-retry" @click="load()">Try again</button>
    </div>

    <!-- No workflow at all: what one is, and the way to the first. -->
    <div v-else-if="!workflows.length" class="px-4 py-16 flex flex-col items-center text-center" data-test="workflows-empty">
      <p class="text-sm font-semibold text-gray-800 dark:text-zinc-200">No workflows yet</p>
      <p class="mt-1 max-w-md text-xs leading-5 text-gray-500 dark:text-zinc-400">
        A workflow chains events and workspaces: each step turns an event into a task in a workspace, and the event that task fires leads to the next. Your supervisor agent builds them with its <span class="font-mono">workflows</span> tool.
      </p>
      <PageActionButton class="mt-5" data-test="workflows-empty-new" @click="openNew">New workflow</PageActionButton>
    </div>

    <div v-else ref="rows" class="px-2 pb-10 space-y-4" data-test="workflows-list" @keydown="onListKeydown">
      <!-- What the slots at a row's end hold, said once. -->
      <div class="hidden @min-[48rem]:flex items-center gap-3 h-6 px-2 text-[11px] text-gray-400 dark:text-zinc-500" aria-hidden="true">
        <span class="flex-1 pl-[26px]">Name</span>
        <span class="w-40">Starts on</span>
        <span class="w-14 text-right">Steps</span>
        <span class="w-24 text-right">Workspaces</span>
        <span class="w-16 text-right">Updated</span>
        <span class="w-8"></span>
      </div>

      <ListGroup v-for="g in groups" :key="g.key" v-model:folded="folded[g.key]" :label="g.label" :count="g.rows.length" :hint="g.hint" :data-test="`workflows-group-${g.key}`">
        <div v-for="wf in g.rows" :key="wf.id" data-test="workflow-row"
          class="group relative flex items-center gap-3 h-10 px-2 rounded-md text-[13px] min-w-0 transition-colors hover:bg-gray-100 dark:hover:bg-zinc-800/60 has-[a:focus-visible]:bg-gray-100 dark:has-[a:focus-visible]:bg-zinc-800/60">
          <span class="flex items-center gap-2.5 min-w-0 flex-1">
            <svg class="w-4 h-4 shrink-0 text-gray-400 dark:text-zinc-500" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="1.5" aria-hidden="true"><path stroke-linecap="round" stroke-linejoin="round" d="M7.217 10.907a2.25 2.25 0 100 2.186m0-2.186c.18.324.283.696.283 1.093s-.103.769-.283 1.093m0-2.186l9.566-5.314m-9.566 7.5l9.566 5.314m0 0a2.25 2.25 0 103.935 2.186 2.25 2.25 0 00-3.935-2.186zm0-12.814a2.25 2.25 0 103.933-2.185 2.25 2.25 0 00-3.933 2.185z" /></svg>
            <RouterLink :to="`/workflows/${wf.id}`" data-row data-test="workflow-link"
              class="shrink min-w-0 truncate font-mono font-medium text-gray-900 dark:text-zinc-100 outline-none after:absolute after:inset-0 after:rounded-md [text-box:trim-both_cap_alphabetic] py-1 -my-1">{{ wf.name }}</RouterLink>
            <span v-if="wf.description" class="hidden @min-[40rem]:block flex-1 min-w-0 truncate text-xs text-gray-500 dark:text-zinc-400 [text-box:trim-both_cap_alphabetic] py-1 -my-1" data-test="workflow-description">{{ firstLine(wf.description) }}</span>
          </span>
          <span class="hidden @min-[48rem]:block w-40 shrink-0 truncate text-[12px] [text-box:trim-both_cap_alphabetic] py-1 -my-1" data-test="workflow-start"
            :class="wf.startEventId ? 'font-mono text-gray-600 dark:text-zinc-300' : 'text-gray-400 dark:text-zinc-500'"
            :title="wf.startEventId ? `Starts on ${eventNames[wf.startEventId] ?? 'an event you cannot see'}` : 'No start event yet'">
            {{ wf.startEventId ? eventNames[wf.startEventId] ?? '—' : 'No start event' }}
          </span>
          <span class="@min-[48rem]:hidden flex items-center gap-2.5 shrink-0" data-test="workflow-usage">
            <CountChip v-if="wf.stepCount" :count="wf.stepCount" kind="step" />
            <CountChip v-if="wf.workspaceCount" :count="wf.workspaceCount" kind="workspace" />
          </span>
          <span class="hidden @min-[48rem]:block w-14 shrink-0 text-right text-[12px] tabular-nums text-gray-500 dark:text-zinc-400 [text-box:trim-both_cap_alphabetic]" data-test="workflow-steps"
            :title="wf.stepCount ? plural(wf.stepCount, 'step') : 'No steps yet'">{{ wf.stepCount || '' }}</span>
          <span class="hidden @min-[48rem]:block w-24 shrink-0 text-right text-[12px] tabular-nums text-gray-500 dark:text-zinc-400 [text-box:trim-both_cap_alphabetic]" data-test="workflow-workspaces"
            :title="wf.workspaceCount ? `Makes tasks in ${plural(wf.workspaceCount, 'workspace')}` : 'Makes no task yet'">{{ wf.workspaceCount || '' }}</span>
          <span class="hidden @min-[48rem]:block w-16 shrink-0 text-right text-[11px] tabular-nums text-gray-400 dark:text-zinc-500 [text-box:trim-both_cap_alphabetic]"
            :title="updatedTip(wf.updatedAt)" data-test="workflow-updated">{{ shortAgo(wf.updatedAt) }}</span>
          <span class="w-8 shrink-0 flex justify-center">
            <button type="button" data-test="workflow-row-delete" :aria-label="`Delete workflow ${wf.name}`" title="Delete workflow" @click="deleting = wf"
              class="relative z-10 p-1.5 rounded-md text-gray-400 dark:text-zinc-500 hover:text-red-500 dark:hover:text-red-400 hover:bg-red-50 dark:hover:bg-red-500/10 transition-opacity outline-none focus-visible:ring-2 focus-visible:ring-gray-900/20 dark:focus-visible:ring-white/20 pointer-fine:opacity-0 pointer-fine:group-hover:opacity-100 pointer-fine:group-focus-within:opacity-100">
              <svg class="w-3.5 h-3.5" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2" aria-hidden="true"><path stroke-linecap="round" stroke-linejoin="round" d="M19 7l-.867 12.142A2 2 0 0116.138 21H7.862a2 2 0 01-1.995-1.858L5 7m5 4v6m4-6v6m1-10V4a1 1 0 00-1-1h-4a1 1 0 00-1 1v3M4 7h16" /></svg>
            </button>
          </span>
        </div>
      </ListGroup>

      <p v-if="!groups.length" class="px-2 py-6 text-[12px] text-gray-500 dark:text-zinc-400" data-test="workflows-no-match">No workflow matches “{{ q.trim() }}”.</p>
    </div>

    <NewWorkflowModal :show="creating" :events="events" @close="creating = false" @created="onCreated" />
    <DeleteModal :show="!!deleting" title="Delete workflow" :message="deleting ? deleteMessage(deleting) : ''"
      @close="deleting = null" @confirm="remove" />
  </div>
</template>
