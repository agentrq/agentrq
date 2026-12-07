<!--
  Copyright 2026 Contextual, Inc. https://agentrq.com
  This notice may not be modified or removed.
  SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial
-->

<!-- Where a session starts, a workspace or a machine, picked the way Git
     Sync's repository is: one field with the sidebar's icon for the kind
     inside its left edge, a list below it that typing narrows, the same icon on
     every row. The list keeps the order it is given, a workspace's forks
     under it. Only a listed one can be picked; what was typed and not picked
     gives way to the chosen one when the field is left. -->
<template>
  <div ref="root" class="relative" @focusout="onFocusOut">
    <svg class="absolute left-3 top-1/2 -translate-y-1/2 w-4 h-4 text-gray-500 dark:text-zinc-400 pointer-events-none"
         fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="1.5" aria-hidden="true">
      <path stroke-linecap="round" stroke-linejoin="round" :d="icon" />
    </svg>
    <input :id="id" ref="input" :value="text" :data-test="dataTest" :class="[fieldClass(false, { size }), 'pl-9']"
           role="combobox" aria-autocomplete="list" :aria-expanded="open" :aria-controls="listId"
           :aria-labelledby="labelledBy || undefined"
           :aria-activedescendant="active >= 0 ? optionId(shown[active]) : undefined"
           :placeholder="placeholder" autocomplete="off" spellcheck="false"
           @input="onInput" @focus="onFocus" @click="open = true" @keydown="onKeydown" />

    <div v-if="open" :data-test="`${dataTest}-menu`"
         class="absolute top-full left-0 right-0 mt-1 z-[130] bg-white dark:bg-zinc-900 border border-gray-200/80 dark:border-zinc-700/70 rounded-xl shadow-[0_12px_32px_-8px_rgba(0,0,0,0.18)] dark:shadow-[0_12px_32px_-8px_rgba(0,0,0,0.6)] p-1">
      <ul :id="listId" role="listbox" :aria-label="listLabel" class="max-h-64 overflow-y-auto custom-scrollbar">
        <li v-for="(it, i) in shown" :id="optionId(it)" :key="it.id" role="option" :aria-selected="it.id === modelValue"
            :data-test="`${dataTest}-option`" :data-value="it.id" :data-active="i === active"
            :class="i === active ? 'bg-gray-100 dark:bg-zinc-800' : ''"
            class="flex items-center gap-2 px-2 py-1.5 rounded-md text-xs text-gray-800 dark:text-zinc-100 cursor-pointer select-none min-w-0"
            @mousedown.prevent="pick(it)" @mousemove="active = i">
          <!-- A fork sits under its parent, indented with the fork mark, as
               in the sidebar. -->
          <ForkIcon v-if="it.fork" data-test="launch-target-fork" class="w-3.5 h-3.5 shrink-0 ml-4 text-gray-600 dark:text-zinc-300" />
          <svg v-else class="w-3.5 h-3.5 shrink-0 text-gray-600 dark:text-zinc-300" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="1.5" aria-hidden="true">
            <path stroke-linecap="round" stroke-linejoin="round" :d="icon" />
          </svg>
          <span class="min-w-0 truncate" :class="it.id === modelValue ? 'font-semibold' : 'font-medium'">{{ it.label ?? it.name }}</span>
          <!-- A ready workspace's folder, or why it cannot take an agent:
               green when it already runs one elsewhere, amber when there is
               something to fix. -->
          <span v-if="it.note" :data-test="`${dataTest}-note`" class="ml-auto pl-2 min-w-0 truncate text-[10px]"
                :class="noteClass(it)">{{ it.note }}</span>
        </li>
      </ul>
      <p v-if="!shown.length" :data-test="`${dataTest}-empty`" class="px-2 py-1.5 text-[11px] text-gray-500 dark:text-zinc-400">{{ emptyText }}</p>
      <p v-else-if="more" :data-test="`${dataTest}-more`" class="px-2 pt-1.5 pb-1 text-[11px] text-gray-400 dark:text-zinc-500">
        {{ more }} more. Keep typing to narrow the list.
      </p>
    </div>
  </div>
