<!--
  Copyright 2026 Contextual, Inc. https://agentrq.com
  This notice may not be modified or removed.
  SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial
-->

<!-- The sidebar's Projects row on a server without projects (src/proEntries.js),
     tagged Pro: it opens a note on AgentRQ Pro beside it, or under it where
     there is no room beside, as in the phone's drawer. Fixed to the screen,
     as the sidebar's list scrolls and would clip it. -->
<template>
  <button ref="trigger" type="button" data-test="pro-projects" @click="toggle" @keydown.enter.prevent="toggle" @keydown.space.prevent="toggle"
          @mouseenter="showTooltip($event, 'Projects')" @mouseleave="hideTooltip"
          aria-haspopup="dialog" :aria-expanded="open" :aria-label="expanded ? undefined : 'Projects'"
          class="w-full flex items-center gap-2.5 px-2 py-1.5 text-xs transition-all duration-150 rounded-md"
          :class="[
            expanded ? '' : 'justify-center',
            open ? 'bg-gray-200 dark:bg-zinc-800 text-black dark:text-white' : 'text-gray-500 dark:text-zinc-400 hover:bg-gray-200 dark:hover:bg-zinc-700 hover:text-gray-900 dark:hover:text-zinc-50'
          ]">
    <svg class="w-4 h-4 shrink-0" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="1.5">
      <path stroke-linecap="round" stroke-linejoin="round" :d="PROJECTS_ICON" />
    </svg>
    <template v-if="expanded">
      <span class="flex-1 text-left">Projects</span>
      <span data-test="pro-tag" class="shrink-0 px-1 rounded border border-gray-300 dark:border-zinc-600 text-[9px] font-semibold leading-[14px] text-gray-500 dark:text-zinc-400">Pro</span>
    </template>
  </button>

  <Teleport to="body">
    <div v-if="open" ref="note" role="dialog" aria-label="Projects" :aria-describedby="noteId" data-test="pro-projects-note"
         @focusout="onFocusout"
         :style="{ top: `${place.top}px`, left: `${place.left}px`, width: `${place.width}px` }"
         :class="[PRO_NOTE_PANEL, 'fixed']">
      <ProNote :id="noteId" :entry="PROJECTS_ENTRY" @follow="close()" />
    </div>
  </Teleport>
</template>

<script setup>
import { ref, useId } from 'vue';

import { PROJECTS_ENTRY, PROJECTS_ICON, PRO_NOTE_PANEL } from '../proEntries';
import { useProNote } from '../composables/useProNote';
import ProNote from './ProNote.vue';

defineProps({
  // Opened, as wide as its label; folded to icons, its icon alone.
  expanded: { type: Boolean, default: true },
  showTooltip: { type: Function, default: () => {} },
  hideTooltip: { type: Function, default: () => {} },
});

const NOTE_WIDTH = 240;
const GAP = 8;
const MARGIN = 8;

const noteId = `pro-projects-note-${useId()}`;
const place = ref({ top: 0, left: 0, width: NOTE_WIDTH });

// Beside the row while the screen has room right of it; else under it, as wide.
function besideOrUnder() {
  const row = trigger.value.getBoundingClientRect();
  place.value = row.right + GAP + NOTE_WIDTH + MARGIN <= window.innerWidth
    ? { top: row.top, left: row.right + GAP, width: NOTE_WIDTH }
    : { top: row.bottom + 4, left: row.left, width: row.width };
}

const { open, trigger, note, toggle, close, onFocusout } = useProNote({ placed: besideOrUnder });
</script>
