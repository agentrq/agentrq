<!--
  Copyright 2027 Contextual, Inc. https://agentrq.com
  This notice may not be modified or removed.
  SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial
-->

<!-- The accounts in the profile menu, a tick at the current one. The tick's
     column is the one the menu's icons stand in. An entry with a page of its
     own is a plain item: there is nothing to tick. -->
<template>
  <div data-test="account-list" role="group" aria-label="Accounts">
    <div v-if="accounts.length" class="max-h-44 overflow-y-auto">
      <button v-for="a in accounts" :key="a.id" type="button" :role="a.to ? 'menuitem' : 'menuitemradio'"
              :aria-checked="a.to ? undefined : a.id === current"
              :disabled="disabled" :title="a.name" @click="$emit('choose', a)"
              class="w-full flex items-center gap-2.5 px-[3px] py-1.5 pointer-coarse:min-h-11 rounded-lg text-[13px] text-left text-gray-700 dark:text-zinc-200 hover:bg-gray-100 dark:hover:bg-zinc-800 transition-colors disabled:opacity-50 disabled:cursor-not-allowed">
        <span class="w-4 h-4 shrink-0" aria-hidden="true">
          <svg v-if="a.id === current" class="w-4 h-4" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="1.75">
            <path stroke-linecap="round" stroke-linejoin="round" d="M4.5 12.75l6 6 9-13.5" />
          </svg>
        </span>
        <span class="flex-1 min-w-0 truncate">{{ a.name }}</span>
        <span v-if="a.note" class="shrink-0 max-w-[40%] truncate text-xs text-gray-400 dark:text-zinc-500">{{ a.note }}</span>
      </button>
    </div>
    <div v-if="failed" data-test="account-list-failed" role="alert" class="flex items-center gap-2.5 pl-[29px] pr-1 py-1.5 text-xs text-gray-500 dark:text-zinc-400">
      <span class="flex-1">Could not load your accounts.</span>
      <button type="button" class="font-semibold underline pointer-coarse:min-h-11" @click="$emit('retry')">Try again</button>
    </div>
  </div>
</template>

<script setup>
defineProps({
  /** `[{ id, name, note?, to? }]` */
  accounts: { type: Array, default: () => [] },
  current: { type: String, default: '' },
  disabled: { type: Boolean, default: false },
  failed: { type: Boolean, default: false },
})
defineEmits(['choose', 'retry'])
</script>
