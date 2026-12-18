<!--
  Copyright 2026 Contextual, Inc. https://agentrq.com
  This notice may not be modified or removed.
  SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial
-->

<!--
  Signing an agent in on a machine, finished in this browser. One way at a
  time: an account, whose link and code are lifted out of the agent's own
  login on the machine, or an API key kept on the machine. The same dialog
  opens from a launch form, the machine page and a start that was refused.
-->
<script setup>
import { computed, nextTick, onUnmounted, ref, watch } from 'vue'
import ModalShell from './ModalShell.vue'
import SegmentedControl from './SegmentedControl.vue'
import CopyField from './CopyField.vue'
import { useAgentSignIn, wayLabel } from '../composables/useAgentSignIn'
import { useEventBus } from '../useEventBus'
import { safeHref } from '../composables/useExtensionView'
import { noAutofill } from '../utils/secretFields'
import { CANCEL_BUTTON, COMPACT_SECONDARY_BUTTON, ERROR, FIELD, HELP, LABEL, PRIMARY_BUTTON } from '../utils/formStyles'

const props = defineProps({
  show: Boolean,
  // { id, name }
  agent: { type: Object, required: true },
  // { id, name }
  machine: { type: Object, required: true },
  workspaceId: { type: String, default: '' },
  // The person's consent to installing an agent the registry publishes no
  // checksum for, as the launch form took it.
  allowUnverified: Boolean,
  // What the last button does once signed in, as "Start Antigravity"; blank
  // closes.
  startLabel: { type: String, default: '' },
  deps: { type: Object, default: () => ({}) },
})
const emit = defineEmits(['close', 'signed-in', 'start'])

const signIn = useAgentSignIn({
  getMachineId: () => props.machine.id,
  getWorkspaceId: () => props.workspaceId,
  getAgent: () => props.agent.id,
  getAllowUnverified: () => props.allowUnverified,
  deps: props.deps,
})
const { ways, wayId, way, step, error, busy, login } = signIn

const name = computed(() => props.agent.name || props.agent.id)
const options = computed(() => ways.value.map((w) => ({ value: w.id, label: wayLabel(w), test: `sign-in-way-${w.id}` })))
const code = ref('')
const key = ref('')
const reveal = ref(false)
const replacing = ref(false)
const codeField = ref(null)

// The login's end is its session's state, on the account's stream, which is
// open only while the dialog is.
const bus = (props.deps.useEventBus ?? useEventBus)(undefined, { buffer: false })
bus.onEvent(signIn.handleEvent)
watch(
  () => props.show,
  (open) => {
    if (open) {
      bus.connect()
      signIn.load()
    } else {
      signIn.stop()
      bus.disconnect()
    }
  },
  { immediate: true }
)
onUnmounted(() => {
  signIn.stop()
  bus.disconnect()
})
// An account's login starts as soon as it is the way shown: opening this
// dialog was the request, and the link is the first thing worth seeing.
watch([way, step], ([w, s]) => {
  if (s === 'choose' && w?.kind === 'link') signIn.start()
})
watch(wayId, (next, prev) => {
  if (!prev) return
  code.value = ''
  key.value = ''
  replacing.value = false
  signIn.stop()
  step.value = 'choose'
})
watch(step, async (s) => {
  if (s === 'done') emit('signed-in', way.value)
  if (s === 'link' && login.value.asksForCode) {
    await nextTick()
    codeField.value?.focus()
  }
})

const link = computed(() => safeHref(login.value.link))
const keyShown = computed(() => way.value?.kind === 'key' && (!way.value.saved || replacing.value) && step.value !== 'done')

function submit() {
  if (way.value?.kind === 'key') {
    if (keyShown.value && key.value.trim()) signIn.saveKey(key.value).then((ok) => ok && (key.value = ''))
    return
  }
  if (step.value === 'link' && login.value.asksForCode) signIn.sendCode(code.value)
}

function finish() {
  if (props.startLabel) emit('start')
  emit('close')
}

// Only a login fails once the ways are known: a refused key stays in its
// form, and a way switched to starts over.
function retry() {
  code.value = ''
  if (ways.value.length) signIn.start()
  else signIn.load()
}
</script>

