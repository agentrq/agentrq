<!--
  Copyright 2027 Contextual, Inc. https://agentrq.com
  This notice may not be modified or removed.
  SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial
-->

<template>
  <!-- One email to every account: written, previewed, sent to oneself, then to all. -->
  <section data-test="mailing" aria-labelledby="mailing-heading" class="flex flex-col gap-4 py-5 border-t border-gray-100 dark:border-zinc-800">
    <div>
      <h3 id="mailing-heading" class="text-sm font-bold text-gray-900 dark:text-white">Email to accounts</h3>
      <p class="mt-1 text-xs/5 text-quiet">
        Changed terms, security and changes to the service go to every account and cannot be unsubscribed from. Use them only for what everyone must know.
        {{ page?.newsToAll ? 'News about features goes to everyone who has not said no.' : 'News about features goes only to those who turned it on in their settings.' }}
      </p>
    </div>

    <p v-if="waiting" data-test="mailing-waiting" role="status" class="text-xs/5 text-quiet">{{ SERVER_AWAY }}</p>
    <div v-else-if="loadError" role="alert" class="flex flex-col items-start gap-3">
      <p data-test="mailing-load-error" class="text-xs/5 text-gray-700 dark:text-zinc-300">{{ loadError }}</p>
      <button type="button" data-test="mailing-retry" :class="SECONDARY_BUTTON" @click="load">Try again</button>
    </div>
    <template v-else-if="page">
      <p v-if="!page.setUp" data-test="mailing-not-set-up" role="note" class="text-xs/5 text-quiet">
        Email is not set up, so nothing can be sent yet.
      </p>

      <div v-else class="flex flex-col gap-4">
        <label class="flex flex-col gap-1.5">
          <span :class="LABEL">About</span>
          <select v-model="draft.kind" data-test="mailing-kind" :class="[FIELD, 'sm:w-64']">
            <option value="" disabled>Choose…</option>
            <option v-for="(label, kind) in KINDS" :key="kind" :value="kind">{{ label }}</option>
          </select>
        </label>
        <p v-if="news" data-test="mailing-news-count" class="-mt-2 text-xs/5 text-quiet">
          {{ page.newsToAll ? `News goes to ${people(page.newsRecipients)}: all but those who said no` : `${people(page.newsRecipients)} asked for news` }}. Closed ones and ones that cannot sign in are left out. Each email carries an unsubscribe link.
        </p>
        <p v-if="news && page.newsLacks" data-test="mailing-news-lacks" role="note" class="-mt-2 text-xs/5 font-bold text-ink">{{ page.newsLacks }}</p>
        <label class="flex flex-col gap-1.5">
          <span :class="LABEL">Subject</span>
          <!-- Enter would save the config this panel sits in. -->
          <input v-model="draft.subject" data-test="mailing-subject" type="text" maxlength="200" :class="FIELD" @keydown.enter.prevent />
        </label>
        <label class="flex flex-col gap-1.5">
          <span :class="LABEL">Text</span>
          <textarea v-model="draft.body" data-test="mailing-body" rows="8" :class="FIELD" />
          <span data-test="mailing-marks" :class="HELP">## Heading, - list item, **bold**, [label](https://…) for a link, or for a button when it is alone in its paragraph. An empty line starts a new paragraph.</span>
          <span data-test="mailing-name-help" :class="HELP">{{ NAME_HELP }}</span>
        </label>

        <div class="flex flex-wrap items-center gap-3">
          <button type="button" data-test="mailing-preview-button" :disabled="!written || busy" :class="SECONDARY_BUTTON" @click="preview">Preview</button>
          <input v-if="!page.testAddress" v-model="to" type="text" inputmode="email" autocomplete="email" data-test="mailing-to"
            aria-label="Address for the test" placeholder="you@example.com" :class="[FIELD, 'w-full sm:w-64']" @keydown.enter.prevent />
          <button type="button" data-test="mailing-test" :disabled="!written || busy || (!page.testAddress && !to.trim())"
            :class="SECONDARY_BUTTON" @click="test">Send it to myself first</button>
        </div>

        <div v-if="shown" data-test="mailing-preview" class="flex flex-col gap-2 rounded-lg border border-gray-200 dark:border-zinc-800 p-3">
          <p data-test="mailing-shown-subject" class="text-xs/5 text-gray-900 dark:text-zinc-100 break-words"><span class="font-bold">Subject:</span> {{ email.subject }}</p>
          <div class="flex flex-wrap gap-2">
            <SegmentedControl v-model="width" chat aria-label="Width of the preview" :options="WIDTHS" />
            <SegmentedControl v-if="shown.name" v-model="nameless" chat aria-label="Who the preview is for" :options="NAMES" />
          </div>
          <p v-if="shown.withoutName && !shown.name" data-test="mailing-no-own-name" class="text-xs/5 text-quiet">
            There is no first name to show for you, so this is the email to an account without one.
          </p>
          <!-- As wide as there, whatever the page is: an email lays itself out by its width. -->
          <div class="overflow-x-auto">
            <!-- Sandboxed with no allowance: the email runs nothing and opens nothing here. -->
            <iframe data-test="mailing-html" title="The email as people will see it" sandbox="" :srcdoc="email.html" :width="width" class="block box-content h-[36rem] max-w-none mx-auto rounded-lg border border-gray-200 dark:border-zinc-700 bg-white" />
          </div>
          <details>
            <summary class="cursor-pointer text-xs/5 text-quiet">Plain text version</summary>
            <pre data-test="mailing-text" class="mt-2 whitespace-pre-wrap break-words font-mono text-[11px]/5 text-gray-700 dark:text-zinc-300">{{ email.text }}</pre>
          </details>
        </div>

        <div v-if="tested" data-test="mailing-tested" class="flex flex-col items-start gap-3">
          <p role="status" class="text-xs/5 text-gray-700 dark:text-zinc-300 break-words">
            The test went to {{ tested.sentTo }}. Read it, then send it. It goes to {{ people(tested.recipients) }}.<span v-if="namelessWords" data-test="mailing-nameless">{{ ` ${namelessWords}` }}</span>
          </p>
          <div v-if="confirming" data-test="mailing-confirm" role="alertdialog" aria-labelledby="mailing-confirm-words"
            class="flex flex-col gap-3 p-3 rounded-lg bg-amber-50 dark:bg-amber-500/10 border border-amber-200 dark:border-amber-500/30">
            <p id="mailing-confirm-words" class="text-xs/5 text-amber-800 dark:text-amber-200">
              Send “{{ draft.subject.trim() }}” to {{ people(tested.recipients) }}? What has gone out cannot be taken back.
            </p>
            <div class="flex flex-wrap gap-2">
              <button type="button" data-test="mailing-cancel" :disabled="busy" :class="CANCEL_BUTTON" @click="confirming = false">Cancel</button>
              <button type="button" data-test="mailing-send" :disabled="busy" :class="PRIMARY_BUTTON" @click="send">Send to {{ people(tested.recipients) }}</button>
            </div>
          </div>
          <button v-else type="button" data-test="mailing-ask" :disabled="busy || !tested.recipients || (news && !!page.newsLacks)" :class="PRIMARY_BUTTON" @click="confirming = true">
            Send to {{ news && !page.newsToAll ? 'subscribers' : news ? 'everyone who has not said no' : 'everyone' }}…
          </button>
        </div>

      </div>

      <p v-if="error" data-test="mailing-error" role="alert" :class="[ERROR, 'break-words']">{{ error }}</p>

      <div v-if="page.setUp" class="flex flex-wrap items-end gap-3">
        <label class="flex flex-col gap-1.5">
          <span :class="LABEL">Emails a minute, at most</span>
          <input v-model="rate" data-test="mailing-rate" type="text" inputmode="numeric" :class="[FIELD, 'w-32']" @keydown.enter.prevent="saveRate" />
        </label>
        <button type="button" data-test="mailing-rate-save" :disabled="busy || Number(rate) === page.perMinute" :class="SECONDARY_BUTTON" @click="saveRate">Set rate</button>
      </div>

      <ul v-if="page.mailings.length" data-test="mailing-list" class="flex flex-col divide-y divide-gray-100 dark:divide-zinc-800 border-t border-gray-100 dark:border-zinc-800">
        <li v-for="m in page.mailings" :key="m.id" data-test="mailing-row" class="flex flex-wrap items-center justify-between gap-3 py-3">
          <div class="min-w-0">
            <p class="text-xs/5 font-bold text-gray-900 dark:text-zinc-100 break-words">{{ m.subject }}</p>
            <p class="text-[11px]/4 text-quiet">{{ KINDS[m.kind] }} · {{ when(m.startedAt) }} · to {{ people(m.recipients) }}{{ m.stoppedAt ? ' · stopped' : '' }}</p>
            <p data-test="mailing-counts" class="mt-1 text-[11px]/4 tabular-nums text-gray-700 dark:text-zinc-300">
              {{ m.sent }} sent<template v-if="m.sending"> · {{ m.sending }} on the way</template> · {{ m.open }} {{ m.stoppedAt ? 'not sent' : 'open' }} · {{ m.failed }} failed<template v-if="m.unsure"> · {{ m.unsure }} unclear</template><template v-if="leftOut(m) > 0"> · {{ leftOut(m) }} left out</template>
            </p>
            <p v-if="m.unsure" data-test="mailing-unsure" class="text-[11px]/4 text-quiet">
              Unclear ones may or may not have arrived. They are not sent again.
            </p>
          </div>
          <button v-if="stoppable(m)" type="button" data-test="mailing-stop" :disabled="busy" :class="QUIET_DANGER_BUTTON" @click="stop(m)">Stop</button>
        </li>
      </ul>
    </template>
  </section>
