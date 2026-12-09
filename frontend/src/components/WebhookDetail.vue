<!--
  Copyright 2026 Contextual, Inc. https://agentrq.com
  This notice may not be modified or removed.
  SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial
-->

<!-- One webhook: its switch and actions, its signing secret, why it is off
     if it was turned off for failing, and its delivery log. -->
<template>
  <div data-test="webhook-detail" class="space-y-6 animate-in fade-in slide-in-from-bottom-2 duration-300">
    <LoadingState v-if="loading" class="py-12" label="Loading the webhook…" />
    <div v-else-if="!webhook" data-test="webhook-missing" class="py-12 text-center space-y-3">
      <p class="text-xs text-gray-500 dark:text-zinc-400">This webhook could not be loaded. It may have been deleted.</p>
      <button type="button" :class="SECONDARY_BUTTON" @click="emit('back')">Back to webhooks</button>
    </div>
    <template v-else>
      <!-- Header: where it sends, then its switch and actions, which wrap
           under the URL on a phone. -->
      <div class="space-y-3">
        <div class="flex items-start gap-2 min-w-0">
          <button type="button" data-test="webhook-back" aria-label="Back to webhooks" title="Back to webhooks" :class="[ICON_BUTTON, '-ml-2 shrink-0']" @click="emit('back')">
            <svg class="w-4 h-4" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2" aria-hidden="true"><path stroke-linecap="round" stroke-linejoin="round" d="M15 19l-7-7 7-7" /></svg>
          </button>
          <div class="min-w-0 flex-1 pt-1">
            <h3 data-test="webhook-title" class="font-mono text-sm font-bold text-gray-900 dark:text-white break-all leading-snug">{{ webhook.url }}</h3>
            <p v-if="webhook.description" class="text-xs text-gray-600 dark:text-zinc-400 mt-1 break-words">{{ webhook.description }}</p>
            <p class="flex items-center gap-1.5 mt-1.5 text-[11px] font-bold" :class="STATE_STYLES[state].text">
              <span class="w-2 h-2 rounded-full" :class="STATE_STYLES[state].dot" aria-hidden="true"></span>
              <span data-test="webhook-state">{{ STATE_LABELS[state] }}</span>
            </p>
          </div>
        </div>

        <div v-if="!readOnly" class="flex flex-wrap items-center gap-x-3 gap-y-2 sm:pl-8">
          <label class="flex items-center gap-2 cursor-pointer">
            <ToggleSwitch data-test="webhook-enabled" :model-value="webhook.enabled" :disabled="!!busy" aria-label="Send events" @update:model-value="setEnabled" />
            <span class="text-[11px] font-bold text-gray-700 dark:text-zinc-200 w-20">{{ busy === 'toggle' ? (webhook.enabled ? 'Turning off…' : 'Checking…') : webhook.enabled ? 'Sending' : 'Not sending' }}</span>
          </label>
          <div class="flex items-center gap-2 ml-auto">
            <button type="button" data-test="webhook-test" :disabled="!webhook.enabled || !!busy" :class="COMPACT_SECONDARY_BUTTON"
                    :title="webhook.enabled ? 'Send a webhook.tested event' : 'Turn the webhook on to send a test event'" @click="sendTest">
              <svg class="w-3.5 h-3.5" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2" aria-hidden="true"><path stroke-linecap="round" stroke-linejoin="round" d="M12 19l9 2-9-18-9 18 9-2zm0 0v-8" /></svg>
              {{ busy === 'test' ? 'Sending…' : 'Send test event' }}
            </button>
            <button type="button" data-test="webhook-edit" aria-label="Edit webhook" title="Edit webhook" :class="ICON_BUTTON" @click="emit('edit', webhook)">
              <svg class="w-4 h-4" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2" aria-hidden="true"><path stroke-linecap="round" stroke-linejoin="round" d="M15.232 5.232l3.536 3.536m-2.036-5.036a2.5 2.5 0 113.536 3.536L6.5 21.036H3v-3.572L16.732 3.732z" /></svg>
            </button>
            <button type="button" data-test="webhook-delete" aria-label="Delete webhook" title="Delete webhook" :disabled="!!busy"
                    :class="[ICON_BUTTON, 'hover:!text-red-500 hover:!bg-red-50 dark:hover:!bg-red-500/10']" @click="confirmDelete = true">
              <svg class="w-4 h-4" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2" aria-hidden="true"><path stroke-linecap="round" stroke-linejoin="round" d="M19 7l-.867 12.142A2 2 0 0116.138 21H7.862a2 2 0 01-1.995-1.858L5 7m5 4v6m4-6v6m1-10V4a1 1 0 00-1-1h-4a1 1 0 00-1 1v3M4 7h16" /></svg>
            </button>
          </div>
        </div>

        <!-- Turning it on checks the endpoint; what the check found, here. -->
        <p v-if="checkError" data-test="webhook-check-error" role="alert" :class="[BANNER, 'bg-red-50 dark:bg-red-500/10 border-red-200 dark:border-red-500/30 text-red-700 dark:text-red-300']">
          <svg class="w-4 h-4 shrink-0 mt-px" viewBox="0 0 20 20" fill="currentColor" aria-hidden="true"><path fill-rule="evenodd" d="M18 10a8 8 0 1 1-16 0 8 8 0 0 1 16 0Zm-8-5a.75.75 0 0 1 .75.75v4.5a.75.75 0 0 1-1.5 0v-4.5A.75.75 0 0 1 10 5Zm0 10a1 1 0 1 0 0-2 1 1 0 0 0 0 2Z" clip-rule="evenodd" /></svg>
          <span><strong>Not turned on.</strong> {{ checkError }}</span>
        </p>
      </div>

      <div v-if="state === 'disabled'" data-test="webhook-failing-banner" :class="[BANNER, 'bg-red-50 dark:bg-red-500/10 border-red-200 dark:border-red-500/30 text-red-800 dark:text-red-200']">
        <svg class="w-4 h-4 shrink-0 mt-px" viewBox="0 0 20 20" fill="currentColor" aria-hidden="true"><path fill-rule="evenodd" d="M8.485 2.495c.673-1.167 2.357-1.167 3.03 0l6.28 10.875c.673 1.167-.17 2.625-1.516 2.625H3.72c-1.347 0-2.189-1.458-1.515-2.625L8.485 2.495ZM10 5a.75.75 0 0 1 .75.75v3.5a.75.75 0 0 1-1.5 0v-3.5A.75.75 0 0 1 10 5Zm0 9a1 1 0 1 0 0-2 1 1 0 0 0 0 2Z" clip-rule="evenodd" /></svg>
        <span>
          <strong>Turned off after failing for a day.</strong>
          Every delivery failed<template v-if="webhook.failingSince"> from {{ when(webhook.failingSince) }}</template>, so AgentRQ stopped sending and emailed you.
          Fix the endpoint, then turn it back on: that checks the endpoint again. The log below shows what it answered.
        </span>
      </div>
      <div v-else-if="state === 'failing'" data-test="webhook-failing-banner" :class="[BANNER, 'bg-amber-50 dark:bg-amber-500/10 border-amber-200 dark:border-amber-500/30 text-amber-800 dark:text-amber-200']">
        <svg class="w-4 h-4 shrink-0 mt-px" viewBox="0 0 20 20" fill="currentColor" aria-hidden="true"><path fill-rule="evenodd" d="M8.485 2.495c.673-1.167 2.357-1.167 3.03 0l6.28 10.875c.673 1.167-.17 2.625-1.516 2.625H3.72c-1.347 0-2.189-1.458-1.515-2.625L8.485 2.495ZM10 5a.75.75 0 0 1 .75.75v3.5a.75.75 0 0 1-1.5 0v-3.5A.75.75 0 0 1 10 5Zm0 9a1 1 0 1 0 0-2 1 1 0 0 0 0 2Z" clip-rule="evenodd" /></svg>
        <span>
          <strong>Failing since {{ when(webhook.failingSince) }}.</strong>
          Deliveries are retried. If none succeeds within a day of then, the webhook is turned off and you are emailed.
        </span>
      </div>

      <!-- The signing secret. Unlike a hook's token it is kept sealed, not
           hashed, since every delivery is signed with it, so it can be shown again. -->
      <section data-test="webhook-secret" :class="CARD" class="space-y-3">
        <div class="flex items-center justify-between gap-3">
          <h4 :class="HEADING">Signing secret</h4>
          <button v-if="!readOnly" type="button" data-test="webhook-rotate" :disabled="!!busy" class="text-[11px] font-bold text-gray-600 dark:text-zinc-300 hover:text-gray-900 dark:hover:text-white underline disabled:opacity-30" @click="confirmRotate = true">Rotate</button>
        </div>
        <p v-if="notice" data-test="webhook-secret-notice" :class="[BANNER, 'bg-amber-50 dark:bg-amber-500/10 border-amber-200 dark:border-amber-500/30 text-amber-800 dark:text-amber-200']">
          <svg class="w-4 h-4 shrink-0 mt-px" viewBox="0 0 20 20" fill="currentColor" aria-hidden="true"><path fill-rule="evenodd" d="M8.485 2.495c.673-1.167 2.357-1.167 3.03 0l6.28 10.875c.673 1.167-.17 2.625-1.516 2.625H3.72c-1.347 0-2.189-1.458-1.515-2.625L8.485 2.495ZM10 5a.75.75 0 0 1 .75.75v3.5a.75.75 0 0 1-1.5 0v-3.5A.75.75 0 0 1 10 5Zm0 9a1 1 0 1 0 0-2 1 1 0 0 0 0 2Z" clip-rule="evenodd" /></svg>
          <span>{{ notice }}</span>
        </p>
        <div v-if="secret" class="flex items-stretch gap-2">
          <CopyField :value="secret" label="Signing secret" copy-label="Copy the secret" input-test="webhook-secret-value" class="flex-1 min-w-0" />
          <button type="button" data-test="webhook-hide" :class="[COMPACT_SECONDARY_BUTTON, 'shrink-0 w-20 !px-0']" @click="hide">Hide</button>
        </div>
        <div v-else class="flex items-stretch gap-2">
          <code data-test="webhook-secret-masked" class="flex-1 min-w-0 flex items-center px-3 py-2.5 rounded-sm bg-gray-50 dark:bg-zinc-800/50 border border-gray-200 dark:border-zinc-700 text-xs font-mono text-gray-500 dark:text-zinc-400 truncate">whsec_••••••••••••••••••••••••</code>
          <button v-if="!readOnly" type="button" data-test="webhook-reveal" :disabled="busy === 'reveal'" :class="[COMPACT_SECONDARY_BUTTON, 'shrink-0 w-20 !px-0']" @click="reveal">Reveal</button>
        </div>
        <p :class="HELP">
          Check each delivery's <code class="font-mono">webhook-signature</code> with it.
          <template v-if="rotatedUntil"> The previous secret also signs every delivery until <span data-test="webhook-previous-expires" class="font-semibold text-gray-700 dark:text-zinc-200">{{ when(rotatedUntil) }}</span>.</template>
          <template v-if="readOnly"> Reveal it on the parent workspace's settings.</template>
        </p>
      </section>

      <section :class="CARD" class="space-y-2">
        <h4 :class="HEADING">Events</h4>
        <div data-test="webhook-detail-events" class="flex flex-wrap gap-1.5">
          <span v-for="e in webhook.events" :key="e" :class="CHIP">{{ e === ALL_EVENTS ? 'All events' : e }}</span>
        </div>
      </section>

      <WebhookDeliveries ref="log" :workspace-id="workspaceId" :webhook-id="webhook.id" :enabled="webhook.enabled" :read-only="readOnly" />

      <DeleteModal :show="confirmDelete" title="Delete webhook" confirm-label="Delete"
                   :message="`Delete the webhook to ${webhook.url}? It stops being sent events at once, and its delivery log is deleted.`"
                   @close="confirmDelete = false" @confirm="remove" />
      <DeleteModal :show="confirmRotate" title="Rotate the signing secret?" confirm-label="Rotate"
                   message="Deliveries are signed with a new secret from now on. The old one keeps signing beside it for 24 hours, so your endpoint can switch to the new one without missing a message."
                   @close="confirmRotate = false" @confirm="rotate" />
    </template>
  </div>
