<!--
  Copyright 2026 Contextual, Inc. https://agentrq.com
  This notice may not be modified or removed.
  SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial
-->

<!-- A webhook's delivery log, newest first: each event sent, how its endpoint
     answered, and every attempt. A row opens on what was sent and received. -->
<template>
  <section data-test="webhook-deliveries" class="space-y-3">
    <div class="flex flex-wrap items-center justify-between gap-2">
      <h4 :class="HEADING">Deliveries</h4>
      <div class="flex items-center gap-1" role="group" aria-label="Show">
        <button v-for="f in FILTERS" :key="f.value" type="button" :data-test="`webhook-filter-${f.value}`" :aria-pressed="filter === f.value"
                class="px-2.5 py-1 text-[11px] font-bold rounded-sm transition-colors"
                :class="filter === f.value ? 'bg-gray-900 text-white dark:bg-white dark:text-zinc-900' : 'text-gray-500 dark:text-zinc-400 hover:bg-gray-100 dark:hover:bg-zinc-800'"
                @click="filter = f.value">{{ f.label }}<span v-if="f.value === 'failed' && failedCount" data-test="webhook-failed-count" class="ml-1 tabular-nums">{{ failedCount }}</span></button>
      </div>
    </div>

    <LoadingState v-if="loading" class="py-8" label="Loading deliveries…" />
    <p v-else-if="!shown.length" data-test="webhook-no-deliveries" class="py-8 text-center text-xs text-gray-500 dark:text-zinc-400 border border-dashed border-gray-200 dark:border-zinc-800 rounded-sm">
      {{ deliveries.length ? 'No failed deliveries in what is loaded.' : 'Nothing sent yet. Send a test event to see one here.' }}
    </p>
    <ul v-else class="rounded-sm border border-gray-100 dark:border-zinc-800 divide-y divide-gray-100 dark:divide-zinc-800">
      <li v-for="d in shown" :key="d.id" data-test="webhook-delivery">
        <button type="button" data-test="webhook-delivery-row" :aria-expanded="isOpen(d.id)"
                class="w-full flex flex-wrap sm:flex-nowrap items-center gap-x-3 gap-y-1 px-3 py-2.5 text-left hover:bg-gray-50 dark:hover:bg-zinc-800/50 transition-colors outline-none focus-visible:bg-gray-50 dark:focus-visible:bg-zinc-800/50"
                @click="flip(d.id)">
          <span :class="[PILL, deliveryPill(d.status)]">{{ statusLabel(d) }}</span>
          <span class="flex-1 min-w-0 font-mono text-[11px] font-semibold text-gray-800 dark:text-zinc-200 truncate">{{ d.eventType }}</span>
          <span class="order-last basis-full sm:order-none sm:basis-auto flex items-center gap-3 text-[11px] tabular-nums text-gray-500 dark:text-zinc-400 pl-0.5 sm:pl-0">
            <span data-test="webhook-delivery-status" class="font-bold" :class="responseTone(d.responseStatus)">{{ d.responseStatus || '—' }}</span>
            <span>{{ d.durationMs }} ms</span>
            <span v-if="d.attempts > 1">{{ d.attempts }} attempts</span>
            <span class="sm:w-28 sm:text-right">{{ when(d.createdAt) }}</span>
          </span>
          <svg class="w-4 h-4 shrink-0 text-gray-400 dark:text-zinc-500 transition-transform" :class="{ 'rotate-180': isOpen(d.id) }"
               fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2" aria-hidden="true"><path stroke-linecap="round" stroke-linejoin="round" d="M19 9l-7 7-7-7" /></svg>
        </button>

        <div v-if="isOpen(d.id)" data-test="webhook-delivery-detail" class="px-3 pb-4 pt-1 space-y-4 bg-gray-50/60 dark:bg-zinc-800/20">
          <dl class="grid grid-cols-1 sm:grid-cols-2 gap-x-6 gap-y-2 text-[11px]">
            <div class="min-w-0">
              <dt :class="TERM">webhook-id</dt>
              <dd class="font-mono text-gray-800 dark:text-zinc-200 break-all">{{ d.messageId }}</dd>
            </div>
            <div v-if="d.status === 'pending'" data-test="webhook-next-attempt">
              <dt :class="TERM">Next attempt</dt>
              <dd class="text-gray-800 dark:text-zinc-200">{{ when(d.nextAttemptAt) }}</dd>
            </div>
          </dl>

          <p v-if="d.error" data-test="webhook-delivery-error" class="px-3 py-2 rounded-sm text-xs bg-red-50 dark:bg-red-500/10 border border-red-200 dark:border-red-500/30 text-red-700 dark:text-red-300 break-words">{{ d.error }}</p>

          <div v-if="d.history.length" class="space-y-1.5">
            <p :class="TERM">Attempts</p>
            <ol data-test="webhook-delivery-history" class="space-y-1">
              <li v-for="(a, i) in d.history" :key="i" class="flex flex-wrap items-baseline gap-x-3 gap-y-0.5 text-[11px] tabular-nums">
                <span class="w-5 text-gray-400 dark:text-zinc-500">{{ i + 1 }}.</span>
                <span class="text-gray-600 dark:text-zinc-300">{{ whenExact(a.at) }}</span>
                <span class="font-bold" :class="responseTone(a.responseStatus)">{{ a.responseStatus || '—' }}</span>
                <span class="text-gray-500 dark:text-zinc-400">{{ a.durationMs }} ms</span>
                <span v-if="a.error" class="basis-full sm:basis-auto pl-8 sm:pl-0 text-red-600 dark:text-red-400 break-words">{{ a.error }}</span>
              </li>
            </ol>
          </div>

          <div v-if="d.responseBody" class="space-y-1.5">
            <p :class="TERM">Response body</p>
            <pre data-test="webhook-delivery-response" :class="PRE">{{ d.responseBody }}</pre>
          </div>

          <div class="space-y-1.5">
            <p :class="TERM">Payload</p>
            <CopyField wrap :value="prettyPayload(d.payload)" label="Payload" copy-label="Copy the payload" input-test="webhook-delivery-payload" class="max-h-72 overflow-y-auto custom-scrollbar" />
          </div>

          <div v-if="!readOnly" class="flex items-center justify-end gap-3">
            <p v-if="!enabled" class="text-[11px] text-gray-500 dark:text-zinc-400">Turn the webhook on to redeliver.</p>
            <button type="button" data-test="webhook-redeliver" :disabled="d.status === 'pending' || !enabled || busy === d.id" :class="COMPACT_SECONDARY_BUTTON"
                    :title="d.status === 'pending' ? 'Still being tried' : 'Send this message again, with the same webhook-id'" @click="redeliver(d)">
              <svg class="w-3.5 h-3.5" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2" aria-hidden="true"><path stroke-linecap="round" stroke-linejoin="round" d="M4 4v5h.582m15.356 2A8.001 8.001 0 004.582 9m0 0H9m11 11v-5h-.581m0 0a8.003 8.003 0 01-15.357-2m15.357 2H15" /></svg>
              Redeliver
            </button>
          </div>
        </div>
      </li>
    </ul>

    <LoadMoreButton v-if="more && !loading" data-test="webhook-more" :loading="loadingMore" @click="loadMore" />
    <p class="text-[11px] text-gray-400 dark:text-zinc-500">A failed delivery is tried again for about 18 hours. Deliveries are kept for a while, then deleted.</p>
  </section>
