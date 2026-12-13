<!--
  Copyright 2026 Contextual, Inc. https://agentrq.com
  This notice may not be modified or removed.
  SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial
-->

<template>
  <AdminLayout fill>
    <div class="flex flex-col w-full flex-1 min-h-0">
      <div class="w-full px-4 py-2 mb-6 shrink-0">
        <p class="text-[11px] font-medium text-gray-500 dark:text-zinc-400">Setup · step 1 of 1</p>
        <h1 class="text-lg md:text-2xl font-black text-gray-800 dark:text-zinc-200 leading-tight">Choose the license</h1>
        <p class="text-xs text-gray-500 dark:text-zinc-400 mt-0.5 max-w-2xl">
          Before anything else, choose the license this server runs under. You can change it later on the Config page.
        </p>
      </div>
      <div class="px-4 flex-1 min-h-0 flex flex-col">
        <div v-if="error" data-test="setup-error" role="alert" :class="ERROR">{{ error }}</div>
        <LoadingState v-else-if="!block" class="py-8" />
        <!-- The card scrolls; Save and continue stays at its bottom. -->
        <div v-else :class="[FORM_CARD, 'flex-1 min-h-0 overflow-y-auto']">
          <div class="p-4 sm:p-8 min-h-full flex flex-col">
            <AdminLicensePanel :block="block" save-label="Save and continue" :cancellable="false" @saved="done" />
          </div>
        </div>
      </div>
    </div>
  </AdminLayout>
</template>

<script setup>
/** The first step an admin takes on a new server: choosing its license. */
import { onMounted, ref } from 'vue'
import { useRouter } from 'vue-router'
import AdminLayout from '../components/AdminLayout.vue'
import AdminLicensePanel from '../components/AdminLicensePanel.vue'
import LoadingState from '../components/LoadingState.vue'
import { ERROR, FORM_CARD } from '../utils/formStyles'
import { useToasts } from '../composables/useToasts'
import { fetchAdminConfigurations } from '../api'

const router = useRouter()
const { addToast } = useToasts()
const block = ref(null)
const error = ref('')

onMounted(async () => {
  try {
    const list = await fetchAdminConfigurations()
    if (list === null) return router.replace('/admin/login')
    block.value = list.find((b) => b.key === 'license')?.value ?? {}
  } catch (err) {
    error.value = err.message
  }
})

function done() {
  addToast('Saved the license.', 'success')
  router.replace('/admin/stats')
}
</script>
