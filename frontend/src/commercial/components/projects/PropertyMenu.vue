<!--
  Copyright 2026 Contextual, Inc. https://agentrq.com
  This notice may not be modified or removed.
  SPDX-License-Identifier: LicenseRef-AgentRQ-Commercial
-->

<!-- A property edited where it is shown (status, priority, a member, a
     milestone): the value is the button, quiet until pointed at, and a click
     opens its choices under it, each with its icon from the `icon` slot.
     Keys: ↑ ↓ (or Enter, Space) open it, ↑ ↓ Home End move, a letter jumps,
     Enter or Space picks, Escape closes, Tab closes and moves on. `field`
     gives it a form field's edge, for a dialog.

     `searchable` puts a search field over the choices, which takes the
     focus and the typing: the page answers its `search` with new options
     (an issue picker searching the team). Space then types; Enter picks.

     Disabled, it stays focusable and readable, never opens, and says why:
     `reason` under it ("Follows its 2 tasks"), `lockedTip` in its tooltip.
     A status that follows its tasks is shown, not offered.

     The choices float over the page, kept inside the window (useAnchoredMenu):
     opening them never widens, scrolls or shifts what is under them. -->
<template>
  <div ref="root" class="relative min-w-0" :class="field ? 'w-full' : 'inline-flex flex-col items-start max-w-full'" @keydown="onKeydown" @keyup="onKeyup">
    <button ref="trigger" type="button" role="combobox" :aria-label="ariaLabel || null" aria-haspopup="listbox" :aria-expanded="open ? 'true' : 'false'"
            :aria-controls="open ? listId : null" :aria-activedescendant="open && active >= 0 ? optionId(active) : null"
            :aria-disabled="disabled ? 'true' : null" :aria-describedby="reason ? reasonId : null" :data-test="dataTest"
            @click="toggle" @mouseenter="showTip" @mouseleave="hideTip" @focus="showTip" @blur="hideTip"
            :class="[field ? FIELD_LOOK : INLINE_LOOK, disabled ? 'cursor-default' : '']"
            class="flex items-center gap-2 min-w-0 text-gray-800 dark:text-zinc-200 outline-none focus-visible:ring-2 focus-visible:ring-gray-900/20 dark:focus-visible:ring-white/25 transition-colors">
      <slot name="value" :selected="selected">
        <slot name="icon" :option="selected" />
        <span class="truncate [text-box:trim-both_cap_alphabetic] py-1 -my-1" :class="selected ? '' : 'text-gray-400 dark:text-zinc-500'" :title="fullTitle && selected ? selected.label : null" @mouseenter="fullTitle || titleIfCut($event, selected?.label || placeholder)" data-test="property-value">{{ selected?.label || placeholder }}</span>
      </slot>
      <svg v-if="disabled" class="w-3 h-3 shrink-0 text-gray-400 dark:text-zinc-500" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2" aria-hidden="true" data-test="property-lock"><path stroke-linecap="round" stroke-linejoin="round" d="M16.5 10.5V6.75a4.5 4.5 0 10-9 0v3.75m-.75 11.25h10.5a2.25 2.25 0 002.25-2.25v-6.75a2.25 2.25 0 00-2.25-2.25H6.75a2.25 2.25 0 00-2.25 2.25v6.75a2.25 2.25 0 002.25 2.25z" /></svg>
      <svg v-else-if="field" class="ml-auto w-3 h-3 shrink-0 text-gray-400 dark:text-zinc-500" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2.5" aria-hidden="true"><path stroke-linecap="round" stroke-linejoin="round" d="M19 9l-7 7-7-7" /></svg>
    </button>
    <p v-if="reason" :id="reasonId" class="mt-0.5 text-[11px] leading-4 text-gray-400 dark:text-zinc-500" data-test="property-reason">{{ reason }}</p>
    <div v-if="open" ref="panel" :class="searchable ? 'w-72' : 'w-52'" data-test="property-options"
         class="fixed top-0 left-0 z-[130] flex flex-col max-w-[calc(100vw-1rem)] bg-white dark:bg-zinc-900 border border-gray-200/80 dark:border-zinc-700/70 rounded-xl shadow-[0_12px_32px_-8px_rgba(0,0,0,0.18)] dark:shadow-[0_12px_32px_-8px_rgba(0,0,0,0.6)] p-1">
      <input v-if="searchable" ref="searchField" v-model="query" type="text" role="combobox" aria-expanded="true" aria-autocomplete="list"
             :aria-label="searchLabel" :aria-controls="listId" :aria-activedescendant="active >= 0 ? optionId(active) : null"
             :placeholder="searchLabel" autocomplete="off" spellcheck="false" data-test="property-search"
             class="shrink-0 w-full mb-1 px-2 h-8 text-xs bg-gray-50 dark:bg-zinc-800/60 border border-gray-200 dark:border-zinc-700 rounded-md text-gray-900 dark:text-zinc-100 placeholder-gray-400 dark:placeholder-zinc-500 outline-none focus:border-gray-400 dark:focus:border-zinc-500" />
      <ul ref="list" :id="listId" role="listbox" :aria-label="ariaLabel || null" class="min-h-0 max-h-64 overflow-y-auto custom-scrollbar">
        <li v-for="(opt, i) in options" :id="optionId(i)" :key="String(opt.value)" role="option" :aria-selected="opt.value === modelValue ? 'true' : 'false'"
            @mousedown.prevent="pick(opt)" @mousemove="active = i" data-test="property-option"
            :class="i === active ? 'bg-gray-100 dark:bg-zinc-800' : ''"
            class="flex items-center gap-2 h-8 px-2 rounded-md text-xs text-gray-800 dark:text-zinc-100 cursor-pointer select-none min-w-0">
          <!-- A fixed slot, empty for a choice with no icon ("No milestone"),
               so every name starts in the same place. The icon is decoration:
               the choice is named by its label alone. -->
          <span v-if="$slots.icon" class="w-4 h-4 shrink-0 flex items-center justify-center" aria-hidden="true" data-test="property-option-icon"><slot name="icon" :option="opt" /></span>
          <span v-if="opt.prefix" class="shrink-0 tabular-nums text-gray-400 dark:text-zinc-500 [text-box:trim-both_cap_alphabetic] py-1 -my-1" data-test="property-option-prefix">{{ opt.prefix }}</span>
          <span class="flex-1 min-w-0 truncate [text-box:trim-both_cap_alphabetic] py-1 -my-1" :class="opt.value === modelValue ? 'font-semibold' : 'font-medium'" @mouseenter="titleIfCut($event, opt.label)" data-test="property-option-label">{{ opt.label }}</span>
          <svg v-if="opt.value === modelValue" class="w-3.5 h-3.5 shrink-0 text-gray-900 dark:text-white" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2.5" aria-hidden="true" data-test="property-check"><path stroke-linecap="round" stroke-linejoin="round" d="M5 13l4 4L19 7" /></svg>
        </li>
        <li v-if="searchable && !options.length" role="presentation" class="px-2 py-1.5 text-xs text-gray-400 dark:text-zinc-500" data-test="property-empty">{{ emptyText }}</li>
      </ul>
    </div>
  </div>
