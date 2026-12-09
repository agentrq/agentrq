<!--
  Copyright 2026 Contextual, Inc. https://agentrq.com
  This notice may not be modified or removed.
  SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial
-->

<!-- Adds a webhook, or edits one. The server checks the endpoint before it
     saves, so how to pass that check is said before the first field. -->
<template>
  <div data-test="webhook-form" class="space-y-6 animate-in fade-in slide-in-from-bottom-2 duration-300">
    <div class="flex items-center gap-2 min-w-0">
      <button type="button" data-test="webhook-form-back" aria-label="Back to webhooks" title="Back to webhooks" :class="ICON_BUTTON" @click="emit('cancel')">
        <svg class="w-4 h-4" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2" aria-hidden="true"><path stroke-linecap="round" stroke-linejoin="round" d="M15 19l-7-7 7-7" /></svg>
      </button>
      <h3 class="text-sm font-black text-gray-900 dark:text-white truncate">{{ webhook ? 'Edit webhook' : 'Add a webhook' }}</h3>
    </div>

    <!-- The check, said first: a URL that cannot pass it cannot be saved. -->
    <section data-test="webhook-check-help" class="rounded-sm border border-gray-200 dark:border-zinc-700 bg-gray-50/60 dark:bg-zinc-800/30 p-4 space-y-3">
      <div class="flex items-start gap-3">
        <svg class="w-4 h-4 shrink-0 mt-0.5 text-gray-700 dark:text-zinc-300" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2" aria-hidden="true"><path stroke-linecap="round" stroke-linejoin="round" d="M9 12l2 2 4-4m5.618-4.016A11.955 11.955 0 0112 2.944a11.955 11.955 0 01-8.618 3.04A12.02 12.02 0 003 9c0 5.591 3.824 10.29 9 11.622 5.176-1.332 9-6.03 9-11.622 0-1.042-.133-2.052-.382-3.016z" /></svg>
        <div class="min-w-0 space-y-1">
          <p class="text-xs font-bold text-gray-900 dark:text-zinc-100">Your endpoint is checked before it is saved</p>
          <p :class="HELP" class="leading-relaxed">
            AgentRQ sends it a signed <code :class="CODE">webhook.verification</code> event. Answer 2xx with the event's
            <code :class="CODE">data.challenge</code>, as the body or as <code :class="CODE">{"challenge": "…"}</code>.
            Every delivery is signed as <a href="https://www.standardwebhooks.com" target="_blank" rel="noopener" class="underline font-semibold">Standard Webhooks</a> signs it,
            with the secret you get once the webhook is saved.
          </p>
          <button type="button" data-test="webhook-snippet-toggle" :aria-expanded="showCode" class="text-[11px] font-bold text-gray-900 dark:text-white underline" @click="showCode = !showCode">
            {{ showCode ? 'Hide the example' : 'Show an example in Node' }}
          </button>
        </div>
      </div>
      <div v-if="showCode" class="space-y-2">
        <SegmentedControl v-model="snippet" :options="snippetOptions" aria-label="Example" />
        <CopyField wrap :value="snippetCode" label="Example endpoint" copy-label="Copy the code" input-test="webhook-snippet" class="max-h-80 overflow-y-auto custom-scrollbar" />
      </div>
    </section>

    <FormField label="Endpoint URL" required :error="urlError" id="webhookUrl"
               description="Where to send events. https:// to a public address, unless your server allows private networks.">
      <template #default="{ id, describedBy, invalid }">
        <input :id="id" v-model="url" data-test="webhook-url" type="url" inputmode="url" spellcheck="false" autocapitalize="off" autocorrect="off" autocomplete="off"
               :aria-describedby="describedBy" :aria-invalid="invalid" :class="[FIELD, 'font-mono']" placeholder="https://example.com/agentrq"
               @blur="touch('url')" @input="serverError = ''" @keydown.enter.prevent="submit" />
      </template>
    </FormField>

    <FormField label="Description" optional :error="shownErrors.description" id="webhookDescription">
      <template #default="{ id, describedBy, invalid }">
        <input :id="id" v-model="description" data-test="webhook-description" type="text"
               :aria-describedby="describedBy" :aria-invalid="invalid" :class="FIELD" placeholder="e.g. Post finished tasks to #releases"
               @blur="touch('description')" @keydown.enter.prevent="submit" />
      </template>
      <template #description>What it is for, so you know it again in the list. {{ description.trim().length }}/{{ MAX_DESCRIPTION }}</template>
    </FormField>

    <WebhookEventPicker v-model="events" :event-types="eventTypes" :error="shownErrors.events" @update:model-value="touch('events')" />

    <p v-if="throttled" data-test="webhook-throttled" class="flex items-start gap-2 px-3 py-2 rounded-sm bg-amber-50 dark:bg-amber-500/10 border border-amber-200 dark:border-amber-500/30 text-xs text-amber-800 dark:text-amber-200">
      <svg class="w-4 h-4 shrink-0" viewBox="0 0 20 20" fill="currentColor" aria-hidden="true"><path fill-rule="evenodd" d="M10 18a8 8 0 100-16 8 8 0 000 16zm.75-13a.75.75 0 00-1.5 0v5c0 .2.08.39.22.53l3 3a.75.75 0 101.06-1.06l-2.78-2.78V5z" clip-rule="evenodd" /></svg>
      <span>{{ serverError }}</span>
    </p>

    <div data-test="webhook-form-actions" class="flex items-center justify-end gap-3 pt-2">
      <button type="button" data-test="webhook-cancel" :class="SECONDARY_BUTTON" @click="emit('cancel')">Cancel</button>
      <button type="button" data-test="webhook-save" :disabled="busy" :class="PRIMARY_BUTTON" @click="submit">
        <svg v-if="busy" class="w-3.5 h-3.5 animate-spin" viewBox="0 0 24 24" fill="none" stroke="currentColor" aria-hidden="true"><path stroke-linecap="round" stroke-linejoin="round" stroke-width="3" d="M4 12a8 8 0 018-8v8H4z" /></svg>
        {{ busy ? busyLabel : webhook ? 'Save changes' : 'Add webhook' }}
      </button>
    </div>
  </div>
