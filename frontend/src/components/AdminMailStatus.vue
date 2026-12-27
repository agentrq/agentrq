<!--
  Copyright 2026 Contextual, Inc. https://agentrq.com
  This notice may not be modified or removed.
  SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial
-->

<template>
  <!-- Whether email goes out: a refused one is otherwise only a line in the server's log. -->
  <div data-test="mail-status" class="flex flex-col gap-3 py-5 border-b border-gray-100 dark:border-zinc-800">
    <p v-if="waiting" data-test="mail-waiting" role="status" class="text-xs/5 text-quiet">{{ SERVER_AWAY }}</p>
    <div v-else-if="loadError" role="alert" class="flex flex-col items-start gap-3">
      <p data-test="mail-error" class="text-xs/5 text-gray-700 dark:text-zinc-300">{{ loadError }}</p>
      <button type="button" data-test="mail-retry" :class="SECONDARY_BUTTON" @click="load">Try again</button>
    </div>
    <p v-else-if="status && !status.setUp" data-test="mail-not-set-up" role="note" class="text-xs/5 text-quiet">
      Email is not set up, so none is sent. Turn Enabled on and set a host below, save, and restart the server.
    </p>
    <template v-else-if="status">
      <div v-if="status.failingSince" data-test="mail-failing" role="alert"
        class="p-3 rounded-lg bg-amber-50 dark:bg-amber-500/10 border border-amber-200 dark:border-amber-500/30 text-xs/5 text-amber-800 dark:text-amber-200">
        <p class="font-bold">The last email did not go out.</p>
        <p class="mt-1">Sending has failed since {{ when(status.failingSince) }}, last at {{ when(status.lastFailedAt) }}. The mail server's answer:</p>
        <p data-test="mail-reason" class="mt-1 font-mono break-words">{{ status.reason }}</p>
      </div>
      <p v-else data-test="mail-ok" class="text-xs/5 text-quiet">No email has failed since the last one that went out.</p>
      <div class="flex flex-wrap items-center gap-3">
        <!-- Not type="email": inside the config's form, a half typed address would block its Save. -->
        <input v-if="!status.testAddress" v-model="to" type="text" inputmode="email" autocomplete="email" data-test="mail-test-to"
          aria-label="Address for the test email" placeholder="you@example.com" :class="[FIELD, 'w-full sm:w-64']" @keydown.enter.prevent="send" />
        <button type="button" data-test="mail-test" :disabled="sending || (!status.testAddress && !to.trim())" :class="SECONDARY_BUTTON" @click="send">
          {{ sending ? 'Sending…' : 'Send test email' }}
        </button>
        <p class="text-xs/5 text-quiet min-w-0 break-words">
          {{ status.testAddress ? `It goes to ${status.testAddress}.` : 'Root has no email address, so type one.' }}
          It is sent with the settings the server started with.
        </p>
      </div>
      <p v-if="sentTo" data-test="mail-sent" role="status" class="text-xs/5 text-gray-700 dark:text-zinc-300 break-words">
        The mail server took the test email for {{ sentTo }}.
      </p>
      <p v-if="sendError" data-test="mail-send-error" role="alert" :class="[ERROR, 'break-words']">{{ sendError }}</p>
    </template>
  </div>
</template>

<script setup>
import { onMounted, ref } from 'vue'
import { fetchAdminMailStatus, sendAdminTestEmail } from '../api'
import { SERVER_AWAY, useServerWait } from '../composables/useServerWait'
import { withClock } from '../composables/useTimeFormat'
import { ERROR, FIELD, SECONDARY_BUTTON } from '../utils/formStyles'

const emit = defineEmits(['signed-out'])

const status = ref(null)
const loadError = ref('')
const to = ref('')
const sending = ref(false)
const sentTo = ref('')
const sendError = ref('')
// The page tells the admin to restart the server, so the first read waits for it.
const { read, waiting } = useServerWait()

const when = (at) => new Date(at).toLocaleString([], withClock({ month: 'short', day: 'numeric', hour: '2-digit', minute: '2-digit' }))

async function load() {
  loadError.value = ''
  try {
    const answer = await read(fetchAdminMailStatus)
    if (answer === null) return emit('signed-out')
    status.value = answer
  } catch (err) {
    loadError.value = err.message
  }
}

async function send() {
  if (sending.value || (!status.value.testAddress && !to.value.trim())) return
  sending.value = true
  sentTo.value = ''
  sendError.value = ''
  try {
    const sent = await sendAdminTestEmail(to.value.trim())
    if (sent === null) return emit('signed-out')
    sentTo.value = sent.sentTo
  } catch (err) {
    sendError.value = err.message
  } finally {
    sending.value = false
  }
  // The test is a send like any other: it may have changed how things stand.
  await load()
}

onMounted(load)
</script>
