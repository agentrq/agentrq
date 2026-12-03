<!--
  Copyright 2026 Contextual, Inc. https://agentrq.com
  This notice may not be modified or removed.
  SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial
-->

<!--
  Signing an agent in on a machine, each way it offers as a row. A login runs
  in the machine's terminal, which this opens with the login ready; an API key
  is typed here and kept on the machine, never on the server.
-->
<script setup>
import { computed, reactive, ref, watch } from 'vue'
import { useRouter } from 'vue-router'
import { isKeyMethod, keysSaved, useAgentSignIn } from '../composables/useAgentSignIn'
import { safeHref } from '../composables/useExtensionView'
import { terminalPath } from '../composables/useTerminalView'
import { COMPACT_PRIMARY_BUTTON, COMPACT_SECONDARY_BUTTON, ERROR, HELP, LABEL, fieldClass } from '../utils/formStyles'

const props = defineProps({
  idPrefix: { type: String, required: true },
  machineId: { type: String, default: '' },
  workspaceId: { type: String, default: '' },
  agent: { type: String, default: '' },
  allowUnverified: { type: Boolean, default: false },
  // Open from the start, as in the dialog a sign-in note opens. In a launch
  // form it waits behind a button: most launches need no sign-in.
  open: { type: Boolean, default: false },
})

const router = useRouter()
const signIn = useAgentSignIn({
  getMachineId: () => props.machineId,
  getWorkspaceId: () => props.workspaceId,
  getAgent: () => props.agent,
  getAllowUnverified: () => props.allowUnverified,
})
const { methods, listed, loading, error, busy } = signIn

const FIELD = fieldClass(false, { size: 'compact' })
const name = computed(() => props.agent.trim())
const expanded = ref(props.open)
// What is typed into the key fields, by method and variable.
const typed = reactive({})
const key = (method, v) => `${method.id}\n${v.name}`
const fieldId = (method, v) => `${props.idPrefix}-key-${method.id}-${v.name}`

function typedFor(method) {
  return Object.fromEntries((method.vars ?? []).map((v) => [v.name, typed[key(method, v)]]))
}

function expand() {
  expanded.value = true
  signIn.load()
}
if (expanded.value) signIn.load()

// Another agent or machine is another list. A launch form folds rather than
// asking the machine at every keystroke of the agent's name.
watch(
  () => `${props.machineId}\n${name.value}`,
  () => {
    for (const k of Object.keys(typed)) delete typed[k]
    if (props.open) signIn.load()
    else expanded.value = false
  }
)

async function start(method) {
  const to = terminalPath(await signIn.signIn(method))
  if (to) router.push(to)
}

async function save(method) {
  if (!(await signIn.saveKeys(method, typedFor(method)))) return
  // Saved, so something was typed: the method has fields to empty.
  for (const v of method.vars) delete typed[key(method, v)]
}
</script>

<template>
  <div class="min-w-0 space-y-2" :data-test="`${idPrefix}-sign-in`">
    <button v-if="!expanded" type="button" :class="COMPACT_SECONDARY_BUTTON" :disabled="!machineId || !name"
            :data-test="`${idPrefix}-sign-in-open`" @click="expand">
      Sign in…
    </button>
    <template v-else>
      <p v-if="loading" :class="HELP">Asking the machine how {{ name }} signs in…</p>
      <p v-else-if="!error && !listed" :class="HELP">
        The machine could not say how {{ name }} signs in.
        <button type="button" class="underline font-semibold" :data-test="`${idPrefix}-sign-in-retry`" @click="signIn.load()">Ask again</button>
      </p>
      <p v-else-if="!error && !methods.length" :class="HELP">{{ name }} has nothing to sign in with.</p>

      <ul v-if="methods.length" class="space-y-2">
        <li v-for="m in methods" :key="m.id" :data-test="`${idPrefix}-sign-in-method`"
            class="min-w-0 rounded-lg border border-gray-200 dark:border-zinc-700 p-3 space-y-2">
          <div class="min-w-0">
            <p class="text-xs font-bold text-gray-800 dark:text-zinc-200 break-words">
              {{ m.name || m.id }}
              <span v-if="isKeyMethod(m) && keysSaved(m)" class="ml-1 text-[10px] font-semibold text-green-700 dark:text-green-400">Saved on this machine</span>
            </p>
            <p v-if="m.description" class="break-words" :class="HELP">{{ m.description }}</p>
          </div>

          <form v-if="isKeyMethod(m)" class="space-y-2" @submit.prevent="save(m)">
            <div v-for="v in m.vars" :key="v.name" class="min-w-0 space-y-1">
              <label :for="fieldId(m, v)" :class="LABEL">
                {{ v.label || v.name }}<span v-if="v.optional" class="font-normal text-gray-500 dark:text-zinc-400"> (optional)</span>
              </label>
              <input :id="fieldId(m, v)" v-model="typed[key(m, v)]" :type="v.secret ? 'password' : 'text'" :name="v.name"
                     autocomplete="off" spellcheck="false" autocapitalize="off" autocorrect="off"
                     :placeholder="v.set ? 'Saved; type a new one to replace it' : v.name" :class="FIELD" />
            </div>
            <div class="flex flex-wrap items-center gap-3">
              <button type="submit" :class="COMPACT_PRIMARY_BUTTON" :data-test="`${idPrefix}-sign-in-save`"
                      :disabled="!!busy || !Object.values(typedFor(m)).some((value) => value?.trim())">
                {{ busy === m.id ? 'Saving…' : 'Save on this machine' }}
              </button>
              <a v-if="safeHref(m.link)" :href="safeHref(m.link)" target="_blank" rel="noopener noreferrer"
                 class="text-[11px] font-semibold underline text-gray-700 dark:text-zinc-200">Get a key</a>
            </div>
          </form>

          <div v-else class="flex flex-wrap items-center gap-3">
            <button type="button" :class="COMPACT_PRIMARY_BUTTON" :disabled="!!busy || !workspaceId"
                    :data-test="`${idPrefix}-sign-in-start`" @click="start(m)">
              {{ busy === m.id ? 'Starting…' : 'Sign in' }}
            </button>
            <span :class="HELP">{{ workspaceId ? 'Opens the machine\'s terminal with the login ready.' : 'Pick a workspace: the login runs in its folder.' }}</span>
          </div>
        </li>
      </ul>

      <p v-if="error" class="break-words" :class="ERROR" :data-test="`${idPrefix}-sign-in-error`">{{ error }}</p>
    </template>
  </div>
</template>
