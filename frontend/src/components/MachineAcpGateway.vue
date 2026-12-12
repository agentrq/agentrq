<!--
  Copyright 2026 Contextual, Inc. https://agentrq.com
  This notice may not be modified or removed.
  SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial
-->
<script setup>
// The acp-gateway program a machine runs for this account in place of npx,
// for a machine with no npm registry to fetch it from. The machine keeps it
// and checks the program is there before saving; blank goes back to what the
// machine runs on its own.
import { ref, computed, onMounted, watch } from 'vue'
import { fetchMachineAcpGateway, setMachineAcpGateway } from '../api'
import { FIELD, LABEL, HELP, ERROR, PRIMARY_BUTTON, SECONDARY_BUTTON } from '../utils/formStyles'
import LoadingState from './LoadingState.vue'

const props = defineProps({
  machineId: { type: String, required: true },
  // Whether the machine is connected: when it comes back, it is asked again.
  online: { type: Boolean, default: false },
})

const UNAVAILABLE = {
  offline: 'This machine is not connected. Its acp-gateway setting shows here once it is.',
  outdated: 'Update agentrqd on this machine to set its acp-gateway from here.',
}
const NPX = 'npx -y @agentrq/acp-gateway@latest'

const program = ref('')
const fallback = ref('')
const unavailable = ref('')
// Why the machine could not read the account's setting, such as a hand edit.
const readError = ref('')
const loading = ref(true)
const loadError = ref('')
const input = ref('')
const saving = ref(false)
const saveError = ref('')

const runs = computed(() => program.value || fallback.value || NPX)
const changed = computed(() => input.value.trim() !== program.value)

function show(data) {
  program.value = data.program ?? ''
  fallback.value = data.default ?? ''
  readError.value = data.error ?? ''
  input.value = program.value
}

// The first load shows the loading state; a reload keeps what is on screen.
async function load() {
  try {
    const data = await fetchMachineAcpGateway(props.machineId)
    unavailable.value = data.unavailable ?? ''
    show(data)
    loadError.value = ''
  } catch (e) {
    loadError.value = e.message
  } finally {
    loading.value = false
  }
}

function retry() {
  loading.value = true
  loadError.value = ''
  load()
}

async function save(value) {
  saving.value = true
  saveError.value = ''
  try {
    show(await setMachineAcpGateway(props.machineId, value))
  } catch (e) {
    saveError.value = e.message
  } finally {
    saving.value = false
  }
}

onMounted(load)
watch(() => props.online, (online) => { if (online) load() })
</script>

<template>
  <div class="space-y-6">
    <div>
      <h2 class="text-sm font-bold text-gray-800 dark:text-zinc-200">ACP gateway</h2>
      <p :class="[HELP, 'mt-1']">
        The program that runs ACP agents on this machine for your account. Without one, agentrqd fetches it with npx; on
        a machine with no npm registry, install <span class="whitespace-nowrap">acp-gateway</span> there and give its full path.
      </p>
    </div>

    <LoadingState v-if="loading" label="Loading…" />
    <div v-else-if="loadError" class="flex items-center justify-between gap-4">
      <p :class="ERROR" data-test="acp-gateway-error">{{ loadError }}</p>
      <button type="button" :class="SECONDARY_BUTTON" @click="retry">Retry</button>
    </div>
    <p v-else-if="unavailable" :class="HELP" data-test="acp-gateway-unavailable">
      {{ UNAVAILABLE[unavailable] ?? UNAVAILABLE.offline }}
    </p>
    <form v-else class="space-y-4" data-test="acp-gateway-form" @submit.prevent="save(input.trim())">
      <div class="space-y-1.5">
        <label for="acp-gateway-program" :class="LABEL">Program</label>
        <input
          id="acp-gateway-program"
          v-model="input"
          :class="[FIELD, 'font-mono']"
          :placeholder="fallback || '/opt/acp-gateway/bin/acp-gateway'"
          autocomplete="off"
          spellcheck="false"
        />
        <p :class="HELP" data-test="acp-gateway-runs">
          Runs <span class="font-mono break-all">{{ runs }}</span>
          <!-- Spans, not templates: a translated page breaks a template's bare text. -->
          <span v-if="!program && fallback">, set on this machine with <span class="font-mono whitespace-nowrap">--acp-gateway</span>.</span>
          <span v-else-if="!program">, the default.</span>
        </p>
      </div>
      <p v-if="readError" :class="ERROR" data-test="acp-gateway-read-error">{{ readError }}</p>
      <p v-if="saveError" :class="ERROR" data-test="acp-gateway-save-error">{{ saveError }}</p>
      <!-- The custom agent form's buttons, in the same place. -->
      <div class="flex items-center justify-end gap-2">
        <!-- Also when the machine could not use what is saved: clearing is
             how a person removes a setting the page cannot show. -->
        <button v-if="program || readError" type="button" :disabled="saving" :class="SECONDARY_BUTTON" data-test="acp-gateway-clear" @click="save('')">
          Clear
        </button>
        <button type="submit" :disabled="saving || !changed" :class="PRIMARY_BUTTON">{{ saving ? 'Saving…' : 'Save' }}</button>
      </div>
    </form>
  </div>
</template>
