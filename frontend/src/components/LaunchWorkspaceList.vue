<!--
  Copyright 2026 Contextual, Inc. https://agentrq.com
  This notice may not be modified or removed.
  SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial
-->

<!--
  The machine page's workspaces, as a column of the agent picker's grid:
  searched in its header, every row on the picker's 28px, the chosen one
  checked. Each row says, before it is picked, its folder or why it cannot
  take an agent, and a fork sits under its parent as in the sidebar.
-->
<script setup>
import { computed, nextTick, onMounted, ref } from 'vue'
import ForkIcon from './ForkIcon.vue'
import { WORKSPACE_ICON } from '../composables/useTeamMode'

const props = defineProps({
  // `workspaceOptions`: [{ id, name, label, fork, ready, note, tone }], in
  // the sidebar's order.
  items: { type: Array, required: true },
})
const chosen = defineModel({ type: String, default: '' })

const query = ref('')
const list = ref(null)
const shown = computed(() => {
  const q = query.value.trim().toLowerCase()
  return q ? props.items.filter((it) => it.name.toLowerCase().includes(q)) : props.items
})

function pick(id) {
  chosen.value = id
  query.value = ''
}

function pickFirst() {
  if (shown.value.length) pick(shown.value[0].id)
}

// A folder reads as a path; a reason is a state, in its tone.
function noteClass(it) {
  if (it.ready) return 'font-mono font-normal text-gray-400 dark:text-zinc-500'
  return it.tone === 'good'
    ? 'font-bold uppercase tracking-wider text-emerald-600 dark:text-emerald-400'
    : 'font-bold uppercase tracking-wider text-amber-600 dark:text-amber-400'
}

// The chosen one in view inside the list, never the page.
onMounted(async () => {
  await nextTick()
  const on = list.value?.querySelector('[aria-checked="true"]')
  if (on) list.value.scrollTop = on.offsetTop - list.value.clientHeight / 2 + on.clientHeight / 2
})

const ROW = 'min-h-7 shrink-0 px-2 py-1.5 rounded-md flex items-center gap-2 text-left text-[11px] leading-4 font-semibold transition-colors outline-none focus-visible:ring-1 focus-visible:ring-inset focus-visible:ring-gray-400 dark:focus-visible:ring-zinc-500'
const ROW_ON = 'bg-gray-100 dark:bg-zinc-800 text-gray-900 dark:text-white'
const ROW_OFF = 'text-gray-600 dark:text-zinc-400 hover:bg-gray-50 dark:hover:bg-zinc-800/60 hover:text-gray-900 dark:hover:text-zinc-100'
</script>

<template>
  <div class="flex flex-col min-w-0 min-h-0 bg-white dark:bg-zinc-900" data-test="launch-workspaces">
    <label class="h-10 shrink-0 px-3.5 flex items-center gap-2 border-b border-gray-100 dark:border-zinc-800 cursor-text">
      <svg class="w-3.5 h-3.5 shrink-0 text-gray-400 dark:text-zinc-500" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2" aria-hidden="true"><path stroke-linecap="round" d="M21 21l-4.3-4.3M18 11a7 7 0 11-14 0 7 7 0 0114 0z" /></svg>
      <input v-model="query" type="text" placeholder="Search workspaces" aria-label="Search workspaces" autocomplete="off" spellcheck="false"
             data-test="launch-workspace-search" @keydown.enter.prevent="pickFirst"
             class="min-w-0 flex-1 bg-transparent text-[11px] font-semibold text-gray-900 dark:text-zinc-100 placeholder-gray-400 dark:placeholder-zinc-500 outline-none" />
    </label>
    <div ref="list" role="radiogroup" aria-label="Workspace" class="relative flex-1 min-h-0 overflow-y-auto overscroll-contain p-1.5 flex flex-col gap-px custom-scrollbar">
      <button v-for="it in shown" :key="it.id" type="button" role="radio" :aria-checked="it.id === chosen" :data-workspace="it.id"
              @click="pick(it.id)" :class="[ROW, it.id === chosen ? ROW_ON : ROW_OFF]">
        <ForkIcon v-if="it.fork" class="w-3.5 h-3.5 shrink-0 ml-3 opacity-80" />
        <svg v-else class="w-3.5 h-3.5 shrink-0 opacity-80" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="1.5" aria-hidden="true">
          <path stroke-linecap="round" stroke-linejoin="round" :d="WORKSPACE_ICON" />
        </svg>
        <span class="shrink-0 max-w-[60%] truncate">{{ it.label ?? it.name }}</span>
        <span v-if="it.note" class="ml-auto pl-2 min-w-0 truncate text-[10px]" :class="noteClass(it)" data-test="launch-workspace-note">{{ it.note }}</span>
        <svg v-if="it.id === chosen" class="w-3.5 h-3.5 shrink-0" :class="!it.note && 'ml-auto'" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2.5" aria-hidden="true"><path stroke-linecap="round" stroke-linejoin="round" d="M5 13l4 4L19 7" /></svg>
      </button>
      <p v-if="!shown.length" class="px-2 py-1.5 text-[11px] text-gray-400 dark:text-zinc-500">{{ items.length ? 'No match' : 'No workspaces yet.' }}</p>
    </div>
  </div>
</template>
