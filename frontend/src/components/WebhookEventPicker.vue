<!--
  Copyright 2026 Contextual, Inc. https://agentrq.com
  This notice may not be modified or removed.
  SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial
-->

<!-- The events a webhook is sent: every event, whole namespaces, or events
     one by one. A namespace ticked whole is sent the ones added to it later,
     so its events are shown ticked and locked rather than listed. -->
<template>
  <fieldset data-test="webhook-events" :aria-describedby="error ? `${id}-error` : undefined" class="min-w-0">
    <legend :class="LABEL" class="mb-1.5">Events</legend>

    <label data-test="webhook-events-all" :class="[ROW, 'border', selected.includes(ALL_EVENTS) ? ON : OFF]">
      <input type="checkbox" :checked="selected.includes(ALL_EVENTS)" :disabled="disabled" :class="BOX" @change="emit('update:modelValue', toggleAll(selected))" />
      <span class="min-w-0">
        <span class="block text-xs font-bold text-gray-900 dark:text-zinc-100">All events</span>
        <span class="block text-[11px] text-gray-500 dark:text-zinc-400">Every event this workspace sends, including ones added later.</span>
      </span>
    </label>

    <div class="mt-2 rounded-sm border border-gray-200 dark:border-zinc-700 divide-y divide-gray-100 dark:divide-zinc-800"
         :class="{ 'opacity-60': selected.includes(ALL_EVENTS) }">
      <div v-for="group in groups" :key="group.namespace" :data-test="`webhook-ns-${group.namespace}`">
        <div class="flex items-center gap-3 px-3 py-2">
          <input type="checkbox" :data-test="`webhook-ns-${group.namespace}-all`" :aria-label="`All ${label(group.namespace)} events`"
                 :checked="countCovered(selected, group) === group.events.length"
                 :indeterminate="partial(group)"
                 :disabled="disabled || selected.includes(ALL_EVENTS)" :class="BOX"
                 @change="emit('update:modelValue', toggleNamespace(selected, group.namespace))" />
          <button type="button" :data-test="`webhook-ns-${group.namespace}-toggle`" :aria-expanded="isOpen(group.namespace)"
                  class="flex-1 min-w-0 flex items-center gap-2 text-left outline-none focus-visible:underline" @click="flip(group.namespace)">
            <span class="text-xs font-bold text-gray-900 dark:text-zinc-100">{{ label(group.namespace) }}</span>
            <span class="hidden sm:inline font-mono text-[11px] text-gray-400 dark:text-zinc-500">{{ namespaceAll(group.namespace) }}</span>
            <span class="ml-auto shrink-0 text-[11px] font-semibold tabular-nums" data-test="webhook-ns-count"
                  :class="countCovered(selected, group) ? 'text-gray-700 dark:text-zinc-200' : 'text-gray-400 dark:text-zinc-500'">
              {{ countCovered(selected, group) }} of {{ group.events.length }}
            </span>
            <svg class="w-4 h-4 shrink-0 text-gray-400 dark:text-zinc-500 transition-transform" :class="{ 'rotate-180': isOpen(group.namespace) }"
                 fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2" aria-hidden="true"><path stroke-linecap="round" stroke-linejoin="round" d="M19 9l-7 7-7-7" /></svg>
          </button>
        </div>
        <ul v-if="isOpen(group.namespace)" class="pb-2">
          <li v-for="e in group.events" :key="e.type">
            <label :data-test="`webhook-event-${e.type}`" class="flex items-start gap-3 pl-10 pr-3 py-1.5 cursor-pointer hover:bg-gray-50 dark:hover:bg-zinc-800/50">
              <input type="checkbox" :checked="covers(selected, e.type)" :disabled="disabled || locked(e.type)" :class="[BOX, 'mt-0.5']"
                     @change="emit('update:modelValue', toggleEvent(selected, e.type))" />
              <span class="min-w-0">
                <span class="block font-mono text-[11px] font-semibold text-gray-800 dark:text-zinc-200 break-all">{{ e.type }}</span>
                <span class="block text-[11px] text-gray-500 dark:text-zinc-400">{{ e.description }}</span>
              </span>
            </label>
          </li>
        </ul>
      </div>
    </div>
    <FieldError v-if="error" :id="`${id}-error`" :message="error" />
  </fieldset>
</template>

<script setup>
import { computed, ref } from 'vue'
import FieldError from './FieldError.vue'
import { LABEL } from '../utils/formStyles'
import {
  ALL_EVENTS, countCovered, covers, groupEventTypes, namespaceAll, toggleAll, toggleEvent, toggleNamespace,
} from '../utils/webhooks'

const props = defineProps({
  modelValue: { type: Array, required: true },
  eventTypes: { type: Array, required: true },
  error: { type: String, default: '' },
  disabled: Boolean,
  id: { type: String, default: 'webhookEvents' },
})
const emit = defineEmits(['update:modelValue'])

const ROW = 'flex items-start gap-3 px-3 py-2.5 rounded-sm cursor-pointer transition-colors'
const ON = 'border-gray-900 dark:border-white bg-gray-50 dark:bg-zinc-800'
const OFF = 'border-gray-200 dark:border-zinc-700 hover:border-gray-300 dark:hover:border-zinc-600'
const BOX = 'w-4 h-4 shrink-0 accent-gray-900 dark:accent-white'

const NAMES = { task: 'Tasks', message: 'Messages', workspace: 'Workspace', pano: 'Pano', skill: 'Skills', preset: 'Presets', session: 'Sessions' }
const label = (ns) => NAMES[ns] || ns

const selected = computed(() => props.modelValue)
const groups = computed(() => groupEventTypes(props.eventTypes))

// Taken whole, by its namespace or as every event: unticked there, not here.
const locked = (type) => covers(selected.value, type) && !selected.value.includes(type)
const partial = (group) => {
  const n = countCovered(selected.value, group)
  return n > 0 && n < group.events.length
}

// A namespace with events picked one by one starts open, so they show.
const open = ref(new Set(groupEventTypes(props.eventTypes)
  .filter((g) => g.events.some((e) => props.modelValue.includes(e.type)))
  .map((g) => g.namespace)))
const isOpen = (ns) => open.value.has(ns)
function flip(ns) {
  const next = new Set(open.value)
  if (!next.delete(ns)) next.add(ns)
  open.value = next
}
</script>
