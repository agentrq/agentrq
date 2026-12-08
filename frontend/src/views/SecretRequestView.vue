<!--
  Copyright 2026 Contextual, Inc. https://agentrq.com
  This notice may not be modified or removed.
  SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial
-->

<!-- An agent's request for a secret, /secrets/request/:token: the link its
     question carries, single use, for the account it was made for only. The
     value typed here is saved to the account's secrets; the agent is told
     the name. Expired, used, another account's or unknown all read the same.
     Public, so a signed-out visitor is offered the sign-in and comes back. The
     token moves from the address bar to this tab's sessionStorage at once, so
     it survives the sign-in without passing through its redirect_url, and
     stays out of the history and the last page remembered. -->
<script setup>
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { answerSecretRequest, declineSecretRequest, fetchSecretRequest, fetchUser, getTask, getWorkspace } from '../api'
import { agentDisplayName } from '../composables/useAgentPicker'
import { HELP, PRIMARY_BUTTON, SECONDARY_BUTTON } from '../utils/formStyles'
import { requestMessageHtml, usedBySentence, valueError } from '../utils/secrets'
import FormField from '../components/FormField.vue'
import LoadingState from '../components/LoadingState.vue'
import SecretValueInput from '../components/SecretValueInput.vue'

const route = useRoute()
const router = useRouter()

const TOKEN_KEY = 'agentrq:secret-request-token'
const PAGE = '/secrets/request'

function storage(fn) {
  try {
    return fn(window.sessionStorage)
  } catch {
    return null
  }
}

// The link's token, kept for this tab, and the address bar without it.
function takeToken() {
  const fromLink = route.params.token
  if (!fromLink) return storage((s) => s.getItem(TOKEN_KEY)) || ''
  storage((s) => s.setItem(TOKEN_KEY, fromLink))
  router.replace(PAGE)
  return fromLink
}
const forget = () => storage((s) => s.removeItem(TOKEN_KEY))

// loading, signedOut, ready, saved, declined, gone or error.
const state = ref('loading')
let token = ''
const request = ref(null)
const workspace = ref(null)
const task = ref(null)
const value = ref('')
const touched = ref(false)
// 'save' or 'decline' while one is sent.
const busy = ref('')
const err = ref('')
const answer = ref(null)
const now = ref(Date.now())
let ticker = 0

const minutesLeft = computed(() => Math.ceil((new Date(request.value.expiresAt).getTime() - now.value) / 60000))
const expired = computed(() => state.value === 'ready' && minutesLeft.value <= 0)
const shownState = computed(() => (expired.value ? 'gone' : state.value))
const valueShown = computed(() => (touched.value ? valueError(value.value) : ''))
// The agent's words, without links or images: nothing here leads elsewhere.
const message = computed(() => requestMessageHtml(request.value.message))
// Who asks: the agent that wrote the question, by the name the task page gives it.
const asker = computed(() => {
  const asked = task.value?.messages?.find((m) => m.metadata?.mode === 'secret' && m.metadata.url?.endsWith(`/${token}`))
  const agent = asked?.agent || task.value?.chosenAgent
  return agent ? agentDisplayName(workspace.value, agent) : 'An agent'
})
const heading = computed(() => (workspace.value ? `${asker.value} in ${workspace.value.name} asks for a secret` : `${asker.value} asks for a secret`))
// Said under the field when the account keeps the name already.
const replaces = computed(() => {
  const r = request.value
  if (!r.exists) return ''
  const uses = r.usedBy.length ? `, used by ${usedBySentence(r.usedBy)}` : ''
  return `You already have ${r.name}. Saving replaces its value${uses}.`
})
const taskLink = computed(() => `/workspaces/${request.value.workspaceId}/tasks/${request.value.taskId}`)
const signInHref = computed(() => router.resolve({ path: '/login', query: { redirect_url: router.resolve(PAGE).href } }).href)

async function load() {
  state.value = 'loading'
  err.value = ''
  let signedIn
  try {
    signedIn = !!(await fetchUser())
  } catch {
    signedIn = false
  }
  if (!signedIn) {
    state.value = token ? 'signedOut' : 'gone'
    return
  }
  try {
    request.value = await fetchSecretRequest(token)
    state.value = 'ready'
  } catch (e) {
    if (e.status === 404) gone()
    else {
      err.value = reason(e)
      state.value = 'error'
    }
    return
  }
  // The workspace and task only add to the card; without them it still asks.
  const { workspaceId, taskId } = request.value
  getWorkspace(workspaceId).then((r) => { workspace.value = r.workspace }, () => {})
  getTask(workspaceId, taskId).then((r) => { task.value = r.task }, () => {})
}

// The server's reason, or plain words for a request that never reached it.
const reason = (e) => (e.status ? e.message : 'AgentRQ could not be reached. Check your connection.')

function gone() {
  value.value = ''
  forget()
  state.value = 'gone'
}

async function act(declining) {
  if (busy.value) return
  if (!declining) {
    touched.value = true
    if (valueShown.value) return
  }
  busy.value = declining ? 'decline' : 'save'
  err.value = ''
  try {
    answer.value = declining ? await declineSecretRequest(token) : await answerSecretRequest(token, value.value)
    value.value = ''
    forget()
    state.value = declining ? 'declined' : 'saved'
  } catch (e) {
    if (e.status === 404) gone()
    else err.value = reason(e)
  } finally {
    busy.value = ''
  }
}

