<!--
  Copyright 2026 Contextual, Inc. https://agentrq.com
  This notice may not be modified or removed.
  SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial
-->

<!-- Import data, under Export my data in the account's Your Data: the file
     that one downloads, from this server or another, brought into the account.
     The server checks it at once and says what it would bring in, leave as it
     is and leave out; only once the person approves that is it imported, in
     the background, and how it ended is shown here, since a server may send no
     email. Also an add-on's own kind of file (`kind`), such as a team's,
     brought into the thing `of`; without it the import makes a new one. The
     slot is what is said beside its button. -->
<template>
  <div v-if="offered" class="space-y-2" data-test="import">
    <div :class="ACTION_ROW" data-test="import-row">
      <div class="min-w-0 flex-1 space-y-2">
        <p :class="HELP" class="max-w-prose" data-test="import-rules"><slot>
          Bring in a file that Export my data downloaded, from this server or another. What is in your account stays. Your first import brings in everything in the file; after that, a file brings in only what was made after the file you imported last was exported.{{ maxBytes ? ` Imports take up to ${maxBytes >> 20} MB.` : '' }}
        </slot></p>
        <p v-if="!own" :class="HELP" class="max-w-prose" data-test="import-one-account">
          Tasks and Pano docs can be in only one account on this server. If you imported them into another account here, delete that account first.
        </p>
      </div>
      <button v-if="!plan" type="button" data-test="import-data" :disabled="busy || underWay" :class="[SECONDARY_BUTTON, ACTION_ROW_BUTTON]" @click="input.click()">
        <svg class="w-3.5 h-3.5" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2" aria-hidden="true"><path stroke-linecap="round" stroke-linejoin="round" d="M4 16v2a2 2 0 002 2h12a2 2 0 002-2v-2M17 9l-5-5m0 0L7 9m5-5v12" /></svg>
        {{ busy ? 'Checking…' : label }}
      </button>
    </div>
    <input ref="input" type="file" accept=".gz,application/gzip" class="hidden" data-test="import-file" @change="picked">
    <div v-if="plan" data-test="import-plan" role="region" aria-label="What this import does" class="text-xs text-gray-600 dark:text-zinc-300 max-w-prose space-y-1.5 break-words">
      <!-- Not there on a server from before it. First when no task or doc comes in. -->
      <p v-if="plan.counts.heldBack && noneComes" data-test="import-held" class="font-bold text-amber-700 dark:text-amber-400">No task or Pano doc of this file comes in. {{ plan.counts.heldBack }}</p>
      <p class="font-bold">{{ lines(plan.counts).length ? 'This file brings in:' : 'This file brings in nothing new.' }}</p>
      <ul class="list-disc pl-4 space-y-0.5" data-test="import-counts">
        <li v-for="line in lines(plan.counts)" :key="line">{{ line }}</li>
      </ul>
      <p v-if="plan.counts.heldBack && !noneComes" data-test="import-held" class="text-amber-700 dark:text-amber-400">{{ plan.counts.heldBack }}</p>
      <div v-for="list in plan.counts.shown ?? []" :key="list.label" data-test="import-shown">
        <p class="font-bold">{{ list.label }}:</p>
        <ImportedWork :titles="list.items" />
      </div>
      <div v-if="plan.counts.schedules.length" data-test="import-schedules">
        <p class="font-bold">These scheduled tasks run again here. Once the import is done, delete them on the old server, or they run on both:</p>
        <ImportedWork :titles="plan.counts.schedules" :texts="plan.counts.scheduleTexts" :notes="plan.counts.scheduleTimes" />
      </div>
      <div v-if="plan.counts.activeTriggers.length" data-test="import-triggers">
        <p class="font-bold">These triggers make tasks for your agents when their event is published:</p>
        <ImportedWork :titles="plan.counts.activeTriggers" :texts="plan.counts.activeTriggerTexts" />
      </div>
      <div v-if="plan.counts.activeSteps?.length" data-test="import-steps">
        <p class="font-bold">These workflow steps make tasks for your agents when their workflow runs, which a scheduled task may start:</p>
        <ImportedWork :titles="plan.counts.activeSteps" :texts="plan.counts.activeStepTexts" />
      </div>
      <div v-if="plan.counts.completedTasks?.length" data-test="import-completed-tasks">
        <p class="font-bold">These tasks are here already, from an older file. From now on each starts something, and its agent is told this in addition:</p>
        <ImportedWork :titles="plan.counts.completedTasks" :texts="plan.counts.completedTaskTexts" />
      </div>
      <div v-if="plan.counts.completedWorkspaces?.length" data-test="import-completed-workspaces">
        <p class="font-bold">These workspaces are here already, and get settings from this file:</p>
        <ImportedWork :titles="plan.counts.completedWorkspaces" />
      </div>
      <!-- Not there on a server from before it. -->
      <div v-if="plan.counts.agentTexts?.length" data-test="import-agent-texts">
        <p class="font-bold">Your agents can read these texts by themselves, in any task from now on:</p>
        <ImportedTexts :key="plan.approval" :texts="plan.counts.agentTexts" :load="textAt" />
      </div>
      <p v-if="plan.counts.tasks" data-test="import-tasks-note">
        Tasks come in with all their messages. Finished ones stay finished and open ones come in blocked, so{{ plan.counts.schedules.length ? ', but for the scheduled tasks above,' : '' }} no agent starts one because of this import. Your agents can still look up any of them and read it: import only a file that you, or somebody you trust, exported.
      </p>
      <p v-if="plan.counts.agentTexts?.length || plan.counts.completedTaskTexts?.length || plan.counts.scheduleTexts?.length || plan.counts.activeTriggerTexts?.length || plan.counts.activeStepTexts?.length" data-test="import-read">
        Open each to read what your agents are told. Import it only if you know what it says.
      </p>
      <!-- Not there on a server from before it. -->
      <ImportedFiles v-if="plan.counts.files" :found="plan.counts.files" />
      <p v-if="plan.counts.unchanged" data-test="import-unchanged">
        Left as they are: {{ plural(plan.counts.unchanged, 'record') }} {{ own ? `already in the ${kind}` : 'older than the file you imported last, or already in your account' }}.
      </p>
      <div v-if="plan.counts.skipped.length" data-test="import-skipped">
        <p class="font-bold">Left out:</p>
        <ul class="list-disc pl-4 space-y-0.5 max-h-40 overflow-y-auto">
          <li v-for="(why, i) in plan.counts.skipped" :key="i">{{ why }}</li>
        </ul>
        <p v-if="!own" class="font-bold">{{ plan.counts.heldBack ? 'Of what is left out, only what is in another account can be imported later.' : 'What this import leaves out cannot be imported later.' }}</p>
      </div>
      <p v-for="note in plan.notes" :key="note" data-test="import-note" class="text-amber-700 dark:text-amber-400">{{ note }}</p>
      <DataNotes v-if="plan.addOnNotes?.length" :notes="plan.addOnNotes" data-test="import-add-on-notes" />
    </div>
    <div v-if="plan" :class="BUTTON_ROW" data-test="import-actions">
      <button type="button" data-test="import-cancel" :disabled="busy" :class="CANCEL_BUTTON" @click="plan = null">
        Cancel
      </button>
      <button type="button" data-test="import-confirm" :disabled="busy" :class="PRIMARY_BUTTON" @click="confirm">
        {{ busy ? 'Starting…' : 'Import' }}
      </button>
    </div>
    <p v-if="status" data-test="import-status" role="status" class="text-xs text-gray-600 dark:text-zinc-300 max-w-prose">{{ status }}</p>
    <!-- An earlier import's files may still be on their way. -->
    <ImportedFiles v-if="!plan && last?.files && (last.files.waiting || ended)" :found="ended?.counts?.files" :now="last.files" :stopping="stopping" @stop="stop" />
    <div v-if="refusal" data-test="import-reasons" role="alert" class="text-xs text-red-600 dark:text-red-400 max-w-prose space-y-1 break-words">
      <p class="font-bold">{{ refusal.message }}</p>
      <ul v-if="refusal.reasons.length" class="list-disc pl-4 space-y-0.5 max-h-40 overflow-y-auto">
        <li v-for="(reason, i) in refusal.reasons" :key="i">{{ reason }}</li>
      </ul>
    </div>
  </div>
