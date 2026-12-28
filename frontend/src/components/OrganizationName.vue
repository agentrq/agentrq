<!--
  Copyright 2026 Contextual, Inc. https://agentrq.com
  This notice may not be modified or removed.
  SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial
-->

<!-- The name of the account worked on, above the page or in the desktop title
     bar. A click lists the accounts, as the profile menu does. -->
<template>
  <!-- Under everything that covers the window, which stands at 50 or more;
       while open, over the notice at the top of a page. -->
  <div v-click-outside="() => (open = false)" class="min-w-0" :class="open ? 'z-[70]' : 'z-10'">
    <button type="button" data-test="organization-name" :title="name" :aria-label="`${name}, switch account`"
            aria-haspopup="menu" :aria-expanded="open" @click="toggle"
            class="max-w-full flex items-center gap-1 h-7 px-2 rounded-md text-xs font-semibold text-gray-700 dark:text-zinc-200 hover:bg-gray-200 dark:hover:bg-zinc-800 transition-colors outline-none focus-visible:ring-2 focus-visible:ring-gray-300 dark:focus-visible:ring-zinc-600"
            :class="open ? 'bg-gray-200 dark:bg-zinc-800' : ''">
      <span class="truncate max-w-72">{{ name }}</span>
      <svg class="w-3.5 h-3.5 shrink-0 text-gray-400 dark:text-zinc-500" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2" aria-hidden="true"><path stroke-linecap="round" stroke-linejoin="round" d="M8.25 15L12 18.75 15.75 15m-7.5-6L12 5.25 15.75 9" /></svg>
    </button>
    <div v-if="open" role="menu" data-test="organization-menu"
         :class="['absolute top-full mt-1 w-64 z-[220] p-1 bg-white dark:bg-zinc-900 border border-gray-200/80 dark:border-zinc-700/70 rounded-xl shadow-[0_12px_32px_-8px_rgba(0,0,0,0.18)] dark:shadow-[0_12px_32px_-8px_rgba(0,0,0,0.6)]', alignRight ? 'right-0' : 'left-0']">
      <p v-if="!accounts.length && !failed" data-test="organization-loading" class="px-3 py-2 text-xs text-gray-500 dark:text-zinc-400">Loading…</p>
      <AccountList :accounts="accounts" :current="current" :disabled="disabled" :failed="failed"
                   @choose="choose" @retry="$emit('open')" />
    </div>
  </div>
</template>

<script setup>
import { ref } from 'vue'
import AccountList from './AccountList.vue'
import { useMenuEscape } from '../composables/useMenuEscape'

defineProps({
  name: { type: String, required: true },
  accounts: { type: Array, default: () => [] },
  current: { type: String, default: '' },
  disabled: { type: Boolean, default: false },
  failed: { type: Boolean, default: false },
  /** At the right end of a bar, the list opens leftwards. */
  alignRight: { type: Boolean, default: false },
})
const emit = defineEmits(['open', 'choose'])

const open = ref(false)
useMenuEscape(() => open.value, () => { open.value = false })

function toggle() {
  open.value = !open.value
  // Read again, as the profile menu does when it opens.
  if (open.value) emit('open')
}

function choose(account) {
  open.value = false
  emit('choose', account)
}
</script>
