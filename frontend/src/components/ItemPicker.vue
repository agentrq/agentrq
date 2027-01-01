<!--
  Copyright 2027 Contextual, Inc. https://agentrq.com
  This notice may not be modified or removed.
  SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial
-->

<!-- The app's own dropdown, in place of a native <select>: each item may carry
     a person's avatar (`owner`) or the avatars of everyone it belongs to
     (`owners`), the chosen one is ticked, and a long list gets a search box.
     Arrows, Home/End, Enter, Escape and typing a letter work as in a select.
     While it is open a letter is the picker's, never a page shortcut's.
     `extra` adds choices of a second kind under a separator (a filter menu's
     Blocked / Not blocked), picked apart from the first: each kind keeps
     its own tick, the second's in `extraValue`, and picking it again
     clears it. The button names both.
     The menu floats over the page, kept inside the window (useAnchoredMenu):
     opening it never widens, scrolls or shifts what is under it. -->
<template>
  <div ref="root" class="relative" :class="block ? 'w-full' : 'inline-block min-w-0 max-w-[12rem]'" :data-shortcuts="open ? 'off' : null" @keydown="onKeydown">
    <button ref="trigger" type="button" :data-test="dataTest" :aria-label="ariaLabel" aria-haspopup="listbox" :aria-expanded="open"
            :disabled="disabled" @click="toggle"
            :class="tool ? toolClass : [FIELD, block ? 'h-9' : 'h-8', icon ? '@max-[48rem]:w-8 @max-[48rem]:justify-center' : '']">
      <!-- A tool's icon, given as the slot. -->
      <slot v-if="tool" />
      <template v-else>
      <span v-if="selected?.owner" class="shrink-0 flex"><OwnerAvatar :owner="selected.owner" /></span>
      <span v-else-if="selected?.owners?.length" class="shrink-0 flex -space-x-1"><OwnerAvatar v-for="o in selected.owners.slice(0, 3)" :key="o.userId ?? o.name" :owner="o" /></span>
      <svg v-else-if="icon" data-test="picker-icon" class="hidden @max-[48rem]:block w-4 h-4 shrink-0 text-gray-500 dark:text-zinc-400" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2"><path stroke-linecap="round" stroke-linejoin="round" :d="icon" /></svg>
      <span class="flex-1 min-w-0 truncate text-left" :class="[label ? '' : 'text-gray-400 dark:text-zinc-500', icon ? '@max-[48rem]:hidden' : '']" data-test="picker-label">{{ label || placeholder }}</span>
      <svg class="w-3 h-3 shrink-0 text-gray-400 dark:text-zinc-500 transition-transform" :class="[open ? 'rotate-180' : '', icon ? '@max-[48rem]:hidden' : '']" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2.5"><path stroke-linecap="round" stroke-linejoin="round" d="M19 9l-7 7-7-7" /></svg>
      </template>
    </button>

    <div v-if="open" ref="menu" :data-test="`${dataTest}-menu`"
         class="fixed top-0 left-0 z-[130] flex flex-col w-64 max-w-[calc(100vw-1rem)] bg-white dark:bg-zinc-900 border border-gray-200/80 dark:border-zinc-700/70 rounded-xl shadow-[0_12px_32px_-8px_rgba(0,0,0,0.18)] dark:shadow-[0_12px_32px_-8px_rgba(0,0,0,0.6)] p-1">
      <input v-if="searchable" ref="search" v-model="query" type="text" :data-test="`${dataTest}-search`" placeholder="Search" aria-label="Search" autocomplete="off"
             class="shrink-0 w-full mb-1 px-2 py-1.5 text-xs bg-gray-50 dark:bg-zinc-800/60 border border-gray-200 dark:border-zinc-700 rounded-md text-gray-900 dark:text-zinc-100 placeholder-gray-400 dark:placeholder-zinc-500 outline-none focus:border-gray-400 dark:focus:border-zinc-500" />
      <ul ref="list" role="listbox" :aria-label="ariaLabel" class="min-h-0 max-h-64 overflow-y-auto custom-scrollbar">
        <template v-for="(it, i) in rows" :key="`${it.extra ? 'x' : 'm'}${it.value}`">
          <!-- A listbox holds only options: the line is drawn, not announced. -->
          <li v-if="it.extra && i === shown.length" role="none" aria-hidden="true" class="my-1 h-px bg-gray-100 dark:bg-zinc-800" data-test="picker-separator"></li>
          <li role="option" :aria-selected="checked(it)" :data-index="i"
              :data-test="`${dataTest}-option`" :data-value="it.value" :data-active="i === active"
              @click="pick(it)" @mousemove="active = i"
              :class="i === active ? 'bg-gray-100 dark:bg-zinc-800' : ''"
              class="flex items-center gap-2 px-2 py-1.5 rounded-md text-xs text-gray-800 dark:text-zinc-100 cursor-pointer select-none">
            <span class="w-3.5 shrink-0 text-gray-900 dark:text-white">
              <svg v-if="checked(it)" data-test="picker-check" class="w-3.5 h-3.5" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2.5"><path stroke-linecap="round" stroke-linejoin="round" d="M5 13l4 4L19 7" /></svg>
            </span>
            <!-- One slot for a face, kept by the rows without one, so every
                 name starts in the same place; the face is decoration, its
                 name is the row's. -->
            <span v-if="avatars" class="w-4 h-4 shrink-0 flex" aria-hidden="true" data-test="picker-avatar"><OwnerAvatar v-if="it.owner" :owner="it.owner" /></span>
            <span class="truncate" :class="[checked(it) ? 'font-semibold' : 'font-medium', it.detail ? 'shrink-0 max-w-[55%]' : 'flex-1 min-w-0']" @mouseenter="titleIfCut($event, it.label)" data-test="picker-option-label">{{ it.label }}</span>
            <span v-if="it.detail" class="flex-1 min-w-0 truncate text-right text-[11px] text-gray-400 dark:text-zinc-500" @mouseenter="titleIfCut($event, it.detail)" data-test="picker-option-detail">{{ it.detail }}</span>
            <span v-if="it.owners?.length" class="shrink-0 flex -space-x-1">
              <OwnerAvatar v-for="o in it.owners.slice(0, 3)" :key="o.userId ?? o.name" :owner="o" />
              <span v-if="it.owners.length > 3" class="text-[9px] text-gray-400 dark:text-zinc-500 pl-1.5">+{{ it.owners.length - 3 }}</span>
            </span>
          </li>
        </template>
        <li v-if="rows.length === 0" data-test="picker-empty" class="px-2 py-1.5 text-xs text-gray-400 dark:text-zinc-500">No match</li>
      </ul>
    </div>
  </div>
