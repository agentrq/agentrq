<!--
  Copyright 2026 Contextual, Inc. https://agentrq.com
  This notice may not be modified or removed.
  SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial
-->

<script setup>
/**
 * The machines enrolled against this account.
 *
 * Thin on purpose: every rule — what a live update may overwrite, how a
 * session count moves, what an absent reading means — is in
 * `useMachines` and `useMachineFormat`, where it is tested.
 */
import { ref, computed, onMounted, onUnmounted } from 'vue'
import { PRIMARY_BUTTON, SECONDARY_BUTTON } from '../utils/formStyles'
import { useRouter } from 'vue-router'
import { useMachines } from '../composables/useMachines'
import {
  daemonOutdated,
  DAEMON_OUTDATED_HINT,
  needsServe,
  offlineLabel,
} from '../composables/useMachineFormat'
import { useEventBus } from '../useEventBus'
import { ONLY_HOLDER_ADDS_MACHINES } from '../utils/pageAccount'
import { useStreamReconnect } from '../composables/useStreamReconnect'
import { onWebMCPChange } from '../composables/useWebMCPChanges'
import {
  detectPlatform,
  platformLabel,
  installGuide,
  PLATFORMS,
  DAEMON_DOCS_URL,
  SERVE_COMMAND,
} from '../composables/useDaemonInstall'
import CopyField from '../components/CopyField.vue'
import SegmentedControl from '../components/SegmentedControl.vue'
import PageActionButton from '../components/PageActionButton.vue'
import MachineUsageTiles from '../components/MachineUsageTiles.vue'

const router = useRouter()
const {
  machines,
  loading,
  error,
  enrolmentCode,
  enrolCommand,
  mayAdd,
  load,
  requestCode,
  dismissCode,
  handleEvent,
} = useMachines({ onEnrolled: (id) => router.push(`/machines/${id}#info`) })

const { connect, disconnect, onEvent, isConnected } = useEventBus(undefined, { buffer: false })
useStreamReconnect(isConnected, () => load({ quiet: true }))

// The browser's OS picks which tab opens and nothing else. You are usually
// setting up a machine other than the one you are looking at — a build box, a
// server, a spare laptop — so every platform stays one click away.
const platform = ref(detectPlatform(navigator.userAgent))
const platformOptions = PLATFORMS.map((p) => ({ value: p, label: platformLabel(p), test: `platform-${p}` }))
const guide = computed(() => installGuide(platform.value, enrolCommand.value))

onMounted(async () => {
  await load()
  // Nobody with zero machines wants a card that just says so — the add-a-machine
  // screen is what they came here to see, so skip straight to it.
  if (machines.value.length === 0) await requestCode()
  // onEvent rather than a watcher on the buffer: a machine going offline is a
  // transition, and two events landing in one flush would collapse into one.
  onEvent(handleEvent)
  connect()
})
onUnmounted(disconnect)
// A rename or removal by a browser agent is not among the live events.
onWebMCPChange(() => load({ quiet: true }))
</script>