</template>

<script setup>
import { computed, onMounted, onUnmounted, ref, watch } from 'vue'
import { fetchAdminMailings, previewAdminMailing, sendAdminMailing, setAdminMailingRate, stopAdminMailing, testAdminMailing } from '../api'
import { SERVER_AWAY, useServerWait } from '../composables/useServerWait'
import SegmentedControl from './SegmentedControl.vue'
import { withClock } from '../composables/useTimeFormat'
import { CANCEL_BUTTON, ERROR, FIELD, HELP, LABEL, PRIMARY_BUTTON, QUIET_DANGER_BUTTON, SECONDARY_BUTTON } from '../utils/formStyles'

const KINDS = { terms: 'Changed terms', security: 'Security', change: 'Change to the service', news: 'News about features' }
const REFRESH_MS = 5000
// The email is at most 600 px wide, with its page around it on a computer.
const WIDTHS = [{ value: 680, label: 'Computer', test: 'mailing-computer' }, { value: 390, label: 'Phone', test: 'mailing-phone' }]
const NAMES = [{ value: false, label: 'Your name', test: 'mailing-named' }, { value: true, label: 'No name', test: 'mailing-unnamed' }]
const NAME_HELP = '{{name}} is the recipient’s first name, in the subject too. Accounts without a clear one get the text without it: “Hi {{name}},” becomes “Hi,”.'

