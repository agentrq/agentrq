<!--
  Copyright 2026 Contextual, Inc. https://agentrq.com
  This notice may not be modified or removed.
  SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial
-->

<template>
  <AdminLayout fill>
    <div class="flex flex-col w-full flex-1 min-h-0">
      <div class="w-full px-4 py-2 mb-6 shrink-0">
        <p data-test="setup-step" class="text-[11px] font-medium text-gray-500 dark:text-zinc-400">Setup · step {{ onRegions ? 2 : 1 }} of 2</p>
        <template v-if="onRegions">
          <h1 class="text-lg md:text-2xl font-black text-gray-800 dark:text-zinc-200 leading-tight">Regions (optional)</h1>
          <p class="text-xs text-gray-500 dark:text-zinc-400 mt-0.5 max-w-2xl">
            List the regions people can choose between, each a server of its own with its own database.
            With one server, you need none. You can change them later on the Config page.
          </p>
        </template>
        <template v-else>
          <h1 class="text-lg md:text-2xl font-black text-gray-800 dark:text-zinc-200 leading-tight">Choose the license</h1>
          <p class="text-xs text-gray-500 dark:text-zinc-400 mt-0.5 max-w-2xl">
            Before anything else, choose the license this server runs under. You can change it later on the Config page.
          </p>
        </template>
      </div>
      <div class="px-4 flex-1 min-h-0 flex flex-col">
        <div v-if="error" data-test="setup-error" role="alert" :class="ERROR">{{ error }}</div>
        <LoadingState v-else-if="!license" class="py-8" />
        <!-- The card scrolls; its buttons stay at its bottom. -->
        <div v-else :key="onRegions ? 'regions' : 'license'" :class="[FORM_CARD, 'flex-1 min-h-0 overflow-y-auto']">
          <div class="p-4 sm:p-8 min-h-full flex flex-col gap-6">
            <template v-if="onRegions">
              <AdminRegionFields :fields="draft" :original="regions.value" :env="regions.env" />
              <StickyActions>
                <p v-if="missing" data-test="region-missing" role="status" :class="[ERROR, ACTIONS_MESSAGE]">{{ missing }}</p>
                <p v-else-if="saveError" data-test="setup-regions-error" :role="refusal.path('regions') ? undefined : 'alert'" :class="[ERROR, ACTIONS_MESSAGE]">{{ saveError }}</p>
                <button type="button" data-test="setup-skip" :disabled="busy" @click="finish" :class="own ? SECONDARY_BUTTON : PRIMARY_BUTTON">
                  {{ own ? 'Skip' : 'Continue without regions' }}
                </button>
                <button v-if="own" type="button" data-test="setup-save" :disabled="busy || !changed || Boolean(missing)" @click="asking = true" :class="PRIMARY_BUTTON">
                  Save and finish
                </button>
              </StickyActions>
            </template>
            <AdminLicensePanel v-else :block="license" save-label="Save and continue" :cancellable="false" @saved="licenseSaved" />
          </div>
        </div>
      </div>
      <ConfigReasonModal v-model="reason" :show="asking" title="Save the regions" @close="closeReason" @confirm="saveRegions">
        <p>The regions take effect when the server restarts.</p>
      </ConfigReasonModal>
    </div>
  </AdminLayout>
</template>

<script setup>
/**
 * What an admin sets on a new server: its license first, then its regions, if
 * it is one of several. The step is in the address, so a reload stays on it.
 */
import { computed, onMounted, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import AdminLayout from '../components/AdminLayout.vue'
import AdminLicensePanel from '../components/AdminLicensePanel.vue'
import AdminRegionFields from '../components/AdminRegionFields.vue'
import ConfigReasonModal from '../components/ConfigReasonModal.vue'
import LoadingState from '../components/LoadingState.vue'
import StickyActions from '../components/StickyActions.vue'
import { ERROR, FORM_CARD, PRIMARY_BUTTON, SECONDARY_BUTTON } from '../utils/formStyles'
import { ACTIONS_MESSAGE, missingOwnRegion } from '../utils/adminRegions'
import { useConfigRefusal } from '../composables/useConfigRefusal'
import { useToasts } from '../composables/useToasts'
import { fetchAdminConfigurations, updateAdminConfiguration } from '../api'

const router = useRouter()
const route = useRoute()
const { addToast } = useToasts()
const license = ref(null)
const regions = ref(null)
const draft = ref(null)
const error = ref('')
const saveError = ref('')
const refusal = useConfigRefusal(() => draft.value)
const busy = ref(false)
// Asked for before a save, and kept through one that is refused.
const asking = ref(false)
const reason = ref('')

// The license comes first, whatever the address says.
const onRegions = computed(() => route.query.step === 'regions' && Boolean(license.value?.edition))
const own = computed(() => regions.value.env?.current)
const changed = computed(() => JSON.stringify(draft.value) !== JSON.stringify(regions.value.value))
const missing = computed(() => missingOwnRegion(draft.value.list, own.value))
// A refusal is about the list as it was sent.
watch(draft, () => { saveError.value = '' }, { deep: true })

onMounted(async () => {
  try {
    const list = await fetchAdminConfigurations()
    if (list === null) return router.replace('/admin/login')
    const block = (key) => list.find((b) => b.key === key)
    regions.value = block('regions') ?? { value: { list: [] } }
    draft.value = JSON.parse(JSON.stringify(regions.value.value))
    license.value = block('license')?.value ?? {}
  } catch (err) {
    error.value = err.message
  }
})

function licenseSaved(saved) {
  license.value = saved.value
  router.push({ path: '/admin/setup', query: { step: 'regions' } })
}

function closeReason() {
  asking.value = false
  reason.value = ''
}

async function saveRegions() {
  asking.value = false
  busy.value = true
  saveError.value = ''
  refusal.sending('regions')
  try {
    const saved = await updateAdminConfiguration('regions', draft.value, reason.value)
    if (saved === null) return router.replace('/admin/login')
    addToast('Saved the regions. They take effect when the server restarts.', 'success')
    finish()
  } catch (err) {
    const said = refusal.mark(err.message, 'regions')
    saveError.value = said || err.message
    if (said) refusal.goTo()
  } finally {
    busy.value = false
  }
}

function finish() {
  router.replace('/admin/hooks')
}
</script>
