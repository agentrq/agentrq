<!--
  Copyright 2027 Contextual, Inc. https://agentrq.com
  This notice may not be modified or removed.
  SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial
-->

<template>
  <AdminLayout>
    <div class="flex flex-col w-full">
      <div class="w-full px-4 py-2 mb-6 shrink-0">
        <h1 class="text-lg md:text-2xl font-black text-gray-800 dark:text-zinc-200 truncate leading-tight">Maintenance</h1>
        <p class="text-xs text-gray-500 dark:text-zinc-400 mt-0.5">
          While it is on, only admins are served and only their changes are saved, so the database can be copied or moved.
        </p>
      </div>

      <div class="px-4 flex flex-col gap-6 pb-10 max-w-2xl">
        <div v-if="error" data-test="maintenance-error" role="alert"
          class="p-3 rounded-sm bg-red-50 dark:bg-red-500/10 border border-red-200 dark:border-red-500/30 text-xs text-red-700 dark:text-red-300 break-words">
          {{ error }}
        </div>

        <LoadingState v-if="!status && !error" class="py-8" />

        <template v-if="status">
          <section v-if="active" data-test="maintenance-status" role="status" :class="['rounded-sm border p-4 text-sm', status.quiet ? QUIET : WAITING]">
            <p class="font-bold">{{ status.quiet ? 'On, and the database is quiet: a copy can begin.' : 'On, but the database is not quiet yet.' }}</p>
            <p v-if="status.quiet" class="mt-1 text-xs/5">
              Every table refuses each write but an admin's. A copy made now is in maintenance too: switch it off there.
            </p>
            <p v-else-if="status.unguarded.length" class="mt-1 text-xs/5 wrap-anywhere">
              This cannot be proved for these tables: <span class="font-mono text-[11px]">{{ status.unguarded.join(', ') }}</span>
            </p>
            <p v-else-if="status.problem" class="mt-1 text-xs/5 wrap-anywhere">
              The database cannot be closed yet, it is tried again: <span class="font-mono text-[11px]">{{ status.problem }}</span>
            </p>
            <p v-else-if="status.waitingFor" class="mt-1 text-xs/5 wrap-anywhere">
              A write to <span class="font-mono text-[11px]">{{ status.waitingFor }}</span> is still open.
            </p>
            <p v-else class="mt-1 text-xs/5">The servers finish what they were doing, for half a minute at most.</p>
            <ul v-if="status.servers.length" class="mt-3 text-xs/5">
              <li v-for="(server, i) in status.servers" :key="i" data-test="maintenance-server" class="wrap-anywhere">
                <span class="font-mono text-[11px]">{{ server.name }}</span>: {{ server.drained ? 'has stopped writing' : status.quiet ? 'did not finish in time; what it still writes is refused' : 'is finishing' }}
              </li>
            </ul>
            <p class="mt-3 text-xs/5 wrap-anywhere">
              A cluster's own tables stay writable and need no copy: <span class="font-mono text-[11px]">{{ status.openTables.join(', ') }}</span>
            </p>
          </section>

          <form class="flex flex-col gap-4" data-test="maintenance-form" @submit.prevent="submit">
            <div class="space-y-1.5">
              <label for="maintenance-message" :class="LABEL">Text (optional)</label>
              <textarea id="maintenance-message" v-model="message" data-test="maintenance-text" rows="3" :maxlength="MAX_TEXT" :class="FIELD" @input="changed = true"></textarea>
              <p :class="HELP">Shown on the maintenance page, and told to agents.</p>
            </div>
            <div class="space-y-1.5">
              <span :class="LABEL">Expected end (optional)</span>
              <DateTimeInput :model-value="endsAt" data-test="maintenance-until" :class="FIELD" @update:model-value="setEnd" />
            </div>
            <div class="flex flex-wrap gap-2">
              <template v-if="active">
                <button type="submit" data-test="maintenance-save" :class="SECONDARY_BUTTON" :disabled="busy || !changed">Save</button>
                <button type="button" data-test="maintenance-off" :class="PRIMARY_BUTTON" :disabled="busy" @click="act(endAdminMaintenance)">Switch maintenance off</button>
              </template>
              <button v-else type="submit" data-test="maintenance-on" :class="PRIMARY_BUTTON" :disabled="busy">Switch maintenance on…</button>
            </div>
          </form>
        </template>
      </div>
    </div>

    <ModalShell :show="asking" title="Switch maintenance on?" as="form" teleport anchored data-test="maintenance-confirm" @close="asking = false" @submit="start">
      <p class="text-sm text-gray-600 dark:text-zinc-300">
        Everybody but the admins sees the maintenance page, and agents, scheduled tasks and hooks wait, until you switch it off. Nobody is signed out.
      </p>
      <template #footer>
        <button type="button" :class="CANCEL_BUTTON" @click="asking = false">Cancel</button>
        <button type="submit" data-test="maintenance-confirm-on" :class="PRIMARY_BUTTON" :disabled="busy">Switch on</button>
      </template>
    </ModalShell>
  </AdminLayout>
