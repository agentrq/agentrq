<!--
  Copyright 2026 Contextual, Inc. https://agentrq.com
  This notice may not be modified or removed.
  SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial
-->

<!-- Silencing the live stream's toasts for a while, on this device: for the
     whole account, or for one workspace when `workspaceId` is given, picking
     which kinds of news. The rules are in useToastSilence. -->
<template>
  <fieldset :data-test="testId" class="min-w-0 space-y-4">
    <legend class="mb-4 ml-1 text-[10px] font-bold text-gray-400 dark:text-zinc-500 uppercase tracking-widest">Silence Toasts on This Device</legend>
    <div v-if="current" class="flex flex-wrap items-center gap-3">
      <p data-test="toast-silence-until" class="text-xs text-gray-700 dark:text-zinc-300">
        <span class="font-bold text-gray-900 dark:text-zinc-100">{{ silencedLabel }}</span>
        silenced until <span class="font-bold text-gray-900 dark:text-zinc-100">{{ untilLabel }}</span>.
      </p>
      <button type="button" data-test="toast-silence-resume" :class="SECONDARY_BUTTON" @click="resume">Turn back on</button>
    </div>
    <template v-else>
      <div class="grid grid-cols-1 gap-2">
        <label v-for="type in SILENCE_TYPES" :key="type.key" :data-test="`toast-silence-type-${type.key}`"
               class="flex items-center justify-between p-4 bg-gray-50 dark:bg-zinc-800/50 rounded-sm cursor-pointer hover:bg-gray-100 dark:hover:bg-zinc-800 transition-all border border-transparent hover:border-gray-200 dark:hover:border-zinc-700 shadow-sm">
          <span class="flex items-center gap-4">
            <span class="p-2 bg-white dark:bg-zinc-800 rounded-sm shadow-sm border border-gray-100 dark:border-zinc-700">
              <svg class="w-4 h-4 text-black dark:text-white" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2" aria-hidden="true">
                <path stroke-linecap="round" stroke-linejoin="round" :d="ICONS[type.key]" />
              </svg>
            </span>
            <span class="text-xs font-bold text-gray-700 dark:text-zinc-200">{{ type.label }}</span>
          </span>
          <ToggleSwitch v-model="picked[type.key]" />
        </label>
      </div>
      <div class="flex flex-wrap items-center gap-3">
        <SegmentedControl v-model="minutes" :options="SILENCE_DURATIONS" />
        <button type="button" data-test="toast-silence-start" :disabled="!pickedTypes.length" :class="PRIMARY_BUTTON"
                @click="silence(minutes, pickedTypes)">Silence</button>
      </div>
    </template>
    <p :class="HELP">{{ help }}</p>
  </fieldset>
</template>

<script setup>
import { computed, onUnmounted, reactive, ref, watch } from 'vue';
import SegmentedControl from './SegmentedControl.vue';
import ToggleSwitch from './ToggleSwitch.vue';
import { HELP, PRIMARY_BUTTON, SECONDARY_BUTTON } from '../utils/formStyles';
import { SILENCE_DURATIONS, SILENCE_TYPES, useToastSilence } from '../composables/useToastSilence';
import { withClock } from '../composables/useTimeFormat';

const props = defineProps({
  // Empty for the whole account.
  workspaceId: { type: String, default: '' },
});

// The workspace's Event Triggers icons, and a link for the agent's connection.
const ICONS = {
  taskCreated: 'M12 4v16m8-8H4',
  taskStatusUpdated: 'M9 12l2 2 4-4m6 2a9 9 0 11-18 0 9 9 0 0118 0z',
  taskReceivedMessage: 'M8 10h.01M12 10h.01M16 10h.01M9 16H5a2 2 0 01-2-2V6a2 2 0 012-2h14a2 2 0 012 2v8a2 2 0 01-2 2h-5l-5 5v-5z',
  agentNeedsInput: 'M12 8v4m0 4h.01M10.29 3.86L1.82 18a2 2 0 001.71 3h16.94a2 2 0 001.71-3L13.71 3.86a2 2 0 00-3.42 0z',
  agentConnection: 'M13.828 10.172a4 4 0 00-5.656 0l-4 4a4 4 0 105.656 5.656l1.102-1.101m-.758-4.899a4 4 0 005.656 0l4-4a4 4 0 00-5.656-5.656l-1.1 1.1',
};

const testId = computed(() => (props.workspaceId ? 'workspace-toast-silence' : 'account-toast-silence'));
const help = computed(() => (props.workspaceId
  ? 'Holds back this workspace’s pop-ups in this browser only, for the time picked. Email, push and Slack are not affected.'
  : 'Holds back pop-ups from every workspace in this browser only, for the time picked. Email, push and Slack are not affected.'));

const minutes = ref(30);
const picked = reactive(Object.fromEntries(SILENCE_TYPES.map((t) => [t.key, true])));
const pickedTypes = computed(() => SILENCE_TYPES.filter((t) => picked[t.key]).map((t) => t.key));

const { current, silence, resume, refresh, stop } = useToastSilence(() => props.workspaceId);
watch(() => props.workspaceId, refresh);
onUnmounted(stop);

// "All toasts", or the kinds held back by name.
const silencedLabel = computed(() => {
  const types = current.value.types;
  if (SILENCE_TYPES.every((t) => types.includes(t.key))) return 'All toasts';
  return SILENCE_TYPES.filter((t) => types.includes(t.key)).map((t) => t.label).join(', ');
});

// A weekday too, when it ends on another day.
const untilLabel = computed(() => {
  const end = new Date(current.value.until);
  const sameDay = end.toDateString() === new Date().toDateString();
  return end.toLocaleString('en-US', withClock(sameDay
    ? { hour: '2-digit', minute: '2-digit' }
    : { weekday: 'short', hour: '2-digit', minute: '2-digit' }));
});
</script>