</template>

<script setup>
import { computed, ref, watch } from 'vue'
import { deleteWebhook, getWebhook, revealWebhookSecret, rotateWebhookSecret, testWebhook, updateWebhook } from '../api'
import CopyField from './CopyField.vue'
import DeleteModal from './DeleteModal.vue'
import LoadingState from './LoadingState.vue'
import ToggleSwitch from './ToggleSwitch.vue'
import WebhookDeliveries from './WebhookDeliveries.vue'
import { useToasts } from '../composables/useToasts'
import { onWebMCPChange } from '../composables/useWebMCPChanges'
import { COMPACT_SECONDARY_BUTTON, HELP, SECONDARY_BUTTON } from '../utils/formStyles'
import { ALL_EVENTS, STATE_LABELS, STATE_STYLES, refusalMessage, webhookState, when } from '../utils/webhooks'

const props = defineProps({
  workspaceId: { type: String, required: true },
  webhookId: { type: String, required: true },
  readOnly: Boolean,
  // The secret the create answered, shown at once with a notice to copy it.
  freshSecret: { type: String, default: '' },
})
const emit = defineEmits(['back', 'edit', 'changed', 'deleted'])

const CARD = 'rounded-sm border border-gray-100 dark:border-zinc-800 p-4'
const HEADING = 'text-[10px] font-bold text-gray-400 dark:text-zinc-500 uppercase tracking-widest'
const BANNER = 'flex items-start gap-2 px-3 py-2.5 rounded-sm border text-xs leading-relaxed'
const CHIP = 'px-1.5 py-0.5 rounded-sm text-[10px] font-mono font-semibold bg-gray-100 dark:bg-zinc-800 text-gray-700 dark:text-zinc-300 border border-gray-200 dark:border-zinc-700'
const ICON_BUTTON = 'p-2 rounded-sm text-gray-400 dark:text-zinc-500 hover:text-gray-900 dark:hover:text-white hover:bg-gray-100 dark:hover:bg-zinc-800 transition-colors disabled:opacity-30 outline-none focus-visible:ring-2 focus-visible:ring-gray-900/20 dark:focus-visible:ring-white/25'