</template>

<script setup>
import { computed, onUnmounted, ref, watch } from 'vue'
import { fetchWebhookDeliveries, redeliverWebhook } from '../api'
import CopyField from './CopyField.vue'
import LoadingState from './LoadingState.vue'
import LoadMoreButton from './LoadMoreButton.vue'
import { useToasts } from '../composables/useToasts'
import { COMPACT_SECONDARY_BUTTON } from '../utils/formStyles'
import { DELIVERY_PAGE, deliveryPill, prettyPayload, responseTone, when, whenExact } from '../utils/webhooks'

const props = defineProps({
  workspaceId: { type: String, required: true },
  webhookId: { type: String, required: true },
  // Redelivering needs the webhook on.
  enabled: Boolean,
  readOnly: Boolean,
})

const HEADING = 'text-[10px] font-bold text-gray-400 dark:text-zinc-500 uppercase tracking-widest'
const TERM = 'text-[10px] font-bold uppercase tracking-widest text-gray-400 dark:text-zinc-500'
const PILL = 'shrink-0 px-1.5 py-0.5 rounded-sm text-[10px] font-black uppercase tracking-widest'
const PRE = 'max-h-48 overflow-auto custom-scrollbar px-3 py-2 rounded-sm bg-white dark:bg-zinc-900 border border-gray-200 dark:border-zinc-700 text-[11px] font-mono text-gray-800 dark:text-zinc-200 whitespace-pre-wrap break-words'
const FILTERS = [{ value: 'all', label: 'All' }, { value: 'failed', label: 'Failed' }]
// While a delivery is about to be tried, the log looks again this often, and
// at most this many times, so a test event's answer shows without a reload.
const POLL_MS = 2000
const POLL_MAX = 15

