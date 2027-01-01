<!--
  Copyright 2027 Contextual, Inc. https://agentrq.com
  This notice may not be modified or removed.
  SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial
-->

<!-- What answers a task in a list, as small icons on the line they answer:
     allow, deny, and open it to read first. A finger gets a larger target. -->
<template>
  <div v-settled="card" class="shrink-0 flex items-center gap-0.5">
    <button v-if="allow" type="button" :title="allow" :aria-label="allow" :data-test="`${name}-allow`" @click="$emit('allow')"
            :class="[ICON, 'text-green-600 dark:text-green-400 hover:bg-green-50 dark:hover:bg-green-500/10']"><svg v-bind="SVG"><path d="M5 12.5l4.5 4.5L19 7.5" /></svg></button>
    <button v-if="deny" type="button" title="Deny" aria-label="Deny" :data-test="`${name}-deny`" @click="$emit('deny')"
            :class="[ICON, 'text-red-600 dark:text-red-400 hover:bg-red-50 dark:hover:bg-red-500/10']"><svg v-bind="SVG"><path d="M6 6l12 12M18 6L6 18" /></svg></button>
    <button type="button" title="Review" aria-label="Review" :data-test="`${name}-open`" data-not-an-answer @click="$emit('open')"
            :class="[ICON, 'text-gray-500 dark:text-zinc-400 hover:text-gray-900 dark:hover:text-zinc-50 hover:bg-gray-200/70 dark:hover:bg-zinc-700']"><svg v-bind="SVG"><path d="M2.5 12S6 5.5 12 5.5 21.5 12 21.5 12 18 18.5 12 18.5 2.5 12 2.5 12z" /><circle cx="12" cy="12" r="2.75" /></svg></button>
  </div>
</template>

<script setup>
import { vSettled } from '../composables/useSettledAnswer';

const ICON = 'size-6 pointer-coarse:size-9 inline-flex items-center justify-center rounded-md transition-colors outline-none focus-visible:ring-2 focus-visible:ring-gray-900/20 dark:focus-visible:ring-white/25';
const SVG = { class: 'size-4', fill: 'none', viewBox: '0 0 24 24', stroke: 'currentColor', 'stroke-width': 2, 'stroke-linecap': 'round', 'stroke-linejoin': 'round', 'aria-hidden': true };

defineProps({
  /** The card or task answered: a second click never lands on the next one. */
  card: { type: String, default: undefined },
  name: { type: String, required: true },
  /** What allowing is called here; none where it must be read first. */
  allow: { type: String, default: '' },
  deny: { type: Boolean, default: false },
});
defineEmits(['allow', 'deny', 'open']);
</script>