function open() {
  token = takeToken()
  load()
}

// A second link opened on this page takes its place.
watch(() => route.params.token, (t) => { if (t) open() })

onMounted(() => {
  open()
  ticker = setInterval(() => { now.value = Date.now() }, 15000)
})
onBeforeUnmount(() => {
  clearInterval(ticker)
  value.value = ''
})
</script>

<template>
  <div class="grow flex items-start sm:items-center justify-center p-4 pt-[8vh] sm:pt-4 overflow-y-auto">
    <div class="w-full max-w-md bg-white dark:bg-zinc-900 border border-gray-200 dark:border-zinc-800 rounded-xl p-6 sm:p-8 space-y-5"
      data-test="secret-request" :data-state="shownState">
      <LoadingState v-if="shownState === 'loading'" label="Opening the request…" />

      <template v-else-if="shownState === 'signedOut'">
        <h1 class="text-xl font-black text-gray-900 dark:text-white leading-tight">An agent asks for a secret</h1>
        <p class="text-sm text-gray-500 dark:text-zinc-400">Sign in to see the request.</p>
        <a :href="signInHref" data-test="secret-request-sign-in" :class="PRIMARY_BUTTON">Sign in</a>
      </template>

      <template v-else-if="shownState === 'ready'">
        <div class="space-y-1">
          <h1 data-test="secret-request-heading" class="text-xl font-black text-gray-900 dark:text-white leading-tight break-words">{{ heading }}</h1>
          <p :class="HELP" class="min-w-0">
            <template v-if="task">On <RouterLink :to="taskLink" data-test="secret-request-for" class="underline break-words">{{ task.title }}</RouterLink> · </template>
            <span data-test="secret-request-expires">Expires in {{ minutesLeft }} min</span>
          </p>
        </div>
        <!-- Sanitised, its links and images taken out. -->
        <div v-if="request.message" data-test="secret-request-message" class="markdown-body text-sm text-gray-700 dark:text-zinc-300" v-html="message"></div>
        <div class="space-y-1">
          <p class="text-sm text-gray-700 dark:text-zinc-300">Saved as <span class="font-bold font-mono text-gray-900 dark:text-white break-all" data-test="secret-request-name">{{ request.name }}</span></p>
          <p data-test="secret-request-private" :class="HELP">The agent gets the name, never the value.</p>
        </div>
        <form class="space-y-4" @submit.prevent="act(false)">
          <FormField v-slot="f" label="Value" required :error="valueShown" :description="replaces">
            <SecretValueInput :id="f.id" v-model="value" :described-by="f.describedBy" :invalid="f.invalid" autofocus
              @update:model-value="touched = true" />
          </FormField>
          <p v-if="err" data-test="secret-request-error" class="text-sm text-red-600 dark:text-red-400">{{ err }}</p>
          <div class="flex flex-col-reverse sm:flex-row sm:justify-end gap-2">
            <button type="button" data-test="secret-request-decline" :disabled="!!busy" :class="SECONDARY_BUTTON" @click="act(true)">{{ busy === 'decline' ? 'Declining…' : 'Decline' }}</button>
            <button type="submit" data-test="secret-request-save" :disabled="!!busy" :class="PRIMARY_BUTTON">{{ busy === 'save' ? 'Saving…' : 'Save' }}</button>
          </div>
        </form>
      </template>

      <template v-else-if="shownState === 'saved'">
        <h1 data-test="secret-request-done" class="text-xl font-black text-gray-900 dark:text-white leading-tight">Saved as <span class="font-mono [overflow-wrap:anywhere]">{{ answer.name }}</span></h1>
        <RouterLink :to="taskLink" data-test="secret-request-task" :class="PRIMARY_BUTTON">Back to the task</RouterLink>
      </template>

      <template v-else-if="shownState === 'declined'">
        <h1 class="text-xl font-black text-gray-900 dark:text-white leading-tight">Declined</h1>
        <p data-test="secret-request-done" class="text-sm text-gray-500 dark:text-zinc-400">
          The agent is told you declined.<template v-if="!answer.agentWaiting"> It had stopped waiting, so it may ask again.</template>
        </p>
        <RouterLink :to="taskLink" data-test="secret-request-task" :class="PRIMARY_BUTTON">Back to the task</RouterLink>
      </template>

      <template v-else-if="shownState === 'gone'">
        <h1 class="text-xl font-black text-gray-900 dark:text-white leading-tight">Link no longer valid</h1>
        <p data-test="secret-request-gone" class="text-sm text-gray-500 dark:text-zinc-400">This link has expired or was already used. Ask the agent to request it again.</p>
        <RouterLink to="/" class="inline-flex text-[11px] font-black uppercase tracking-widest text-gray-700 dark:text-zinc-200 underline">Go to AgentRQ</RouterLink>
      </template>

      <template v-else>
        <h1 class="text-xl font-black text-gray-900 dark:text-white leading-tight">Couldn't open the request</h1>
        <p data-test="secret-request-error" class="text-sm text-red-600 dark:text-red-400">{{ err }}</p>
        <button type="button" data-test="secret-request-retry" :class="SECONDARY_BUTTON" @click="load">Try again</button>
      </template>
    </div>
  </div>
</template>
