<!--
  Copyright 2026 Contextual, Inc. https://agentrq.com
  This notice may not be modified or removed.
  SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial
-->

<script setup>
/**
 * The `?` sheet.
 *
 * Rendered straight from `SHORTCUTS`, so a binding added there shows up here
 * without anyone remembering to document it — a shortcut nobody can discover is
 * a shortcut nobody uses.
 */
import { computed } from 'vue';

import { SHORTCUTS, formatShortcut } from '../composables/useKeyboardShortcuts';
import ModalShell from './ModalShell.vue';
import { shortcutGroups, useAddOns } from '../addons';

const props = defineProps({
  show: Boolean,
  /** Whether this keyboard's modifier is Command rather than Control. */
  mac: Boolean,
});
const emit = defineEmits(['close']);

// Core's scopes, then those of the add-ons that are on, in the bundle's order.
const addOns = useAddOns();
const scopes = computed(() => [
  { scope: 'global', title: 'Anywhere' },
  { scope: 'task', title: 'In a task' },
  { scope: 'lists', title: 'On Events, Hooks and Workflows' },
  ...shortcutGroups(addOns.value).map((g) => ({ scope: g.scope, title: g.title })),
]);

const groups = computed(() =>
  scopes.value.map((group) => ({
    ...group,
    items: SHORTCUTS.filter((s) => s.scope === group.scope).map((s) => ({
      ...s,
      combo: formatShortcut(s, { mac: props.mac }),
    })),
  }))
);
</script>

<template>
  <ModalShell :show="show" title="Keyboard shortcuts" panel data-test="shortcuts-help" @close="emit('close')">
    <section v-for="group in groups" :key="group.scope" class="px-5 py-4 border-b border-gray-100 dark:border-zinc-800">
      <h4 class="text-[9px] font-black uppercase tracking-widest text-gray-400 dark:text-zinc-500 mb-3">{{ group.title }}</h4>
      <ul class="flex flex-col gap-2.5">
        <li v-for="item in group.items" :key="item.id" class="flex items-start justify-between gap-4">
          <span class="min-w-0">
            <span class="block text-[13px] font-medium text-gray-900 dark:text-zinc-100">{{ item.label }}</span>
            <span v-if="item.hint" class="block text-[11px] text-gray-400 dark:text-zinc-500">{{ item.hint }}</span>
          </span>
          <kbd data-test="shortcut-key" class="shrink-0 min-w-[22px] text-center text-[10px] leading-none font-mono text-gray-700 dark:text-zinc-200 border border-gray-200 dark:border-zinc-700 rounded px-1.5 py-[5px] [text-box:trim-both_cap_alphabetic]">{{ item.combo }}</kbd>
        </li>
      </ul>
    </section>
    <p class="px-5 py-3 text-[11px] text-gray-400 dark:text-zinc-500 bg-gray-50/50 dark:bg-zinc-800/30">Single-key shortcuts pause while you are typing in a field.</p>
  </ModalShell>
</template>
