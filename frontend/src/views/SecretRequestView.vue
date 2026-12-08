<!--
  Copyright 2026 Contextual, Inc. https://agentrq.com
  This notice may not be modified or removed.
  SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial
-->

<!-- An agent's request for a secret, /secrets/request/:token: the link its
     question carries, single use, for the account it was made for only. The
     value typed here is saved to the account's secrets; the agent is told
     the name. Expired, used, another account's or unknown all read the same. -->
<script setup>
import { computed, onBeforeUnmount, onMounted, ref } from 'vue'
import { useRoute } from 'vue-router'
import { answerSecretRequest, declineSecretRequest, fetchSecretRequest, getWorkspace } from '../api'
import { renderMarkdown } from '../utils/markdown'
import { HELP, PRIMARY_BUTTON, SECONDARY_BUTTON } from '../utils/formStyles'
import { usedBySentence, valueError } from '../utils/secrets'
import FormField from '../components/FormField.vue'
import LoadingState from '../components/LoadingState.vue'
import SecretValueInput from '../components/SecretValueInput.vue'

const route = useRoute()
const token = route.params.token

// loading, ready, saved, declined, gone or error.
const state = ref('loading')
const request = ref(null)
const workspaceName = ref('')
const value = ref('')
const touched = ref(false)
const busy = ref(false)
const err = ref('')
const answer = ref(null)
const now = ref(Date.now())
let ticker = 0

const minutesLeft = computed(() => Math.ceil((new Date(request.value.expiresAt).getTime() - now.value) / 60000))
const expired = computed(() => state.value === 'ready' && minutesLeft.value <= 0)
const shownState = computed(() => (expired.value ? 'gone' : state.value))
const valueShown = computed(() => (touched.value ? valueError(value.value) : ''))
const message = computed(() => renderMarkdown(request.value.message))
// Said under the field when the account keeps the name already.
const replaces = computed(() => {
  const r = request.value
  if (!r.exists) return ''
  const uses = r.usedBy.length ? `, used by ${usedBySentence(r.usedBy)}` : ''
  return `You already have ${r.name}. Saving replaces its value${uses}.`
})
const taskLink = computed(() => `/workspaces/${request.value.workspaceId}/tasks/${request.value.taskId}`)

async function load() {
  try {
    request.value = await fetchSecretRequest(token)
    state.value = 'ready'
  } catch (e) {
    if (e.status === 404) state.value = 'gone'
    else {
      err.value = e.message
      state.value = 'error'
    }
    return
  }
  // The workspace's name only adds to the card; without it the card still asks.
  getWorkspace(request.value.workspaceId).then((w) => { workspaceName.value = w.name }, () => {})
}

async function act(declining) {
  touched.value = true
  if (busy.value || (!declining && valueShown.value)) return
  busy.value = true
  err.value = ''
  try {
    answer.value = declining ? await declineSecretRequest(token) : await answerSecretRequest(token, value.value)
    value.value = ''
    state.value = declining ? 'declined' : 'saved'
  } catch (e) {
    if (e.status === 404) state.value = 'gone'
    else err.value = e.message
  } finally {
    busy.value = false
  }
}

onMounted(() => {
  load()
  ticker = setInterval(() => { now.value = Date.now() }, 15000)
})
onBeforeUnmount(() => clearInterval(ticker))
</script>

<template>
  <div class="grow flex items-start sm:items-center justify-center p-4 pt-[8vh] sm:pt-4 overflow-y-auto">
    <div class="w-full max-w-md bg-white dark:bg-zinc-900 border border-gray-200 dark:border-zinc-800 rounded-xl p-6 sm:p-8 space-y-5"
      data-test="secret-request" :data-state="shownState">
      <LoadingState v-if="shownState === 'loading'" label="Opening the request…" />

      <template v-else-if="shownState === 'ready'">
        <div class="space-y-1">
          <h1 class="text-xl font-black text-gray-900 dark:text-white leading-tight">
            {{ workspaceName ? `An agent in ${workspaceName} asks for a secret` : 'An agent asks for a secret' }}
          </h1>
          <p data-test="secret-request-expires" :class="HELP">Expires in {{ minutesLeft }} min</p>
        </div>
        <!-- renderMarkdown sanitises the agent's text. -->
        <div v-if="request.message" data-test="secret-request-message" class="markdown-body text-sm text-gray-700 dark:text-zinc-300" v-html="message"></div>
        <p class="text-sm font-bold font-mono text-gray-900 dark:text-white break-all" data-test="secret-request-name">{{ request.name }}</p>
        <form class="space-y-4" @submit.prevent="act(false)">
          <FormField v-slot="f" label="Value" required :error="valueShown" :description="replaces">
            <SecretValueInput :id="f.id" v-model="value" :described-by="f.describedBy" :invalid="f.invalid" autofocus
              @update:model-value="touched = true" />
          </FormField>
          <p v-if="err" data-test="secret-request-error" class="text-sm text-red-600 dark:text-red-400">{{ err }}</p>
          <div class="flex flex-col-reverse sm:flex-row sm:justify-end gap-2">
            <button type="button" data-test="secret-request-decline" :disabled="busy" :class="SECONDARY_BUTTON" @click="act(true)">Decline</button>
            <button type="submit" data-test="secret-request-save" :disabled="busy" :class="PRIMARY_BUTTON">{{ busy ? 'Saving…' : 'Save to my secrets' }}</button>
          </div>
        </form>
      </template>

      <template v-else-if="shownState === 'saved' || shownState === 'declined'">
        <h1 class="text-xl font-black text-gray-900 dark:text-white leading-tight">{{ shownState === 'saved' ? 'Saved' : 'Declined' }}</h1>
        <p data-test="secret-request-done" class="text-sm text-gray-500 dark:text-zinc-400">
          <template v-if="shownState === 'saved'">The agent gets the name <span class="font-mono font-semibold text-gray-900 dark:text-white">{{ answer.name }}</span>, never the value.</template>
          <template v-else>The agent is told you declined.</template>
          <template v-if="!answer.agentWaiting"> It had stopped waiting, so it may ask again.</template>
        </p>
        <RouterLink :to="taskLink" data-test="secret-request-task" :class="PRIMARY_BUTTON">Back to the task</RouterLink>
      </template>

      <template v-else-if="shownState === 'gone'">
        <h1 class="text-xl font-black text-gray-900 dark:text-white leading-tight">Link no longer valid</h1>
        <p data-test="secret-request-gone" class="text-sm text-gray-500 dark:text-zinc-400">This link has expired or was already used. Ask the agent to request it again.</p>
        <RouterLink to="/" class="inline-flex text-[11px] font-black uppercase tracking-widest text-gray-700 dark:text-zinc-200 underline">Go to AgentRQ</RouterLink>
      </template>

      <p v-else data-test="secret-request-error" class="text-sm text-red-600 dark:text-red-400">{{ err }}</p>
    </div>
  </div>
</template>
