<!--
  Copyright 2026 Contextual, Inc. https://agentrq.com
  This notice may not be modified or removed.
  SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial
-->

<!-- A workspace's webhooks: the list, one webhook's page when the route names
     it (?webhook=, where the turned-off email links), and the form to add or
     edit one. Every change applies at once; there is no Save for the page. -->
<template>
  <div data-test="webhooks" class="min-w-0">
    <WebhookForm v-if="creating || editing" :key="editing?.id || 'new'" :workspace-id="workspaceId" :webhook="editing" :event-types="eventTypes"
                 @saved="saved" @cancel="closeForm" />

    <WebhookDetail v-else-if="selectedId" :workspace-id="workspaceId" :webhook-id="selectedId" :read-only="readOnly"
                   :fresh-secret="fresh.id === selectedId ? fresh.secret : ''"
                   @back="select('')" @edit="editing = $event" @changed="replace" @deleted="removed" />

    <div v-else class="space-y-6 animate-in fade-in slide-in-from-bottom-2 duration-300">
      <div class="flex flex-wrap items-start justify-between gap-x-4 gap-y-3">
        <div class="min-w-0 flex-1 basis-64 space-y-1">
          <div class="flex items-center gap-2">
            <h3 class="text-[10px] font-bold text-gray-400 dark:text-zinc-500 uppercase tracking-widest">Webhooks</h3>
            <span v-if="webhooks.length" data-test="webhooks-count" :class="COUNT_BADGE">{{ webhooks.length }} of {{ MAX_WEBHOOKS }}</span>
          </div>
          <p v-if="webhooks.length" class="text-[11px] text-gray-500 dark:text-zinc-400 font-medium leading-relaxed">
            Send this workspace's events to your own endpoints as they happen, signed so they can tell the events came from AgentRQ.
          </p>
        </div>
        <button v-if="!readOnly && webhooks.length" type="button" data-test="webhook-add" :disabled="webhooks.length >= MAX_WEBHOOKS" :class="PRIMARY_BUTTON"
                :title="webhooks.length >= MAX_WEBHOOKS ? `A workspace has up to ${MAX_WEBHOOKS} webhooks` : undefined" @click="startCreate">
          <svg class="w-3.5 h-3.5" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2.5" aria-hidden="true"><path stroke-linecap="round" stroke-linejoin="round" d="M12 5v14M5 12h14" /></svg>
          Add webhook
        </button>
      </div>

      <!-- A fork is sent nothing of its own: its events go to its parent's. -->
      <p v-if="readOnly" data-test="webhooks-fork-note" class="text-[11px] text-gray-600 dark:text-zinc-300 font-medium leading-relaxed">
        These are {{ parentName }}'s webhooks, and this fork's events are sent to them too.
        Change them in <router-link :to="`/workspaces/${parentId}/settings?tab=webhooks`" class="font-bold underline text-gray-900 dark:text-white">{{ parentName }}'s settings</router-link>.
      </p>

      <LoadingState v-if="loading" class="py-12" label="Loading webhooks…" />

      <div v-else-if="!webhooks.length" data-test="webhooks-empty"
           class="py-12 border-2 border-dashed border-gray-100 dark:border-zinc-800 rounded-sm flex flex-col items-center justify-center text-center px-6 sm:px-10 bg-gray-50/30 dark:bg-zinc-900/30">
        <div class="w-12 h-12 rounded-full bg-white dark:bg-zinc-800 flex items-center justify-center mb-4 border border-gray-100 dark:border-zinc-700 shadow-sm">
          <svg class="w-6 h-6 text-gray-400 dark:text-zinc-500" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="1.75" aria-hidden="true"><path stroke-linecap="round" stroke-linejoin="round" :d="WEBHOOK_ICON" /></svg>
        </div>
        <p class="text-[10px] font-bold text-gray-500 dark:text-zinc-400 uppercase tracking-widest">No webhooks yet</p>
        <p class="text-[11px] text-gray-500 dark:text-zinc-400 mt-2 font-medium leading-relaxed max-w-md">
          A webhook sends an HTTP POST to your URL each time something happens here: a task is created or completed, a message
          arrives, a Pano doc changes. Use it to post to chat, start a build or keep another system in step.
        </p>
        <button v-if="!readOnly" type="button" data-test="webhook-add-first" :class="[PRIMARY_BUTTON, 'mt-5']" @click="startCreate">
          <svg class="w-3.5 h-3.5" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2.5" aria-hidden="true"><path stroke-linecap="round" stroke-linejoin="round" d="M12 5v14M5 12h14" /></svg>
          Add webhook
        </button>
      </div>

      <ul v-else class="grid grid-cols-1 gap-2">
        <li v-for="w in webhooks" :key="w.id">
          <button type="button" data-test="webhook-row" :aria-label="`Open the webhook to ${w.url}`" @click="select(w.id)"
                  class="w-full text-left flex flex-col sm:flex-row sm:items-start gap-x-4 gap-y-2 p-4 bg-gray-50 dark:bg-zinc-800/50 rounded-sm border border-gray-100 dark:border-zinc-800 hover:border-gray-900 dark:hover:border-white transition-all shadow-sm min-w-0 outline-none focus-visible:border-gray-900 dark:focus-visible:border-white">
            <div class="min-w-0 flex-1 space-y-1.5">
              <div class="flex items-center gap-2 min-w-0">
                <span class="w-2 h-2 rounded-full shrink-0" :class="STATE_STYLES[webhookState(w)].dot" aria-hidden="true"></span>
                <span class="font-mono text-xs font-bold text-gray-900 dark:text-zinc-100 truncate">{{ w.url }}</span>
              </div>
              <p v-if="w.description" class="text-[11px] text-gray-600 dark:text-zinc-400 font-medium truncate pl-4">{{ w.description }}</p>
              <div class="flex flex-wrap items-center gap-1.5 pl-4">
                <span data-test="webhook-row-state" class="text-[10px] font-bold" :class="STATE_STYLES[webhookState(w)].text">{{ STATE_LABELS[webhookState(w)] }}</span>
                <span class="text-gray-300 dark:text-zinc-600" aria-hidden="true">·</span>
                <span data-test="webhook-row-events" class="text-[10px] font-semibold text-gray-500 dark:text-zinc-400">{{ eventsSummary(w.events) }}</span>
                <span v-for="e in chips(w.events)" :key="e" :class="CHIP">{{ e }}</span>
                <span v-if="w.events.length > CHIPS" class="text-[10px] font-semibold text-gray-400 dark:text-zinc-500">+{{ w.events.length - CHIPS }}</span>
              </div>
            </div>
            <div data-test="webhook-row-last" class="shrink-0 flex items-center gap-2 pl-4 sm:pl-0 sm:pt-0.5 text-[11px] tabular-nums text-gray-500 dark:text-zinc-400">
              <template v-if="w.lastDeliveryAt">
                <span :class="[PILL, deliveryPill(w.lastStatus)]">{{ w.lastStatus }}</span>
                <span>{{ when(w.lastDeliveryAt) }}</span>
              </template>
              <span v-else class="text-gray-400 dark:text-zinc-500">Nothing sent yet</span>
              <svg class="hidden sm:block w-4 h-4 text-gray-300 dark:text-zinc-600" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2" aria-hidden="true"><path stroke-linecap="round" stroke-linejoin="round" d="M9 5l7 7-7 7" /></svg>
            </div>
          </button>
        </li>
      </ul>
    </div>
  </div>
