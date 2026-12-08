<!--
  Copyright 2026 Contextual, Inc. https://agentrq.com
  This notice may not be modified or removed.
  SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial
-->

<script setup>
/**
 * Settings › Secrets: the account's named secrets, for hook inputs. A value
 * is typed here and never shown again; each row says what uses it.
 */
import { computed, onMounted, ref } from 'vue'
import { createSecret, deleteSecret, fetchSecrets, rotateSecret } from '../api'
import { useToasts } from '../composables/useToasts'
import { onWebMCPChange } from '../composables/useWebMCPChanges'
import { timeAgo } from '../composables/usePano'
import { withClock } from '../composables/useTimeFormat'
import { CHAT_DANGER_BUTTON, CHAT_SECONDARY_BUTTON, HELP, PRIMARY_BUTTON, SECONDARY_BUTTON, fieldClass } from '../utils/formStyles'
import { MAX_SECRETS, nameError, toSecretName, usedBySentence, valueError } from '../utils/secrets'
import DeleteModal from './DeleteModal.vue'
import FormField from './FormField.vue'
import LoadingState from './LoadingState.vue'
import ModalShell from './ModalShell.vue'
import SecretValueInput from './SecretValueInput.vue'

const { notifyError, notifySuccess } = useToasts()

const secrets = ref([])
const loading = ref(true)
// The secret the dialog gives a new value, or null when it adds one.
const editing = ref(null)
const open = ref(false)
const name = ref('')
const value = ref('')
// What the server refused the name for, shown until it is changed.
const nameRefused = ref('')
// Errors show once a field was typed in, or on Save.
const touched = ref({ name: false, value: false })
const busy = ref(false)
const deleting = ref(null)

const atLimit = computed(() => secrets.value.length >= MAX_SECRETS)
const nameShown = computed(() => (editing.value || !touched.value.name ? '' : nameRefused.value || nameError(name.value)))
const valueShown = computed(() => (touched.value.value ? valueError(value.value) : ''))

async function load({ quiet = false } = {}) {
  if (!quiet) loading.value = true
  try {
    secrets.value = (await fetchSecrets()).secrets ?? []
  } catch (e) {
    notifyError(e.message)
  } finally {
    loading.value = false
  }
}

function openDialog(secret = null) {
  editing.value = secret
  name.value = ''
  value.value = ''
  nameRefused.value = ''
  touched.value = { name: false, value: false }
  open.value = true
}

// Made one the server takes as it is typed, the caret kept where it was.
function typeName(e) {
  const input = e.target
  const typed = input.value
  name.value = toSecretName(typed)
  if (typed !== name.value) {
    const caret = toSecretName(typed.slice(0, input.selectionStart ?? typed.length)).length
    input.value = name.value
    input.setSelectionRange(caret, caret)
  }
  nameRefused.value = ''
  touched.value.name = true
}

function typeValue(v) {
  value.value = v
  touched.value.value = true
}

async function save() {
  touched.value = { name: true, value: true }
  if (busy.value || nameShown.value || valueShown.value) return
  busy.value = true
  try {
    if (editing.value) {
      await rotateSecret(editing.value.id, value.value)
      notifySuccess(`Saved a new value for ${editing.value.name}.`)
    } else {
      await createSecret({ name: name.value, value: value.value })
      notifySuccess(`Added ${name.value}.`)
    }
    close()
    await load({ quiet: true })
  } catch (e) {
    if (!editing.value && e.status === 409) nameRefused.value = e.message
    else notifyError(e.message)
  } finally {
    busy.value = false
  }
}

async function remove() {
  const secret = deleting.value
  deleting.value = null
  try {
    await deleteSecret(secret.id)
    secrets.value = secrets.value.filter((s) => s.id !== secret.id)
    notifySuccess(`Deleted ${secret.name}.`)
  } catch (e) {
    // Deleted already, elsewhere: the row goes too.
    if (e.status === 404) secrets.value = secrets.value.filter((s) => s.id !== secret.id)
    notifyError(e.message)
  }
}

