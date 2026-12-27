<!--
  Copyright 2026 Contextual, Inc. https://agentrq.com
  This notice may not be modified or removed.
  SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial
-->

<template>
  <div class="flex flex-col gap-6 flex-1" data-test="license-panel" @focusin="moved">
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
      <div class="flex items-baseline justify-between gap-3">
        <label for="license-key" :class="LABEL">License key</label>
        <span v-if="people" data-test="license-people" class="text-xs font-medium whitespace-nowrap text-gray-500 dark:text-zinc-400">{{ people }}</span>
      </div>
      <!-- Hidden, one line of dots; shown, the whole key, to read it through. -->
      <div class="relative">
        <textarea v-if="revealed" id="license-key" data-test="license-key" :value="shownKey" @input="type($event.target.value)" rows="4"
          spellcheck="false" v-bind="noAutofill()" :placeholder="keyPlaceholder" :class="[FIELD, 'font-mono text-[11px] break-all pr-10']"></textarea>
        <input v-else id="license-key" data-test="license-key" type="password" :value="shownKey" @input="type($event.target.value)"
          spellcheck="false" v-bind="noAutofill(true)" :placeholder="keyPlaceholder" :class="[FIELD, 'font-mono pr-10']" />
        <SecretRevealButton v-if="shownKey" data-test="license-key-reveal" class="top-0 h-[42px] pointer-coarse:h-11" :revealed="revealed" label="license key"
          @toggle="revealed = !revealed" />
      </div>
      <p :class="HELP">
        The key Contextual, Inc. issued for this server's host. The add-ons use it too, unless they have a key of their own.
        For a key, email <a href="mailto:license@agentrq.com?subject=AgentRQ%20license" class="underline underline-offset-2">license@agentrq.com</a>.
      </p>
    </div>

    <div v-if="error" data-test="license-error" role="alert" :class="ERROR">{{ error }}</div>

    <StickyActions>
      <!-- A new server's first license needs no reason: only a change may have one. -->
      <ConfigReasonField v-if="cancellable && changed" v-model="reason" />
      <button v-if="cancellable" type="button" data-test="license-cancel" :disabled="busy || !changed" @click="cancel" :class="CANCEL_BUTTON">
        Cancel
      </button>
      <button type="button" data-test="license-save" :disabled="busy || !edition || (needsKey && !key)" @click="save" :class="PRIMARY_BUTTON">
        {{ saveLabel }}
      </button>
    </StickyActions>
  </div>
</template>

<script setup>
/**
 * The license the server runs under: an edition, with a key for a licensed
 * one, and how that key stands now. A save takes effect at once.
 */
import { computed, nextTick, onMounted, ref } from 'vue'
import { useRouter } from 'vue-router'
import ConfigReasonField from './ConfigReasonField.vue'
import LicenseStatusNote from './LicenseStatusNote.vue'
import StickyActions from './StickyActions.vue'
import SecretRevealButton from './SecretRevealButton.vue'
import { onNextField } from '../utils/focus'
import { licensePeople } from '../utils/license'
import { noAutofill, SECRET_MASK } from '../utils/secretFields'
import { CANCEL_BUTTON, ERROR, FIELD, HELP, LABEL, PRIMARY_BUTTON } from '../utils/formStyles'
import { fetchAdminLicense, updateAdminConfiguration } from '../api'

const props = defineProps({
  /** The license block as stored: { edition, key }. */
  block: { type: Object, required: true },
  saveLabel: { type: String, default: 'Save' },
  /** Offers Cancel, which puts back the license as stored. */
  cancellable: { type: Boolean, default: true },
})
const emit = defineEmits(['saved', 'refused'])

