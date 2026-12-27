<!--
  Copyright 2026 Contextual, Inc. https://agentrq.com
  This notice may not be modified or removed.
  SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial
-->

<template>
  <AdminLayout>
    <div class="flex flex-col w-full">
      <div class="w-full px-4 py-2 mb-6 shrink-0 flex flex-row items-start justify-between gap-4">
        <div class="flex flex-col min-w-0 flex-1">
          <h1 class="text-lg md:text-2xl font-black text-gray-800 dark:text-zinc-200 truncate leading-tight">Hooks</h1>
          <p class="text-xs text-gray-500 dark:text-zinc-400 mt-0.5">
            Built into this server: every account can turn requests from outside services into events with them.
          </p>
        </div>
        <PageActionButton data-test="hook-add" @click="pick('')" :disabled="busy">
          Add hook
        </PageActionButton>
        <input ref="fileInput" data-test="hook-file" type="file" accept=".wasm,application/wasm" class="hidden" @change="upload" />
      </div>

      <div class="px-4 flex flex-col gap-4 pb-10">
        <div v-if="error && !failed" data-test="hook-error" role="alert"
          class="p-3 rounded-sm bg-red-50 dark:bg-red-500/10 border border-red-200 dark:border-red-500/30 text-xs text-red-700 dark:text-red-300 break-words">
          {{ error }}
        </div>

        <LoadingState v-if="hooks === null" class="py-8" />

        <div v-else-if="!hooks.length" data-test="hook-empty" class="border-t border-line pt-6">
          <p class="text-sm font-bold text-ink">No built-in hooks yet</p>
          <p class="mt-1 text-xs/5 text-quiet">
            Add the <span class="font-mono">agentrq-hook-*.wasm</span> files that come with the server's release.
          </p>
        </div>

        <div v-else class="@container/settings border-t border-line">
          <SettingsEntry v-for="hook in hooks" :key="hook.id" data-test="hook-row" :name="hook.name" heading="h2">
            <template #title>
              <HookIcon :name="hook.name" :icon="hook.icon" />
              <span class="min-w-0 flex-1">
                <span class="block text-sm/5 font-medium text-ink wrap-anywhere">{{ hook.name }} <span class="font-normal text-quiet">{{ hook.version }}</span></span>
                <span v-if="hook.description" class="block text-xs/5 text-quiet wrap-anywhere">{{ hook.description }}</span>
              </span>
            </template>
            <template #beside>
              <!-- The switch says it aloud already. -->
              <span aria-hidden="true" data-test="hook-state" class="w-6 shrink-0 text-right text-xs text-quiet">{{ hook.enabled ? 'On' : 'Off' }}</span>
              <ToggleSwitch data-test="hook-enabled" class="shrink-0" :model-value="hook.enabled" :aria-label="hook.name" :disabled="busy" @update:model-value="toggle(hook)" />
            </template>
            <div class="@min-[40rem]/settings:pl-11">
              <dl class="text-xs/5 text-ink">
                <div :class="FACT">
                  <dt class="text-quiet">Events</dt>
                  <dd data-test="hook-events" class="font-mono text-[11px]/5 wrap-anywhere"><template v-for="(event, i) in hook.events" :key="event.name">{{ i ? ', ' : '' }}<span :title="event.description">{{ event.name }}</span></template></dd>
                </div>
                <div :class="FACT">
                  <dt class="text-quiet">Asks an account for</dt>
                  <dd data-test="hook-inputs" class="wrap-anywhere"><template v-for="(input, i) in hook.inputs" :key="input.name">{{ i ? ', ' : '' }}<span class="font-mono text-[11px]">{{ input.name }}</span>{{ kind(input) }}</template><template v-if="!hook.inputs.length">Nothing</template></dd>
                </div>
                <div :class="FACT">
                  <dt class="text-quiet">File</dt>
                  <dd data-test="hook-file-facts">{{ size(hook.sizeBytes) }}, sha256 <span class="font-mono text-[11px] break-all">{{ hook.sha256 }}</span></dd>
                </div>
              </dl>
              <div class="mt-3 flex flex-wrap gap-2">
                <button type="button" data-test="hook-upgrade" :aria-label="`Upgrade ${hook.name}`" :disabled="busy" @click="pick(hook.id)" :class="SECONDARY_BUTTON">Upgrade</button>
                <button type="button" data-test="hook-delete" :aria-label="`Delete ${hook.name}`" :disabled="busy" @click="deleting = hook" :class="QUIET_DANGER_BUTTON">Delete</button>
              </div>
              <p class="mt-3 text-xs/5 text-quiet text-pretty">
                An upgrade keeps every registration, and is refused if it would break one. A hook that is registered can't be deleted; off, it accepts no requests.
              </p>
            </div>
            <!-- On the line itself, so it is seen with the entry closed too. -->
            <template v-if="error && failed === hook.id" #after>
              <FieldError role="alert" data-test="hook-error" class="pb-3 @min-[40rem]/settings:pl-18" :message="error" />
            </template>
          </SettingsEntry>
        </div>
      </div>
    </div>
    <DeleteModal :show="!!deleting" title="Delete hook"
      :message="deleting ? `Delete the hook ${deleting.name}? Accounts can no longer register it. This is refused while anything registers it.` : ''"
      @close="deleting = null" @confirm="remove" />
  </AdminLayout>