</template>

<script setup>
import { computed, onMounted, onUnmounted, ref, watch } from 'vue'
import { getAccountImport, getDataFileImport, importAccountData, importAccountText, importDataFile, importDataFileText, stopAccountImportFiles, IMPORT_TOO_LARGE } from '../api'
import { useServerWait } from '../composables/useServerWait'
import { withClock } from '../composables/useTimeFormat'
import { useToasts } from '../composables/useToasts'
import { useWorkspaceStore } from '../stores/workspaceStore'
import DataNotes from './DataNotes.vue'
import ImportedFiles from './ImportedFiles.vue'
import ImportedTexts from './ImportedTexts.vue'
import ImportedWork from './ImportedWork.vue'
import { ACTION_ROW, ACTION_ROW_BUTTON, BUTTON_ROW, CANCEL_BUTTON, HELP, PRIMARY_BUTTON, SECONDARY_BUTTON } from '../utils/formStyles'

const props = defineProps({
  kind: { type: String, default: 'account' },
  of: { type: String, default: '' },
  label: { type: String, default: 'Import data' },
})
// An import ended while the page was open.
const emit = defineEmits(['ended'])

const own = computed(() => props.kind !== 'account')
const readLast = () => (own.value ? getDataFileImport(props.kind, props.of) : getAccountImport())
const upload = (file, options) => (own.value ? importDataFile(props.kind, props.of, file, options) : importAccountData(file, options))

