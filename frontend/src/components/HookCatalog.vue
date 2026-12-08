<!--
  Copyright 2026 Contextual, Inc. https://agentrq.com
  This notice may not be modified or removed.
  SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial
-->

<script setup>
/**
 * The hooks to pick from, by group and category, with a search. Each card
 * says what the hook needs and the events it writes. Picking one not yet on
 * the server installs it first; one the catalog installed at an older
 * version offers its upgrade.
 */
import { computed, ref } from 'vue'
import { HELP, fieldClass } from '../utils/formStyles'
import { groupsOf, matches, sections } from '../utils/hookCatalog'
import HookIcon from './HookIcon.vue'

const props = defineProps({
  entries: { type: Array, default: () => [] },
  // The entry whose install or upgrade is running, by key.
  busy: { type: String, default: '' },
})
const emit = defineEmits(['pick', 'upgrade'])

const search = ref('')
const group = ref('')

const groups = computed(() => groupsOf(props.entries))
const shown = computed(() => props.entries.filter((e) => (!group.value || e.group === group.value) && matches(e, search.value)))
const grouped = computed(() => sections(shown.value))

const needs = (e) => e.inputs.filter((i) => i.required).map((i) => i.label || i.name)
const EVENTS_SHOWN = 3

const CHIP = 'px-2.5 h-7 rounded-full text-[11px] font-bold border transition-colors'
const chipClass = (on) => (on
  ? 'bg-gray-900 text-white border-gray-900 dark:bg-white dark:text-black dark:border-white'
  : 'bg-white dark:bg-zinc-900 text-gray-600 dark:text-zinc-300 border-gray-200 dark:border-zinc-700 hover:border-gray-300 dark:hover:border-zinc-600')
</script>