</template>

<script setup>
import { computed, nextTick, onBeforeUnmount, ref, watch } from 'vue';
import OwnerAvatar from './OwnerAvatar.vue';
import { SEARCH_THRESHOLD, filterPickerItems, isTypeaheadKey, stepIndex, typeaheadIndex } from '../composables/usePicker';
import { keepInList, titleIfCut, useAnchoredMenu } from '../composables/useAnchoredMenu';

const props = defineProps({
  modelValue: { type: String, default: '' },
  // [{ value, label, detail?, owner?, owners? }]
  items: { type: Array, default: () => [] },
  ariaLabel: { type: String, default: '' },
  placeholder: { type: String, default: 'Choose…' },
  dataTest: { type: String, default: 'picker' },
  // As wide as its container: in a form, rather than a toolbar. In a
  // toolbar it is 38px, as tall as the status tabs beside it.
  block: { type: Boolean, default: false },
  // An icon's path: in a container under 48rem the trigger folds to it, or
  // to the choice's avatars, with no label, as short as the phone's buttons.
  icon: { type: String, default: '' },
  // The menu's edge: 'right' for a picker near the right of the screen.
  align: { type: String, default: 'left' },
  disabled: { type: Boolean, default: false },
  // One of a composer's tools: only the icon in the slot, marked while `chosen`.
  tool: { type: Boolean, default: false },
  chosen: { type: Boolean, default: false },
  // Choices of a second kind, [{ value, label }], under a separator.
  extra: { type: Array, default: () => [] },
  // The chosen one of `extra`; '' for none.
  extraValue: { type: String, default: '' },
});
const emit = defineEmits(['update:modelValue', 'update:extraValue']);

const FIELD = 'w-full flex items-center gap-1.5 min-w-0 px-2 bg-white dark:bg-zinc-900 border border-gray-200 dark:border-zinc-800 rounded-lg text-xs text-gray-700 dark:text-zinc-200 hover:border-gray-300 dark:hover:border-zinc-700 focus:outline-none focus-visible:ring-2 focus-visible:ring-gray-900/20 dark:focus-visible:ring-white/20 transition-colors disabled:opacity-50';
const toolClass = computed(() => ['flex items-center justify-center w-7 h-7 rounded-md transition-all', props.chosen
  ? 'bg-gray-900 text-white dark:bg-gray-100 dark:text-black border-transparent shadow-sm'
  : 'bg-gray-100 dark:bg-zinc-800 text-gray-500 dark:text-zinc-400 hover:text-gray-900 dark:hover:text-zinc-50 hover:bg-gray-200 dark:hover:bg-zinc-700']);

