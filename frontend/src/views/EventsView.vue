<!--
  Copyright 2026 Contextual, Inc. https://agentrq.com
  This notice may not be modified or removed.
  SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial
-->

<!-- The account's events, one flat row each, by name: what uses an event in
     slots of fixed width at the row's end, so a column reads down. Those
     nothing uses yet, no trigger, workflow or hook, are grouped last.
     Keys: / search, C new event, ↑ ↓ rows, Enter opens, Esc leaves. -->
<script setup>
import { computed, onMounted, reactive, ref } from 'vue'
import { useRouter } from 'vue-router'
import { deleteEvent, fetchAvailableHooks, fetchEvents, fetchHookRegistrations } from '../api'
import { useToasts } from '../composables/useToasts'
import { onWebMCPChange } from '../composables/useWebMCPChanges'
import { useShortcuts } from '../composables/useKeyboardShortcuts'
import { focusFirstRow, onListKeydown } from '../composables/useListKeys'
import { shortAgo } from '../composables/useCardTiming'
import { withClock } from '../composables/useTimeFormat'
import { plural } from '../utils/hooks'
import CountChip from '../components/CountChip.vue'
import DeleteModal from '../components/DeleteModal.vue'
import EventsTabs from '../components/EventsTabs.vue'
import HookIcon from '../components/HookIcon.vue'
import ListGroup from '../components/ListGroup.vue'
import ListSearch from '../components/ListSearch.vue'
import LoadingState from '../components/LoadingState.vue'
import NewEventModal from '../components/NewEventModal.vue'
import PageActionButton from '../components/PageActionButton.vue'

const router = useRouter()
const { notifyError, notifySuccess } = useToasts()

const events = ref([])
const registrations = ref([])
// Each hook's icon, by id.
const icons = ref({})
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
    const [evs, regs, hooks] = await Promise.all([fetchEvents(), fetchHookRegistrations(), fetchAvailableHooks()])
    events.value = evs.events ?? []
    registrations.value = regs.registrations ?? []
    icons.value = Object.fromEntries((hooks.hooks ?? []).map((h) => [h.id, h.icon ?? '']))
    failed.value = ''
  } catch (e) {
    // A list on screen stays; a first read that failed says so, with Try again.
    if (quiet && !failed.value) notifyError(e.message)
    else failed.value = e.message
  } finally {
    loading.value = false
  }
}

// The registrations that route a request to each event, by event id.
const firedBy = computed(() => {
  const by = {}
  for (const reg of registrations.value) {
    for (const id of new Set(Object.values(reg.routes))) (by[id] ??= []).push(reg)
  }
  return by
})

const inUse = (ev) => ev.triggerCount > 0 || ev.workflowCount > 0 || !!firedBy.value[ev.id]

const shown = computed(() => {
  const needle = q.value.trim().toLowerCase()
  return events.value
    .filter((ev) => !needle || ev.name.includes(needle) || ev.payloadGuidelines.toLowerCase().includes(needle))
    .sort((a, b) => a.name.localeCompare(b.name))
})
const groups = computed(() => [
  { key: 'used', label: 'In use', rows: shown.value.filter(inUse) },
  { key: 'unused', label: 'Not used yet', hint: 'No trigger, workflow or hook uses it', rows: shown.value.filter((ev) => !inUse(ev)) },
].filter((g) => g.rows.length))

const firstLine = (text) => text.split('\n')[0]
const firedTip = (ev) => `Fired by ${firedBy.value[ev.id].map((r) => `${r.name} (${r.hookName})`).join(', ')}`
const updatedTip = (iso) => `Updated ${new Date(iso).toLocaleString(undefined, withClock({ month: 'short', day: 'numeric', year: 'numeric', hour: 'numeric', minute: '2-digit' }))}`

// What a delete takes with it: the event's triggers, and its place in workflows.
function deleteMessage(ev) {
  const parts = [`Delete the event ${ev.name}?`]
  if (ev.triggerCount === 1) parts.push('Its trigger goes with it.')
  else if (ev.triggerCount > 1) parts.push(`Its ${ev.triggerCount} triggers go with it.`)
  if (ev.workflowCount) parts.push(`It is taken out of ${plural(ev.workflowCount, 'workflow')}.`)
  return parts.join(' ')
}

function openNew() {
  creating.value = true
}

function onCreated(ev) {
  creating.value = false
  notifySuccess(`Created ${ev.name}`)
  // Fired, it makes nothing until it has a trigger: its page is where to add one.
  router.push(`/events/${ev.id}`)
}

async function remove() {
  const ev = deleting.value
  deleting.value = null
  try {
    await deleteEvent(ev.id)
    events.value = events.value.filter((e) => e.id !== ev.id)
    notifySuccess(`Deleted ${ev.name}`)
  } catch (e) {
    notifyError(e.message)
  }
}

