<!--
  Copyright 2027 Contextual, Inc. https://agentrq.com
  This notice may not be modified or removed.
  SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial
-->

<template>
  <AdminLayout fill>
    <div class="flex flex-col w-full flex-1 min-h-0">
      <div class="w-full px-4 py-2 mb-6 shrink-0 flex flex-wrap items-start justify-between gap-4">
        <div class="flex flex-col min-w-0 flex-1 basis-60">
          <h1 class="text-lg md:text-2xl font-black text-gray-800 dark:text-zinc-200 truncate leading-tight">Admins</h1>
          <p class="text-xs text-gray-500 dark:text-zinc-400 mt-0.5">
            Who may sign in to these pages, and the provider they sign in with.
          </p>
        </div>
        <!-- 39px tall, so 3.5px higher to be centred beside the title. -->
        <div class="md:relative md:-top-[3.5px]">
          <SegmentedControl v-model="tab" :options="TABS" uppercase aria-label="Admins section" />
        </div>
      </div>

      <div class="px-4 flex flex-col gap-4 flex-1 min-h-0">
        <div v-if="error" data-test="admins-error" role="alert"
          class="p-3 rounded-sm bg-red-50 dark:bg-red-500/10 border border-red-200 dark:border-red-500/30 text-xs text-red-700 dark:text-red-300 break-words">
          {{ error }}
        </div>
        <p v-if="session && !superadmin" data-test="admins-readonly" role="note" class="text-xs/5 text-quiet">
          Only the superadmin, who signs in with the root access token, can change this page.
        </p>

        <LoadingState v-if="loading" class="py-8" />
        <template v-else-if="session">
          <!-- Hidden, not gone: what is typed on one tab is there after a look at the other. -->
          <AdminOidcForm v-show="tab === OIDC" :provider="provider" :readonly="!superadmin" @saved="saved" @signed-out="signedOut" />
          <AdminUserList v-show="tab === USERS" :admins="admins" :session="session" :readonly="!superadmin"
            @added="admins = [...admins, $event]" @deleted="readAdmins" @signed-out="signedOut" />
        </template>
      </div>
    </div>
  </AdminLayout>
</template>

<script setup>
/**
 * Who may sign in to the admin pages: the OIDC provider they sign in with, and
 * the admins themselves. Every admin sees both; only the superadmin changes
 * them, which the server enforces.
 */
import { computed, onMounted, ref } from 'vue'
import { useRouter } from 'vue-router'
import AdminLayout from '../components/AdminLayout.vue'
import AdminOidcForm from '../components/AdminOidcForm.vue'
import AdminUserList from '../components/AdminUserList.vue'
import LoadingState from '../components/LoadingState.vue'
import SegmentedControl from '../components/SegmentedControl.vue'
import { useToasts } from '../composables/useToasts'
import { fetchAdminOidc, fetchAdmins, fetchAdminSession } from '../api'

const OIDC = 'oidc'
const USERS = 'users'
const TABS = [
  { value: OIDC, label: 'Provider', test: 'admins-tab-oidc' },
  { value: USERS, label: 'People', test: 'admins-tab-users' },
]

const router = useRouter()
const { addToast } = useToasts()
const tab = ref(OIDC)
const session = ref(null)
const provider = ref(null)
const admins = ref(null)
const error = ref('')
const loading = ref(true)
const superadmin = computed(() => session.value?.role === 'sys_superadmin')

const signedOut = () => router.replace('/admin/login')

async function load() {
  error.value = ''
  try {
    const [who, oidc, list] = await Promise.all([fetchAdminSession(), fetchAdminOidc(), fetchAdmins()])
    if (!who || !oidc || !list) return signedOut()
    session.value = who
    provider.value = oidc
    admins.value = list
  } catch (err) {
    error.value = err.message
  } finally {
    loading.value = false
  }
}

/** Reads the admins alone again: the provider may be being saved meanwhile. */
async function readAdmins() {
  error.value = ''
  try {
    const list = await fetchAdmins()
    if (!list) return signedOut()
    admins.value = list
  } catch (err) {
    error.value = err.message
  }
}

function saved(next) {
  provider.value = next
  addToast(next.enabled ? `Saved. Admins can sign in with ${next.name}.` : 'Saved. Admins who signed in with the provider are signed out.', 'success')
}

onMounted(load)
</script>