</template>

<script setup>
import { computed, onMounted, ref } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { fetchWebhookEventTypes, listWebhooks } from '../api'
import LoadingState from './LoadingState.vue'
import WebhookDetail from './WebhookDetail.vue'
import WebhookForm from './WebhookForm.vue'
import { useToasts } from '../composables/useToasts'
import { onWebMCPChange } from '../composables/useWebMCPChanges'
import { COUNT_BADGE, PRIMARY_BUTTON } from '../utils/formStyles'
import {
  ALL_EVENTS, MAX_WEBHOOKS, STATE_LABELS, WEBHOOK_ICON, STATE_STYLES, deliveryPill, eventsSummary, webhookState, when,
} from '../utils/webhooks'

const props = defineProps({
  workspaceId: { type: String, required: true },
  // A fork's are its parent's, shown and changed there.
  readOnly: Boolean,
  parentId: { type: String, default: '' },
  parentName: { type: String, default: '' },
})

const CHIPS = 3
const CHIP = 'px-1.5 py-0.5 rounded-sm text-[10px] font-mono font-semibold bg-white dark:bg-zinc-900 text-gray-600 dark:text-zinc-300 border border-gray-200 dark:border-zinc-700'
const PILL = 'px-1.5 py-0.5 rounded-sm text-[10px] font-black uppercase tracking-widest'

const route = useRoute()
const router = useRouter()
const { notifyError } = useToasts()

const webhooks = ref([])
const eventTypes = ref([])
const loading = ref(true)
const creating = ref(false)
const editing = ref(null)
// The secret a create answered, for its page to show once.
const fresh = ref({ id: '', secret: '' })

const selectedId = computed(() => route.query.webhook || '')
const chips = (events) => (events.includes(ALL_EVENTS) ? [] : events.slice(0, CHIPS))

/** Opens a webhook's page, or the list for '', on the route so it can be linked. */
function select(id) {
  const query = { ...route.query, tab: 'webhooks' }
  if (id) query.webhook = id
  else delete query.webhook
  router.push({ query })
}

async function load({ quiet = false } = {}) {
  if (!quiet) loading.value = true
  try {
    const [list, types] = await Promise.all([listWebhooks(props.workspaceId), eventTypes.value.length ? null : fetchWebhookEventTypes()])
    webhooks.value = list.webhooks
    if (types) eventTypes.value = types.eventTypes
  } catch (err) {
    notifyError(err.message)
  } finally {
    loading.value = false
  }
}

function startCreate() {
  creating.value = true
}

function closeForm() {
  creating.value = false
  editing.value = null
}

function replace(w) {
  webhooks.value = webhooks.value.map((x) => (x.id === w.id ? { ...w, secret: undefined } : x))
}

function saved(w) {
  if (creating.value) {
    webhooks.value = [...webhooks.value, { ...w, secret: undefined }]
    fresh.value = { id: w.id, secret: w.secret }
    select(w.id)
  } else {
    replace(w)
  }
  closeForm()
}

function removed(id) {
  webhooks.value = webhooks.value.filter((w) => w.id !== id)
  select('')
}

onMounted(load)
// Quietly, and never over the form: it keeps its own fields.
onWebMCPChange(() => load({ quiet: true }))
</script>