<template>
  <div class="flex flex-col h-full w-full overflow-y-auto custom-scrollbar">
    <div class="w-full px-4 py-2 mb-6 shrink-0 flex flex-row items-start justify-between gap-4">
      <div class="flex flex-col min-w-0 flex-1">
        <h1 class="text-lg md:text-2xl font-black text-gray-800 dark:text-zinc-200 truncate leading-tight">
          Machines
        </h1>
        <p class="text-xs text-gray-500 dark:text-zinc-400 mt-0.5">
          Computers running agentrqd that can host agents for your workspaces.
        </p>
      </div>
      <PageActionButton v-if="mayAdd" @click="requestCode">
        Add machine
      </PageActionButton>
    </div>

    <div class="px-4 space-y-6 pb-10">
      <!-- Install, then enrol. The enrol command alone was the whole panel
           once, which is a command you can only run if the thing it names is
           already there — so it answered the second question and not the
           first. The code is shown once; it is stored only as a hash. -->
      <div
        v-if="enrolmentCode"
        class="bg-white dark:bg-zinc-900 border border-gray-200 dark:border-zinc-800 rounded-xl p-5 space-y-4"
      >
        <div class="flex items-start justify-between gap-4">
          <div class="min-w-0">
            <h2 class="text-sm font-bold text-gray-800 dark:text-zinc-200">Add a machine</h2>
            <p class="text-xs text-gray-500 dark:text-zinc-400 mt-1">
              Run these on the machine itself. The code is single-use, expires shortly, and is not
              shown again.
            </p>
          </div>
          <button
            @click="dismissCode"
            :class="['shrink-0', SECONDARY_BUTTON]"
          >
            Done
          </button>
        </div>

        <!-- Before the commands, because enrolling is a grant rather than a
             setup step, and this is the last moment it is easy to stop. -->
        <p class="text-[11px] text-amber-700 dark:text-amber-400 border border-amber-200 dark:border-amber-500/30 bg-amber-50 dark:bg-amber-500/10 rounded-lg px-3 py-2">
          Everyone who works in this AgentRQ account can use this machine: they can start agents,
          open terminals and run commands on it, as the user who starts the daemon.
          <a :href="DAEMON_DOCS_URL" target="_blank" rel="noopener noreferrer" class="underline"
            >What this means</a
          >.
        </p>

        <SegmentedControl
          v-model="platform"
          :options="platformOptions"
          aria-label="Platform"
        />

        <ol class="space-y-3">
          <li v-for="(step, i) in guide.steps" :key="step.title" class="flex gap-3">
            <span
              class="shrink-0 h-5 w-5 rounded-full bg-gray-100 dark:bg-zinc-800 text-gray-600 dark:text-zinc-300 text-[11px] font-black grid place-items-center tabular-nums"
              >{{ i + 1 }}</span
            >
            <div class="min-w-0 flex-1">
              <p class="text-xs leading-5 font-bold text-gray-800 dark:text-zinc-200">{{ step.title }}</p>
              <p v-if="step.hint" class="text-xs text-gray-600 dark:text-zinc-400">{{ step.hint }}</p>
              <CopyField
                v-if="step.lines.length"
                class="mt-1"
                :value="step.lines.join('\n')"
                :label="step.title"
                wrap
                copy-label="Copy command"
              />
            </div>
          </li>
        </ol>
      </div>

      <p v-if="error" class="text-xs text-red-500">{{ error }}</p>

      <div v-if="loading" class="text-xs text-gray-400 dark:text-zinc-500">Loading machines…</div>

      <div
        v-else-if="machines.length === 0 && !enrolmentCode"
        class="border border-gray-100 dark:border-zinc-800 rounded-xl p-8 text-center"
      >
        <template v-if="mayAdd">
          <p class="text-sm font-bold text-gray-800 dark:text-zinc-200">No machines yet</p>
          <p class="text-xs text-gray-500 dark:text-zinc-400 mt-1">
            A machine is a computer running <span class="font-mono">agentrqd</span>. Enrol one and you
            can run agents on it, and watch their terminals from here.
          </p>
          <!-- The empty state is the other moment somebody needs to know where
               the daemon comes from: they have arrived at this page and there is
               nothing on it to explain what one even is. -->
          <button
            @click="requestCode"
            :class="['mt-4', PRIMARY_BUTTON]"
          >
            Add your first machine
          </button>
          <p class="text-[11px] text-gray-400 dark:text-zinc-500 mt-3">
            <a :href="DAEMON_DOCS_URL" target="_blank" rel="noopener noreferrer" class="underline"
              >What enrolling a machine means</a
            >
          </p>
        </template>
        <template v-else>
          <p class="text-sm font-bold text-gray-800 dark:text-zinc-200">Nothing here yet</p>
          <p class="text-xs text-gray-500 dark:text-zinc-400 mt-1">{{ ONLY_HOLDER_ADDS_MACHINES }}</p>
        </template>
      </div>

      <!-- Laid out as a column: a button centres what it holds, and in a row
           stretched to a taller neighbour that floated a card's text to its
           middle. -->
      <div v-else-if="machines.length" class="grid gap-3 md:grid-cols-2">
        <button
          v-for="m in machines"
          :key="m.id"
          @click="router.push(`/machines/${m.id}`)"
          class="flex flex-col text-left border border-gray-100 dark:border-zinc-800 hover:border-gray-200 dark:hover:border-zinc-700 rounded-xl p-4 bg-white dark:bg-zinc-900 transition-colors"
        >
          <div class="flex items-center justify-between gap-3">
            <div class="min-w-0">
              <div class="flex items-center gap-2">
                <span
                  class="h-2 w-2 rounded-full shrink-0"
                  :class="m.online ? 'bg-emerald-500' : 'bg-gray-300 dark:bg-zinc-600'"
                  :title="m.online ? 'Online' : 'Offline'"
                />
                <span class="text-sm font-bold text-gray-900 dark:text-zinc-100 truncate">{{ m.name || m.hostname }}</span>
                <!-- Online, but nothing is sent to it until it is confirmed on its page. -->
                <span
                  v-if="m.needsConfirmation"
                  data-test="machine-held"
                  class="text-[10px] font-black uppercase tracking-widest text-red-600 dark:text-red-400 shrink-0"
                  >Confirm</span
                >
                <span
                  v-if="!m.enabled"
                  class="text-[10px] font-black uppercase tracking-widest text-amber-600 dark:text-amber-400"
                  >Disabled</span
                >
              </div>
              <p class="text-[11px] text-gray-500 dark:text-zinc-400 mt-1 truncate">
                {{ m.os }}/{{ m.arch }} ·
                <span :class="{ 'text-red-600 dark:text-red-400 font-bold': daemonOutdated(m.version) }"
                  >agentrqd {{ m.version || '—' }}</span
                >
              </p>
              <!-- Written out rather than a tooltip, so a phone can read it. -->
              <p v-if="daemonOutdated(m.version)" class="text-[11px] text-red-600 dark:text-red-400 mt-0.5">
                {{ DAEMON_OUTDATED_HINT }}
              </p>
            </div>
            <div class="text-right shrink-0">
              <p class="text-lg font-black text-gray-900 dark:text-zinc-100 tabular-nums">{{ m.sessions ?? 0 }}</p>
              <p class="text-[10px] font-black uppercase tracking-widest text-gray-400 dark:text-zinc-500">
                {{ (m.sessions ?? 0) === 1 ? 'agent' : 'agents' }}
              </p>
            </div>
          </div>

          <!-- Offline, the last readings stopped being true: the slot says
               what brings it back instead, and its page has the copy button. -->
          <p
            v-if="needsServe(m)"
            data-test="machine-offline"
            class="mt-3 pt-3 border-t border-gray-100 dark:border-zinc-800 text-[11px] text-gray-500 dark:text-zinc-400"
          >
            {{ offlineLabel(m) }}. Run <span class="font-mono text-gray-700 dark:text-zinc-300">{{ SERVE_COMMAND }}</span> on it to bring it back.
          </p>
          <!-- The same tiles as Machine Info, so the two read alike. -->
          <div v-else-if="m.metrics" class="mt-3 pt-3 border-t border-gray-100 dark:border-zinc-800 grid grid-cols-2 gap-2">
            <MachineUsageTiles :metrics="m.metrics" />
          </div>
          <!-- A machine that has never reported says so, rather than showing zeros. -->
          <p v-else class="mt-3 pt-3 border-t border-gray-100 dark:border-zinc-800 text-[11px] text-gray-400 dark:text-zinc-500">
            No readings yet
          </p>
        </button>
      </div>
    </div>
  </div>
</template>