</template>

<script setup>
import { computed, onBeforeUnmount, ref, useId, watch } from 'vue';
import { useTooltipStore } from '../../../stores/tooltipStore';
import { isTypeaheadKey, stepIndex, typeaheadIndex } from '../../../composables/usePicker';
import { keepInList, titleIfCut, useAnchoredMenu } from '../../../composables/useAnchoredMenu';

const props = defineProps({
  modelValue: { type: [String, Number], default: '' },
  // [{ value, label, ... }]: the slots get the whole option.
  options: { type: Array, default: () => [] },
  ariaLabel: { type: String, default: '' },
  placeholder: { type: String, default: 'None' },
  disabled: Boolean,
  // Why it is disabled (or how it is set), in words under it.
  reason: { type: String, default: '' },
  // The tooltip of a disabled menu: how to change it after all.
  lockedTip: { type: String, default: '' },
  field: Boolean,
  align: { type: String, default: 'left' },
  dataTest: { type: String, default: 'property-menu' },
  // A search field over the choices; the page answers `search` with new options.
  searchable: Boolean,
  searchLabel: { type: String, default: 'Search' },
  // What a searchable menu with no choices says.
  emptyText: { type: String, default: 'No match' },
  // The value's whole label in its tooltip, for one long enough to be cut
  // short (an issue's title).
  fullTitle: Boolean,
});
// search: what is typed in a searchable menu, '' as it opens.
const emit = defineEmits(['update:modelValue', 'search']);
const tooltip = useTooltipStore();

const FIELD_LOOK = 'w-full h-[42px] pointer-coarse:min-h-11 px-3 rounded-lg border border-gray-300 dark:border-zinc-700 bg-white dark:bg-zinc-950 hover:border-gray-400 dark:hover:border-zinc-600 text-sm';
// No wider than its column, padding and all: a long value is cut short.
const INLINE_LOOK = 'max-w-[calc(100%+0.75rem)] h-7 px-1.5 -mx-1.5 rounded-md text-xs hover:bg-gray-100 dark:hover:bg-zinc-800 aria-disabled:hover:bg-transparent';

