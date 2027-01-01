<!--
  Copyright 2027 Contextual, Inc. https://agentrq.com
  This notice may not be modified or removed.
  SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial
-->

<!-- The button that downloads a file of data, the account's or an add-on's own
     kind (`kind`, of the thing `of`), and what the server says of it. The slot
     is what is said beside it. -->
<template>
  <div v-if="$slots.default || !off" :class="ACTION_ROW" data-test="export-row">
    <div v-if="$slots.default" class="min-w-0 flex-1 space-y-3"><slot /></div>
    <button v-if="!off" type="button" data-test="export-data" :disabled="exporting" :class="[SECONDARY_BUTTON, ACTION_ROW_BUTTON]" @click="exportData">
      <svg class="w-3.5 h-3.5" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2" aria-hidden="true"><path stroke-linecap="round" stroke-linejoin="round" d="M4 16v2a2 2 0 002 2h12a2 2 0 002-2v-2M7 10l5 5m0 0l5-5m-5 5V4" /></svg>
      {{ exporting ? 'Preparing…' : label }}
    </button>
  </div>
  <p v-if="off" data-test="export-off" class="text-xs text-gray-500 dark:text-zinc-400 max-w-prose">The admin of this server has switched this export off. Ask them if you need your data.</p>
  <DataNotes v-if="notes.length" role="status" data-test="export-notes" :notes="notes" />
</template>

<script setup>
import { computed, onMounted, ref, watch } from 'vue'
import { exportAccountData, exportDataFile, fetchUser } from '../api'
import { withClock } from '../composables/useTimeFormat'
import { useToasts } from '../composables/useToasts'
import { ACTION_ROW, ACTION_ROW_BUTTON, SECONDARY_BUTTON } from '../utils/formStyles'
import DataNotes from './DataNotes.vue'

const props = defineProps({
  kind: { type: String, default: 'account' },
  of: { type: String, default: '' },
  label: { type: String, default: 'Export my data' },
})

// How long the saved file's address outlives the click: long enough for the
// browser to start reading it.
const REVOKE_DELAY_MS = 40_000

const { notifyError, notifySuccess } = useToasts()
const exporting = ref(false)
const notes = ref([])
// The kinds the server's admin switched off; not read, the server refuses them.
const kindsOff = ref([])
const off = computed(() => kindsOff.value.includes(props.kind))
onMounted(async () => {
  kindsOff.value = (await fetchUser().catch(() => null))?.exportsOff ?? []
})
watch(() => [props.kind, props.of], () => { notes.value = [] })

// When the next export is allowed, on the account's clock: a weekday too,
// since it is often tomorrow.
const retryTime = (at) => at.toLocaleString('en-US', withClock({ weekday: 'short', hour: '2-digit', minute: '2-digit' }))

async function exportData() {
  exporting.value = true
  const { kind, of } = props
  try {
    const file = await (kind === 'account' ? exportAccountData() : exportDataFile(kind, of))
    if (kind === props.kind && of === props.of) notes.value = file.notes ?? []
    const url = URL.createObjectURL(file.blob)
    const a = document.createElement('a')
    a.href = url
    a.download = file.filename
    document.body.appendChild(a)
    a.click()
    a.remove()
    setTimeout(() => URL.revokeObjectURL(url), REVOKE_DELAY_MS)
    notifySuccess('Your data is downloading')
  } catch (e) {
    const message = e?.message || 'Failed to export your data'
    notifyError(e?.retryAt ? `${message}. Try again after ${retryTime(e.retryAt)}.` : message)
  } finally {
    exporting.value = false
  }
}
</script>
