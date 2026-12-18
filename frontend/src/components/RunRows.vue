<!--
  Copyright 2026 Contextual, Inc. https://agentrq.com
  This notice may not be modified or removed.
  SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial
-->

<script setup>
/**
 * A Runs tab: its title, a search, then what the runs made, grouped by
 * status in the order work moves through them, newest first in each. Done
 * and turned-down groups start folded, since they only grow. A row is its
 * status, a title, where it went and how long ago, each in a slot of its
 * own width, so nothing moves when a value changes length; on a narrow
 * screen the place folds under the title.
 *
 * A row: { key, to?, status, ref?, title, mono?, quiet?, detail?, place?, at };
 * `ref` is a short reference shown before the title.
 * `status` is a key of `statuses`, [{ value, label, glyph, folded? }]; one
 * not there comes last, under its own name. A row with `to` is a link, and
 * ↑ ↓ walk the links. The `end` slot adds fixed cells before the time, and
 * `head-end` their names.
 */
import { computed, onBeforeUnmount, reactive, ref } from 'vue'
import { shortAgo } from '../composables/useCardTiming'
import { useShortcuts } from '../composables/useKeyboardShortcuts'
import { focusFirstRow, onListKeydown } from '../composables/useListKeys'
import { fullTime } from '../utils/runRows'
import ListGroup from './ListGroup.vue'
import ListSearch from './ListSearch.vue'
import LoadingState from './LoadingState.vue'
import LoadMoreButton from './LoadMoreButton.vue'
import RunStatusIcon from './RunStatusIcon.vue'

const props = defineProps({
  title: { type: String, required: true },
  help: { type: String, default: '' },
  rows: { type: Array, required: true },
  statuses: { type: Array, required: true },
  loading: Boolean,
  // Why the first read failed; the list offers Try again.
  failed: { type: String, default: '' },
  // What the rows are, plural: "runs", "requests".
  noun: { type: String, default: 'runs' },
  nameLabel: { type: String, default: 'Task' },
  // The place column's name; none: no place column.
  placeLabel: { type: String, default: '' },
  timeLabel: { type: String, default: 'Created' },
  // What draws a status (`status`), when the rows are an add-on's items;
  // none: the run status icon, as `statuses` names its glyph.
  icon: { type: [Object, Function], default: null },
  // More rows on the server, and that page on its way.
  more: Boolean,
  loadingMore: Boolean,
})
const emit = defineEmits(['retry', 'more'])

const q = ref('')
const search = ref(null)
const list = ref(null)
useShortcuts({ 'search-list': () => search.value?.focus() })

// The times count on by the minute.
const now = ref(Date.now())
const timer = setInterval(() => { now.value = Date.now() }, 60_000)
onBeforeUnmount(() => clearInterval(timer))

const known = computed(() => Object.fromEntries(props.statuses.map((s) => [s.value, s])))
const statusOf = (value) => known.value[value] ?? { value, label: value, glyph: value }
const folded = reactive(Object.fromEntries(props.statuses.filter((s) => s.folded).map((s) => [s.value, true])))

const shown = computed(() => {
  const needle = q.value.trim().toLowerCase()
  if (!needle) return props.rows
  return props.rows.filter((r) => [r.title, r.detail, r.place, statusOf(r.status).label].some((t) => t?.toLowerCase().includes(needle)))
})
const groups = computed(() => {
  const order = [...props.statuses.map((s) => s.value), ...shown.value.map((r) => r.status)]
  return [...new Set(order)]
    .map((value) => ({ ...statusOf(value), rows: shown.value.filter((r) => r.status === value) }))
    .filter((g) => g.rows.length)
})
</script>