const root = ref(null);
const trigger = ref(null);
const search = ref(null);
const list = ref(null);
const menu = ref(null);
const open = ref(false);
const query = ref('');
const active = ref(-1);

const selected = computed(() => props.items.find((it) => it.value === props.modelValue) || null);
const { place } = useAnchoredMenu({
  open, trigger, menu, away: () => close(false), align: () => props.align,
  // A tool's opens above and inside its composer, as the menus beside it do.
  side: props.tool ? 'above' : 'below', inBox: props.tool,
});
const searchable = computed(() => props.items.length > SEARCH_THRESHOLD);
const avatars = computed(() => props.items.some((it) => it.owner));
const shown = computed(() => filterPickerItems(props.items, query.value));
const extraSelected = computed(() => props.extra.find((it) => it.value === props.extraValue) || null);
// Every row the keys move through: the first kind's, then the second's.
const rows = computed(() => [...shown.value, ...filterPickerItems(props.extra, query.value).map((it) => ({ ...it, extra: true }))]);
const checked = (it) => (it.extra ? it.value === props.extraValue : it.value === props.modelValue);
// "High · Blocked"; the second kind alone when the first is its "any".
const label = computed(() => {
  if (!extraSelected.value) return selected.value?.label || '';
  return selected.value?.value ? `${selected.value.label} · ${extraSelected.value.label}` : extraSelected.value.label;
});

// Typing a letter in a list with no search box: the letters typed within a
// moment, as a select reads them.
let typed = '';
let typedAt = 0;

function onOutside(e) {
  if (!root.value?.contains(e.target)) close(false);
}

async function show() {
  if (open.value || props.disabled) return;
  query.value = '';
  open.value = true;
  active.value = Math.max(0, shown.value.findIndex((it) => it.value === props.modelValue));
  document.addEventListener('mousedown', onOutside);
  await nextTick();
  if (searchable.value) search.value?.focus({ preventScroll: true });
  reveal();
}

function close(refocus = true) {
  if (!open.value) return;
  open.value = false;
  document.removeEventListener('mousedown', onOutside);
  if (refocus) trigger.value?.focus();
}

const toggle = () => (open.value ? close() : show());

function pick(it) {
  if (it.extra) emit('update:extraValue', it.value === props.extraValue ? '' : it.value);
  else emit('update:modelValue', it.value);
  close();
}

// The active row kept in sight as the arrows move it.
function reveal() {
  keepInList(list.value, list.value?.querySelector(`[data-index="${active.value}"]`));
}

function move(i) {
  active.value = i;
  nextTick(reveal);
}

function onKeydown(e) {
  if (!open.value) {
    if (['ArrowDown', 'ArrowUp', 'Enter', ' '].includes(e.key) && e.target === trigger.value) {
      e.preventDefault();
      show();
    }
    return;
  }
  const n = rows.value.length;
  switch (e.key) {
    case 'Escape':
      // One Escape closes the menu, never the dialog around it.
      e.preventDefault();
      e.stopPropagation();
      close();
      return;
    case 'ArrowDown':
    case 'ArrowUp':
      e.preventDefault();
      move(stepIndex(active.value, e.key === 'ArrowDown' ? 1 : -1, n));
      return;
    case 'Home':
    case 'End':
      if (e.target === search.value) return;
      e.preventDefault();
      move(e.key === 'Home' ? 0 : n - 1);
      return;
    case 'Enter':
      e.preventDefault();
      if (rows.value[active.value]) pick(rows.value[active.value]);
      return;
    case 'Tab':
      close(false);
      return;
    default:
      if (e.target === search.value || !isTypeaheadKey(e)) return;
      typed = Date.now() - typedAt > 600 ? e.key : typed + e.key;
      typedAt = Date.now();
      {
        // A word typed out stays on its item; one letter again moves on.
        const from = typed.length > 1 ? active.value - 1 : active.value;
        const i = typeaheadIndex(rows.value, typed, from);
        if (i >= 0) move(i);
      }
  }
}

// The search narrows the list: the first match is the one Enter picks.
watch(query, () => { active.value = rows.value.length ? 0 : -1; });
// A shorter list changes the menu's height, and one opened upward moves with it.
watch(rows, () => {
  if (open.value) place();
}, { flush: 'post' });

onBeforeUnmount(() => document.removeEventListener('mousedown', onOutside));
</script>