const POLL_MS = 3000
// The files of an import may take hours.
const FILES_POLL_MS = 15000
// How long the page says how the last import ended.
const TOLD_MS = 7 * 24 * 60 * 60 * 1000

const { notifyError } = useToasts()
const { read } = useServerWait()
const workspaceStore = useWorkspaceStore()

const input = ref(null)
const busy = ref(false)
// Not on a server from before it: the desktop app talks to any.
const offered = ref(false)
// A file the server checked, waiting for approval: the file, to send again,
// what the server said it would do, and what to know before.
const plan = ref(null)
// A file the server refused at once: its message and every reason.
const refused = ref(null)
// The account's last import, null for none.
const last = ref(null)
// The most a file may be, null until the server said.
const maxBytes = ref(null)

const underWay = computed(() => ['queued', 'running'].includes(last.value?.status))

const noneComes = computed(() => !plan.value.counts.tasks && !plan.value.counts.panoDocs)

const ended = computed(() => (plan.value || !last.value?.finishedAt || Date.now() - new Date(last.value.finishedAt) > TOLD_MS ? null : last.value))

const KINDS = [
  ['workspaces', 'workspace'], ['tasks', 'task'], ['messages', 'message'], ['memories', 'memory', 'memories'],
  ['presets', 'preset'], ['panoDocs', 'Pano doc'], ['settings', 'setting'],
  ['events', 'event'], ['triggers', 'trigger'], ['workflows', 'workflow'], ['skills', 'skill'],
]
const plural = (n, one, many = `${one}s`) => `${n.toLocaleString('en-US')} ${n === 1 ? one : many}`
const lines = (counts) => [
  ...KINDS.filter(([key]) => counts[key]).map(([key, one, many]) => plural(counts[key], one, many)),
  // Not there on a server from before it.
  ...(counts.completedTasks?.length ? [`what ${plural(counts.completedTasks.length, 'task')} here ${counts.completedTasks.length === 1 ? 'starts' : 'start'} when done`] : []),
  ...(counts.completedWorkspaces?.length ? [`settings of ${plural(counts.completedWorkspaces.length, 'workspace')} here`] : []),
  ...(counts.files?.fetch ? [`${plural(counts.files.fetch, 'file')} fetched afterwards`] : []),
  ...counts.addOns.filter((a) => a.count).map((a) => `${a.label}: ${a.count.toLocaleString('en-US')}`),
]

const inWords = new Intl.ListFormat('en', { type: 'conjunction' })
const at = (time, day) => new Date(time).toLocaleString('en-US', withClock({ ...day, hour: '2-digit', minute: '2-digit' }))

const status = computed(() => {
  if (underWay.value) return 'Your import is under way. You can leave this page. If the server restarts meanwhile, it goes on by itself, after up to 5 minutes.'
  if (ended.value?.status !== 'done') return ''
  return `Your import of ${at(ended.value.finishedAt, { month: 'short', day: 'numeric' })} is done: ${inWords.format(lines(ended.value.counts)) || 'nothing was new'}.${ended.value.counts.heldBack ? ` ${ended.value.counts.heldBack}` : ''}`
})
const refusal = computed(() => {
  if (refused.value || ended.value?.status !== 'failed') return refused.value
  const { finishedAt, reasons } = ended.value
  return {
    message: `Your import of ${at(finishedAt, { month: 'short', day: 'numeric' })} brought nothing in.${reasons.length ? '' : ' It failed on our side: try again.'}`,
    reasons,
  }
})

