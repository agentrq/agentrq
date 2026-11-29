<!--
  Copyright 2026 Contextual, Inc. https://agentrq.com
  This notice may not be modified or removed.
  SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial
-->

<script setup>
/**
 * The vertical tab list beside every settings page: Workspace, Team and
 * Account Settings, Admin Config and a machine's page. A tab is
 * `{ id, label, icon?, badge?, dirty?, group?, divider?, danger? }`: `icon` is an
 * SVG path, or a whole `<svg>`; `group` names a heading drawn when it changes;
 * `divider` draws a rule above the tab; `danger` draws it red.
 *
 * The arrow keys, Home and End move between the tabs and pick one, as a
 * tablist does. Each tab's id is `${idPrefix}-${id}`, for the panel's
 * `aria-labelledby`.
 */
const active = defineModel({ type: String, default: '' })
const props = defineProps({
  tabs: { type: Array, required: true },
  label: { type: String, default: 'Settings sections' },
  idPrefix: { type: String, default: 'settings-tab' },
})

const TAB =
  'flex items-center gap-3 px-4 py-2.5 rounded-sm text-[10px] font-bold uppercase tracking-widest transition-all text-left ' +
  'outline-none focus-visible:ring-2 focus-visible:ring-gray-900/20 dark:focus-visible:ring-white/25'

function tabClass(t) {
  const on = active.value === t.id
  if (t.danger) {
    return on ? 'bg-red-600 text-white shadow-lg shadow-red-500/20' : 'text-red-500 hover:bg-red-50 dark:hover:bg-red-500/10'
  }
  return on
    ? 'bg-gray-900 text-white dark:bg-white dark:text-zinc-900 shadow-lg shadow-black/5'
    : 'text-gray-500 dark:text-zinc-400 hover:bg-gray-100 dark:hover:bg-zinc-800'
}

// The one tab reached with Tab: the picked one, or the first when none is.
function focusable(t, i) {
  return props.tabs.some((x) => x.id === active.value) ? active.value === t.id : i === 0
}

function onKey(e) {
  const buttons = [...e.currentTarget.querySelectorAll('[role=tab]')]
  const n = buttons.length
  const at = buttons.indexOf(e.target)
  const next = { ArrowDown: at + 1, ArrowUp: at - 1 + n, Home: 0, End: n - 1 }[e.key]
  if (next === undefined || at < 0) return
  e.preventDefault()
  const i = next % n
  active.value = props.tabs[i].id
  buttons[i].focus()
}
</script>

<template>
  <nav role="tablist" aria-orientation="vertical" :aria-label="label" class="flex flex-col gap-1 sticky top-0" @keydown="onKey">
    <template v-for="(t, i) in tabs" :key="t.id">
      <div v-if="t.divider" aria-hidden="true" class="my-4 border-t border-gray-100 dark:border-zinc-800"></div>
      <p v-if="t.group && t.group !== tabs[i - 1]?.group" data-test="settings-group-name"
         class="px-4 pb-1 text-[9px] font-black uppercase tracking-widest text-gray-400 dark:text-zinc-500" :class="i ? 'pt-4' : ''">{{ t.group }}</p>
      <button type="button" role="tab" :id="`${idPrefix}-${t.id}`" :data-test="`${idPrefix}-${t.id}`"
              :aria-selected="active === t.id" :tabindex="focusable(t, i) ? 0 : -1"
              :class="[TAB, tabClass(t)]" @click="active = t.id">
        <span v-if="t.icon" class="w-4 h-4 flex items-center justify-center shrink-0" aria-hidden="true">
          <span v-if="t.icon.startsWith('<')" v-html="t.icon" class="w-full h-full flex items-center justify-center [&>svg]:w-full [&>svg]:h-full"></span>
          <svg v-else class="w-full h-full" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2">
            <path stroke-linecap="round" stroke-linejoin="round" :d="t.icon" />
          </svg>
        </span>
        <span class="flex-1 min-w-0 truncate">{{ t.label }}</span>
        <span v-if="t.badge" class="opacity-60">{{ t.badge }}</span>
        <span v-if="t.dirty" data-test="settings-dirty" class="w-1.5 h-1.5 rounded-full bg-amber-500 shrink-0"><span class="sr-only">(unsaved)</span></span>
      </button>
    </template>
  </nav>
</template>
