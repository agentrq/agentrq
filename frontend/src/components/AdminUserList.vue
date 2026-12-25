<!--
  Copyright 2026 Contextual, Inc. https://agentrq.com
  This notice may not be modified or removed.
  SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial
-->

<template>
  <div class="flex flex-col gap-4">
    <form v-if="!readonly" novalidate data-test="admin-add-form" class="flex flex-wrap items-start gap-2" @submit.prevent="add">
      <div class="flex-1 basis-60 min-w-0">
        <input v-model="email" data-test="admin-email" type="email" aria-label="Email of the admin to add" placeholder="name@example.com"
          v-bind="noAutofill()" :aria-invalid="!!error" :aria-describedby="error ? 'admin-add-error' : undefined" :disabled="busy" :class="fieldClass(!!error)" />
        <FieldError v-if="error" id="admin-add-error" data-test="admin-add-error" :message="error" />
      </div>
      <button type="submit" data-test="admin-add" :disabled="busy || !email.trim()" :class="PRIMARY_BUTTON" class="h-[42px]">Add admin</button>
    </form>

    <ul class="bg-white dark:bg-zinc-900 border border-gray-200 dark:border-zinc-800 rounded-sm shadow-sm">
      <li data-test="superadmin-row" :class="ROW">
        <div class="min-w-0 flex-1">
          <p :class="NAME">Superadmin<span v-if="session.role === 'sys_superadmin'" :class="TAG">You</span></p>
          <p :class="HELP">Signs in with the root access token. ID <span class="font-mono">{{ SUPERADMIN_ID }}</span></p>
        </div>
      </li>
      <li v-for="a in admins" :key="a.id" data-test="admin-row" :class="[ROW, a.deletedAt && 'opacity-60']">
        <div class="min-w-0 flex-1">
          <p :class="NAME">
            <!-- calt off: Inter draws the x between an id's digits as ×. -->
            <span class="break-all [font-feature-settings:'calt'_0]">{{ a.email }}</span>
            <span v-if="a.id === session.id" :class="TAG">You</span>
            <span v-if="a.deletedAt" :class="TAG">Deleted</span>
          </p>
          <p :class="HELP">
            <template v-if="a.deletedAt">Deleted {{ when(a.deletedAt) }}</template>
            <template v-else>{{ a.lastSignedInAt ? `Last signed in ${when(a.lastSignedInAt)}` : 'Never signed in' }}</template>
            · Added {{ when(a.createdAt) }} · ID <span class="font-mono">{{ a.id }}</span>
          </p>
        </div>
        <button v-if="!readonly && !a.deletedAt" type="button" data-test="admin-delete" :aria-label="`Delete ${a.email}`" :disabled="busy" :class="CHAT_DANGER_BUTTON" @click="deleting = a">Delete</button>
      </li>
    </ul>

    <DeleteModal :show="!!deleting" title="Delete admin"
      :message="deleting ? `Delete ${deleting.email}? They are signed out of the admin pages at once and can no longer sign in. Their email address is erased. A record with only their ID and dates stays for the audit log.` : ''"
      @close="deleting = null" @confirm="remove" />
  </div>
</template>

<script setup>
/**
 * The admins who may sign in with OIDC, under the superadmin, who always can.
 * A deleted one stays listed, as the audit log's ids still name it.
 */
import { ref } from 'vue'
import DeleteModal from './DeleteModal.vue'
import FieldError from './FieldError.vue'
import { useToasts } from '../composables/useToasts'
import { withClock } from '../composables/useTimeFormat'
import { createAdmin, deleteAdmin } from '../api'
import { CHAT_DANGER_BUTTON, fieldClass, HELP, PRIMARY_BUTTON } from '../utils/formStyles'
import { noAutofill } from '../utils/secretFields'

defineProps({
  admins: { type: Array, required: true },
  // Who is signed in, from fetchAdminSession.
  session: { type: Object, required: true },
  readonly: Boolean,
})
const emit = defineEmits(['added', 'deleted', 'signed-out'])

const SUPERADMIN_ID = '00000000001'
const ROW = 'flex flex-wrap items-center gap-3 p-4 border-b border-gray-100 dark:border-zinc-800 last:border-b-0'
const NAME = 'text-sm font-bold text-gray-900 dark:text-zinc-50'
const TAG = 'ml-2 align-middle text-[9px] font-black uppercase tracking-widest text-gray-500 dark:text-zinc-400'

const { addToast } = useToasts()
const email = ref('')
const error = ref('')
const busy = ref(false)
const deleting = ref(null)

const when = (at) => new Date(at).toLocaleString([], withClock({ year: 'numeric', month: 'short', day: 'numeric', hour: '2-digit', minute: '2-digit' }))

/** Runs one call, saying what went wrong; null then, or once signed out. */
async function act(fn) {
  busy.value = true
  error.value = ''
  try {
    const res = await fn()
    if (res) return res
    emit('signed-out')
  } catch (err) {
    error.value = err.message
  } finally {
    busy.value = false
  }
  return null
}

async function add() {
  const admin = await act(() => createAdmin(email.value.trim()))
  if (!admin) return
  email.value = ''
  emit('added', admin)
  addToast(`Added ${admin.email}.`, 'success')
}

async function remove() {
  const admin = deleting.value
  deleting.value = null
  if (!(await act(() => deleteAdmin(admin.id)))) return
  emit('deleted')
  addToast(`Deleted ${admin.email}.`, 'success')
}
</script>
