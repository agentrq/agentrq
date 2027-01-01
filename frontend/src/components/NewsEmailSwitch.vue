<!--
  Copyright 2027 Contextual, Inc. https://agentrq.com
  This notice may not be modified or removed.
  SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial
-->

<!-- Whether the account is emailed news: off until turned on or, where the server
     says newsToAll, on until turned off, for all that its team writes. -->
<template>
  <section v-if="!closed || toAll" data-test="news-email" class="min-w-0 space-y-2">
    <h2 :class="LABEL">{{ toAll ? 'Emails from our team' : 'Email' }}</h2>
    <label class="flex items-center justify-between gap-4 p-4 bg-gray-50 dark:bg-zinc-800/50 rounded-sm cursor-pointer">
      <span id="news-email-name" class="text-xs font-bold text-gray-700 dark:text-zinc-200">{{ toAll ? 'News, tips and questions about AgentRQ' : 'News about new features' }}</span>
      <ToggleSwitch :model-value="on" :disabled="!read || saving" aria-labelledby="news-email-name" data-test="news-email-switch" @update:model-value="save" />
    </label>
    <p v-if="waiting" role="status" :class="HELP">{{ SERVER_AWAY }}</p>
    <p v-else-if="failed" role="alert" :class="ERROR">Could not read this setting.</p>
    <p v-if="toAll" :class="HELP">On until you turn it off. Emails that your account needs come either way: about signing in, invitations, payments, the end of a trial, the deletion of data, terms, security and changes to the service.</p>
    <p v-else :class="HELP">Off unless you turn it on. Emails about terms, security and changes to the service come either way.</p>
  </section>
</template>

<script setup>
import { onMounted, ref } from 'vue'
import { fetchAccountSettings, updateAccountSettings } from '../api'
import { SERVER_AWAY, useServerWait } from '../composables/useServerWait'
import { useToasts } from '../composables/useToasts'
import { ERROR, HELP, LABEL } from '../utils/formStyles'
import ToggleSwitch from './ToggleSwitch.vue'

// A closed account is sent no news and may save no settings. Where the switch is
// for the team's emails too, which it does get, the add-on leaves the saving open.
defineProps({ closed: { type: Boolean, default: false } })
const { notifyError } = useToasts()
const { read: reading, waiting } = useServerWait()
const on = ref(false)
const toAll = ref(false)
const read = ref(false)
const failed = ref(false)
const saving = ref(false)

const show = (answer) => {
  on.value = answer.settings.email.news === 'on'
  toAll.value = !!answer.newsToAll
}

onMounted(async () => {
  try {
    show(await reading(fetchAccountSettings))
    read.value = true
  } catch {
    failed.value = true
  }
})

// Moved only by the server's answer.
async function save(next) {
  saving.value = true
  try {
    show(await updateAccountSettings({ email: { news: next ? 'on' : 'off' } }))
  } catch (e) {
    notifyError(e?.message || 'Failed to save account settings')
  } finally {
    saving.value = false
  }
}
</script>