function close() {
  value.value = ''
  open.value = false
}

// The title asks; these say what the delete breaks.
const deleteMessage = (s) => (s.usedBy.length
  ? `Used by ${usedBySentence(s.usedBy)}: their deliveries fail until you give them another secret. This cannot be undone.`
  : 'This cannot be undone.')
const rotateMessage = (s) => (s.usedBy.length ? `Used by ${usedBySentence(s.usedBy)}: they get the new value on their next delivery.` : '')
const when = (at) => new Date(at).toLocaleString([], withClock({ year: 'numeric', month: 'short', day: 'numeric', hour: '2-digit', minute: '2-digit' }))

onMounted(load)
onWebMCPChange(() => load({ quiet: true }))
</script>

<template>
  <div data-test="settings-secrets" class="space-y-6 animate-in fade-in slide-in-from-bottom-2 duration-300">
    <div class="flex flex-wrap items-start justify-between gap-3">
      <p :class="HELP" class="max-w-xl">Secrets you keep for hooks. AgentRQ stores them encrypted and never shows a value again; agents only ever see the name.</p>
      <button v-if="secrets.length" type="button" data-test="secret-add" :disabled="atLimit" :class="SECONDARY_BUTTON" @click="openDialog()">Add secret</button>
    </div>

    <LoadingState v-if="loading" label="Loading secrets…" />

    <div v-else-if="!secrets.length" data-test="secrets-empty"
      class="py-12 px-4 border border-dashed border-gray-200 dark:border-zinc-800 rounded-xl text-center">
      <p class="text-sm font-semibold text-gray-600 dark:text-zinc-300 mb-1">No secrets yet</p>
      <p class="text-xs text-gray-500 dark:text-zinc-400">Add one here, or let an agent ask you for one: it sends you a secure link.</p>
      <button type="button" data-test="secret-add-empty" :class="PRIMARY_BUTTON" class="mt-4" @click="openDialog()">Add secret</button>
    </div>

    <template v-else>
      <p v-if="atLimit" data-test="secrets-limit" :class="HELP">You have {{ MAX_SECRETS }} secrets, the most an account may keep. Delete one to add another.</p>
      <ul class="space-y-1" aria-label="Secrets">
        <li v-for="s in secrets" :key="s.id" data-test="secret-row"
          class="group flex flex-wrap sm:flex-nowrap items-center gap-x-3 gap-y-2 px-3 py-2.5 rounded-lg hover:bg-gray-50 dark:hover:bg-zinc-800/60 focus-within:bg-gray-50 dark:focus-within:bg-zinc-800/60">
          <svg class="w-4 h-4 shrink-0 text-gray-400 dark:text-zinc-500" viewBox="0 0 20 20" fill="currentColor" aria-hidden="true"><path fill-rule="evenodd" d="M8 7a5 5 0 1 1 3.61 4.804l-1.903 1.903A1 1 0 0 1 9 14H8v1a1 1 0 0 1-1 1H6v1a1 1 0 0 1-1 1H3a1 1 0 0 1-1-1v-2a1 1 0 0 1 .293-.707L8.196 8.39A5.002 5.002 0 0 1 8 7Zm5-3a.75.75 0 0 0 0 1.5A1.5 1.5 0 0 1 14.5 7 .75.75 0 0 0 16 7a3 3 0 0 0-3-3Z" clip-rule="evenodd" /></svg>
          <div class="min-w-0 flex-1">
            <p data-test="secret-name" class="text-sm font-bold font-mono text-gray-800 dark:text-zinc-200 truncate">{{ s.name }}</p>
            <p data-test="secret-uses" class="mt-0.5 flex flex-wrap items-center gap-1 text-[11px] text-gray-500 dark:text-zinc-400">
              <template v-if="s.usedBy.length">
                <span>Used by</span>
                <RouterLink v-for="u in s.usedBy.slice(0, 2)" :key="u.id" :to="`/events/hooks/${u.id}`" data-test="secret-use"
                  class="inline-flex items-center h-5 px-1.5 rounded bg-gray-100 dark:bg-zinc-800 text-gray-700 dark:text-zinc-300 hover:text-gray-900 dark:hover:text-white">{{ u.name }}</RouterLink>
                <span v-if="s.usedBy.length > 2" :title="usedBySentence(s.usedBy.slice(2))">+{{ s.usedBy.length - 2 }}</span>
              </template>
              <span v-else>Not used</span>
            </p>
          </div>
          <span class="w-24 shrink-0 text-right text-[11px] text-gray-400 dark:text-zinc-500 tabular-nums" :title="when(s.updatedAt)">Updated {{ timeAgo(s.updatedAt) }}</span>
          <div data-test="secret-actions" class="flex gap-2 shrink-0 pl-7 sm:pl-0 sm:opacity-0 sm:group-hover:opacity-100 sm:group-focus-within:opacity-100 [@media(hover:none)]:opacity-100">
            <button type="button" data-test="secret-rotate" :aria-label="`Rotate ${s.name}`" :class="CHAT_SECONDARY_BUTTON" @click="openDialog(s)">Rotate</button>
            <button type="button" data-test="secret-delete" :aria-label="`Delete ${s.name}`" :class="CHAT_DANGER_BUTTON" @click="deleting = s">Delete</button>
          </div>
        </li>
      </ul>
    </template>

    <ModalShell :show="open" as="form" anchored :title="editing ? `Rotate ${editing.name}` : 'Add secret'" @close="close" @submit="save">
      <template #icon><svg class="h-5 w-5" viewBox="0 0 20 20" fill="currentColor" aria-hidden="true"><path fill-rule="evenodd" d="M8 7a5 5 0 1 1 3.61 4.804l-1.903 1.903A1 1 0 0 1 9 14H8v1a1 1 0 0 1-1 1H6v1a1 1 0 0 1-1 1H3a1 1 0 0 1-1-1v-2a1 1 0 0 1 .293-.707L8.196 8.39A5.002 5.002 0 0 1 8 7Z" clip-rule="evenodd" /></svg></template>
      <p v-if="editing && rotateMessage(editing)" data-test="secret-rotate-uses">{{ rotateMessage(editing) }}</p>
      <FormField v-if="!editing" v-slot="f" label="Name" required :error="nameShown" description="Letters, digits and _; starts with a letter.">
        <input :id="f.id" data-test="secret-name-input" :value="name" autocomplete="off" spellcheck="false" autofocus
          placeholder="PAGERDUTY_WEBHOOK_SECRET" :aria-describedby="f.describedBy" :aria-invalid="f.invalid"
          :class="[fieldClass(f.invalid), 'font-mono']" @input="typeName" />
      </FormField>
      <FormField v-slot="f" :label="editing ? 'New value' : 'Value'" required :error="valueShown">
        <SecretValueInput :id="f.id" :model-value="value" :described-by="f.describedBy" :invalid="f.invalid" :autofocus="!!editing"
          @update:model-value="typeValue" />
      </FormField>
      <template #footer>
        <button type="button" :class="SECONDARY_BUTTON" @click="close">Cancel</button>
        <button type="submit" data-test="secret-save" :disabled="busy" :class="PRIMARY_BUTTON">
          {{ busy ? 'Saving…' : editing ? 'Save new value' : 'Save secret' }}
        </button>
      </template>
    </ModalShell>

    <DeleteModal :show="!!deleting" :title="deleting ? `Delete ${deleting.name}?` : ''" :message="deleting ? deleteMessage(deleting) : ''"
      @close="deleting = null" @confirm="remove" />
  </div>
</template>
