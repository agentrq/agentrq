<!--
  Copyright 2026 Contextual, Inc. https://agentrq.com
  This notice may not be modified or removed.
  SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial
-->

<!-- A webhook's delivery log, newest first: each event sent, and how its
     endpoint answered. Only that is kept, for 3 days: never a payload. -->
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
      {{ deliveries.length ? 'No failed deliveries in what is loaded.' : 'Nothing sent in the last 3 days. Send a test event to see one here.' }}
    </p>
    <ul v-else class="rounded-sm border border-gray-100 dark:border-zinc-800 divide-y divide-gray-100 dark:divide-zinc-800">
      <!-- On a phone the answer and time take a second line, under the event. -->
      <li v-for="d in shown" :key="d.id" data-test="webhook-delivery" class="flex flex-wrap sm:flex-nowrap items-center gap-x-3 gap-y-1 px-3 py-2.5 min-w-0">
        <span data-test="webhook-delivery-state" :class="[PILL, deliveryPill(deliveryState(d.status))]">{{ deliveryState(d.status) }}</span>
        <span class="flex-1 min-w-0 font-mono text-[11px] font-semibold text-gray-800 dark:text-zinc-200 truncate">{{ d.eventType }}</span>
        <span class="basis-full sm:basis-auto flex items-center gap-3 pl-[6.5rem] sm:pl-0 text-[11px] tabular-nums">
          <span data-test="webhook-delivery-status" class="font-bold" :class="responseTone(d.status)">{{ statusText(d.status) }}</span>
          <span class="sm:w-28 sm:text-right text-gray-500 dark:text-zinc-400">{{ when(d.createdAt) }}</span>
        </span>
      </li>
    </ul>

    <LoadMoreButton v-if="more && !loading" data-test="webhook-more" :loading="loadingMore" @click="loadMore" />
    <p class="text-[11px] text-gray-400 dark:text-zinc-500">A failed delivery is retried for about 18 hours. Deliveries are kept for 3 days, without their payloads.</p>
  </section>
</template>

<script setup>
import { computed, onUnmounted, ref, watch } from 'vue'
import { fetchWebhookDeliveries } from '../api'
import LoadingState from './LoadingState.vue'
import LoadMoreButton from './LoadMoreButton.vue'
import { useToasts } from '../composables/useToasts'
import { DELIVERY_PAGE, PENDING, deliveryPill, deliveryState, responseTone, statusText, when } from '../utils/webhooks'

const props = defineProps({
  workspaceId: { type: String, required: true },
  webhookId: { type: String, required: true },
})

const HEADING = 'text-[10px] font-bold text-gray-400 dark:text-zinc-500 uppercase tracking-widest'
// One width for every state, so the event types line up.
const PILL = 'shrink-0 w-[5.75rem] text-center px-1.5 py-0.5 rounded-sm text-[10px] font-black uppercase tracking-widest'
const FILTERS = [{ value: 'all', label: 'All' }, { value: 'failed', label: 'Failed' }]
// While a delivery is pending, the log looks again this often, and at most
// this many times, so a test event's answer shows without a reload.
const POLL_MS = 2000
const POLL_MAX = 15

const { notifyError } = useToasts()

const deliveries = ref([])
const loading = ref(true)
const loadingMore = ref(false)
const more = ref(false)
const filter = ref('all')

const failed = (d) => deliveryState(d.status) === 'failed'
const failedCount = computed(() => deliveries.value.filter(failed).length)
const shown = computed(() => (filter.value === 'all' ? deliveries.value : deliveries.value.filter(failed)))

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

const pending = () => deliveries.value.some((d) => d.status === PENDING)
let timer = 0
let polls = 0
/** Looks again shortly while a delivery is pending. */
function follow() {
  polls = 0
  clearTimeout(timer)
  if (pending()) timer = setTimeout(tick, POLL_MS)
}
async function tick() {
  polls += 1
  try {
    await refresh()
  } catch {
    // The log stays as it was; the next look may do better.
  }
  if (polls < POLL_MAX && pending()) timer = setTimeout(tick, POLL_MS)
}
onUnmounted(() => clearTimeout(timer))

/** Reads the log again without the loading state, and watches a new delivery. */
async function reload() {
  await refresh()
  follow()
}

watch(() => props.webhookId, load, { immediate: true })
defineExpose({ reload })
</script>
