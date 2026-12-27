<!--
  Copyright 2026 Contextual, Inc. https://agentrq.com
  This notice may not be modified or removed.
  SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial
-->

<template>
  <div class="flex-1 min-h-0 flex flex-col">
    <SettingsPanel data-test="admin-users" title="People" help="They sign in with the provider on the other tab.">
      <ul>
        <li data-test="superadmin-row" :class="ROW">
          <div class="min-w-0 flex-1">
            <p :class="NAME">Superadmin<span v-if="session.role === 'sys_superadmin'" :class="TAG">You</span></p>
            <p :class="NOTE">Signs in with the root access token · ID <span class="font-mono">{{ SUPERADMIN_ID }}</span></p>
          </div>
        </li>
        <li v-for="a in admins" :key="a.id" data-test="admin-row" :class="ROW">
          <div class="min-w-0 flex-1">
            <p :class="[NAME, a.deletedAt && 'text-quiet!']">
              <!-- calt off: Inter draws the x between an id's digits as ×. -->
              <span class="break-all [font-feature-settings:'calt'_0]">{{ a.email }}</span>
              <span v-if="a.id === session.id" :class="TAG">You</span>
              <span v-if="a.deletedAt" :class="TAG">Deleted</span>
            </p>
            <p :class="NOTE">
              <template v-if="a.deletedAt">Deleted {{ when(a.deletedAt) }}</template>
              <template v-else>{{ a.lastSignedInAt ? `Last signed in ${when(a.lastSignedInAt)}` : 'Never signed in' }}</template>
              · Added {{ when(a.createdAt) }} · ID <span class="font-mono">{{ a.id }}</span>
            </p>
            <FieldError v-if="error && failed === a.id" role="alert" data-test="admin-error" :message="error" />
          </div>
          <button v-if="!readonly && !a.deletedAt" type="button" data-test="admin-delete" :aria-label="`Delete ${a.email}`" :disabled="busy" :class="QUIET_DANGER_BUTTON" class="shrink-0" @click="deleting = a">Delete</button>
        </li>
      </ul>

      <form v-if="!readonly" novalidate data-test="admin-add-form" class="pt-3 border-t border-line" @submit.prevent="add">
        <SettingRow label="Add an admin by email" :error="failed ? '' : error">
          <template #default="f">
            <div class="flex flex-wrap gap-2 max-w-xl">
              <input :id="f.id" v-model="email" data-test="admin-email" type="email" placeholder="name@example.com"
                v-bind="noAutofill()" :readonly="busy" :aria-invalid="f.invalid || undefined" :aria-describedby="f.describedBy" :class="fieldClass(f.invalid)" class="flex-1 basis-40 min-w-0" @input="error = ''" />
              <button type="submit" data-test="admin-add" :disabled="busy || !email.trim()" :class="PRIMARY_BUTTON" class="shrink-0 min-h-[42px]">Add admin</button>
            </div>
          </template>
        </SettingRow>
      </form>
    </SettingsPanel>

    <!-- Outside the panel, whose container would hold it in. -->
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
import SettingRow from './SettingRow.vue'
import SettingsPanel from './SettingsPanel.vue'
import { useToasts } from '../composables/useToasts'
import { withClock } from '../composables/useTimeFormat'
import { createAdmin, deleteAdmin } from '../api'
import { fieldClass, PRIMARY_BUTTON, QUIET_DANGER_BUTTON } from '../utils/formStyles'
import { noAutofill } from '../utils/secretFields'

defineProps({
  admins: { type: Array, required: true },
  // Who is signed in, from fetchAdminSession.
  session: { type: Object, required: true },
  readonly: Boolean,
})
const emit = defineEmits(['added', 'deleted', 'signed-out'])

const SUPERADMIN_ID = '00000000001'
const ROW = 'flex items-center gap-4 py-2.5 min-h-14 border-t border-line first:border-t-0'
const NAME = 'text-sm/6 font-medium text-ink'
const NOTE = 'text-xs/5 text-quiet'
const TAG = 'ml-2 font-normal text-quiet'

const { addToast } = useToasts()
const email = ref('')
const error = ref('')
// The admin the error is about, or '' for the one being added.
const failed = ref('')
const busy = ref(false)
const deleting = ref(null)

const when = (at) => new Date(at).toLocaleString([], withClock({ year: 'numeric', month: 'short', day: 'numeric', hour: '2-digit', minute: '2-digit' }))

/** Runs one call, saying what went wrong, at the admin with this id if it is about one; null then, or once signed out. */
async function act(fn, id = '') {
  busy.value = true
  failed.value = id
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
  if (!(await act(() => deleteAdmin(admin.id), admin.id))) return
  emit('deleted')
  addToast(`Deleted ${admin.email}.`, 'success')
}
</script>
