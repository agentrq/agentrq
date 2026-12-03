<!--
  Copyright 2026 Contextual, Inc. https://agentrq.com
  This notice may not be modified or removed.
  SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial
-->

<!-- A task row that, on a phone, slides left to show the buttons a desktop
     shows on hover. One row is open at a time; a tap on the row closes it
     rather than opening the task. With `enabled` off it is a plain wrapper. -->
<template>
  <div class="relative" :class="enabled && 'overflow-hidden'" data-test="swipe-row">
    <div v-if="enabled && offset < 0" data-test="swipe-tray"
         class="absolute inset-y-0 right-0 flex justify-end overflow-hidden"
         :style="{ width: `${-offset}px` }">
      <button v-for="a in actions" :key="a.key" type="button" :title="a.label" :data-test="`swipe-${a.key}`"
              class="w-14 h-full shrink-0 flex flex-col items-center justify-center gap-1 text-[10px] font-medium border-l border-white dark:border-zinc-900 first:border-l-0"
              :class="tone(a.key)"
              @click.stop="pick(a, $event)">
        <svg class="w-4 h-4" fill="none" viewBox="0 0 24 24" stroke="currentColor" :stroke-width="a.key === 'up' || a.key === 'down' ? 3 : 2">
          <path stroke-linecap="round" stroke-linejoin="round" :d="ICONS[a.key]" />
        </svg>
        {{ a.label }}
      </button>
    </div>
    <div :class="enabled && 'touch-pan-y'" :style="slideStyle"
         @pointerdown="down" @pointermove="move" @pointerup="up" @pointercancel="reset"
         @click.capture="onClick">
      <slot />
    </div>
  </div>
</template>

<script>
import { ref } from 'vue';

/** The row whose tray is open, shared so opening one closes the others. */
export const openRow = ref(null);

/** A button's width in the tray, Tailwind's `w-14`. */
export const BUTTON_WIDTH = 56;

/** How far a finger moves before the row decides it is a swipe or a scroll. */
export const SLOP = 8;
</script>

<script setup>
import { computed, watch } from 'vue';

const props = defineProps({
  rowKey: { type: [String, Number], required: true },
  actions: { type: Array, default: () => [] },
  enabled: { type: Boolean, default: false },
});
const emit = defineEmits(['action']);

const ICONS = {
  up: 'M5 15l7-7 7 7',
  down: 'M19 9l-7 7-7-7',
  spinUp: 'M13 10V3L4 14h7v7l9-11h-7z',
  move: 'M7.5 21L3 16.5m0 0L7.5 12M3 16.5h13.5m0-13.5L21 7.5m0 0L16.5 12M21 7.5H7.5',
  edit: 'M11 5H6a2 2 0 00-2 2v11a2 2 0 002 2h11a2 2 0 002-2v-5m-1.414-9.414a2 2 0 112.828 2.828L11.828 15H9v-2.828l8.586-8.586z',
  delete: 'M19 7l-.867 12.142A2 2 0 0116.138 21H7.862a2 2 0 01-1.995-1.858L5 7m5 4v6m4-6v6m1-10V4a1 1 0 00-1-1h-4a1 1 0 00-1 1v3M4 7h16',
};

// The app's own greys, with only Delete in red, as its quiet danger buttons are.
const tone = (key) => (key === 'delete'
  ? 'bg-gray-100 text-red-500 dark:bg-zinc-800 dark:text-red-400'
  : 'bg-gray-100 text-gray-700 dark:bg-zinc-800 dark:text-zinc-200');

const key = computed(() => String(props.rowKey));
const isOpen = computed(() => props.enabled && openRow.value === key.value);
const width = computed(() => props.actions.length * BUTTON_WIDTH);

// While a finger is down the row follows it; otherwise it rests open or shut.
const drag = ref(null);
const offset = computed(() => drag.value ?? (isOpen.value ? -width.value : 0));
const slideStyle = computed(() => {
  if (!props.enabled || offset.value === 0) return null;
  return {
    transform: `translateX(${offset.value}px)`,
    transition: drag.value === null ? 'transform 200ms ease-out' : 'none',
  };
});

let start = null;
let swiping = false;
let swallowClick = false;

function down(e) {
  swallowClick = false;
  if (!props.enabled || !width.value || e.button !== 0) return;
  // Touching another row shuts the open one, as a list on a phone does.
  if (openRow.value !== null && openRow.value !== key.value) openRow.value = null;
  start = { x: e.clientX, y: e.clientY, base: offset.value };
  swiping = false;
}

function move(e) {
  if (!start) return;
  const dx = e.clientX - start.x;
  const dy = e.clientY - start.y;
  if (!swiping) {
    if (Math.abs(dy) > SLOP && Math.abs(dy) >= Math.abs(dx)) { start = null; return; }
    if (Math.abs(dx) <= SLOP) return;
    swiping = true;
    e.currentTarget?.setPointerCapture?.(e.pointerId);
  }
  const next = Math.min(0, start.base + dx);
  // Past the tray it gives a third as much, the rubber band of a phone's list.
  drag.value = next < -width.value ? -width.value + (next + width.value) / 3 : next;
}

function up() {
  if (swiping) {
    swallowClick = true;
    openRow.value = drag.value < -width.value / 2 ? key.value : (isOpen.value ? null : openRow.value);
  }
  reset();
}

function reset() {
  start = null;
  swiping = false;
  drag.value = null;
}

function onClick(e) {
  if (!swallowClick && !isOpen.value) return;
  e.stopPropagation();
  e.preventDefault();
  if (!swallowClick) openRow.value = null;
  swallowClick = false;
}

function pick(action, event) {
  openRow.value = null;
  emit('action', action.key, event);
}

watch(() => props.enabled, (on) => { if (!on && openRow.value === key.value) openRow.value = null; });
</script>
