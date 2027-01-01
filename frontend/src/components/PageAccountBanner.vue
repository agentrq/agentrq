<!--
  Copyright 2027 Contextual, Inc. https://agentrq.com
  This notice may not be modified or removed.
  SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial
-->

<template>
  <div v-if="refusal" data-test="page-account-refused" role="alert"
    class="flex items-center justify-center gap-2 px-4 py-1.5 text-xs text-center bg-amber-50 dark:bg-amber-500/10 border-b border-amber-200 dark:border-amber-500/30 text-amber-800 dark:text-amber-200">
    <span>{{ refusal === ACCOUNT_NOT_ALLOWED ? 'You can no longer work in this account.' : 'This tab still shows another account.' }}</span>
    <button type="button" class="font-semibold underline" @click="reload">Reload</button>
    <button v-if="refusal === ACCOUNT_NOT_ALLOWED" type="button" class="font-semibold underline" @click="ownAccount">
      Go to your own account
    </button>
  </div>
</template>

<script setup>
/**
 * Said in place of a page that loads for ever: the server no longer answers it,
 * as it shows another account than the one worked on. It is never reloaded by
 * itself, which could lose a draft.
 */
import { switchAccount } from '../composables/useAccountSwitch'
import { forgetWorkerCaches } from '../composables/useForgetPerson'
import { ACCOUNT_NOT_ALLOWED, refusal } from '../utils/pageAccount'

const props = defineProps({
  env: { type: Object, default: () => ({ caches: globalThis.caches, location: globalThis.location }) },
})

// A read answered from the worker's cache would bring the same page back.
async function reload() {
  await forgetWorkerCaches(props.env)
  props.env.location.reload()
}

// Refused, a reload alone would be refused again. A switch that fails too
// brings the page back with this notice, to try again.
const ownAccount = () => switchAccount('', { env: props.env }).catch(reload)
</script>