</template>

<script setup>
import { computed, ref } from 'vue'
import { createWebhook, updateWebhook } from '../api'
import CopyField from './CopyField.vue'
import FormField from './FormField.vue'
import SegmentedControl from './SegmentedControl.vue'
import WebhookEventPicker from './WebhookEventPicker.vue'
import { FIELD, HELP, PRIMARY_BUTTON, SECONDARY_BUTTON } from '../utils/formStyles'
import { MAX_DESCRIPTION, SNIPPETS, refusalMessage, validateWebhook } from '../utils/webhooks'

const props = defineProps({
  workspaceId: { type: String, required: true },
  // The webhook being edited; null to add one.
  webhook: { type: Object, default: null },
  eventTypes: { type: Array, required: true },
})
const emit = defineEmits(['saved', 'cancel'])

const CODE = 'font-mono text-[11px] px-1 py-0.5 rounded-sm bg-white dark:bg-zinc-900 border border-gray-200 dark:border-zinc-700 text-gray-800 dark:text-zinc-200'
const ICON_BUTTON = 'p-2 -ml-2 rounded-sm text-gray-500 dark:text-zinc-400 hover:text-gray-900 dark:hover:text-white hover:bg-gray-100 dark:hover:bg-zinc-800 transition-colors'

const url = ref(props.webhook?.url ?? '')
const description = ref(props.webhook?.description ?? '')
const events = ref([...(props.webhook?.events ?? [])])
// One click away, so the fields stay in view.
const showCode = ref(false)
const snippet = ref(SNIPPETS[0].id)
const snippetOptions = SNIPPETS.map((s) => ({ value: s.id, label: s.label, test: `webhook-snippet-${s.id}` }))
const snippetCode = computed(() => SNIPPETS.find((s) => s.id === snippet.value).code)

const busy = ref(false)
const serverError = ref('')
const throttled = ref(false)
// A field's error shows once it has been left, or the form sent.
const touched = ref(new Set())
const touch = (field) => { touched.value = new Set(touched.value).add(field) }
const errors = computed(() => validateWebhook({ url: url.value, description: description.value, events: events.value }))
const shownErrors = computed(() => Object.fromEntries(Object.entries(errors.value).filter(([k]) => touched.value.has(k))))
// The server's refusal is about the URL nearly always: the check failed.
const urlError = computed(() => shownErrors.value.url || (throttled.value ? '' : serverError.value))

// Saving checks the endpoint when adding, and when a webhook that is on
// moves; that can take seconds, so the button says so.
const checks = computed(() => !props.webhook || (props.webhook.enabled && url.value.trim() !== props.webhook.url))
const busyLabel = computed(() => (checks.value ? 'Checking endpoint…' : 'Saving…'))

async function submit() {
  touched.value = new Set(['url', 'description', 'events'])
  if (Object.keys(errors.value).length || busy.value) return
  busy.value = true
  serverError.value = ''
  throttled.value = false
  const fields = { url: url.value.trim(), description: description.value.trim(), events: events.value }
  try {
    const res = props.webhook
      ? await updateWebhook(props.workspaceId, props.webhook.id, fields)
      : await createWebhook(props.workspaceId, fields)
    emit('saved', res.webhook)
  } catch (err) {
    throttled.value = err.status === 429
    serverError.value = refusalMessage(err)
  } finally {
    busy.value = false
  }
}
</script>