// The page holds the text, so it stays while another tab of it is open.
const props = defineProps({ draft: { type: Object, required: true } })
const emit = defineEmits(['signed-out'])

const page = ref(null)
const loadError = ref('')
const error = ref('')
const busy = ref(false)
const shown = ref(null)
const width = ref(WIDTHS[0].value)
// Whether the preview is the one for an account without a name.
const nameless = ref(false)
const tested = ref(null)
const confirming = ref(false)
const to = ref('')
const rate = ref('')
const { read, waiting } = useServerWait()
let timer = null
let gone = false

const news = computed(() => props.draft.kind === 'news')
const written = computed(() => Boolean(props.draft.kind && props.draft.subject.trim() && props.draft.body.trim()))
// A changed text has had no test, and its preview is of the old one.
watch(() => [props.draft.kind, props.draft.subject, props.draft.body], () => {
  shown.value = tested.value = null
  confirming.value = false
  error.value = ''
})

const email = computed(() => (nameless.value && shown.value.withoutName) || shown.value)
const namelessWords = computed(() => {
  const { withoutName: n, recipients } = tested.value
  // Not said of a text with no name in it, nor of an email to nobody.
  if (n === undefined || !recipients) return ''
  if (!n) return 'All of them have a first name to use.'
  return `${n} of them ${n === 1 ? 'gets' : 'get'} it without a name.`
})