useShortcuts({
  'search-list': () => search.value.focus(),
  'new-in-list': openNew,
})

onMounted(load)
onWebMCPChange(() => load({ quiet: true }))
</script>

<template>
  <div class="@container flex flex-col h-full w-full overflow-y-auto custom-scrollbar">
    <div class="w-full px-4 py-2 mb-4 shrink-0 flex flex-row items-start justify-between gap-4">
      <div class="flex flex-col min-w-0 flex-1">
        <h1 class="text-lg md:text-2xl font-black text-gray-800 dark:text-zinc-200 truncate leading-tight">Events</h1>
        <p class="text-xs text-gray-500 dark:text-zinc-400 mt-0.5 truncate">Named signals that agents and hooks fire, and triggers turn into tasks.</p>
      </div>
      <PageActionButton data-test="event-new" aria-label="New event" aria-keyshortcuts="c" title="New event (C)"
        class="@max-[40rem]:w-8 @max-[40rem]:px-0 @max-[40rem]:justify-center" @click="openNew">
        <span class="@max-[40rem]:hidden">New event</span>
      </PageActionButton>
    </div>

    <div class="px-4 mb-4 flex items-center gap-2 min-w-0">
      <EventsTabs active="events" />
      <ListSearch ref="search" v-model="q" label="Search events" class="ml-auto w-36 @min-[48rem]:w-56" @down="focusFirstRow(rows)" />
    </div>

    <LoadingState v-if="loading" class="py-16" />

    <div v-else-if="failed" class="px-4 py-16 flex flex-col items-center text-center" data-test="events-failed">
      <p class="text-sm font-semibold text-gray-800 dark:text-zinc-200">The events didn't load</p>
      <p class="mt-1 text-xs text-gray-500 dark:text-zinc-400">{{ failed }}</p>
      <button type="button" class="mt-4 text-xs font-semibold text-gray-900 dark:text-zinc-100 underline underline-offset-2" data-test="events-retry" @click="load()">Try again</button>
    </div>

    <!-- No event at all: what one is, and the way to the first. -->
    <div v-else-if="!events.length" class="px-4 py-16 flex flex-col items-center text-center" data-test="events-empty">
      <p class="text-sm font-semibold text-gray-800 dark:text-zinc-200">No events yet</p>
      <p class="mt-1 max-w-md text-xs leading-5 text-gray-500 dark:text-zinc-400">
        An event is a named signal. A hook fires it when an outside service calls, an agent with <span class="font-mono">workspace publishEvent</span>, and each of its triggers turns it into a task.
      </p>
      <PageActionButton class="mt-5" data-test="events-empty-new" @click="openNew">New event</PageActionButton>
    </div>

    <div v-else ref="rows" class="px-2 pb-10 space-y-4" data-test="events-list" @keydown="onListKeydown">
      <!-- What the slots at a row's end hold, said once. -->
      <div class="hidden @min-[48rem]:flex items-center gap-3 h-6 px-2 text-[11px] text-gray-400 dark:text-zinc-500" aria-hidden="true">
        <span class="flex-1 pl-[26px]">Name</span>
        <span class="w-16 text-right">Triggers</span>
        <span class="w-20 text-right">Workflows</span>
        <span class="w-16 pl-3">Hooks</span>
        <span class="w-16 text-right">Updated</span>
        <span class="w-8"></span>
      </div>

      <ListGroup v-for="g in groups" :key="g.key" :label="g.label" :count="g.rows.length" :hint="g.hint"
        v-model:folded="folded[g.key]" :data-test="`events-group-${g.key}`">
        <div v-for="ev in g.rows" :key="ev.id" data-test="event-row"
          class="group relative flex items-center gap-3 h-10 px-2 rounded-md text-[13px] min-w-0 transition-colors hover:bg-gray-100 dark:hover:bg-zinc-800/60 has-[a:focus-visible]:bg-gray-100 dark:has-[a:focus-visible]:bg-zinc-800/60">
          <span class="flex items-center gap-2.5 min-w-0 flex-1">
            <svg class="w-4 h-4 shrink-0 text-gray-400 dark:text-zinc-500" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="1.5" aria-hidden="true"><path stroke-linecap="round" stroke-linejoin="round" d="M9.348 14.651a3.75 3.75 0 010-5.303m5.304-.002a3.75 3.75 0 010 5.304m-7.425 2.122a6.75 6.75 0 010-9.546m9.546.001a6.75 6.75 0 010 9.545m-11.667 2.121a9.75 9.75 0 010-13.788m13.788.001a9.75 9.75 0 010 13.787M12 12h.008v.008H12V12z" /></svg>
            <RouterLink :to="`/events/${ev.id}`" data-row data-test="event-link"
              class="shrink min-w-0 truncate font-mono font-medium text-gray-900 dark:text-zinc-100 outline-none after:absolute after:inset-0 after:rounded-md [text-box:trim-both_cap_alphabetic] py-1 -my-1">{{ ev.name }}</RouterLink>
            <span v-if="ev.payloadGuidelines" class="hidden @min-[40rem]:block flex-1 min-w-0 truncate text-xs text-gray-500 dark:text-zinc-400 [text-box:trim-both_cap_alphabetic] py-1 -my-1" data-test="event-guidelines">{{ firstLine(ev.payloadGuidelines) }}</span>
          </span>
          <!-- Narrow, a chip per count; wide, a column each. -->
          <span class="@min-[48rem]:hidden flex items-center gap-2.5 shrink-0" data-test="event-usage">
            <CountChip v-if="ev.triggerCount" :count="ev.triggerCount" kind="trigger" />
            <CountChip v-if="ev.workflowCount" :count="ev.workflowCount" kind="workflow" />
          </span>
          <span class="hidden @min-[48rem]:block w-16 shrink-0 text-right text-[12px] tabular-nums text-gray-500 dark:text-zinc-400 [text-box:trim-both_cap_alphabetic]" data-test="event-triggers"
            :title="ev.triggerCount ? plural(ev.triggerCount, 'trigger') : 'No triggers'">{{ ev.triggerCount || '' }}</span>
          <span class="hidden @min-[48rem]:block w-20 shrink-0 text-right text-[12px] tabular-nums text-gray-500 dark:text-zinc-400 [text-box:trim-both_cap_alphabetic]" data-test="event-workflows"
            :title="ev.workflowCount ? `In ${plural(ev.workflowCount, 'workflow')}` : 'In no workflow'">{{ ev.workflowCount || '' }}</span>
          <!-- The hooks that fire it: three icons, then +N. -->
          <span class="hidden @min-[48rem]:flex w-16 shrink-0 items-center pl-3" data-test="event-hooks" :title="firedBy[ev.id] ? firedTip(ev) : 'No hook fires it'">
            <template v-if="firedBy[ev.id]">
              <span class="flex -space-x-1">
                <HookIcon v-for="reg in firedBy[ev.id].slice(0, 3)" :key="reg.id" small :name="reg.hookName" :icon="icons[reg.hookId]" class="ring-2 ring-white dark:ring-zinc-900" />
              </span>
              <span v-if="firedBy[ev.id].length > 3" class="ml-1 text-[11px] text-gray-400 dark:text-zinc-500 tabular-nums">+{{ firedBy[ev.id].length - 3 }}</span>
            </template>
          </span>
          <span class="hidden @min-[48rem]:block w-16 shrink-0 text-right text-[11px] tabular-nums text-gray-400 dark:text-zinc-500 [text-box:trim-both_cap_alphabetic]"
            :title="updatedTip(ev.updatedAt)" data-test="event-updated">{{ shortAgo(ev.updatedAt) }}</span>
          <span class="w-8 shrink-0 flex justify-center">
            <button type="button" data-test="event-row-delete" :aria-label="`Delete event ${ev.name}`" title="Delete event" @click="deleting = ev"
              class="relative z-10 p-1.5 rounded-md text-gray-400 dark:text-zinc-500 hover:text-red-500 dark:hover:text-red-400 hover:bg-red-50 dark:hover:bg-red-500/10 transition-opacity outline-none focus-visible:ring-2 focus-visible:ring-gray-900/20 dark:focus-visible:ring-white/20 pointer-fine:opacity-0 pointer-fine:group-hover:opacity-100 pointer-fine:group-focus-within:opacity-100">
              <svg class="w-3.5 h-3.5" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2" aria-hidden="true"><path stroke-linecap="round" stroke-linejoin="round" d="M19 7l-.867 12.142A2 2 0 0116.138 21H7.862a2 2 0 01-1.995-1.858L5 7m5 4v6m4-6v6m1-10V4a1 1 0 00-1-1h-4a1 1 0 00-1 1v3M4 7h16" /></svg>
            </button>
          </span>
        </div>
      </ListGroup>

      <p v-if="!groups.length" class="px-2 py-6 text-[12px] text-gray-500 dark:text-zinc-400" data-test="events-no-match">No event matches “{{ q.trim() }}”.</p>
    </div>

    <NewEventModal :show="creating" @close="creating = false" @created="onCreated" />
    <DeleteModal :show="!!deleting" title="Delete event"
      :message="deleting ? deleteMessage(deleting) : ''"
      @close="deleting = null" @confirm="remove" />
  </div>
</template>