const id = useId();
const listId = `${id}-list`;
const reasonId = `${id}-reason`;
const optionId = (i) => `${id}-opt-${i}`;

const root = ref(null);
const trigger = ref(null);
const list = ref(null);
const searchField = ref(null);
const panel = ref(null);
const open = ref(false);
const active = ref(-1);
const query = ref('');
const selected = computed(() => props.options.find((o) => o.value === props.modelValue) || null);
// Placed before the watchers below, so the list has its height by the time
// they focus the search or scroll the list.
const { place } = useAnchoredMenu({ open, trigger, menu: panel, away: () => close(false), align: () => props.align });

function showTip(e) {
  if (props.disabled && props.lockedTip) tooltip.show(e, props.lockedTip, 'top');
}
const hideTip = () => {
  if (props.lockedTip) tooltip.hide();
};

function onOutside(e) {
  if (!root.value.contains(e.target)) close(false);
}
function show() {
  if (props.disabled || open.value) return;
  open.value = true;
  if (props.searchable) emit('search', '');
  // The current value, else the first; none when there is nothing to pick.
  active.value = props.options.length ? Math.max(0, props.options.findIndex((o) => o.value === props.modelValue)) : -1;
  document.addEventListener('mousedown', onOutside);
}
// Only ever called while open: the outside listener lives only as long.
function close(refocus = true) {
  open.value = false;
  query.value = '';
  document.removeEventListener('mousedown', onOutside);
  if (refocus) trigger.value.focus();
}
const toggle = () => (open.value ? close() : show());
function pick(opt) {
  if (opt.value !== props.modelValue) emit('update:modelValue', opt.value);
  close();
}

// A button clicks on Space's keyup, after the keydown that picked and closed:
// that click would open the menu again.
let spaceUp = false;
function onKeyup(e) {
  if (e.key !== ' ' || !spaceUp) return;
  spaceUp = false;
  e.preventDefault();
}

function onKeydown(e) {
  if (!open.value) {
    if (e.key === 'ArrowDown' || e.key === 'ArrowUp') {
      e.preventDefault();
      show();
    }
    return;
  }
  const n = props.options.length;
  if (e.key === 'ArrowDown' || e.key === 'ArrowUp') {
    e.preventDefault();
    active.value = stepIndex(active.value, e.key === 'ArrowDown' ? 1 : -1, n);
  } else if (props.searchable && (e.key === ' ' || e.key === 'Home' || e.key === 'End' || isTypeaheadKey(e))) {
    // The search field's: a space, the caret's keys and the letters type.
  } else if (e.key === 'Home' || e.key === 'End') {
    e.preventDefault();
    active.value = e.key === 'Home' ? 0 : n - 1;
  } else if (e.key === 'Enter' || e.key === ' ') {
    e.preventDefault();
    spaceUp = e.key === ' ';
    if (props.options[active.value]) pick(props.options[active.value]);
    // A search with nothing to pick yet keeps what was typed.
    else if (!props.searchable) close();
  } else if (e.key === 'Escape') {
    e.preventDefault();
    e.stopPropagation();
    close();
  } else if (e.key === 'Tab') {
    // Focus stays on the trigger, so Tab moves on from it as from any button.
    close(false);
  } else if (isTypeaheadKey(e)) {
    const i = typeaheadIndex(props.options, e.key, active.value);
    if (i >= 0) active.value = i;
  }
}
// A searchable menu: its field takes the focus as it opens, and what is
// typed asks the page for choices, the first of them active.
watch(open, (now) => {
  if (now && props.searchable) searchField.value.focus({ preventScroll: true });
}, { flush: 'post' });
watch(query, (q) => {
  if (open.value) emit('search', q);
});
watch(() => props.options, (opts) => {
  if (open.value && props.searchable) active.value = opts.length ? 0 : -1;
});
// New choices change the menu's height, and one opened upward moves with it.
watch(() => props.options, () => {
  if (open.value) place();
}, { flush: 'post' });

// The active option kept in sight, on opening and as the keys move it: a
// member list runs past the menu's height.
watch([open, active], () => {
  if (open.value) keepInList(list.value, list.value.children[active.value]);
}, { flush: 'post' });

onBeforeUnmount(() => document.removeEventListener('mousedown', onOutside));
</script>
