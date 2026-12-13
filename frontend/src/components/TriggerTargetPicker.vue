<!--
  Copyright 2026 Contextual, Inc. https://agentrq.com
  This notice may not be modified or removed.
  SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial
-->

<!-- Where an event's trigger creates its work, as one choice: a workspace,
     which gets a task, or an add-on's target (src/addons.js
     `triggerTargets`), which gets the add-on's own work. The value is
     `w:<id>` or `t:<kind>:<id>` (utils/triggerTargets.js). Workspaces come
     first, then each kind's groups. An archived target is offered only when
     it is the one already chosen. Arrows, Home/End, Enter, Escape and typing a letter work as
     in a select; past a few choices the menu has a search box. -->
<template>
  <div ref="root" class="relative w-full" @keydown="onKeydown">
    <button :id="id" ref="trigger" type="button" role="combobox" data-test="trigger-target" aria-haspopup="listbox" :aria-expanded="open ? 'true' : 'false'"
            :aria-controls="open ? listId : null" :aria-activedescendant="open && !searchable && shown[active] ? optionId(active) : null"
            :aria-describedby="describedBy || null" :aria-invalid="invalid ? 'true' : null"
            :class="fieldClass(invalid)" class="flex items-center gap-2 text-left" @click="toggle">
      <component :is="selected.Icon" v-if="selected?.Icon" :icon="selected.icon" :color="selected.color" size="md" />
      <svg v-else-if="selected" class="w-4 h-4 shrink-0 text-gray-500 dark:text-zinc-400" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="1.75" aria-hidden="true"><path stroke-linecap="round" stroke-linejoin="round" :d="WORKSPACE_GLYPH" /></svg>
      <span class="flex-1 min-w-0 truncate" :class="selected ? '' : 'text-gray-400 dark:text-zinc-600'" data-test="trigger-target-label">{{ selected?.label || placeholder }}</span>
      <span v-if="selected?.group" class="shrink-0 max-w-[45%] truncate text-xs text-gray-500 dark:text-zinc-400">{{ selected.group }}</span>
      <svg class="w-3 h-3 shrink-0 text-gray-400 dark:text-zinc-500 transition-transform" :class="open ? 'rotate-180' : ''" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2.5" aria-hidden="true"><path stroke-linecap="round" stroke-linejoin="round" d="M19 9l-7 7-7-7" /></svg>
    </button>

    <div v-if="open" ref="menu" data-test="trigger-target-menu"
         class="fixed top-0 left-0 z-[130] flex flex-col w-64 max-w-[calc(100vw-1rem)] bg-white dark:bg-zinc-900 border border-gray-200/80 dark:border-zinc-700/70 rounded-xl shadow-[0_12px_32px_-8px_rgba(0,0,0,0.18)] dark:shadow-[0_12px_32px_-8px_rgba(0,0,0,0.6)] p-1">
      <input v-if="searchable" ref="search" v-model="query" type="text" data-test="trigger-target-search" :placeholder="`Search ${WHAT}`"
             :aria-label="`Search ${WHAT}`" autocomplete="off" role="combobox" aria-autocomplete="list" aria-expanded="true"
             :aria-controls="listId" :aria-activedescendant="shown[active] ? optionId(active) : null"
             class="w-full mb-1 px-2 py-1.5 text-xs bg-gray-50 dark:bg-zinc-800/60 border border-gray-200 dark:border-zinc-700 rounded-md text-gray-900 dark:text-zinc-100 placeholder-gray-400 dark:placeholder-zinc-500 outline-none focus:border-gray-400 dark:focus:border-zinc-500" />
      <div ref="list" :id="listId" role="listbox" :aria-label="ariaLabel" class="min-h-0 max-h-72 overflow-y-auto custom-scrollbar">
        <div v-for="g in groups" :key="g.key" role="group" :aria-labelledby="`${id}-${g.key}`" data-test="trigger-target-group">
          <div :id="`${id}-${g.key}`" role="presentation"
               class="px-2 pt-2 pb-1 text-[10px] font-bold uppercase tracking-wider text-gray-400 dark:text-zinc-500 truncate">{{ g.label }}</div>
          <div v-for="it in g.items" :id="optionId(it.index)" :key="it.value" role="option" :aria-selected="it.value === modelValue ? 'true' : 'false'"
               data-test="trigger-target-option" :data-value="it.value" :data-index="it.index" :data-active="it.index === active"
               :class="it.index === active ? 'bg-gray-100 dark:bg-zinc-800' : ''"
               class="flex items-center gap-2 px-2 py-1.5 rounded-md text-xs text-gray-800 dark:text-zinc-100 cursor-pointer select-none"
               @click="pick(it)" @mousemove="active = it.index">
            <span class="w-3.5 shrink-0 text-gray-900 dark:text-white">
              <svg v-if="it.value === modelValue" class="w-3.5 h-3.5" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2.5" aria-hidden="true"><path stroke-linecap="round" stroke-linejoin="round" d="M5 13l4 4L19 7" /></svg>
            </span>
            <component :is="it.Icon" v-if="it.Icon" :icon="it.icon" :color="it.color" />
            <svg v-else class="w-3.5 h-3.5 shrink-0 text-gray-500 dark:text-zinc-400" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="1.75" aria-hidden="true"><path stroke-linecap="round" stroke-linejoin="round" :d="WORKSPACE_GLYPH" /></svg>
            <span class="flex-1 min-w-0 truncate" :class="it.value === modelValue ? 'font-semibold' : 'font-medium'">{{ it.label }}</span>
            <span v-if="it.archived" class="shrink-0 text-[10px] font-semibold text-gray-400 dark:text-zinc-500">Archived</span>
          </div>
        </div>
        <div v-if="shown.length === 0" data-test="trigger-target-empty" class="px-2 py-1.5 text-xs text-gray-400 dark:text-zinc-500">
          {{ items.length ? 'No match' : NONE }}
        </div>
      </div>
    </div>
  </div>
