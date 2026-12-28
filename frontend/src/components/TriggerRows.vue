<!--
  Copyright 2026 Contextual, Inc. https://agentrq.com
  This notice may not be modified or removed.
  SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial
-->

<script setup>
/**
 * An event's Triggers tab: its title, a search and Add trigger, then the
 * triggers in a group per place they make their work (utils/triggerRows.js).
 * A row is who works on what it makes, its title and marks, the first line
 * of its body, the event it fires once done and when it was added, each in a
 * slot of its own width; on a narrow screen what it fires folds under the
 * title. A click anywhere on a row opens the trigger to edit, and its title
 * is the button that does it from the keyboard; Delete shows on hover or
 * focus. The row is no overlaid link, so each part's tooltip still shows.
 * Keys: / search, C add, ↑ ↓ rows, Enter opens, Esc leaves.
 */
import { computed, onBeforeUnmount, reactive, ref } from 'vue'
import { shortAgo } from '../composables/useCardTiming'
import { useShortcuts } from '../composables/useKeyboardShortcuts'
import { focusFirstRow, onListKeydown } from '../composables/useListKeys'
import { WORKSPACE_ICON } from '../utils/icons'
import { PAUSED_SINCE_LEFT } from '../utils/pausedWork'
import { fullTime } from '../utils/runRows'
import { article } from '../utils/triggerTargets'
import ListGroup from './ListGroup.vue'
import ListSearch from './ListSearch.vue'
import LoadingState from './LoadingState.vue'
import PageActionButton from './PageActionButton.vue'

const props = defineProps({
  help: { type: String, default: '' },
  groups: { type: Array, required: true },
  loading: Boolean,
  // Why the first read failed; the list offers Try again.
  failed: { type: String, default: '' },
})
const emit = defineEmits(['add', 'edit', 'delete', 'retry'])

const q = ref('')
const search = ref(null)
const list = ref(null)
const folded = reactive({})
useShortcuts({ 'search-list': () => search.value?.focus(), 'new-in-list': () => emit('add') })

// The times count on by the minute.
const now = ref(Date.now())
const timer = setInterval(() => { now.value = Date.now() }, 60_000)
onBeforeUnmount(() => clearInterval(timer))

const count = computed(() => props.groups.reduce((n, g) => n + g.rows.length, 0))

// A search finds a row by who works on it too: "agent", "yolo", "person".
const whoWords = (row) => ({ agent: row.yolo ? 'agent yolo' : 'agent', human: 'human person' })[row.who]
const matches = (g, row, needle) => [row.title, row.detail, row.fires?.name, g.label, whoWords(row)]
  .some((t) => t?.toLowerCase().includes(needle))
const shown = computed(() => {
  const needle = q.value.trim().toLowerCase()
  if (!needle) return props.groups
  return props.groups.map((g) => ({ ...g, rows: g.rows.filter((r) => matches(g, r, needle)) })).filter((g) => g.rows.length)
})

// Who works on what a trigger makes, said in its icon's tooltip.
const WHO = {
  agent: 'An agent works on its task',
  human: 'Its task waits for a person',
}
const makesTip = (g) => `It makes ${article(g.source.makes)} ${g.source.makes}${g.kind === 'target' ? ` in ${g.label}` : ''}`
const whoTip = (row) => (row.yolo ? `${WHO.agent}, running every command without asking (YOLO)` : WHO[row.who])
const firesTip = (fires) => {
  if (fires.loading) return "The event's name has not loaded yet"
  return fires.deleted ? 'The event it fired was deleted: edit the trigger to pick another' : `Fires ${fires.name} once its work is done`
}
const firesText = (fires, deleted) => (fires.loading ? '…' : fires.deleted ? deleted : fires.name)
</script>

