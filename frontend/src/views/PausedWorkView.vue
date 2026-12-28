<!--
  Copyright 2026 Contextual, Inc. https://agentrq.com
  This notice may not be modified or removed.
  SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial
-->

<!-- What people who left the account had waiting: their schedules, and their
     agents' tasks not begun. An admin of the account starts them again here,
     and they are that admin's from then on. -->
<template>
  <div class="flex flex-col h-full w-full overflow-y-auto custom-scrollbar">
    <div class="w-full px-4 py-2 mb-6 shrink-0 flex flex-row items-start justify-between gap-4">
      <div class="flex flex-col min-w-0 flex-1">
        <h1 class="text-lg md:text-2xl font-black text-gray-800 dark:text-zinc-200 truncate leading-tight">Paused work</h1>
        <p class="text-xs text-gray-500 dark:text-zinc-400 mt-0.5">
          Schedules and waiting tasks of people who left. What you start again is yours from then on.
        </p>
      </div>
      <button v-if="tasks.length > 1" type="button" :class="PRIMARY_BUTTON" :disabled="starting" data-test="start-all" @click="startAll">
        Start all {{ total }}
      </button>
    </div>

    <LoadingState v-if="loading" :label="waiting ? SERVER_AWAY : 'Loading paused work…'" />
    <p v-else-if="error" role="alert" data-test="paused-error" class="px-4 text-sm text-red-600 dark:text-red-400">{{ error }}</p>
    <p v-else-if="tasks.length === 0" data-test="paused-empty"
       class="mx-4 py-4 px-4 border border-dashed border-gray-200 dark:border-zinc-800 rounded-xl text-[11px] text-gray-500 dark:text-zinc-500 font-medium">
      Nothing is paused.
    </p>
    <ul v-else class="px-4 space-y-2">
      <li v-for="t in tasks" :key="t.id" data-test="paused-task"
          class="p-4 flex flex-col sm:flex-row sm:items-center gap-3 bg-white dark:bg-zinc-900 border border-gray-200 dark:border-zinc-800 rounded-xl">
        <div class="min-w-0 flex-1">
          <router-link :to="`/workspaces/${t.workspaceId}/tasks/${t.id}`"
                       class="block truncate text-[13px] font-medium text-gray-800 dark:text-zinc-200 hover:underline">{{ t.title }}</router-link>
          <p class="mt-1 text-[11px] text-gray-500 dark:text-zinc-400">{{ kind(t) }} in {{ workspaceName(t) }}</p>
          <p class="mt-0.5 text-[11px] text-gray-500 dark:text-zinc-400 break-words">
            {{ people(t) }} · paused <time :datetime="t.pausedAt" :title="fullTime(t.pausedAt)">{{ timeAgo(t.pausedAt) }}</time>
          </p>
        </div>
        <div v-settled="t.id" class="shrink-0">
          <button type="button" :class="SECONDARY_BUTTON" :disabled="starting" data-test="start-again" :aria-label="`Start again: ${t.title}`" @click="startOne(t)">
            Start again
          </button>
        </div>
      </li>
      <li v-if="total > tasks.length" data-test="paused-more" class="text-[11px] text-gray-500 dark:text-zinc-400">
        The {{ tasks.length }} longest paused of {{ total }}.
      </li>
    </ul>
    <p v-if="!loading && !error" data-test="paused-notes" class="px-4 pt-3 pb-20 text-[11px] text-gray-500 dark:text-zinc-400">
      A task that was to run once, at a time now past, runs at once when you start it.
      What waits in an archived workspace is listed here once you unarchive that.
    </p>
  </div>
</template>

<script setup>
import { onMounted, ref } from 'vue'
import { fetchPausedTasks, startPausedTasks } from '../api'
import LoadingState from '../components/LoadingState.vue'
import { useCron } from '../composables/useCron'
import { timeAgo } from '../composables/usePano'
import { SERVER_AWAY, useServerWait } from '../composables/useServerWait'
import { vSettled } from '../composables/useSettledAnswer'
import { useToasts } from '../composables/useToasts'
import { onWebMCPChange } from '../composables/useWebMCPChanges'
import { useWorkspaceStore } from '../stores/workspaceStore'
import { PRIMARY_BUTTON, SECONDARY_BUTTON } from '../utils/formStyles'
import { fullTime } from '../utils/runRows'

const { formatCron } = useCron()
const { notifySuccess, notifyError } = useToasts()
const { read, waiting } = useServerWait()
const workspaceStore = useWorkspaceStore()

const loading = ref(true)
const starting = ref(false)
const error = ref('')
const tasks = ref([])
const total = ref(0)

async function load() {
  try {
    const got = await read(fetchPausedTasks)
    tasks.value = got.tasks
    total.value = got.total
    error.value = ''
  } catch (e) {
    error.value = e.message
  }
  loading.value = false
}

const workspaceName = (t) => workspaceStore.getWorkspace(t.workspaceId)?.name || 'a workspace'
const kind = (t) => (t.cronSchedule ? `Schedule, ${formatCron(t.cronSchedule)},` : 'Task not begun')

// Somebody whose account is gone has an id alone, and an older task nobody.
const named = (person) => person.name || person.email || 'somebody whose account was deleted'
function people(t) {
  if (!t.madeBy.id) return `Last changed by ${named(t.changedBy)}`
  const made = `Made by ${named(t.madeBy)}`
  return !t.changedBy.id || t.changedBy.id === t.madeBy.id ? made : `${made}, last changed by ${named(t.changedBy)}`
}

async function start(what, done) {
  starting.value = true
  try {
    const { started } = await startPausedTasks(what)
    notifySuccess(started.length === 0 ? 'Somebody started it already' : done(started.length))
    tasks.value = tasks.value.filter((t) => !started.includes(t.id))
    total.value -= started.length
  } catch (e) {
    notifyError(e.message)
  }
  starting.value = false
  await load()
}
const startOne = (t) => start({ taskIds: [t.id] }, () => `Started again: ${t.title}`)
const startAll = () => start({ all: true }, (n) => `Started ${n} again`)

onMounted(load)
onWebMCPChange(load)
</script>