const people = (n) => (n === 1 ? '1 account' : `${n} accounts`)
const when = (at) => new Date(at).toLocaleString([], withClock({ month: 'short', day: 'numeric', hour: '2-digit', minute: '2-digit' }))
// Accounts it was started for that have no email: deleted since, or for news
// ones that said no, are closed or cannot sign in.
const leftOut = (m) => m.recipients - m.sent - (m.sending || 0) - m.open - m.failed - m.unsure
const stoppable = (m) => !m.stoppedAt && m.open > 0
// One on its way ends after a stop too.
const moving = (m) => stoppable(m) || m.sending > 0

// The counts move while an email goes out.
function refreshLater() {
  clearTimeout(timer)
  if (!gone && page.value?.mailings.some(moving)) timer = setTimeout(refresh, REFRESH_MS)
}

// A rate nobody typed follows the server's, so an old one is not put back.
function show(answer) {
  if (!page.value || rate.value === String(page.value.perMinute)) rate.value = String(answer.perMinute)
  page.value = answer
}

// A read that fails leaves the last counts, and is tried again.
async function refresh() {
  try {
    const answer = await fetchAdminMailings()
    if (answer === null) return emit('signed-out')
    show(answer)
  } catch {
    // The counts shown stay.
  }
  refreshLater()
}

async function load() {
  loadError.value = ''
  try {
    const answer = await read(fetchAdminMailings)
    if (answer === null) return emit('signed-out')
    show(answer)
    refreshLater()
  } catch (err) {
    loadError.value = err.message
  }
}

// One request at a time: its answer, or null once signed out.
async function ask(request) {
  if (busy.value) return undefined
  busy.value = true
  error.value = ''
  try {
    const answer = await request()
    if (answer === null) emit('signed-out')
    return answer ?? undefined
  } catch (err) {
    error.value = err.message
    return undefined
  } finally {
    busy.value = false
  }
}

const text = () => ({ kind: props.draft.kind, subject: props.draft.subject, body: props.draft.body })

// An answer for a text that was changed meanwhile says nothing of this one.
async function askOfText(request) {
  const asked = text()
  const answer = await ask(() => request(asked))
  const now = text()
  return Object.keys(asked).every((k) => asked[k] === now[k]) ? answer : undefined
}

async function preview() {
  const answer = await askOfText(previewAdminMailing)
  if (!answer) return
  shown.value = answer
  nameless.value = false
}

async function test() {
  tested.value = null
  confirming.value = false
  const answer = await askOfText((mail) => testAdminMailing(mail, to.value.trim()))
  if (!answer) return
  tested.value = answer
  await preview()
}

async function send() {
  const answer = await ask(() => sendAdminMailing(tested.value.id))
  confirming.value = false
  if (answer) props.draft.kind = props.draft.subject = props.draft.body = ''
  // A failed call may have started it all the same: only the list says.
  await refresh()
}

async function stop(m) {
  if (await ask(() => stopAdminMailing(m.id))) await refresh()
}

async function saveRate() {
  if (Number(rate.value) === page.value.perMinute) return
  if (await ask(() => setAdminMailingRate(Number(rate.value)))) await refresh()
}

onMounted(load)
onUnmounted(() => {
  gone = true
  clearTimeout(timer)
})
</script>