</template>

<script setup>
/** The operator's switch for maintenance mode, and whether the database is quiet. */
import { computed, onMounted, onUnmounted, ref } from 'vue'
import { useRouter } from 'vue-router'
import AdminLayout from '../components/AdminLayout.vue'
import DateTimeInput from '../components/DateTimeInput.vue'
import LoadingState from '../components/LoadingState.vue'
import ModalShell from '../components/ModalShell.vue'
import { endAdminMaintenance, fetchAdminMaintenance, startAdminMaintenance, updateAdminMaintenance } from '../api'
import { CANCEL_BUTTON, FIELD, HELP, LABEL, PRIMARY_BUTTON, SECONDARY_BUTTON } from '../utils/formStyles'

const QUIET = 'border-green-200 dark:border-green-500/30 bg-green-50 dark:bg-green-500/10 text-green-800 dark:text-green-300'
const WAITING = 'border-amber-200 dark:border-amber-500/30 bg-amber-50 dark:bg-amber-500/10 text-amber-800 dark:text-amber-300'
// The server's own limit.
const MAX_TEXT = 500
const LOOK_EVERY_MS = 2000

const router = useRouter()
const status = ref(null)
const error = ref('')
const busy = ref(false)
const asking = ref(false)
const message = ref('')
const endsAt = ref('')
// Typed in since it was read: what another admin saves shows until then.
const changed = ref(false)
const active = computed(() => status.value?.phase !== 'off')

/** An instant as DateTimeInput takes it, on this browser's clock. */
function local(iso) {
  if (!iso) return ''
  const d = new Date(iso)
  return new Date(d - d.getTimezoneOffset() * 60_000).toISOString().slice(0, 16)
}

function show(now) {
  status.value = now
  if (changed.value) return
  message.value = active.value ? now.message : ''
  endsAt.value = active.value ? local(now.endsAt) : ''
}

function setEnd(value) {
  endsAt.value = value
  changed.value = true
}

/** Makes a change, if any, and shows how it then stands. */
async function act(call) {
  busy.value = true
  error.value = ''
  try {
    const now = await call({ message: message.value, endsAt: endsAt.value ? new Date(endsAt.value).toISOString() : null })
    if (!now) return router.replace('/admin/login')
    changed.value = false
    show(now)
  } catch (err) {
    error.value = err.message
  } finally {
    busy.value = false
  }
}

function submit() {
  if (active.value) act(updateAdminMaintenance)
  else asking.value = true
}

function start() {
  asking.value = false
  act(startAdminMaintenance)
}

let timer = null
let gone = false
async function look() {
  try {
    const now = await fetchAdminMaintenance()
    if (gone) return
    if (!now) return router.replace('/admin/login')
    // One read before a change of this page's own is old.
    if (!busy.value) {
      show(now)
      if (error.value === UNREAD) error.value = ''
    }
  } catch {
    if (!status.value) error.value = UNREAD
  }
  if (!gone) timer = setTimeout(look, LOOK_EVERY_MS)
}
const UNREAD = 'Whether maintenance is on could not be read. Trying again…'
onMounted(look)
onUnmounted(() => { gone = true; clearTimeout(timer) })
</script>
