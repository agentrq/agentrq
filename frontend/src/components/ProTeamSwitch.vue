<!--
  Copyright 2026 Contextual, Inc. https://agentrq.com
  This notice may not be modified or removed.
  SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial
-->

<!-- The Me | Team switch on a server without teams (src/proEntries.js): Me is
     where you are, and the Team side, or the folded sidebar's team icon,
     opens a note on AgentRQ Pro in the switch's menu. Drawn as the Teams
     add-on's switch is, which takes its place on a server that has it. -->
<template>
  <div class="relative" data-test="pro-team-switch">
    <!-- Folded sidebar: one button, the note beside it. -->
    <button v-if="collapsed" ref="trigger" type="button" data-test="pro-team-icon" @click="toggle" @keydown.enter.prevent="toggle" @keydown.space.prevent="toggle"
            aria-label="Team" aria-haspopup="dialog" :aria-expanded="open"
            class="relative w-full flex items-center justify-center py-1.5 rounded-md transition-colors"
            :class="open ? 'bg-gray-200 dark:bg-zinc-800 text-black dark:text-white' : 'text-gray-500 dark:text-zinc-400 hover:bg-gray-200 dark:hover:bg-zinc-700'">
      <svg class="w-4 h-4" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="1.5"><path stroke-linecap="round" stroke-linejoin="round" :d="TEAM_ICON" /></svg>
    </button>

    <div v-else class="flex p-0.5 bg-gray-200/70 dark:bg-zinc-800 border border-gray-200 dark:border-zinc-700/50 rounded-lg h-8">
      <span data-test="pro-switch-me" aria-current="true"
            class="px-3 rounded-md text-[11px] font-semibold shrink-0 flex items-center bg-white dark:bg-zinc-700 text-black dark:text-white shadow-sm">Me</span>
      <button ref="trigger" type="button" data-test="pro-switch-team" @click="toggle" @keydown.enter.prevent="toggle" @keydown.space.prevent="toggle"
              aria-haspopup="dialog" :aria-expanded="open"
              class="flex-1 min-w-0 px-2 rounded-md text-[11px] font-semibold transition-all flex items-center gap-1 text-gray-500 dark:text-zinc-400 hover:text-gray-800 dark:hover:text-zinc-200">
        <span class="truncate">Team</span>
        <svg class="w-3 h-3 ml-auto shrink-0 transition-transform" :class="open ? 'rotate-180' : ''" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2.5"><path stroke-linecap="round" stroke-linejoin="round" d="M19 9l-7 7-7-7" /></svg>
      </button>
    </div>

    <div v-if="open" ref="note" role="dialog" aria-label="Team" :aria-describedby="noteId" data-test="pro-team-note"
         @focusout="onFocusout"
         :class="[PRO_NOTE_PANEL, 'absolute', collapsed ? 'left-full top-0 ml-2 w-60' : 'left-0 right-0 top-full mt-1']">
      <ProNote :id="noteId" :entry="TEAMS_ENTRY" @follow="close()" />
    </div>
  </div>
</template>

<script setup>
import { useId } from 'vue';

import { PRO_NOTE_PANEL, TEAMS_ENTRY, TEAM_ICON } from '../proEntries';
import { useProNote } from '../composables/useProNote';
import ProNote from './ProNote.vue';

defineProps({ collapsed: { type: Boolean, default: false } });

const noteId = `pro-team-note-${useId()}`;
const { open, trigger, note, toggle, close, onFocusout } = useProNote();
</script>
