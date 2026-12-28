<!--
  Copyright 2026 Contextual, Inc. https://agentrq.com
  This notice may not be modified or removed.
  SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial
-->

<!-- What people who left the account had set up. Their schedules, their
     agents' tasks not begun, their event triggers and workflow steps wait
     here: an admin of the account starts them again, and they are that
     admin's from then on. What others use too goes on, and is listed to be
     changed: hook addresses, Slack channels, and what an agent made for
     nobody known. -->
<template>
  <div class="flex flex-col h-full w-full overflow-y-auto custom-scrollbar">
    <div class="w-full px-4 py-2 mb-6 shrink-0 flex flex-row items-start justify-between gap-4">
      <div class="flex flex-col min-w-0 flex-1">
        <h1 class="text-lg md:text-2xl font-black text-gray-800 dark:text-zinc-200 truncate leading-tight">Paused work</h1>
        <p class="text-xs text-gray-500 dark:text-zinc-400 mt-0.5">
          What people who left had set up. What you start again is yours from then on.
        </p>
      </div>
      <button v-if="waitingCount > 1" type="button" :class="PRIMARY_BUTTON" :disabled="starting" data-test="start-all" @click="startAll">
        Start all {{ waitingCount }}
      </button>
    </div>

    <LoadingState v-if="loading" :label="waiting ? SERVER_AWAY : 'Loading paused work…'" />
    <p v-else-if="error" role="alert" data-test="paused-error" class="px-4 text-sm text-red-600 dark:text-red-400">{{ error }}</p>
    <div v-else class="px-4 space-y-6">
      <p v-if="waitingCount === 0" data-test="paused-empty"
         class="py-4 px-4 border border-dashed border-gray-200 dark:border-zinc-800 rounded-xl text-[11px] text-gray-500 dark:text-zinc-500 font-medium">
        Nothing is paused.
      </p>

      <section v-for="s in sections" :key="s.key" :data-test="`section-${s.key}`" :aria-label="s.title">
        <h2 class="text-sm font-bold text-gray-900 dark:text-zinc-50">{{ s.title }}</h2>
        <p v-if="s.help" class="text-xs text-gray-500 dark:text-zinc-400 mt-0.5">{{ s.help }}</p>
        <ul class="mt-2 space-y-2">
          <li v-for="row in s.rows" :key="row.key" :data-test="`row-${s.key}`"
              class="p-4 flex flex-col sm:flex-row sm:items-center gap-3 bg-white dark:bg-zinc-900 border border-gray-200 dark:border-zinc-800 rounded-xl">
            <div class="min-w-0 flex-1">
              <router-link v-if="row.to" :to="row.to" class="block truncate text-[13px] font-medium text-gray-800 dark:text-zinc-200 hover:underline">{{ row.title }}</router-link>
              <p v-else class="truncate text-[13px] font-medium text-gray-800 dark:text-zinc-200">{{ row.title }}</p>
              <p v-if="row.detail" class="mt-1 text-[11px] text-gray-500 dark:text-zinc-400 break-words">{{ row.detail }}</p>
              <p v-if="row.pausedAt" class="mt-0.5 text-[11px] text-gray-500 dark:text-zinc-400 break-words">
                {{ row.people }} · paused <time :datetime="row.pausedAt" :title="fullTime(row.pausedAt)">{{ timeAgo(row.pausedAt) }}</time>
              </p>
            </div>
            <div v-if="row.act" v-settled="row.key" class="shrink-0">
              <button type="button" :class="SECONDARY_BUTTON" :disabled="starting" :data-test="row.test" :aria-label="`${row.label}: ${row.title}`" @click="row.act">
                {{ row.label }}
              </button>
            </div>
            <p v-else-if="row.ownerOnly" data-test="owner-only" class="shrink-0 sm:max-w-56 text-[11px] text-gray-500 dark:text-zinc-400">{{ row.ownerOnly }}</p>
          </li>
          <li v-if="s.more" data-test="paused-more" class="text-[11px] text-gray-500 dark:text-zinc-400">{{ s.more }}</li>
        </ul>
      </section>

      <!-- The add-ons' parts, such as the teams a person who left is still in. -->
      <component :is="part" v-for="(part, i) in addOnParts" :key="i" />
    </div>
    <p v-if="!loading && !error" data-test="paused-notes" class="px-4 pt-3 pb-20 text-[11px] text-gray-500 dark:text-zinc-400">
      A task that was to run once, at a time now past, runs at once when you start it.
      What waits in an archived workspace is listed here once you unarchive that.
    </p>

    <DeleteModal :show="!!renewing" title="Give the address a new secret?" confirm-label="New secret"
      :message="`The address of ${renewing?.name} stops working at once. Until the service has the new one, its requests are not saved.`"
      @close="renewing = null" @confirm="renew" />
    <DeleteModal :show="!!disconnecting" title="Disconnect Slack?" confirm-label="Disconnect"
      :message="`#${disconnecting?.name} stops reaching ${workspaceName(disconnecting)}. You can connect it again in the workspace's settings.`"
      @close="disconnecting = null" @confirm="disconnect" />
  </div>