<template>
  <div class="space-y-4" data-test="hook-catalog">
    <div class="flex flex-col sm:flex-row sm:items-center gap-3">
      <div class="relative sm:w-72">
        <svg class="absolute left-3 top-1/2 -translate-y-1/2 w-4 h-4 text-gray-400 dark:text-zinc-500 pointer-events-none" viewBox="0 0 20 20" fill="currentColor" aria-hidden="true"><path fill-rule="evenodd" d="M9 3.5a5.5 5.5 0 1 0 0 11 5.5 5.5 0 0 0 0-11ZM2 9a7 7 0 1 1 12.452 4.391l3.328 3.329a.75.75 0 1 1-1.06 1.06l-3.329-3.328A7 7 0 0 1 2 9Z" clip-rule="evenodd" /></svg>
        <input v-model="search" type="search" data-test="catalog-search" aria-label="Search hooks" placeholder="Search hooks or events"
          autocomplete="off" :class="fieldClass()" class="pl-9" />
      </div>
      <div v-if="groups.length > 1" class="flex flex-wrap gap-1.5" role="group" aria-label="Group">
        <button type="button" data-test="catalog-group" :aria-pressed="!group" :class="[CHIP, chipClass(!group)]" @click="group = ''">All</button>
        <button v-for="g in groups" :key="g" type="button" data-test="catalog-group" :aria-pressed="group === g"
          :class="[CHIP, chipClass(group === g)]" @click="group = group === g ? '' : g">{{ g }}</button>
      </div>
    </div>

    <p v-if="!entries.length" data-test="catalog-empty" :class="HELP">
      No hook is available yet. Your server's operator adds the built-in ones.
    </p>
    <p v-else-if="!shown.length" data-test="catalog-none" :class="HELP">
      No hook matches. Try another word, or <button type="button" class="underline" @click="search = ''; group = ''">show them all</button>.
    </p>

    <section v-for="s in grouped" :key="s.title" :aria-label="s.title" class="space-y-2">
      <h3 class="text-[11px] font-bold uppercase tracking-widest text-gray-500 dark:text-zinc-400">{{ s.title }}</h3>
      <ul class="grid gap-2 sm:grid-cols-2 xl:grid-cols-3">
        <li v-for="e in s.items" :key="e.key" data-test="catalog-entry" :data-name="e.name"
          class="flex flex-col gap-3 p-3 rounded-lg border border-gray-200 dark:border-zinc-700 bg-white dark:bg-zinc-900 hover:border-gray-300 dark:hover:border-zinc-600">
          <div class="flex items-start gap-3 min-w-0">
            <HookIcon :name="e.name" :icon="e.icon" />
            <div class="min-w-0 flex-1">
              <p class="flex flex-wrap items-baseline gap-x-2 text-sm font-bold font-mono text-gray-900 dark:text-zinc-50">
                {{ e.name }}
                <span class="font-sans text-[10px] font-semibold text-gray-400 dark:text-zinc-500">{{ e.version }}</span>
                <span v-if="e.hook" data-test="catalog-installed" class="font-sans text-[9px] font-black uppercase tracking-widest text-emerald-600 dark:text-emerald-400">{{ e.hook.builtIn ? 'built in' : 'installed' }}</span>
              </p>
              <p v-if="e.description" class="text-xs text-gray-500 dark:text-zinc-400 mt-0.5 line-clamp-2">{{ e.description }}</p>
            </div>
          </div>
          <dl class="space-y-1 text-[11px] text-gray-600 dark:text-zinc-300">
            <div v-if="needs(e).length" class="flex gap-1.5" data-test="catalog-needs">
              <dt class="shrink-0 text-gray-400 dark:text-zinc-500">Checks with</dt>
              <dd class="min-w-0 truncate">{{ needs(e).join(', ') }}</dd>
            </div>
            <div v-if="e.events.length" class="flex gap-1.5" data-test="catalog-events">
              <dt class="shrink-0 text-gray-400 dark:text-zinc-500">Events</dt>
              <dd class="min-w-0 flex flex-wrap gap-1">
                <span v-for="ev in e.events.slice(0, EVENTS_SHOWN)" :key="ev.name" :title="ev.description"
                  class="px-1.5 rounded bg-gray-100 dark:bg-zinc-800 font-mono">{{ ev.name }}</span>
                <span v-if="e.events.length > EVENTS_SHOWN" :title="e.events.slice(EVENTS_SHOWN).map((ev) => ev.name).join(', ')">+{{ e.events.length - EVENTS_SHOWN }}</span>
              </dd>
            </div>
          </dl>
          <div class="mt-auto flex flex-wrap items-center gap-2">
            <button type="button" data-test="catalog-pick" :disabled="!!busy"
              class="inline-flex items-center gap-1.5 px-3 h-8 rounded-lg bg-black dark:bg-white text-white dark:text-black text-[11px] font-black uppercase tracking-widest hover:bg-gray-800 dark:hover:bg-zinc-200 disabled:opacity-50"
              @click="emit('pick', e)">
              {{ busy === e.key && !e.hook ? 'Installing…' : e.hook ? 'Use' : 'Add' }}
            </button>
            <button v-if="e.upgrade" type="button" data-test="catalog-upgrade" :disabled="!!busy"
              class="px-3 h-8 rounded-lg border border-gray-300 dark:border-zinc-700 text-[11px] font-black uppercase tracking-widest text-gray-700 dark:text-zinc-200 hover:bg-gray-50 dark:hover:bg-zinc-800 disabled:opacity-50"
              @click="emit('upgrade', e)">
              {{ busy === e.key ? 'Upgrading…' : `Upgrade to ${e.upgrade}` }}
            </button>
            <a v-if="e.entry?.docsUrl" :href="e.entry.docsUrl" target="_blank" rel="noopener noreferrer" data-test="catalog-docs"
              class="ml-auto text-[11px] text-gray-500 dark:text-zinc-400 underline underline-offset-2 hover:text-gray-800 dark:hover:text-zinc-200">Source</a>
          </div>
        </li>
      </ul>
    </section>
  </div>
</template>
