<!--
  Copyright 2026 Contextual, Inc. https://agentrq.com
  This notice may not be modified or removed.
  SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial
-->

<template>
  <div data-test="config-history">
    <div v-if="error" data-test="config-history-error" role="alert" :class="ERROR" class="mb-4 break-words">{{ error }}</div>
    <LoadingState v-if="!history && !error" class="py-8" />
    <ol v-else-if="history" class="border border-gray-200 dark:border-zinc-800 rounded-sm">
      <li data-test="config-version-current" :class="ROW">
        <p :class="NAME">Version {{ history.currentVersion }}<span :class="TAG">Current</span></p>
      </li>
      <li v-for="h in history.histories" :key="h.version" data-test="config-version" :class="ROW">
        <div class="min-w-0 flex-1">
          <p :class="NAME">Version {{ h.version }}</p>
          <p :class="HELP">Replaced {{ when(h.overriddenAt) }} by <span class="break-all [font-feature-settings:'calt'_0]">{{ who(h.overriddenBy) }}</span></p>
          <p class="mt-1 text-xs text-gray-700 dark:text-zinc-300 whitespace-pre-wrap break-words"><template v-if="h.overrideReason && h.overrideReason !== ROLLBACK">{{ h.overrideReason }}</template><template v-else>{{ h.overrideReason ? `${ROLLBACK} ` : '' }}<span data-test="config-no-reason" class="text-gray-500 dark:text-zinc-400">No reason given</span></template></p>
        </div>
        <button type="button" data-test="config-rollback" :aria-label="`Roll back to version ${h.version}`" :disabled="busy" :class="CHAT_SECONDARY_BUTTON"
          @click="ask(h.version)">Roll back</button>
      </li>
    </ol>

    <ConfigReasonModal v-model="reason" :show="asking" :title="`Roll back to version ${target}`" confirm-label="Roll back" :max="ROLLBACK_REASON_MAX"
      @close="close" @confirm="rollback">
      <p>
        The whole config goes back to version {{ target }}, as a new version. Settings added to the server since keep their value.
        It takes effect when the server restarts; the license, at once.
      </p>
      <p v-if="unsaved" data-test="config-rollback-unsaved" :class="ERROR">Your unsaved changes on this page will be lost.</p>
    </ConfigReasonModal>
  </div>
</template>

<script setup>
/**
 * The versions of the config the server keeps: the one in use, and those
 * replaced, each with who replaced it and why, to roll back to.
 */
import { onMounted, ref } from 'vue'
import ConfigReasonModal from './ConfigReasonModal.vue'
import LoadingState from './LoadingState.vue'
import { useToasts } from '../composables/useToasts'
import { withClock } from '../composables/useTimeFormat'
import { fetchAdminConfigurationHistories, fetchAdmins, rollbackAdminConfiguration } from '../api'
import { CHAT_SECONDARY_BUTTON, ERROR, HELP } from '../utils/formStyles'

defineProps({
  // Whether the page holds edits a rollback would drop.
  unsaved: Boolean,
})
const emit = defineEmits(['rolled-back', 'signed-out'])

const SUPERADMIN_ID = '00000000001'
// The server puts it before a rollback's reason, or alone where none is given.
const ROLLBACK = '[ROLLBACK]'
// What it leaves, with a space, of the 255 characters the server keeps.
const ROLLBACK_REASON_MAX = 244
const ROW = 'flex flex-wrap items-center gap-3 p-4 border-b border-gray-100 dark:border-zinc-800 last:border-b-0'
const NAME = 'text-sm font-bold text-gray-900 dark:text-zinc-50'
const TAG = 'ml-2 align-middle text-[9px] font-black uppercase tracking-widest text-gray-500 dark:text-zinc-400'

const { addToast } = useToasts()
const history = ref(null)
const emails = ref({})
const error = ref('')
const busy = ref(false)
const asking = ref(false)
const target = ref(0)
// Kept through a rollback that is refused, for the same version.
const reason = ref('')

const when = (at) => new Date(at).toLocaleString([], withClock({ year: 'numeric', month: 'short', day: 'numeric', hour: '2-digit', minute: '2-digit' }))
const who = (id) => (id === SUPERADMIN_ID ? 'Superadmin' : emails.value[id] ?? id)

async function load() {
  const [list, admins] = await Promise.all([
    fetchAdminConfigurationHistories(),
    // Without them, an admin is shown by id.
    fetchAdmins().catch(() => null),
  ])
  if (list === null) return emit('signed-out')
  emails.value = Object.fromEntries((admins ?? []).map((a) => [a.id, a.email]))
  history.value = list
}

function ask(version) {
  if (version !== target.value) reason.value = ''
  target.value = version
  asking.value = true
}

function close() {
  asking.value = false
  reason.value = ''
}

async function rollback() {
  asking.value = false
  busy.value = true
  error.value = ''
  try {
    if (!(await rollbackAdminConfiguration(target.value, reason.value))) return emit('signed-out')
    reason.value = ''
    // Said before the list is read again, which may fail on its own.
    addToast(`Rolled back to version ${target.value}. It takes effect when the server restarts.`, 'success')
    emit('rolled-back')
    await load()
  } catch (err) {
    error.value = err.message
  } finally {
    busy.value = false
  }
}

onMounted(() => load().catch((err) => { error.value = err.message }))
</script>
