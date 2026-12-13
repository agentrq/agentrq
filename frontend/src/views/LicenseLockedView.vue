<!--
  Copyright 2026 Contextual, Inc. https://agentrq.com
  This notice may not be modified or removed.
  SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial
-->

<template>
  <div class="fixed inset-0 z-50 flex items-center justify-center p-4 bg-zinc-50 dark:bg-zinc-950">
    <div data-test="license-locked" role="alert" :class="[FORM_CARD, 'w-full max-w-md p-8 text-center']">
      <h1 class="text-lg font-black text-gray-900 dark:text-zinc-100">This server is locked</h1>
      <p class="mt-2 text-sm text-gray-600 dark:text-zinc-300">{{ lockMessage }}</p>
      <p class="mt-2 text-xs text-gray-500 dark:text-zinc-400">
        Your work is kept. Everything opens again once the admin saves a license key that holds.
      </p>
      <p v-if="checked" data-test="still-locked" class="mt-3 text-xs text-amber-700 dark:text-amber-300">Still locked.</p>
      <button type="button" data-test="try-again" :class="[PRIMARY_BUTTON, 'mt-6']" :disabled="checking" @click="tryAgain">Try again</button>
    </div>
  </div>
</template>

<script setup>
/** In place of every page while the server's license is locked. */
import { ref } from 'vue'
import { fetchLicenseNotice } from '../api'
import { FORM_CARD, PRIMARY_BUTTON } from '../utils/formStyles'
import { lockMessage } from '../utils/licenseLock'

const props = defineProps({
  /** Opens the app afresh, once the lock has lifted. */
  reopen: { type: Function, default: () => window.location.assign(`${(window.__AGENTRQ_BASE_PATH__ || '').replace(/\/$/, '')}/`) },
})

const checking = ref(false)
const checked = ref(false)

async function tryAgain() {
  checking.value = true
  try {
    const notice = await fetchLicenseNotice().catch(() => ({ locked: true }))
    if (!notice?.locked) return props.reopen()
    if (notice.message) lockMessage.value = notice.message
    checked.value = true
  } finally {
    checking.value = false
  }
}
</script>
