<!--
  Copyright 2026 Contextual, Inc. https://agentrq.com
  This notice may not be modified or removed.
  SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial
-->

<template>
  <div class="flex flex-col gap-6" data-test="license-panel">
    <LicenseStatusNote :status="status" />

    <fieldset class="flex flex-col gap-3">
      <legend :class="[LABEL, 'mb-2']">Edition</legend>
      <label v-for="e in EDITIONS" :key="e.id" :data-test="`license-edition-${e.id}`"
        class="flex items-start gap-3 p-4 rounded-xl border cursor-pointer transition-colors"
        :class="edition === e.id
          ? 'border-gray-900 dark:border-zinc-100 bg-gray-50 dark:bg-zinc-800/50'
          : 'border-gray-200 dark:border-zinc-800 hover:border-gray-300 dark:hover:border-zinc-700'">
        <input type="radio" name="license-edition" :value="e.id" v-model="edition" class="mt-1 accent-black dark:accent-white" />
        <span class="flex flex-col gap-1 min-w-0">
          <span class="text-sm font-semibold text-gray-900 dark:text-white">{{ e.title }}</span>
          <span class="text-xs text-gray-500 dark:text-zinc-400">{{ e.summary }}</span>
          <ul class="mt-1 flex flex-col gap-0.5 text-xs text-gray-600 dark:text-zinc-300">
            <li v-for="line in e.includes" :key="line" class="flex gap-1.5"><span aria-hidden="true">✓</span>{{ line }}</li>
            <li v-for="line in e.excludes" :key="line" class="flex gap-1.5 text-gray-400 dark:text-zinc-500"><span aria-hidden="true">✕</span>{{ line }}</li>
          </ul>
          <a :href="e.url" target="_blank" rel="noopener noreferrer" class="text-[11px] font-bold underline underline-offset-2 text-gray-500 dark:text-zinc-400 w-fit">Read the license</a>
        </span>
      </label>
    </fieldset>

    <div v-if="needsKey" class="flex flex-col gap-1.5">
      <label for="license-key" :class="LABEL">License key</label>
      <textarea id="license-key" data-test="license-key" v-model.trim="key" rows="4" spellcheck="false"
        placeholder="eyJhbGciOiJFZERTQSIs…" :class="[FIELD, 'font-mono text-[11px] break-all']"></textarea>
      <p :class="HELP">
        The key Contextual, Inc. issued for this server's host. The add-ons use it too, unless they have a key of their own.
        For a key, email <a href="mailto:hi@agentrq.com?subject=AgentRQ%20license" class="underline underline-offset-2">hi@agentrq.com</a>.
      </p>
    </div>

    <div v-if="error" data-test="license-error" role="alert" :class="ERROR">{{ error }}</div>

    <div class="flex justify-end">
      <button type="button" data-test="license-save" :disabled="busy || !edition || (needsKey && !key)" @click="save" :class="PRIMARY_BUTTON">
        {{ saveLabel }}
      </button>
    </div>
  </div>
</template>

<script setup>
/**
 * The license the server runs under: an edition, with a key for a licensed
 * one, and how that key stands now. A save takes effect at once.
 */
import { computed, onMounted, ref } from 'vue'
import { useRouter } from 'vue-router'
import LicenseStatusNote from './LicenseStatusNote.vue'
import { ERROR, FIELD, HELP, LABEL, PRIMARY_BUTTON } from '../utils/formStyles'
import { fetchAdminLicense, updateAdminConfiguration } from '../api'

const props = defineProps({
  /** The license block as stored: { edition, key }. */
  block: { type: Object, required: true },
  saveLabel: { type: String, default: 'Save' },
})
const emit = defineEmits(['saved'])

/** The editions, and what each allows and requires, in plain words. */
const EDITIONS = [
  {
    id: 'agplv3',
    title: 'GNU AGPLv3',
    summary: 'Free for any use, commercial too, as long as you share the source of any change you make with the people who use your server.',
    includes: ['AgentRQ itself, with no limit on accounts or agents', 'No license key'],
    excludes: ['Commercial use of the Pro add-ons, which need a license of their own'],
    url: 'https://www.gnu.org/licenses/agpl-3.0.html',
  },
  {
    id: 'polyform-noncommercial',
    title: 'PolyForm Noncommercial 1.0.0',
    summary: 'For noncommercial use only: personal projects, research, hobbies, charities, schools and public bodies.',
    includes: ['AgentRQ itself, and the Pro add-ons the key names', 'The accounts and running agents the key allows, if it sets a limit'],
    excludes: ['Any commercial use', 'Use after the key expires: the server locks 7 days later'],
    url: 'https://polyformproject.org/licenses/noncommercial/1.0.0/',
  },
  {
    id: 'commercial',
    title: 'Commercial',
    summary: "For a business, without the AGPL's duty to share your changes.",
    includes: [
      'No restriction on use while the key is current, commercial use included',
      'AgentRQ itself, and the Pro add-ons the key names',
      'The accounts and running agents the key allows, if it sets a limit',
    ],
    excludes: ['Use after the key expires: the server locks 7 days later'],
    url: 'https://agentrq.com',
  },
]

const router = useRouter()
const edition = ref(props.block.edition || 'agplv3')
const key = ref(props.block.key || '')
const status = ref(null)
const busy = ref(false)
const error = ref('')

const needsKey = computed(() => edition.value !== 'agplv3')

async function loadStatus() {
  const s = await fetchAdminLicense()
  if (s === null) return router.replace('/admin/login')
  status.value = s
}

async function save() {
  busy.value = true
  error.value = ''
  try {
    const saved = await updateAdminConfiguration('license', { edition: edition.value, key: needsKey.value ? key.value : '' })
    if (saved === null) return router.replace('/admin/login')
    await loadStatus()
    emit('saved', saved)
  } catch (err) {
    error.value = err.message
  } finally {
    busy.value = false
  }
}

onMounted(() => loadStatus().catch((err) => { error.value = err.message }))
</script>