const { notifyError, notifySuccess } = useToasts()

const deliveries = ref([])
const loading = ref(true)
const loadingMore = ref(false)
const more = ref(false)
const filter = ref('all')
const busy = ref('')
const open = ref(new Set())

const failedCount = computed(() => deliveries.value.filter((d) => d.status === 'failed').length)
const shown = computed(() => (filter.value === 'all' ? deliveries.value : deliveries.value.filter((d) => d.status === 'failed')))

const statusLabel = (d) => (d.status === 'pending' && d.attempts > 0 ? 'retrying' : d.status)
const isOpen = (id) => open.value.has(id)
function flip(id) {
  const next = new Set(open.value)
  if (!next.delete(id)) next.add(id)
  open.value = next
}

/** Reads the log again, as many as are shown (up to the API's 100), quietly. */
async function refresh() {
  const limit = Math.min(100, Math.max(DELIVERY_PAGE, deliveries.value.length))
  const page = await fetchWebhookDeliveries(props.workspaceId, props.webhookId, { limit })
  deliveries.value = page.deliveries
  more.value = page.deliveries.length === limit
}

async function load() {
  loading.value = true
  deliveries.value = []
  try {
    await refresh()
    follow()
  } catch (err) {
    notifyError(err.message)
  } finally {
    loading.value = false
  }
}

async function loadMore() {
  loadingMore.value = true
  try {
    const page = await fetchWebhookDeliveries(props.workspaceId, props.webhookId, { before: deliveries.value.at(-1).id, limit: DELIVERY_PAGE })
    deliveries.value = [...deliveries.value, ...page.deliveries]
    more.value = page.deliveries.length === DELIVERY_PAGE
  } catch (err) {
    notifyError(err.message)
  } finally {
    loadingMore.value = false
  }
}

// A delivery whose next attempt is due within seconds: worth watching for.
const due = (d) => d.status === 'pending' && new Date(d.nextAttemptAt) - Date.now() < 10000
let timer = 0
let polls = 0
/** Looks again shortly while a delivery is about to be tried. */
function follow() {
  polls = 0
  clearTimeout(timer)
  if (deliveries.value.some(due)) timer = setTimeout(tick, POLL_MS)
}
async function tick() {
  polls += 1
  try {
    await refresh()
  } catch {
    // The log stays as it was; the next look may do better.
  }
  if (polls < POLL_MAX && deliveries.value.some(due)) timer = setTimeout(tick, POLL_MS)
}
onUnmounted(() => clearTimeout(timer))

async function redeliver(d) {
  busy.value = d.id
  try {
    await redeliverWebhook(props.workspaceId, props.webhookId, d.id)
    notifySuccess('Sent again, with the same webhook-id.')
    await refresh()
    follow()
  } catch (err) {
    notifyError(err.message)
  } finally {
    busy.value = ''
  }
}

/** Reads the log again without the loading state, and watches a new delivery. */
async function reload() {
  await refresh()
  follow()
}

watch(() => props.webhookId, load, { immediate: true })
defineExpose({ reload })
</script>