let timer
let gone = false
// Counts what the page is about: an answer about the one before is dropped.
let about = 0
// Counts what the person did about the last import: a poll sent before that
// says how it was.
let done = 0
onUnmounted(() => {
  gone = true
  clearTimeout(timer)
})

// follow reads how the last import is until it has ended.
async function follow() {
  const before = underWay.value
  const mine = about
  const asked = done
  try {
    const newest = await read(readLast)
    if (mine !== about || asked !== done) return
    last.value = newest.last
    maxBytes.value = newest.maxBytes
    offered.value = true
  } catch (e) {
    if (mine !== about) return
    // One that may not read it may still be let import.
    offered.value ||= e?.status !== 404
    if (asked === done) keepFollowing()
    return
  }
  keepFollowing()
  if (before && !underWay.value) {
    workspaceStore.fetchWorkspaces()
    emit('ended', last.value)
  }
}
function keepFollowing() {
  clearTimeout(timer)
  const wait = underWay.value ? POLL_MS : last.value?.files?.waiting ? FILES_POLL_MS : 0
  timer = gone || !wait ? null : setTimeout(follow, wait)
}
onMounted(follow)
watch(() => [props.kind, props.of], () => {
  about++
  clearTimeout(timer)
  plan.value = refused.value = last.value = maxBytes.value = null
  offered.value = false
  follow()
})

// send sends the file, checked only or approved, and shows how it went.
async function send(file, options) {
  busy.value = true
  const mine = about
  try {
    await reading
    if (mine !== about) return null
    const sent = await upload(file, options)
    return mine === about ? sent : null
  } catch (e) {
    if (mine !== about) return null
    plan.value = null
    if (e.reasons?.length) refused.value = { message: 'This file cannot be imported.', reasons: e.reasons }
    // What to do about the file itself stays to be read.
    else if ([413, 422].includes(e.status)) refused.value = { message: e.message, reasons: [] }
    else notifyError(e.retryAt ? `${e.message}. Try again after ${at(e.retryAt, { weekday: 'short' })}.` : e.message)
    return null
  } finally {
    busy.value = false
  }
}

// tooLarge asks for the limit again before it says so: whoever runs the server
// may have raised it since the page was opened.
async function tooLarge(file) {
  const over = () => maxBytes.value !== null && file.size > maxBytes.value
  if (!over()) return false
  const mine = about
  busy.value = true
  try {
    const { maxBytes: most } = await readLast()
    if (mine === about) maxBytes.value = most
  } catch {
    // The one it said before stands.
  } finally {
    busy.value = false
  }
  return over()
}

async function picked(event) {
  const file = event.target.files[0]
  // The same file picked again must fire change again.
  event.target.value = ''
  if (!file) return
  refused.value = null
  const mine = about
  const over = await tooLarge(file)
  if (mine !== about) return
  if (over) {
    refused.value = { message: IMPORT_TOO_LARGE, reasons: [] }
    return
  }
  const checked = await send(file)
  if (checked) plan.value = { file, counts: checked.counts, notes: checked.notes, addOnNotes: checked.addOnNotes, approval: checked.approval }
}

// The server takes one upload of an account at a time: each text waits for the
// one before, and the next file, or the approval, for the one under way.
let reading = Promise.resolve()
function textAt(at) {
  const asked = plan.value
  const text = reading.then(() => {
    if (plan.value !== asked || busy.value) throw new Error('It was not read')
    const { file, approval } = asked
    return own.value ? importDataFileText(props.kind, props.of, file, { at, approval }) : importAccountText(file, { at, approval })
  })
  reading = text.catch(() => {})
  return text
}

// Whether the files of the last import are being stopped.
const stopping = ref(false)
async function stop() {
  stopping.value = true
  const mine = about
  try {
    const newest = await stopAccountImportFiles()
    if (mine !== about) return
    done++
    last.value = newest.last
    keepFollowing()
  } catch (e) {
    if (mine === about) notifyError(e.message)
  } finally {
    stopping.value = false
  }
}

async function confirm() {
  const queued = await send(plan.value.file, { confirm: true, approval: plan.value.approval })
  if (!queued) return
  plan.value = null
  done++
  last.value = queued
  keepFollowing()
}
</script>