<template>
  <section aria-labelledby="runs-title" data-test="runs">
    <div class="mb-3 flex items-start gap-3 min-w-0">
      <div class="flex-1 min-w-0">
        <h2 id="runs-title" class="text-sm font-bold text-gray-900 dark:text-zinc-50">{{ title }}</h2>
        <p v-if="help" class="text-xs text-gray-500 dark:text-zinc-400 mt-0.5">{{ help }}</p>
      </div>
      <ListSearch v-if="rows.length && !loading && !failed" ref="search" v-model="q" :label="`Search ${noun}`" class="w-36 @min-[48rem]:w-56 shrink-0" @down="focusFirstRow(list)" />
    </div>

    <LoadingState v-if="loading" class="py-12" />

    <div v-else-if="failed" class="py-12 flex flex-col items-center text-center" data-test="runs-failed">
      <p class="text-sm font-semibold text-gray-800 dark:text-zinc-200">The {{ noun }} didn't load</p>
      <p class="mt-1 text-xs text-gray-500 dark:text-zinc-400">{{ failed }}</p>
      <button type="button" class="mt-4 text-xs font-semibold text-gray-900 dark:text-zinc-100 underline underline-offset-2" data-test="runs-retry" @click="emit('retry')">Try again</button>
    </div>

    <div v-else-if="!rows.length" class="py-12 flex flex-col items-center text-center" data-test="runs-empty">
      <slot name="empty" />
    </div>

    <div v-else ref="list" class="@container -mx-2 space-y-4" data-test="run-list" @keydown="onListKeydown">
      <!-- What the slots at a row's end hold, said once. -->
      <div class="hidden @min-[40rem]:flex items-center gap-3 h-6 px-2 text-[11px] text-gray-400 dark:text-zinc-500" aria-hidden="true">
        <span class="flex-1 pl-[46px]">{{ nameLabel }}</span>
        <span v-if="placeLabel" class="w-40">{{ placeLabel }}</span>
        <slot name="head-end" />
        <span class="w-16 text-right">{{ timeLabel }}</span>
      </div>

      <ListGroup v-for="g in groups" :key="g.value" :label="g.label" :count="g.rows.length" v-model:folded="folded[g.value]" :data-test="`runs-group-${g.value}`">
        <template #icon><component :is="icon" v-if="icon" :status="g.value" /><RunStatusIcon v-else :glyph="g.glyph" :label="g.label" /></template>
        <div v-for="row in g.rows" :key="row.key" data-test="run-row"
          class="group relative flex items-center gap-3 min-h-10 py-1.5 px-2 rounded-md text-[13px] min-w-0 transition-colors hover:bg-gray-100 dark:hover:bg-zinc-800/60 has-[a:focus-visible]:bg-gray-100 dark:has-[a:focus-visible]:bg-zinc-800/60">
          <!-- The icon under the group's: past the chevron's room. -->
          <span class="w-3 shrink-0" aria-hidden="true"></span>
          <span class="-ml-1 flex shrink-0"><component :is="icon" v-if="icon" :status="g.value" /><RunStatusIcon v-else :glyph="g.glyph" :label="g.label" /></span>
          <span class="flex-1 min-w-0">
            <component :is="row.to ? 'RouterLink' : 'span'" :to="row.to" :data-row="row.to ? '' : null" data-test="run-title"
              class="block truncate outline-none [text-box:trim-both_cap_alphabetic] py-1 -my-1"
              :class="[row.to ? 'after:absolute after:inset-0 after:rounded-md' : '', row.mono ? 'font-mono text-[12px]' : '', row.quiet ? 'text-gray-500 dark:text-zinc-400' : 'text-gray-900 dark:text-zinc-100']"
              :title="row.detail ? `${row.title} · ${row.detail}` : row.title"><span v-if="row.ref" class="mr-1.5 font-mono text-[12px] text-gray-500 dark:text-zinc-400" data-test="run-ref">{{ row.ref }}</span>{{ row.title }}<span v-if="row.detail" class="font-sans text-[12px] text-gray-500 dark:text-zinc-400"> · {{ row.detail }}</span></component>
            <span v-if="row.place" class="@min-[40rem]:hidden block truncate mt-0.5 text-[11px] text-gray-500 dark:text-zinc-400" data-test="run-folded">{{ row.place }}</span>
          </span>
          <span v-if="placeLabel" class="hidden @min-[40rem]:block w-40 shrink-0 truncate text-[12px] text-gray-500 dark:text-zinc-400 [text-box:trim-both_cap_alphabetic] py-1 -my-1" :title="row.place" data-test="run-place">{{ row.place }}</span>
          <slot name="end" :row="row" />
          <span class="w-16 shrink-0 text-right text-[11px] tabular-nums text-gray-400 dark:text-zinc-500 [text-box:trim-both_cap_alphabetic]" :title="fullTime(row.at)" data-test="run-time">{{ shortAgo(row.at, now) }}</span>
        </div>
      </ListGroup>

      <p v-if="!groups.length" class="px-2 py-6 text-[12px] text-gray-500 dark:text-zinc-400" data-test="runs-no-match">No {{ noun.replace(/s$/, '') }} matches “{{ q.trim() }}”.</p>
      <LoadMoreButton v-if="more" data-test="runs-more" :loading="loadingMore" @click="emit('more')" />
    </div>
  </section>
</template>