</template>

<script setup>
import { computed, onMounted, ref } from 'vue'
import { useRouter } from 'vue-router'
import { pausedWorkParts, useAddOns } from '../addons'
import {
  fetchPausedTasks, fetchPausedWork, removeWorkspaceSlackChannel, rotateHookToken, startPausedTasks, startPausedWork,
} from '../api'
import DeleteModal from '../components/DeleteModal.vue'
import LoadingState from '../components/LoadingState.vue'
import { useCron } from '../composables/useCron'
import { timeAgo } from '../composables/usePano'
import { SERVER_AWAY, useServerWait } from '../composables/useServerWait'
import { vSettled } from '../composables/useSettledAnswer'
import { useToasts } from '../composables/useToasts'
import { onWebMCPChange } from '../composables/useWebMCPChanges'
import { useWorkspaceStore } from '../stores/workspaceStore'
import { PRIMARY_BUTTON, SECONDARY_BUTTON } from '../utils/formStyles'
import { rememberTokenUrl } from '../utils/hooks'
import { pageAccountRead } from '../utils/pageAccount'
import { fullTime } from '../utils/runRows'

const { formatCron } = useCron()
const { notifySuccess, notifyError } = useToasts()
const { read, waiting } = useServerWait()
const workspaceStore = useWorkspaceStore()
const router = useRouter()
const addOns = useAddOns()
const addOnParts = computed(() => pausedWorkParts(addOns.value))

const loading = ref(true)
const starting = ref(false)
const error = ref('')
const tasks = ref([])
const total = ref(0)
const work = ref({ paused: [], total: 0, agentMade: [], hooks: [], slackChannels: [] })
const renewing = ref(null)
const disconnecting = ref(null)

async function load() {
  try {
    const [got, more] = await read(() => Promise.all([fetchPausedTasks(), fetchPausedWork()]))
    tasks.value = got.tasks
    total.value = got.total
    work.value = more
    error.value = ''
  } catch (e) {
    error.value = e.message
  }
  loading.value = false
}

const workspaceName = (t) => workspaceStore.getWorkspace(t?.workspaceId)?.name || 'a workspace'
const schedule = (t) => `Schedule, ${formatCron(t.cronSchedule)}, in ${workspaceName(t)}`

// Somebody whose account is gone has an id alone, and an older task nobody.
const named = (person) => person.name || person.email || 'somebody whose account was deleted'
function people(t) {
  if (!t.madeBy.id) return `Last changed by ${named(t.changedBy)}`
  const made = `Made by ${named(t.madeBy)}`
  return !t.changedBy.id || t.changedBy.id === t.madeBy.id ? made : `${made}, last changed by ${named(t.changedBy)}`
}

// A trigger or a step: what sets it off, and where it makes its task.
function starts(a) {
  const on = a.eventName || 'a deleted event'
  const from = a.kind === 'step' ? `Step of ${a.workflowName || 'a deleted workflow'} on ${on}` : `Trigger on ${on}`
  return a.workspaceId ? `${from}, in ${workspaceName(a)}` : from
}

const PAGES = {
  trigger: (a) => `/events/${a.eventId}`,
  step: (a) => `/workflows/${a.workflowId}`,
  schedule: (a) => `/workspaces/${a.workspaceId}/tasks/${a.id}`,
}

// The person whose account this is changes an address or a connection: an
// admin of it sees it is there.
const own = computed(() => pageAccountRead() === '')
const byOwner = (ownerOnly, button) => (own.value ? button : { ownerOnly })