const { notifyError, notifySuccess } = useToasts()

const webhook = ref(null)
const loading = ref(true)
// What is running: toggle, test, reveal, rotate or delete; '' for nothing.
const busy = ref('')
const checkError = ref('')
const secret = ref('')
const notice = ref('')
const confirmDelete = ref(false)
const confirmRotate = ref(false)
const log = ref(null)

const state = computed(() => webhookState(webhook.value))
// Shown only while it still signs: the server keeps the time after it passes.
const rotatedUntil = computed(() => {
  const at = webhook.value.previousSecretExpiresAt
  return at && new Date(at) > new Date() ? at : ''
})

async function load({ quiet = false } = {}) {
  if (!quiet) loading.value = true
  try {
    webhook.value = (await getWebhook(props.workspaceId, props.webhookId)).webhook
  } catch (err) {
    // A quiet read keeps what is shown, unless the webhook is gone.
    if (!quiet || err.status === 404) webhook.value = null
    notifyError(err.message)
  } finally {
    loading.value = false
  }
}

watch(() => props.webhookId, async () => {
  secret.value = props.freshSecret
  notice.value = props.freshSecret ? 'Copy it now and give it to your endpoint. You can reveal it again here later.' : ''
  checkError.value = ''
  await load()
}, { immediate: true })