<template>
  <section aria-labelledby="triggers-title" data-test="triggers" class="@container">
    <!-- Narrow, the search takes a row of its own under the title. -->
    <div class="mb-3 flex flex-wrap @min-[40rem]:flex-nowrap items-start gap-3 min-w-0">
      <div class="flex-1 min-w-0">
        <h2 id="triggers-title" class="text-sm font-bold text-gray-900 dark:text-zinc-50">Triggers</h2>
        <p v-if="help" class="text-xs text-gray-500 dark:text-zinc-400 mt-0.5">{{ help }}</p>
      </div>
      <ListSearch v-if="count && !loading && !failed" ref="search" v-model="q" label="Search triggers" class="order-last basis-full @min-[40rem]:order-none @min-[40rem]:basis-auto @min-[40rem]:w-36 @min-[48rem]:w-56 shrink-0" @down="focusFirstRow(list)" />
      <PageActionButton data-test="trigger-add" aria-label="Add trigger" aria-keyshortcuts="c" title="Add trigger (C)"
        class="@max-[40rem]:w-8 @max-[40rem]:px-0 @max-[40rem]:justify-center" @click="emit('add')">
        <span class="@max-[40rem]:hidden">Add trigger</span>
      </PageActionButton>
    </div>

    <LoadingState v-if="loading" class="py-12" />

    <div v-else-if="failed" class="py-12 flex flex-col items-center text-center" data-test="triggers-failed">
      <p class="text-sm font-semibold text-gray-800 dark:text-zinc-200">The triggers didn't load</p>
      <p class="mt-1 text-xs text-gray-500 dark:text-zinc-400">{{ failed }}</p>
      <button type="button" class="mt-4 text-xs font-semibold text-gray-900 dark:text-zinc-100 underline underline-offset-2" data-test="triggers-retry" @click="emit('retry')">Try again</button>
    </div>

    <div v-else-if="!count" class="py-12 flex flex-col items-center text-center" data-test="triggers-empty">
      <slot name="empty" />
    </div>

    <div v-else ref="list" class="-mx-2 space-y-4" data-test="trigger-list" @keydown="onListKeydown">
      <!-- What the slots at a row's end hold, said once. -->
      <div class="hidden @min-[40rem]:flex items-center gap-3 h-6 px-2 text-[11px] text-gray-400 dark:text-zinc-500" aria-hidden="true">
        <span class="flex-1 pl-[46px]">Task</span>
        <span class="w-40">Then fires</span>
        <span class="w-16 text-right">Added</span>
        <span class="w-8"></span>
      </div>

      <ListGroup v-for="g in shown" :key="g.key" :label="g.label" :count="g.rows.length" :hint="g.hint" v-model:folded="folded[g.key]" :data-test="`triggers-group-${g.kind}`">
        <template #icon>
          <component :is="g.source.Icon" v-if="g.kind === 'target'" :icon="g.target.icon" :color="g.target.color" />
          <component :is="g.source.Icon" v-else-if="g.source" />
          <svg v-else class="w-3.5 h-3.5 shrink-0 text-gray-400 dark:text-zinc-500" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="1.5" aria-hidden="true" data-test="workspace-icon"><path stroke-linecap="round" stroke-linejoin="round" :d="WORKSPACE_ICON" /></svg>
        </template>
        <div v-for="row in g.rows" :key="row.key" data-test="trigger-row" @click="emit('edit', row.trigger)"
          class="group relative flex items-center gap-3 min-h-10 py-1.5 px-2 rounded-md text-[13px] min-w-0 cursor-pointer transition-colors hover:bg-gray-100 dark:hover:bg-zinc-800/60 has-[[data-row]:focus-visible]:bg-gray-100 dark:has-[[data-row]:focus-visible]:bg-zinc-800/60">
          <!-- The icon under the group's: past the chevron's room. -->
          <span class="w-3 shrink-0" aria-hidden="true"></span>
          <span class="-ml-1 flex shrink-0 text-gray-500 dark:text-zinc-400" data-test="trigger-who" :data-who="row.who">
            <span v-if="row.who === 'target'" role="img" class="flex" :aria-label="makesTip(g)" :title="makesTip(g)"><component :is="g.source.Icon" :icon="g.target?.icon" :color="g.target?.color" /></span>
            <svg v-else role="img" :aria-label="whoTip(row)" class="w-3.5 h-3.5" viewBox="0 0 14 14" fill="none" stroke="currentColor" stroke-width="1">
              <title>{{ whoTip(row) }}</title>
              <template v-if="row.who === 'agent'">
                <rect x="2.5" y="4.5" width="9" height="7" rx="2" />
                <path d="M7 4.5V2.5" />
                <circle cx="5.5" cy="8" r="1" fill="currentColor" stroke="none" />
                <circle cx="8.5" cy="8" r="1" fill="currentColor" stroke="none" />
              </template>
              <template v-else>
                <circle cx="7" cy="4.5" r="2" />
                <path d="M2.5 12.5C2.5 10 4.5 8.5 7 8.5S11.5 10 11.5 12.5" />
              </template>
            </svg>
          </span>
          <span class="flex-1 min-w-0">
            <span class="flex items-center gap-2 min-w-0">
              <button type="button" data-row data-test="trigger-title" :title="`Edit trigger: ${row.title}`" aria-haspopup="dialog"
                class="shrink min-w-0 truncate text-left outline-none [text-box:trim-both_cap_alphabetic] py-1 -my-1"
                :class="row.paused ? 'text-gray-500 dark:text-zinc-400' : 'text-gray-900 dark:text-zinc-100'">{{ row.title }}</button>
              <!-- A tag's text is trimmed to its capitals, so it sits in the middle
                   of its box whatever the font's ascent. -->
              <span v-if="row.yolo" data-test="trigger-yolo" title="The agent runs every command without asking"
                class="shrink-0 inline-flex items-center h-4 px-1 rounded text-[10px] font-semibold leading-none bg-amber-50 text-amber-700 dark:bg-amber-500/10 dark:text-amber-300"><span class="[text-box:trim-both_cap_alphabetic]">YOLO</span></span>
              <span v-if="row.paused" data-test="trigger-paused"
                :title="row.pausedSinceLeft ? PAUSED_SINCE_LEFT : `The ${g.source.label} is archived: it makes nothing until the ${g.source.label} is unarchived`"
                class="shrink-0 inline-flex items-center h-4 px-1 rounded text-[10px] font-semibold leading-none bg-gray-100 text-gray-600 dark:bg-zinc-800 dark:text-zinc-300"><span class="[text-box:trim-both_cap_alphabetic]">Paused</span></span>
              <span v-if="row.detail" class="hidden @min-[40rem]:block flex-1 min-w-0 truncate text-xs text-gray-500 dark:text-zinc-400 [text-box:trim-both_cap_alphabetic] py-1 -my-1" data-test="trigger-detail">{{ row.detail }}</span>
            </span>
            <!-- Narrow, what it fires folds under the title. -->
            <span v-if="row.fires" class="@min-[40rem]:hidden block truncate mt-0.5 text-[11px] text-gray-500 dark:text-zinc-400" data-test="trigger-folded">
              Then fires <span :class="row.fires.deleted ? 'text-red-500 dark:text-red-400' : 'font-mono'">{{ firesText(row.fires, 'a deleted event') }}</span>
            </span>
          </span>
          <span class="hidden @min-[40rem]:block w-40 shrink-0 truncate text-[12px] [text-box:trim-both_cap_alphabetic] py-1 -my-1" data-test="trigger-fires"
            :class="row.fires?.deleted ? 'text-red-500 dark:text-red-400' : 'font-mono text-gray-500 dark:text-zinc-400'" :title="row.fires ? firesTip(row.fires) : 'Fires nothing once done'">{{ row.fires ? firesText(row.fires, 'Deleted event') : '' }}</span>
          <span class="w-16 shrink-0 text-right text-[11px] tabular-nums text-gray-400 dark:text-zinc-500 [text-box:trim-both_cap_alphabetic]" :title="`Added ${fullTime(row.at)}`" data-test="trigger-time">{{ shortAgo(row.at, now) }}</span>
          <span class="w-8 shrink-0 flex justify-center">
            <button type="button" data-test="trigger-delete" :aria-label="`Delete trigger ${row.title}`" title="Delete trigger" @click.stop="emit('delete', row)"
              class="relative z-10 p-1.5 rounded-md text-gray-400 dark:text-zinc-500 hover:text-red-500 dark:hover:text-red-400 hover:bg-red-50 dark:hover:bg-red-500/10 transition-opacity outline-none focus-visible:ring-2 focus-visible:ring-gray-900/20 dark:focus-visible:ring-white/20 pointer-fine:opacity-0 pointer-fine:group-hover:opacity-100 pointer-fine:group-focus-within:opacity-100">
              <svg class="w-3.5 h-3.5" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2" aria-hidden="true"><path stroke-linecap="round" stroke-linejoin="round" d="M19 7l-.867 12.142A2 2 0 0116.138 21H7.862a2 2 0 01-1.995-1.858L5 7m5 4v6m4-6v6m1-10V4a1 1 0 00-1-1h-4a1 1 0 00-1 1v3M4 7h16" /></svg>
            </button>
          </span>
        </div>
      </ListGroup>

      <p v-if="!shown.length" class="px-2 py-6 text-[12px] text-gray-500 dark:text-zinc-400" data-test="triggers-no-match">No trigger matches “{{ q.trim() }}”.</p>
    </div>
  </section>
</template>
