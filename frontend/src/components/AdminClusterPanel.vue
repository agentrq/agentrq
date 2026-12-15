<!--
  Copyright 2026 Contextual, Inc. https://agentrq.com
  This notice may not be modified or removed.
  SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial
-->

<template>
  <!-- Read-only: cluster mode is set in env vars on each instance, never here. -->
  <div class="@container flex flex-col" data-test="cluster-panel">
    <p data-test="cluster-env" class="pb-6 text-xs/5 text-gray-500 dark:text-zinc-400">
      Set with env vars on each instance, and never stored:
      <template v-for="(name, i) in ENV_VARS" :key="name"><code class="font-mono text-gray-700 dark:text-zinc-300">{{ name }}</code>{{ i < ENV_VARS.length - 1 ? ', ' : '.' }}</template>
    </p>

    <div v-if="error" data-test="cluster-error" role="alert" class="flex flex-col items-start gap-3">
      <p class="text-sm/6 text-gray-700 dark:text-zinc-300">{{ error }}</p>
      <button type="button" data-test="cluster-retry" :class="SECONDARY_BUTTON" @click="$emit('retry')">Try again</button>
    </div>

    <div v-else-if="status" class="divide-y divide-gray-100 dark:divide-zinc-800">
      <section data-test="cluster-self" class="py-6 first:pt-0" aria-labelledby="cluster-self-title">
        <h3 id="cluster-self-title" class="text-sm/6 font-semibold text-gray-900 dark:text-white">This instance</h3>
        <dl class="mt-3 grid gap-x-8 gap-y-3 @xl:grid-cols-[minmax(0,2fr)_minmax(0,3fr)]">
          <template v-for="row in selfRows" :key="row.label">
            <dt class="text-xs/6 font-semibold text-gray-500 dark:text-zinc-400">{{ row.label }}</dt>
            <dd :data-test="`cluster-self-${row.key}`" class="min-w-0 break-all text-sm/6 text-gray-900 dark:text-white" :class="row.mono && 'font-mono'">{{ row.value }}</dd>
          </template>
        </dl>
      </section>

      <section data-test="cluster-instances" class="py-6" aria-labelledby="cluster-instances-title">
        <div class="flex items-center gap-2">
          <h3 id="cluster-instances-title" class="text-sm/6 font-semibold text-gray-900 dark:text-white">Live instances</h3>
          <span :class="COUNT_BADGE" data-test="cluster-instance-count">{{ status.instances.length }}</span>
        </div>
        <p class="text-xs/5 text-gray-500 dark:text-zinc-400">Every instance that sent a heartbeat in the last few seconds, as of when this page loaded.</p>
        <p v-if="!status.instances.length" data-test="cluster-no-instances" class="mt-3 text-sm/6 text-gray-500 dark:text-zinc-400">
          None. This instance has not joined the live list.
        </p>
        <!-- Narrow, as on a phone, each instance is one wrapping line, with no headers to scroll to. -->
        <div v-else class="mt-3">
          <table class="block w-full text-left text-sm/6 @xl:table">
            <thead class="hidden @xl:table-header-group">
              <tr class="text-xs/6 font-semibold text-gray-500 dark:text-zinc-400">
                <th scope="col" class="pr-6 font-semibold">Instance</th>
                <th scope="col" class="pr-6 font-semibold">Upstream address</th>
                <th scope="col" class="pr-6 font-semibold">Last seen</th>
                <th scope="col" class="font-semibold">State</th>
              </tr>
            </thead>
            <tbody class="block @xl:table-row-group">
              <tr v-for="i in status.instances" :key="i.id" data-test="cluster-instance" :data-self="i.self || undefined"
                class="flex flex-wrap gap-x-4 py-1.5 @xl:table-row @xl:py-0">
                <td class="basis-full whitespace-nowrap @xl:pr-6 @xl:py-1">
                  <span class="font-mono text-gray-900 dark:text-white">{{ i.id }}</span>
                  <span v-if="i.self" data-test="cluster-instance-self" :class="['ml-2', COUNT_BADGE]">This one</span>
                </td>
                <td class="whitespace-nowrap font-mono text-gray-700 @xl:pr-6 @xl:py-1 dark:text-zinc-300">{{ i.upstreamAddr }}</td>
                <td class="whitespace-nowrap text-gray-700 dark:text-zinc-300 @xl:pr-6 @xl:py-1" :title="when(i.lastSeen)">{{ ago(i.lastSeen) }}</td>
                <td class="whitespace-nowrap text-gray-700 dark:text-zinc-300 @xl:py-1" data-test="cluster-instance-state">{{ i.draining ? 'Draining' : 'Serving' }}</td>
              </tr>
            </tbody>
          </table>
        </div>
      </section>

      <section data-test="cluster-settings" class="py-6 last:pb-0" aria-labelledby="cluster-settings-title">
        <h3 id="cluster-settings-title" class="text-sm/6 font-semibold text-gray-900 dark:text-white">Settings in effect</h3>
        <p class="text-xs/5 text-gray-500 dark:text-zinc-400">A secret only shows whether it is set. Trusted proxies and the stores come from this config's own blocks.</p>
        <dl class="mt-3 grid gap-x-8 gap-y-3 @xl:grid-cols-[minmax(0,2fr)_minmax(0,3fr)]">
          <template v-for="row in settingRows" :key="row.label">
            <dt class="text-xs/6 font-semibold text-gray-500 dark:text-zinc-400">{{ row.label }}</dt>
            <dd :data-test="`cluster-setting-${row.key}`" class="min-w-0 break-all text-sm/6 text-gray-900 dark:text-white" :class="row.mono && 'font-mono'">{{ row.value }}</dd>
          </template>
        </dl>
      </section>
    </div>
  </div>