/** Runs one change, its refusal shown as a toast unless `onError` takes it; its answer, or null. */
async function act(kind, fn, onError = (err) => notifyError(err.message)) {
  busy.value = kind
  try {
    return await fn()
  } catch (err) {
    onError(err)
    return null
  } finally {
    busy.value = ''
  }
}

function changed(w) {
  webhook.value = w
  emit('changed', w)
}

async function setEnabled(enabled) {
  checkError.value = ''
  const res = await act('toggle', () => updateWebhook(props.workspaceId, webhook.value.id, { enabled }), (err) => { checkError.value = refusalMessage(err) })
  if (!res) return
  changed(res.webhook)
  notifySuccess(enabled ? 'Turned on: the endpoint passed its check.' : 'Turned off: no events are sent to it.')
}

async function sendTest() {
  if (!(await act('test', () => testWebhook(props.workspaceId, webhook.value.id)))) return
  notifySuccess('Test event queued.')
  // Sent either way: a log that cannot be read just now stays as it was.
  await log.value.reload().catch(() => {})
}

async function reveal() {
  const res = await act('reveal', () => revealWebhookSecret(props.workspaceId, webhook.value.id))
  if (res) secret.value = res.webhook.secret
}

function hide() {
  secret.value = ''
  notice.value = ''
}

async function rotate() {
  confirmRotate.value = false
  const res = await act('rotate', () => rotateWebhookSecret(props.workspaceId, webhook.value.id))
  if (!res) return
  const { secret: next, ...rest } = res.webhook
  changed(rest)
  secret.value = next
  notice.value = `New secret made. Give it to your endpoint: the old one keeps signing until ${when(rest.previousSecretExpiresAt)}.`
}

async function remove() {
  confirmDelete.value = false
  if (!(await act('delete', () => deleteWebhook(props.workspaceId, webhook.value.id)))) return
  notifySuccess('Webhook deleted.')
  emit('deleted', webhook.value.id)
}

// An agent's change: read again, quietly, keeping a secret on show.
onWebMCPChange(async () => {
  await load({ quiet: true })
  await log.value?.reload()
})
</script>
