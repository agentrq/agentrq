<!--
  Copyright 2026 Contextual, Inc. https://agentrq.com
  This notice may not be modified or removed.
  SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial
-->

<!--
  Signing an agent in on a machine. A status line says where it stands; with
  more than one way, a switch picks one, and only that one is shown. A login
  runs in the machine's terminal, which this opens with the login ready; an
  API key is typed here and kept on the machine, never on the server.
-->
<script setup>
import { computed, reactive, ref, watch } from 'vue'
import { useRouter } from 'vue-router'
import AgentLogo from './AgentLogo.vue'
import SegmentedControl from './SegmentedControl.vue'
import { firstMethod, isKeyMethod, keysSaved, methodLabel, useAgentSignIn } from '../composables/useAgentSignIn'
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
  // Where the agent stands on the machine, as the launch form's check found:
  // 'checking', 'ready', 'signInRequired', 'notInstalled', or '' unknown.
  status: { type: String, default: '' },
  // The agent's name as the picker shows it, for the folded line's label.
  label: { type: String, default: '' },
  // Folded as the bottom section of the agent picker's box, like an agent's row.
  inset: { type: Boolean, default: false },
})
// A key saved on the machine, which the agent reads only when it starts.
const emit = defineEmits(['saved'])

const router = useRouter()
const signIn = useAgentSignIn({
  getMachineId: () => props.machineId,
  getWorkspaceId: () => props.workspaceId,
  getAgent: () => props.agent,
  getAllowUnverified: () => props.allowUnverified,
})
const { methods, listed, loading, error, busy } = signIn

// 16px on a phone, or iOS zooms the page into the field.
const FIELD = `${fieldClass(false, { size: 'compact' })} max-sm:text-base pr-16`
// Taller on a phone, where a finger presses them.
const TAP = 'max-sm:py-3 max-sm:w-full'
const name = computed(() => props.agent.trim())
// The folded line's words and dot for each status the check can report.
const STATUS = {
  checking: { text: 'Checking…', dot: 'bg-gray-300 dark:bg-zinc-600 animate-pulse' },
  ready: { text: 'Signed in', dot: 'bg-emerald-500' },
  signInRequired: { text: 'Not signed in', dot: 'bg-red-500' },
  notInstalled: { text: 'Not installed', dot: 'bg-gray-300 dark:bg-zinc-600' },
}
const shown = computed(() => STATUS[props.status] ?? null)
// Open or folded; a launch form folds its agent picker while this is open.
const expanded = defineModel('expanded', { type: Boolean, default: false })
if (props.open) expanded.value = true
// What is typed into the key fields, by method and variable.
const typed = reactive({})
const key = (method, v) => `${method.id}\n${v.name}`
const fieldId = (method, v) => `${props.idPrefix}-key-${method.id}-${v.name}`
// The key fields shown in plain text, by field.
const revealed = reactive({})
// A saved key's form, open to type a new one.
const replacing = ref(false)

const pickedId = ref('')
const picked = computed(() => methods.value.find((m) => m.id === pickedId.value) ?? null)
const options = computed(() =>
  methods.value.map((m) => ({ value: m.id, label: methodLabel(m, methods.value), name: m.name || m.id, description: m.description, test: `${props.idPrefix}-sign-in-pick-${m.id}` }))
)
// Signed in as far as this machine can tell: only a saved key says so.
const saved = computed(() => methods.value.find((m) => isKeyMethod(m) && keysSaved(m)) ?? null)

// A pick stays across a reload, as after saving a key, while the way is still there.
watch(methods, (list) => {
  if (list.length && !list.some((m) => m.id === pickedId.value)) pickedId.value = firstMethod(list).id
})
watch(pickedId, () => {
  replacing.value = false
})

function typedFor(method) {
  return Object.fromEntries((method.vars ?? []).map((v) => [v.name, typed[key(method, v)]]))
}

// Asked when it opens. A launch form opens it in another place, so the copy
// that is folded never asks.
watch(expanded, (open) => open && signIn.load(), { immediate: true })

// Another agent or machine is another list. A launch form folds rather than
// asking the machine at every keystroke of the agent's name.
watch(
  () => `${props.machineId}\n${name.value}`,
  () => {
    for (const k of Object.keys(typed)) delete typed[k]
    replacing.value = false
    if (props.open) signIn.load()
    else expanded.value = false
  }
)