</template>

<script setup>
/**
 * Cluster mode as it is in effect on the instance that answered: read-only,
 * since its settings live in each instance's env vars.
 */
import { computed } from 'vue'
import { withClock } from '../composables/useTimeFormat'
import { COUNT_BADGE, SECONDARY_BUTTON } from '../utils/formStyles'

const props = defineProps({
  status: { type: Object, default: null },
  error: { type: String, default: '' },
})
defineEmits(['retry'])

/** Every env var cluster mode reads, in the order an operator sets them. */
const ENV_VARS = [
  'AGENTRQ_CLUSTER_ENABLED',
  'AGENTRQ_INSTANCE_ID',
  'AGENTRQ_CLUSTER_UPSTREAM_ADDR',
  'AGENTRQ_CLUSTER_INTERNAL_ADDR',
  'AGENTRQ_CLUSTER_SECRET',
  'AGENTRQ_CLUSTER_SECRET_PREVIOUS',
]

const when = (at) => new Date(at).toLocaleString([], withClock({ month: 'short', day: 'numeric', hour: '2-digit', minute: '2-digit', second: '2-digit' }))

/** How long before the database's clock a beat landed. */
function ago(at) {
  const s = Math.max(0, Math.round((new Date(props.status.now) - new Date(at)) / 1000))
  return s < 1 ? 'Just now' : `${s} s ago`
}

function node(n) {
  if (!n) return 'Not held in the database'
  return n.pinned ? `${n.number}, set by idgen.node` : `${n.number}, leased`
}

const selfRows = computed(() => {
  const s = props.status.self
  return [
    { key: 'id', label: 'Instance id', value: s.instanceId, mono: true },
    { key: 'node', label: 'Id-generator node', value: node(s.node), mono: false },
    { key: 'upstream', label: 'Upstream address', value: s.upstreamAddr, mono: true },
    { key: 'internal', label: 'Internal address', value: s.internalAddr, mono: true },
    { key: 'started', label: 'Started', value: when(s.startedAt), mono: false },
  ]
})

const setOrNot = (set) => (set ? 'Set' : 'Not set')

const settingRows = computed(() => {
  const s = props.status.settings
  return [
    { key: 'secret', label: 'Secret', value: setOrNot(s.secretSet) },
    { key: 'secret-previous', label: 'Previous secret', value: setOrNot(s.secretPreviousSet) },
    { key: 'trusted-proxies', label: 'Trusted proxies', value: s.trustedProxies.join(', ') || 'None', mono: s.trustedProxies.length > 0 },
    ...s.stores.map((st) => ({ key: `store-${st.name}`, label: `${st.name.charAt(0).toUpperCase()}${st.name.substring(1)} store`, value: st.storage === 's3' ? 'S3' : st.storage, mono: false })),
  ]
})
</script>