</template>

<script setup>
import { computed, ref, useId, watch } from 'vue';

import ForkIcon from './ForkIcon.vue';
import { fieldClass } from '../utils/formStyles';
import { stepIndex } from '../composables/usePicker';

const props = defineProps({
  // The chosen one's id; '' for none.
  modelValue: { type: String, default: '' },
  // [{ id, name, label?, fork?, note?, ready?, tone? }], in the order listed:
  // a row says `label` (a fork's short name), the field and the search use
  // `name`; `note` is said beside it, as a folder when `ready`, else in its
  // `tone` ('good' or 'warn'); a `fork` is indented under its parent.
  items: { type: Array, default: () => [] },
  // The sidebar's icon for what is picked: an outline path.
  icon: { type: String, required: true },
  // The prefix of every option's id, and so of each one's own: `${idPrefix}-${id}`.
  idPrefix: { type: String, required: true },
  listLabel: { type: String, default: '' },
  labelledBy: { type: String, default: '' },
  placeholder: { type: String, default: '' },
  emptyText: { type: String, default: 'Nothing matches.' },
  // `form` beside a form's fields, `compact` in a small popover.
  size: { type: String, default: 'form' },
  id: { type: String, default: '' },
  dataTest: { type: String, default: 'launch-target' },
});
const emit = defineEmits(['update:modelValue']);

// A long list shows this many at a time, the closest first.
const SHOWN = 50;

const root = ref(null);
const input = ref(null);
const open = ref(false);
const active = ref(-1);
// What was typed; null when the field shows the chosen one's name.
const query = ref(null);
const listId = `${useId()}-list`;

const chosen = computed(() => props.items.find((it) => it.id === props.modelValue) ?? null);
const text = computed(() => (query.value ?? chosen.value?.name ?? ''));

// Those holding what was typed, ignoring case, in the order given.
const matches = computed(() => {
  const q = (query.value ?? '').trim().toLowerCase();
  return props.items.filter((it) => it.name.toLowerCase().includes(q));
});
const shown = computed(() => matches.value.slice(0, SHOWN));
const more = computed(() => matches.value.length - shown.value.length);

watch(shown, () => { active.value = -1; });

const optionId = (it) => `${props.idPrefix}-${it.id}`;

function noteClass(it) {
  if (it.ready) return 'font-mono text-gray-400 dark:text-zinc-500';
  return it.tone === 'good'
    ? 'font-bold uppercase tracking-wider text-emerald-600 dark:text-emerald-400'
    : 'font-bold uppercase tracking-wider text-amber-600 dark:text-amber-400';
}

// Focusing selects the name, so typing replaces it and searches.
function onFocus() {
  open.value = true;
  input.value.select();
}

function onInput(e) {
  query.value = e.target.value;
  open.value = true;
}

function close() {
  open.value = false;
  query.value = null;
}

function pick(it) {
  emit('update:modelValue', it.id);
  close();
}

function onKeydown(e) {
  if (e.key === 'ArrowDown' || e.key === 'ArrowUp') {
    e.preventDefault();
    open.value = true;
    active.value = stepIndex(active.value, e.key === 'ArrowDown' ? 1 : -1, shown.value.length);
  } else if (e.key === 'Enter' && open.value && active.value >= 0) {
    e.preventDefault();
    pick(shown.value[active.value]);
  } else if (e.key === 'Escape' && open.value) {
    e.preventDefault();
    e.stopPropagation();
    close();
  }
}

// Focus leaving the field and its list closes the list. A field taken away
// with its dialog still sends one, after it is gone: nothing is left to close.
function onFocusOut(e) {
  if (root.value && !root.value.contains(e.relatedTarget)) close();
}
</script>