// Opens the terminal a login or an install runs in, which offers the way back
// here once it ends.
function openTerminal(session) {
  const to = terminalPath(session)
  const back = router.currentRoute?.value?.fullPath
  if (to) router.push(back ? { path: to, query: { back } } : to)
}
const start = async (method) => openTerminal(await signIn.signIn(method))
const install = async () => openTerminal(await signIn.install())

async function save(method) {
  if (!(await signIn.saveKeys(method, typedFor(method)))) return
  // Saved, so something was typed: the method has fields to empty.
  for (const v of method.vars) delete typed[key(method, v)]
  replacing.value = false
  emit('saved', method)
}
</script>

<template>
  <div class="min-w-0 space-y-3" :data-test="`${idPrefix}-sign-in`">
    <!-- One line, like an agent's row, with one compact button at its end. -->
    <div v-if="!expanded" class="flex flex-wrap items-center gap-x-3 gap-y-2"
         :class="inset && 'px-3 py-2.5 border-t border-gray-200 dark:border-zinc-800 bg-gray-50/60 dark:bg-zinc-950/40'">
      <AgentLogo v-if="inset" :name="`${name} ${label}`" :size="20" />
      <!-- Where the agent stands, said before anybody presses anything. -->
      <div v-if="shown || inset" class="flex-1 min-w-0" role="status" :data-test="`${idPrefix}-sign-in-state`" :data-state="status">
        <p v-if="inset" class="text-xs font-bold text-gray-900 dark:text-zinc-100 truncate">{{ label || name }}</p>
        <p v-if="shown" class="flex items-center gap-1.5 text-[11px]"
           :class="inset ? 'font-medium text-gray-500 dark:text-zinc-400' : 'text-xs font-bold text-gray-900 dark:text-zinc-100'">
          <span class="size-2 shrink-0 rounded-full" :class="shown.dot" aria-hidden="true"></span>
          <span class="min-w-0 break-words">{{ shown.text }}</span>
        </p>
      </div>
      <!-- Not installed: installing comes first, and offers the login itself. -->
      <button v-if="status === 'notInstalled'" type="button" :class="[COMPACT_PRIMARY_BUTTON, 'shrink-0']" :disabled="!workspaceId || !!busy"
              :data-test="`${idPrefix}-sign-in-install`" @click="install">
        <svg class="w-3.5 h-3.5" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2" aria-hidden="true"><path stroke-linecap="round" stroke-linejoin="round" d="M4 16v1a3 3 0 003 3h10a3 3 0 003-3v-1m-4-4l-4 4m0 0l-4-4m4 4V4" /></svg>
        {{ busy === 'install' ? 'Opening…' : 'Install' }}
      </button>
      <button v-else type="button" :class="[status === 'signInRequired' ? COMPACT_PRIMARY_BUTTON : COMPACT_SECONDARY_BUTTON, 'shrink-0']" :disabled="!machineId || !name"
              :data-test="`${idPrefix}-sign-in-open`" @click="expanded = true">
        <svg class="w-3.5 h-3.5" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2" aria-hidden="true"><path stroke-linecap="round" stroke-linejoin="round" d="M15 7a2 2 0 012 2m4 0a6 6 0 01-7.743 5.743L11 17H9v2H7v2H4a1 1 0 01-1-1v-2.586a1 1 0 01.293-.707l5.964-5.964A6 6 0 1121 9z" /></svg>
        {{ status === 'signInRequired' ? 'Sign in' : 'Sign in…' }}
      </button>
      <p v-if="error" :class="[ERROR, 'basis-full']" role="alert" :data-test="`${idPrefix}-sign-in-folded-error`">{{ error }}</p>
    </div>
    <div v-else class="min-w-0 rounded-xl border border-gray-200 dark:border-zinc-800 bg-white dark:bg-zinc-900 overflow-hidden">
      <!-- Where it stands, before anything to do about it. -->
      <div class="flex items-center gap-2 px-4 py-3 border-b border-gray-100 dark:border-zinc-800 bg-gray-50/60 dark:bg-zinc-950/40"
           :data-test="`${idPrefix}-sign-in-status`">
        <span v-if="loading" class="size-2 shrink-0 rounded-full bg-gray-300 dark:bg-zinc-600 animate-pulse" aria-hidden="true"></span>
        <svg v-else-if="saved" class="w-4 h-4 shrink-0 text-emerald-600 dark:text-emerald-400" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2.5" aria-hidden="true"><path stroke-linecap="round" stroke-linejoin="round" d="M5 13l4 4L19 7" /></svg>
        <span v-else class="size-2 shrink-0 rounded-full bg-amber-400" aria-hidden="true"></span>
        <p class="min-w-0 text-xs font-bold text-gray-900 dark:text-zinc-100 break-words">
          <span v-if="loading">Checking how {{ name }} signs in…</span>
          <span v-else-if="saved">{{ name }} has an API key on this machine</span>
          <span v-else-if="methods.length">Choose how {{ name }} signs in</span>
          <span v-else>Signing {{ name }} in</span>
        </p>
      </div>

      <div class="p-4 space-y-3">
        <div v-if="loading" class="space-y-2" aria-hidden="true">
          <div class="h-8 w-48 max-w-full rounded-lg bg-gray-100 dark:bg-zinc-800 animate-pulse"></div>
          <div class="h-9 rounded-sm bg-gray-100 dark:bg-zinc-800 animate-pulse"></div>
        </div>
        <p v-else-if="!error && !listed" :class="HELP" :data-test="`${idPrefix}-sign-in-unlisted`">
          The machine could not say how {{ name }} signs in.
          <button type="button" class="underline font-semibold text-gray-900 dark:text-zinc-100" :data-test="`${idPrefix}-sign-in-retry`" @click="signIn.load()">Ask again</button>
        </p>
        <p v-else-if="!error && !methods.length" :class="HELP">{{ name }} needs no sign-in: start it as it is.</p>

        <template v-if="picked">
          <!-- Two ways are an either/or; more are a list, each said in full. -->
          <SegmentedControl v-if="methods.length === 2" v-model="pickedId" :options="options" :aria-label="`How ${name} signs in`" stretch />
          <div v-else-if="methods.length > 2" role="radiogroup" :aria-label="`How ${name} signs in`" class="space-y-1.5">
            <label v-for="o in options" :key="o.value" :data-test="o.test"
                   class="flex items-start gap-3 rounded-lg border px-3 py-2.5 max-sm:py-3 cursor-pointer transition-colors has-[:focus-visible]:ring-2 has-[:focus-visible]:ring-gray-900/20 dark:has-[:focus-visible]:ring-white/25"
                   :class="o.value === pickedId ? 'border-gray-900 dark:border-zinc-300 bg-gray-50 dark:bg-zinc-800/60' : 'border-gray-200 dark:border-zinc-800 hover:border-gray-300 dark:hover:border-zinc-700'">
              <input v-model="pickedId" type="radio" :name="`${idPrefix}-sign-in-method`" :value="o.value" class="mt-0.5 size-4 shrink-0 accent-gray-900 dark:accent-white" />
              <span class="min-w-0">
                <span class="block text-xs font-bold text-gray-900 dark:text-zinc-100 break-words">{{ o.name }}</span>
                <span v-if="o.description" class="block break-words" :class="HELP">{{ o.description }}</span>
              </span>
            </label>
          </div>
          <p v-if="methods.length <= 2 && picked.description" class="break-words" :class="HELP" :data-test="`${idPrefix}-sign-in-description`">{{ picked.description }}</p>

          <!-- An API key: saved shows as a check, with Replace to type a new one. -->
          <template v-if="isKeyMethod(picked)">
            <div v-if="keysSaved(picked) && !replacing" :data-test="`${idPrefix}-sign-in-saved`"
                 class="flex flex-wrap items-center gap-x-3 gap-y-2 rounded-lg border border-emerald-200 dark:border-emerald-500/30 bg-emerald-50 dark:bg-emerald-500/10 px-3 py-2.5">
              <svg class="w-4 h-4 shrink-0 text-emerald-600 dark:text-emerald-400" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2.5" aria-hidden="true"><path stroke-linecap="round" stroke-linejoin="round" d="M5 13l4 4L19 7" /></svg>
              <p class="flex-1 min-w-0 text-[11px] font-semibold text-emerald-900 dark:text-emerald-200">
                Saved on this machine <span class="font-mono tracking-widest">••••••••</span>
              </p>
              <button type="button" :class="COMPACT_SECONDARY_BUTTON" :data-test="`${idPrefix}-sign-in-replace`" @click="replacing = true">Replace</button>
            </div>

            <form v-else class="space-y-3" @submit.prevent="save(picked)">
              <div v-for="(v, i) in picked.vars" :key="v.name" class="min-w-0 space-y-1.5">
                <div class="flex items-baseline justify-between gap-3">
                  <label :for="fieldId(picked, v)" :class="LABEL">
                    {{ v.label || v.name }}<span v-if="v.optional" class="font-normal text-gray-500 dark:text-zinc-400"> (optional)</span>
                  </label>
                  <a v-if="i === 0 && safeHref(picked.link)" :href="safeHref(picked.link)" target="_blank" rel="noopener noreferrer"
                     class="shrink-0 text-[11px] font-semibold underline text-gray-700 dark:text-zinc-200" :data-test="`${idPrefix}-sign-in-get-key`">Get a key ↗</a>
                </div>
                <div class="relative">
                  <input :id="fieldId(picked, v)" v-model="typed[key(picked, v)]" :type="v.secret && !revealed[key(picked, v)] ? 'password' : 'text'" :name="v.name"
                         autocomplete="off" spellcheck="false" autocapitalize="off" autocorrect="off"
                         :placeholder="v.set ? 'Saved; type a new one to replace it' : 'Paste it here'" :class="FIELD" />
                  <button v-if="v.secret" type="button" :data-test="`${idPrefix}-sign-in-reveal`" @click="revealed[key(picked, v)] = !revealed[key(picked, v)]"
                          :aria-pressed="!!revealed[key(picked, v)]" :aria-label="revealed[key(picked, v)] ? 'Hide' : 'Show'"
                          class="absolute inset-y-0 right-0 px-3 text-[10px] font-semibold text-gray-500 dark:text-zinc-400 hover:text-gray-900 dark:hover:text-white">
                    {{ revealed[key(picked, v)] ? 'Hide' : 'Show' }}
                  </button>
                </div>
              </div>
              <p :class="HELP">Kept in a file only you can read on this machine. AgentRQ passes it on and never stores it.</p>
              <div class="flex flex-wrap items-center gap-2 max-sm:flex-col-reverse max-sm:items-stretch">
                <button v-if="replacing" type="button" :class="[COMPACT_SECONDARY_BUTTON, TAP]" @click="replacing = false">Keep the saved key</button>
                <button type="submit" :class="[COMPACT_PRIMARY_BUTTON, TAP]" :data-test="`${idPrefix}-sign-in-save`"
                        :disabled="!!busy || !Object.values(typedFor(picked)).some((value) => value?.trim())">
                  {{ busy === picked.id ? 'Saving…' : 'Save key' }}
                </button>
              </div>
            </form>
          </template>

          <!-- A login: the steps, then the button that starts it. -->
          <template v-else>
            <ol class="space-y-1.5" :data-test="`${idPrefix}-sign-in-steps`">
              <li v-for="(step, i) in ['Opens the machine\'s terminal with the login ready', 'Finish it there, as the login asks', 'Come back and start ' + name]" :key="i"
                  class="flex items-start gap-2.5 text-[11px] font-medium text-gray-700 dark:text-zinc-300">
                <span class="grid place-items-center size-4 shrink-0 rounded-full bg-gray-100 dark:bg-zinc-800 text-[9px] font-black text-gray-600 dark:text-zinc-300">{{ i + 1 }}</span>
                {{ step }}
              </li>
            </ol>
            <div class="flex flex-wrap items-center gap-3">
              <button type="button" :class="[COMPACT_PRIMARY_BUTTON, TAP]" :disabled="!!busy || !workspaceId"
                      :data-test="`${idPrefix}-sign-in-start`" @click="start(picked)">
                {{ busy === picked.id ? 'Opening…' : 'Open login terminal' }}
              </button>
              <span v-if="!workspaceId" :class="HELP">Pick a workspace: the login runs in its folder.</span>
            </div>
          </template>
        </template>

        <p v-if="error" class="break-words" :class="ERROR" :data-test="`${idPrefix}-sign-in-error`">{{ error }}</p>
      </div>
    </div>
  </div>
</template>