<template>
  <ModalShell :show="show" :title="`Sign in to ${name}`" as="form" anchored teleport data-test="agent-sign-in" @close="emit('close')" @submit="submit">
    <template #icon>
      <svg class="h-5 w-5" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="1.75" aria-hidden="true"><path stroke-linecap="round" stroke-linejoin="round" d="M15 7a2 2 0 012 2m4 0a6 6 0 01-7.743 5.743L11 17H9v2H7v2H4a1 1 0 01-1-1v-2.586a1 1 0 01.293-.707l5.964-5.964A6 6 0 1121 9z" /></svg>
    </template>

    <p data-test="agent-sign-in-where">
      On <span class="font-semibold text-gray-900 dark:text-zinc-100">{{ machine.name }}</span>, for every workspace that runs {{ name }} there.
    </p>

    <p v-if="step === 'loading'" :class="HELP" role="status">Asking {{ machine.name }} how {{ name }} signs in…</p>

    <template v-else-if="ways.length">
      <SegmentedControl v-if="ways.length > 1 && step !== 'done'" v-model="wayId" :options="options" stretch :aria-label="`How ${name} signs in`" />

      <!-- An account: the link and the code, lifted out of the login. -->
      <div v-if="way?.kind === 'link'" class="space-y-4" role="status" aria-live="polite" data-test="agent-sign-in-link">
        <p v-if="step === 'starting'" :class="HELP">Getting a sign-in link from {{ machine.name }}…</p>
        <template v-else-if="step === 'link' || step === 'checking'">
          <ol class="space-y-4">
            <li class="space-y-2">
              <p :class="LABEL"><span class="text-gray-400 dark:text-zinc-500">1.</span> Open the sign-in page and sign in</p>
              <a :href="link" target="_blank" rel="noopener noreferrer" data-test="agent-sign-in-open"
                 :class="[COMPACT_SECONDARY_BUTTON, 'max-sm:w-full pointer-coarse:min-h-11']">
                Open sign-in page
                <svg class="w-3 h-3" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2.5" aria-hidden="true"><path stroke-linecap="round" stroke-linejoin="round" d="M14 5h5v5M19 5l-9 9M10 5H5v14h14v-5" /></svg>
              </a>
            </li>
            <li v-if="login.code" class="space-y-2">
              <p :class="LABEL"><span class="text-gray-400 dark:text-zinc-500">2.</span> Enter this code there</p>
              <CopyField :value="login.code" label="Code" copy-label="Copy code" input-test="agent-sign-in-device-code"
                         class="max-w-[16rem] [&_input]:text-base [&_input]:tracking-[0.2em] [&_input]:font-bold" />
              <p v-if="!login.asksForEnter" :class="HELP">{{ name }} finishes here on its own once you have.</p>
            </li>
            <li v-else-if="login.asksForCode" class="space-y-2">
              <label for="agent-sign-in-code" :class="LABEL"><span class="text-gray-400 dark:text-zinc-500">2.</span> Paste the code the page shows</label>
              <input id="agent-sign-in-code" ref="codeField" v-model="code" type="text" :disabled="step === 'checking'" data-test="agent-sign-in-code"
                     v-bind="noAutofill()" spellcheck="false" autocapitalize="off" autocorrect="off"
                     placeholder="Code" :class="[FIELD, 'font-mono max-sm:text-base']" />
            </li>
          </ol>
        </template>
      </div>

      <!-- An API key, kept on the machine. -->
      <div v-else-if="way?.kind === 'key' && step !== 'done'" class="space-y-3" data-test="agent-sign-in-key">
        <div v-if="way.saved && !replacing" class="flex flex-wrap items-center gap-3" data-test="agent-sign-in-key-saved">
          <svg class="w-4 h-4 shrink-0 text-gray-900 dark:text-zinc-100" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2.5" aria-hidden="true"><path stroke-linecap="round" stroke-linejoin="round" d="M5 13l4 4L19 7" /></svg>
          <p class="flex-1 min-w-0 text-[13px] text-gray-900 dark:text-zinc-100">A key is saved on {{ machine.name }}.</p>
          <button type="button" :class="COMPACT_SECONDARY_BUTTON" data-test="agent-sign-in-key-remove" :disabled="busy" @click="signIn.saveKey('')">Remove</button>
          <button type="button" :class="COMPACT_SECONDARY_BUTTON" data-test="agent-sign-in-key-replace" @click="replacing = true">Replace</button>
        </div>
        <template v-else>
          <div class="flex items-baseline justify-between gap-3">
            <label for="agent-sign-in-key" :class="LABEL">{{ way.keyLabel || 'API key' }}</label>
            <a v-if="safeHref(way.keyLink)" :href="safeHref(way.keyLink)" target="_blank" rel="noopener noreferrer" data-test="agent-sign-in-get-key"
               class="shrink-0 text-[11px] font-semibold underline text-gray-700 dark:text-zinc-200">Get a key</a>
          </div>
          <div class="relative">
            <input id="agent-sign-in-key" v-model="key" :type="reveal ? 'text' : 'password'" data-test="agent-sign-in-key-field"
                   v-bind="noAutofill(!reveal)" spellcheck="false" autocapitalize="off" autocorrect="off"
                   placeholder="Paste it here" :class="[FIELD, 'pr-16 font-mono max-sm:text-base']" />
            <button type="button" :aria-pressed="reveal" :aria-label="reveal ? 'Hide key' : 'Show key'" @click="reveal = !reveal"
                    class="absolute inset-y-0 right-0 px-3 text-[11px] font-semibold text-gray-500 dark:text-zinc-400 hover:text-gray-900 dark:hover:text-white">
              {{ reveal ? 'Hide' : 'Show' }}
            </button>
          </div>
          <p :class="HELP">Kept on {{ machine.name }} in a file only you can read. AgentRQ passes it on and never stores it.</p>
        </template>
      </div>
    </template>
    <p v-else-if="step === 'choose'" :class="HELP" role="status" data-test="agent-sign-in-none">
      {{ name }} has no sign-in that can be finished from another device. Sign it in on {{ machine.name }} itself.
    </p>
    <p v-if="error && step !== 'failed'" :class="ERROR" role="alert" data-test="agent-sign-in-error">{{ error }}</p>

    <p v-if="step === 'done'" class="flex items-center gap-2 text-[13px] text-gray-900 dark:text-zinc-100" role="status" data-test="agent-sign-in-done">
      <svg class="w-4 h-4 shrink-0" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2.5" aria-hidden="true"><path stroke-linecap="round" stroke-linejoin="round" d="M5 13l4 4L19 7" /></svg>
      {{ way?.kind === 'key' ? `${name} uses this key from its next start.` : `${name} is signed in on ${machine.name}.` }}
    </p>
    <div v-if="step === 'failed'" class="space-y-1" role="alert" data-test="agent-sign-in-failed">
      <p :class="ERROR">{{ ways.length ? 'The sign-in did not finish.' : error }}</p>
      <p v-if="ways.length && error" class="break-words" :class="HELP">{{ error }}</p>
    </div>

    <template #footer>
      <button type="button" :class="CANCEL_BUTTON" data-test="agent-sign-in-cancel" @click="emit('close')">{{ step === 'done' ? 'Close' : 'Cancel' }}</button>
      <button v-if="step === 'done'" type="button" :class="PRIMARY_BUTTON" data-test="agent-sign-in-finish" @click="finish">{{ startLabel || 'Done' }}</button>
      <button v-else-if="step === 'failed'" type="button" :class="PRIMARY_BUTTON" data-test="agent-sign-in-retry" @click="retry">Try again</button>
      <template v-else-if="!ways.length && step === 'choose'" />
      <button v-else-if="way?.kind === 'key'" type="submit" :class="PRIMARY_BUTTON" data-test="agent-sign-in-save"
              :disabled="busy || (keyShown && !key.trim()) || !keyShown">{{ busy ? 'Saving…' : 'Save key' }}</button>
      <button v-else-if="login.asksForCode || step === 'checking'" type="submit" :class="PRIMARY_BUTTON" data-test="agent-sign-in-submit"
              :disabled="step === 'checking' || !code.trim()">{{ step === 'checking' ? 'Signing in…' : 'Sign in' }}</button>
      <!-- Once pressed, the login is checking, and the button above says so. -->
      <button v-else-if="login.asksForEnter" type="button" :class="PRIMARY_BUTTON" data-test="agent-sign-in-confirm"
              @click="signIn.confirm()">I've signed in</button>
      <button v-else type="button" :class="PRIMARY_BUTTON" disabled>{{ login.code ? 'Waiting for you…' : 'Sign in' }}</button>
    </template>
  </ModalShell>
</template>