/** The editions, and what each allows and requires, in plain words. */
const EDITIONS = [
  {
    id: 'agplv3',
    title: 'GNU AGPLv3',
    summary: 'Free for any use, commercial too, as long as you share the source of any change you make with the people who use your server.',
    includes: ['AgentRQ itself, with no limit on accounts or agents', 'No license key'],
    excludes: [
      'Commercial use of the Pro add-ons, which need a license of their own',
      'Scaling out across several instances: the server runs as one',
    ],
    url: 'https://www.gnu.org/licenses/agpl-3.0.html',
  },
  {
    id: 'polyform-noncommercial',
    title: 'PolyForm Noncommercial 1.0.0',
    summary: 'For noncommercial use only: personal projects, research, hobbies, charities, schools and public bodies.',
    includes: ['AgentRQ itself, and the Pro add-ons the key names', 'The accounts and running agents the key allows, if it sets a limit'],
    excludes: [
      'Any commercial use',
      'Scaling out across several instances: the server runs as one',
      'Use after the key expires: the server locks 7 days later',
    ],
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
      'Horizontal autoscaling across many instances, with an additional component on purchase',
    ],
    excludes: ['Use after the key expires: the server locks 7 days later'],
    url: 'https://agentrq.com',
  },
]

const router = useRouter()
// The license as stored, which Cancel puts back and a save moves on.
const stored = ref({ edition: props.block.edition || 'agplv3', key: props.block.key || '' })
const edition = ref(stored.value.edition)
const key = ref(stored.value.key)
const status = ref(null)
const busy = ref(false)
const error = ref('')
// Why it changes, if the admin says: kept through a save that is refused.
const reason = ref('')

// The key typed shown in the clear, to read it through.
const revealed = ref(false)

// A stored key comes as the mask, never itself: the field is then empty, and
// says it is set.
const shownKey = computed(() => (key.value === SECRET_MASK ? '' : key.value))
const keyPlaceholder = computed(() => (key.value === SECRET_MASK ? 'Set. Type a new key to replace it' : 'eyJhbGciOiJFZERTQSIs…'))

/** Takes the key typed; emptied, a stored key stays as it is, and the next one typed is hidden. */
async function type(text) {
  const typed = text.trim()
  key.value = typed === '' && stored.value.key === SECRET_MASK ? SECRET_MASK : typed
  if (typed || !revealed.value) return
  revealed.value = false
  await nextTick()
  // Hidden, it is another field: the typing goes on in it.
  document.getElementById('license-key').focus()
}

const needsKey = computed(() => edition.value !== 'agplv3')
// The accounts there are against the number the stored key allows.
const people = computed(() => licensePeople(status.value))
const changed = computed(() => edition.value !== stored.value.edition || (needsKey.value && key.value !== stored.value.key))
// A reason goes with the change it is for: saved, cancelled, or put back by hand
// and left so. A key emptied to type it again is as stored for a moment.
const moved = onNextField(() => { if (!changed.value) reason.value = '' })

function cancel() {
  edition.value = stored.value.edition
  key.value = stored.value.key
  reason.value = ''
  revealed.value = false
  error.value = ''
}

async function loadStatus() {
  const s = await fetchAdminLicense()
  if (s === null) return router.replace('/admin/login')
  status.value = s
}

async function save() {
  busy.value = true
  error.value = ''
  const [sentKey, sentReason] = [key.value, reason.value]
  try {
    const saved = await updateAdminConfiguration('license', { edition: edition.value, key: needsKey.value ? sentKey : '' }, sentReason)
    if (saved === null) return router.replace('/admin/login')
    stored.value = { edition: saved.value?.edition || 'agplv3', key: saved.value?.key || '' }
    // The key sent is now the stored one, which only its mask stands for. One
    // typed since, and a reason for it, are the next change.
    if (key.value === sentKey) {
      key.value = stored.value.key
      revealed.value = false
    }
    if (!changed.value || reason.value === sentReason) reason.value = ''
    // Before the status is read, which may fail on its own.
    emit('saved', saved)
    await loadStatus()
  } catch (err) {
    error.value = err.message
    emit('refused', err.message)
  } finally {
    busy.value = false
  }
}

onMounted(() => loadStatus().catch((err) => { error.value = err.message }))
</script>