const sections = computed(() => {
  const { paused, agentMade, hooks, slackChannels } = work.value
  const startButton = (act) => ({ act, label: 'Start again', test: 'start-again' })
  return [
    {
      key: 'tasks',
      title: 'Schedules and tasks',
      more: total.value > tasks.value.length ? `The ${tasks.value.length} longest paused of ${total.value}.` : '',
      rows: tasks.value.map((t) => ({
        key: t.id, title: t.title, to: PAGES.schedule(t), pausedAt: t.pausedAt, people: people(t),
        detail: t.cronSchedule ? schedule(t) : `Task not begun in ${workspaceName(t)}`,
        ...startButton(() => startTask(t)),
      })),
    },
    {
      key: 'triggers',
      title: 'Event triggers and workflow steps',
      help: 'Their events make nothing of these until you start them.',
      more: work.value.total > paused.length ? `${paused.length} of ${work.value.total} are listed.` : '',
      rows: paused.map((a) => ({
        key: a.id, title: a.title, to: PAGES[a.kind](a), pausedAt: a.pausedAt, people: people(a), detail: starts(a),
        ...startButton(() => startAutomation(a)),
      })),
    },
    {
      key: 'agent',
      title: 'Made by an agent',
      help: 'These run. No person is known for them: change or delete what should not go on.',
      rows: agentMade.map((a) => ({
        key: a.id, title: a.title, to: PAGES[a.kind](a), detail: `${a.kind === 'schedule' ? schedule(a) : starts(a)} · made by an agent`,
      })),
    },
    {
      key: 'hooks',
      title: 'Hook addresses',
      help: 'Whoever has an address can still call it.',
      rows: hooks.map((h) => ({
        key: h.id, title: h.name, to: `/events/hooks/${h.id}`, detail: h.enabled ? '' : 'Turned off',
        ...byOwner("The account's owner can give it a new secret.", { act: () => (renewing.value = h), label: 'New secret', test: 'new-secret' }),
      })),
    },
    {
      key: 'slack',
      title: 'Slack channels',
      help: 'Whoever is in a connected channel can still act in its workspace.',
      rows: slackChannels.map((c) => ({
        key: c.workspaceId, title: `#${c.name}`, detail: `Connected to ${workspaceName(c)}`,
        ...byOwner("The account's owner can disconnect it.", { act: () => (disconnecting.value = c), label: 'Disconnect', test: 'disconnect' }),
      })),
    },
  ].filter((s) => s.rows.length)
})

const waitingCount = computed(() => total.value + work.value.total)

// Runs one change, says how it went, and reads the page again.
async function change(run) {
  starting.value = true
  try {
    notifySuccess(await run())
  } catch (e) {
    notifyError(e.message)
  }
  starting.value = false
  await load()
}

const started = (count, one) => (count === 0 ? 'Somebody started it already' : one)
const startTask = (t) => change(async () => {
  const got = await startPausedTasks({ taskIds: [t.id] })
  return started(got.started.length, `Started again: ${t.title}`)
})
const startAutomation = (a) => change(async () => {
  const got = await startPausedWork(a.kind === 'step' ? { stepIds: [a.id] } : { triggerIds: [a.id] })
  return started(got.started.length, `Started again: ${a.title}`)
})
const startAll = () => change(async () => {
  let count = 0
  if (total.value) count += (await startPausedTasks({ all: true })).started.length
  if (work.value.paused.length) count += (await startPausedWork({ all: true })).started.length
  return started(count, `Started ${count} again`)
})

// The new address is shown once, on the hook's own page.
async function renew() {
  const { id } = renewing.value
  renewing.value = null
  starting.value = true
  try {
    rememberTokenUrl(id, (await rotateHookToken(id)).urlWithToken)
    notifySuccess('New secret made. The old address no longer works.')
    router.push(`/events/hooks/${id}`)
  } catch (e) {
    notifyError(e.message)
  }
  starting.value = false
}

function disconnect() {
  const channel = disconnecting.value
  disconnecting.value = null
  return change(async () => {
    await removeWorkspaceSlackChannel(channel.workspaceId)
    return `Disconnected #${channel.name}`
  })
}

onMounted(load)
onWebMCPChange(load)
</script>