</template>

<script setup>
import { computed, nextTick, onBeforeUnmount, ref, watch } from 'vue';
import { fieldClass } from '../utils/formStyles';
import { SEARCH_THRESHOLD, isTypeaheadKey, stepIndex, typeaheadIndex } from '../composables/usePicker';
import { keepInList, useAnchoredMenu } from '../composables/useAnchoredMenu';
import { article, capital } from '../utils/triggerTargets';

// The app's workspace glyph: a stack, as a workspace holds a stack of tasks.
const WORKSPACE_GLYPH = 'M6.429 9.75L2.25 12l4.179 2.25m0-4.5l5.571 3 5.571-3m-11.142 0L2.25 7.5 12 2.25l9.75 5.25-4.179 2.25m0 0L21.75 12l-4.179 2.25m0 0l4.179 2.25L12 21.75 2.25 16.5l4.179-2.25m11.142 0l-5.571 3-5.571-3';

const props = defineProps({
  // 'w:<workspace id>', 't:<kind>:<target id>' or '' for none yet.
  modelValue: { type: String, default: '' },
  // [{ id, name }]
  workspaces: { type: Array, default: () => [] },
  // The add-ons' kinds of target, each with its groups:
  // [{ kind, label, Icon, groups: [{ id, name, targets: [{ id, name, icon, color, archived }] }] }]
  sources: { type: Array, default: () => [] },
  id: { type: String, default: 'trigger-target' },
  describedBy: { type: String, default: '' },
  invalid: { type: Boolean, default: false },
});
const emit = defineEmits(['update:modelValue']);

// The menu and the row the arrows are on, named for assistive technology:
// focus stays on the button, or the search box, while the arrows move.
const listId = computed(() => `${props.id}-list`);
const optionId = (i) => `${props.id}-opt-${i}`;

const root = ref(null);
const trigger = ref(null);
const search = ref(null);
const list = ref(null);
const menu = ref(null);
const open = ref(false);
const query = ref('');
const active = ref(-1);

// What the menu offers, in words: "workspaces and boards".
const plural = computed(() => ['workspaces', ...props.sources.map((s) => `${s.label}s`)]);
const WHAT = computed(() => plural.value.join(' and '));
const NONE = computed(() => `No ${plural.value.join(' or ')} yet`);
const ariaLabel = computed(() => capital(WHAT.value));
const placeholder = computed(() => `Select a workspace${props.sources.map((s) => ` or ${article(s.label)} ${s.label}`).join('')}…`);

const workspaceGroup = computed(() => ({
  key: 'workspaces',
  label: 'Workspaces',
  items: props.workspaces.map((ws) => ({ value: `w:${ws.id}`, label: ws.name })),
}));

const targetGroups = computed(() => props.sources.flatMap((source) => (source.groups ?? []).map((group) => ({
  key: `${source.kind}-${group.id}`,
  label: group.name,
  items: (group.targets ?? [])
    .map((t) => ({
      value: `t:${source.kind}:${t.id}`, label: t.name, Icon: source.Icon, icon: t.icon, color: t.color, group: group.name, archived: !!t.archived,
    }))
    .filter((it) => !it.archived || it.value === props.modelValue),
}))));

const items = computed(() => [workspaceGroup.value, ...targetGroups.value].flatMap((g) => g.items));
const selected = computed(() => items.value.find((it) => it.value === props.modelValue) || null);
const searchable = computed(() => items.value.length > SEARCH_THRESHOLD);

// A group's own name matches its every target, so a team's name finds them.
const groups = computed(() => {
  const q = query.value.trim().toLowerCase();
  let index = 0;
  return [workspaceGroup.value, ...targetGroups.value]
    .map((g) => ({
      ...g,
      items: g.items
        .filter((it) => !q || it.label.toLowerCase().includes(q) || (it.group || '').toLowerCase().includes(q))
        .map((it) => ({ ...it, index: index++ })),
    }))
    .filter((g) => g.items.length);
});
const shown = computed(() => groups.value.flatMap((g) => g.items));

let typed = '';
let typedAt = 0;

function onOutside(e) {
  if (!root.value?.contains(e.target)) close(false);
}

async function show() {
  query.value = '';
  open.value = true;
  active.value = Math.max(0, shown.value.findIndex((it) => it.value === props.modelValue));
  document.addEventListener('mousedown', onOutside);
  await nextTick();
  if (searchable.value) search.value.focus();
  reveal();
}

function close(refocus = true) {
  open.value = false;
  document.removeEventListener('mousedown', onOutside);
  if (refocus) trigger.value.focus();
}

const toggle = () => (open.value ? close() : show());
useAnchoredMenu({ open, trigger, menu, away: () => close(false) });

function pick(it) {
  emit('update:modelValue', it.value);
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
  const n = shown.value.length;
  switch (e.key) {
    case 'Escape':
      // One Escape closes the menu, never the form around it.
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
      // Ctrl/⌘ Enter still saves the form.
      if (e.ctrlKey || e.metaKey) return;
      e.preventDefault();
      e.stopPropagation();
      if (shown.value[active.value]) pick(shown.value[active.value]);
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
        const i = typeaheadIndex(shown.value, typed, from);
        if (i >= 0) move(i);
      }
  }
}

// The search narrows the list: the first match is the one Enter picks.
watch(query, () => { active.value = shown.value.length ? 0 : -1; });

onBeforeUnmount(() => document.removeEventListener('mousedown', onOutside));
</script>