</template>

<script setup>
/**
 * The operator's built-in hooks: add one from its .wasm file, upgrade it,
 * turn it off for every account, or delete it.
 */
import { onMounted, ref } from 'vue'
import { QUIET_DANGER_BUTTON, SECONDARY_BUTTON } from '../utils/formStyles'
import { useRouter } from 'vue-router'
import AdminLayout from '../components/AdminLayout.vue'
import LoadingState from '../components/LoadingState.vue'
import DeleteModal from '../components/DeleteModal.vue'
import FieldError from '../components/FieldError.vue'
import SettingsEntry from '../components/SettingsEntry.vue'
import HookIcon from '../components/HookIcon.vue'
import ToggleSwitch from '../components/ToggleSwitch.vue'
import { useToasts } from '../composables/useToasts'
import { deleteAdminHook, fetchAdminHooks, setAdminHookEnabled, uploadAdminHook } from '../api'
import PageActionButton from '../components/PageActionButton.vue'

// A fact and what it is, side by side as a setting is, where there is room.
const FACT = 'grid gap-x-10 py-1 @min-[40rem]/settings:grid-cols-[minmax(0,15rem)_minmax(0,1fr)]'

const router = useRouter()
const hooks = ref(null)
const error = ref('')
// The hook the error is about, or '' for the page.
const failed = ref('')
const deleting = ref(null)
const { addToast } = useToasts()
const busy = ref(false)
const fileInput = ref(null)
// The hook the next picked file upgrades; '' adds a new one.
let upgrading = ''

const signedOut = () => router.replace('/admin/login')

/** Runs one call, saying what went wrong, at the hook with this id if it is about one; false once the session has ended. */
async function act(fn, id = '') {
  busy.value = true
  error.value = ''
  failed.value = id
  try {
    const res = await fn()
    if (res === null || res === false) {
      signedOut()
      return false
    }
    return res
  } catch (err) {
    error.value = err.message
    return false
  } finally {
    busy.value = false
  }
}

async function load() {
  const list = await act(fetchAdminHooks)
  if (list) hooks.value = list
  else if (hooks.value === null && error.value) hooks.value = []
}

function pick(id) {
  upgrading = id
  fileInput.value.value = ''
  fileInput.value.click()
}

async function upload(e) {
  const file = e.target.files?.[0]
  if (!file) return
  const id = upgrading
  const hook = await act(() => uploadAdminHook(file, id), id)
  if (!hook) return
  await load()
  addToast(id ? `Upgraded ${hook.name} to ${hook.version}.` : `Added ${hook.name} ${hook.version}.`, 'success')
}

async function toggle(hook) {
  const updated = await act(() => setAdminHookEnabled(hook.id, !hook.enabled), hook.id)
  if (updated) hooks.value = hooks.value.map((h) => (h.id === updated.id ? updated : h))
}

async function remove() {
  const hook = deleting.value
  deleting.value = null
  if (await act(() => deleteAdminHook(hook.id), hook.id)) {
    hooks.value = hooks.value.filter((h) => h.id !== hook.id)
    addToast(`Deleted ${hook.name}.`, 'success')
  }
}

/** What an account should know of an input: " (secret, optional)". */
function kind({ secret, required }) {
  const said = [secret && 'secret', !required && 'optional'].filter(Boolean).join(', ')
  return said && ` (${said})`
}

function size(bytes) {
  return bytes >= 1 << 20 ? `${(bytes / (1 << 20)).toFixed(1)} MB` : `${Math.max(1, Math.round(bytes / 1024))} KB`
}

onMounted(load)
</script>
