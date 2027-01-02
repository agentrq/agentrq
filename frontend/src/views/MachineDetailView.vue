<!--
  Copyright 2027 Contextual, Inc. https://agentrq.com
  This notice may not be modified or removed.
  SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial
-->

<script setup>
/**
 * One machine: what it has left, what is running on it, and what can be done
 * to it.
 *
 * The destructive parts read their wording from `useMachineDetail` rather than
 * inventing it here. A confirm dialog that does not name what it destroys is
 * not consent, and that sentence is worth testing.
 */
import { ref, computed, watch, onMounted, onUnmounted } from 'vue'
import { BUTTON, DISABLED_BUTTON, PRIMARY_BUTTON, PRIMARY_COLORS, QUIET_DANGER_BUTTON, SECONDARY_BUTTON, SECONDARY_COLORS } from '../utils/formStyles'
import { useRoute, useRouter } from 'vue-router'
import ToggleSwitch from '../components/ToggleSwitch.vue'
import {
  useMachineDetail,
  updateConsequence,
  deleteConsequence,
  REMOTE_CONTROL_MIN_VERSION,
} from '../composables/useMachineDetail'
import {
  formatBytes,
  formatUptime,
  formatLoadAvg,
  formatAge,
  diskUsedPercent,
  nearlyFull,
  isSessionLive,
  sessionTone,
  sessionLabel,
  sessionSummary,
  daemonOutdated,
  DAEMON_OUTDATED_HINT,
  needsServe,
  offlineLabel,
} from '../composables/useMachineFormat'
import { SERVE_COMMAND } from '../composables/useDaemonInstall'
import CopyField from '../components/CopyField.vue'
import { useEventBus } from '../useEventBus'
import { useStreamReconnect } from '../composables/useStreamReconnect'
import { useToasts } from '../composables/useToasts'
import { onWebMCPChange } from '../composables/useWebMCPChanges'
import DeleteModal from '../components/DeleteModal.vue'
import SessionActionIcon from '../components/SessionActionIcon.vue'
import AgentPickerPanel from '../components/AgentPickerPanel.vue'
import AgentModeRow from '../components/AgentModeRow.vue'
import UnverifiedAgentConsent from '../components/UnverifiedAgentConsent.vue'
import AgentSignInDialog from '../components/AgentSignInDialog.vue'
import LaunchTargetInput from '../components/LaunchTargetInput.vue'
import { WORKSPACE_ICON } from '../utils/icons'
import MachineUsageTiles from '../components/MachineUsageTiles.vue'
import MachineCustomAgents from '../components/MachineCustomAgents.vue'
import MachineAcpGateway from '../components/MachineAcpGateway.vue'
import SettingsTabs from '../components/SettingsTabs.vue'
import { useAgentLaunch } from '../composables/useAgentLaunch'
import { useLaunchPicker } from '../composables/useAgentPicker'
import { terminalPath } from '../composables/useTerminalView'
import { useSessionRestart, canRestart, restartLabel, sessionConfirm } from '../composables/useSessionRestart'

const route = useRoute()
const router = useRouter()
const { notifySuccess, notifyError } = useToasts()

const machineId = String(route.params.id ?? '')
const detail = useMachineDetail({ machineId })
const { machine, sessions, liveSessions, canControl, updating, loading, error, busy } = detail
const restarter = useSessionRestart()
const { session: restarting } = restarter

const { connect, disconnect, onEvent, isConnected } = useEventBus(undefined, { buffer: false })
useStreamReconnect(isConnected, () => detail.load({ quiet: true }))

const showDelete = ref(false)
const showRestart = ref(false)

// Destructured because refs keep their reactivity through it, and the
// alternative — reaching through `launcher.x.value` in every binding — is
// where a missing `.value` hides.
const launcher = useAgentLaunch({ machine, sessions })
const {
  choices: launchChoices,
  onlyChoice: onlyWorkspace,
  workspaceId: launchWorkspace,
  params: launchParams,
  blockers: launchBlockers,
  canLaunch,
  launching,
  error: launchError,
  acpAgents: launchAcpAgents,
  unverifiedAgent: launchUnverifiedAgent,
} = launcher
// The picker Start agent uses, over this launch's own kind and parameters.
const picker = useLaunchPicker(launcher, () => launchWorkspace.value)
const {
  selection: launchSelection,
  agents: launchRail,
  agent: launchPicked,
  models: launchModels,
  autocompacts: launchAutocompacts,
  loading: launchModelsLoading,
  modelsNote: launchModelsNote,
  state: launchAgentState,
  recall: recallLaunchAgent,
  modes: launchModes,
  mode: launchMode,
} = picker
// An agent that is not signed in would be refused: Start signs it in instead.
const launchSigningIn = ref(false)

// The picker's height in rows: its model list's, which the screen may cap.
const launchRows = computed(() => launchModels.value.length)
// The launch form's two labels, on a wide screen only: on a phone the rows
// speak for themselves, and the room is the lists'.
const FORM_LABEL = 'hidden md:block mb-1.5 text-[10px] font-black uppercase tracking-widest text-gray-400 dark:text-zinc-500'

const liveCount = computed(() => liveSessions.value.length)
const updateText = computed(() => updateConsequence(liveCount.value))
const handUpdateText = `Update agentrqd on this machine by hand to ${REMOTE_CONTROL_MIN_VERSION} or newer to restart or update it from here.`
const deleteText = computed(() => deleteConsequence(machine.value, liveCount.value))
const outdated = computed(() => daemonOutdated(machine.value?.version))

// The server refuses the agents of a machine that waits to be confirmed, so
// none is shown as fine.
const shownTone = (s) =>
  machine.value?.needsConfirmation && isSessionLive(s.status) ? 'muted' : sessionTone(s.status)

const TABS = [
  { id: 'sessions', label: 'Sessions', icon: 'M4 6h16M4 12h16M4 18h7' },
  { id: 'new-session', label: 'New Session', icon: 'M12 4v16m8-8H4' },
  {
    id: 'custom-agents',
    label: 'Custom Agents',
    icon: 'M17 14v6m-3-3h6M6 10h2a2 2 0 002-2V6a2 2 0 00-2-2H6a2 2 0 00-2 2v2a2 2 0 002 2zm10 0h2a2 2 0 002-2V6a2 2 0 00-2-2h-2a2 2 0 00-2 2v2a2 2 0 002 2zM6 20h2a2 2 0 002-2v-2a2 2 0 00-2-2H6a2 2 0 00-2 2v2a2 2 0 002 2z',
  },
  {
    id: 'info',
    label: 'Machine Info',
    icon: 'M13 16h-1v-4h-1m1-4h.01M21 12a9 9 0 11-18 0 9 9 0 0118 0z',
  },
  {
    id: 'settings',
    label: 'Settings',
    icon: 'M10.325 4.317c.426-1.756 2.924-1.756 3.35 0a1.724 1.724 0 002.573 1.066c1.543-.94 3.31.826 2.37 2.37a1.724 1.724 0 001.065 2.572c1.756.426 1.756 2.924 0 3.35a1.724 1.724 0 00-1.066 2.573c.94 1.543-.826 3.31-2.37 2.37a1.724 1.724 0 00-2.572 1.065c-.426 1.756-2.924 1.756-3.35 0a1.724 1.724 0 00-2.573-1.066c-1.543.94-3.31-.826-2.37-2.37a1.724 1.724 0 00-1.065-2.572c-1.756-.426-1.756-2.924 0-3.35a1.724 1.724 0 001.066-2.573c-.94-1.543.826-3.31 2.37-2.37.996.608 2.296.07 2.572-1.065z',
  },
]

// Tracks an explicit click only. Until somebody clicks a tab, it follows
// whether this machine has ever run a session — so a machine with none opens
// straight on the form that starts one, and a machine that already has some
// opens on the list of them. A tab named in the hash (`#info`) counts as a click,
// and a real click drops the hash, or a reload or Back would reopen that tab.
const tabInHash = (hash) => {
  const id = String(hash ?? '').slice(1)
  return TABS.some((t) => t.id === id) ? id : ''
}
const chosenTab = ref(tabInHash(route.hash))
watch(
  () => route.hash,
  (hash) => {
    const id = tabInHash(hash)
    if (id) chosenTab.value = id
  }
)
const activeTab = computed({
  // A session mid-restart keeps the list open, though its row has gone.
  get: () => chosenTab.value || (sessions.value.length === 0 && !restarting.value ? 'new-session' : 'sessions'),
  set: (id) => {
    chosenTab.value = id
    if (route.hash) router.replace({ query: route.query, hash: '' })
  },
})

// Restart / Update: an icon on a phone, its words beside it from sm up.
const ICON_TEXT_BUTTON = `${BUTTON} shrink-0 px-2.5 sm:px-5 ${SECONDARY_COLORS} ${DISABLED_BUTTON}`
const ICON_TEXT_PRIMARY = `${BUTTON} shrink-0 px-2.5 sm:px-4 ${PRIMARY_COLORS} ${DISABLED_BUTTON}`

const TONES = {
  good: 'text-emerald-600 dark:text-emerald-400',
  pending: 'text-amber-600 dark:text-amber-400',
  bad: 'text-red-600 dark:text-red-400',
  muted: 'text-gray-400 dark:text-zinc-500',
}

// The same tokens as a filled dot. Text colours, which is what TONES holds,
// are chosen to be readable as words and read as grey at eight pixels across.
// The update and restart button on a phone, where it is this icon alone: the
// row beside it already says which of the two it is.
const REFRESH_ICON =
  'M4 4v5h.582m15.356 2A8.001 8.001 0 004.582 9m0 0H9m11 11v-5h-.581m0 0a8.003 8.003 0 01-15.357-2m15.357 2H15'

// Machine Info's readings, one tile each, as the session cards are drawn.
const TILE = 'border border-gray-100 dark:border-zinc-800 rounded-lg p-3 bg-gray-50/60 dark:bg-zinc-800/30'
const TILE_LABEL = 'text-[10px] font-black uppercase tracking-widest text-gray-400 dark:text-zinc-500'
// The charts' palette: gray then black in light, neon in dark.
const METER_FILL = 'bg-gray-500 dark:bg-[#aec477]'
// Running out of disk is the one reading that stops work, so it alone is red.
const DISK_FULL = 'bg-red-800'

const DOTS = {
  good: 'bg-emerald-500',
  pending: 'bg-amber-500',
  bad: 'bg-red-500',
  muted: 'bg-gray-300 dark:bg-zinc-600',
}

onMounted(() => {
  detail.load()
  launcher.load()
  onEvent(detail.handleEvent)
  connect()
})
onUnmounted(disconnect)
// A rename by a browser agent is not among the live events.
onWebMCPChange(() => detail.load({ quiet: true }))

async function toggleEnabled() {
  const next = !machine.value?.enabled
  if (await detail.setEnabled(next)) {
    notifySuccess(next ? 'Machine enabled' : 'Machine disabled')
  } else {
    notifyError(error.value)
  }
}

// Empty is the server's limit; 0 is no cap, where the server sets none.
const limitInput = ref('')
watch(
  () => machine.value?.maxSessions,
  (n) => {
    limitInput.value = n ?? ''
  },
  { immediate: true },
)
const limitText = computed(() => {
  const n = machine.value?.sessionLimit
  return n ? `${n} agents at once` : 'No limit'
})
// The setting of an older agentrqd that holds a machine below the server's limit, by sessionLimitFrom.
const daemonSettings = {
  machineFlag: '--max-per-machine',
  machineEnv: 'AGENTRQD_MAX_PER_MACHINE',
  profileFlag: '--max-per-profile',
  profileEnv: 'AGENTRQD_MAX_PER_PROFILE',
  profileDefault: 'default',
}
// agentrqd has only the server's limit, so it shows only when an older one's own setting holds the machine lower.
// The setting is its own part, kept on one line: a flag broken at its hyphen reads as two.
const limitSources = computed(() => {
  const say = (n, unset) => (n == null ? unset : n === 0 ? 'no limit' : n)
  const m = machine.value
  const caps = `Server ${say(m?.sessionCeiling || 0)} · This machine ${say(m?.maxSessions, 'not set')}`
  const setting = daemonSettings[m?.sessionLimitFrom]
  if (setting) return { before: `${caps} · agentrqd's `, setting, after: ` ${m.sessionLimit}. The lowest applies.` }
  if (m?.sessionLimitFrom === 'olderDaemon') {
    return {
      before: `${caps}. This agentrqd is too old to take the server's limit and may hold it lower with its own `,
      setting: '--max-per-profile',
      after: ': update agentrqd.',
    }
  }
  return { before: `${caps}. The lowest applies.`, setting: '', after: '' }
})
// The server's limit is a ceiling: under one, a machine can only go lower.
const limitCeiling = computed(() => machine.value?.sessionCeiling || 0)
const limitHint = computed(() => {
  const own = machine.value?.maxSessions != null
  const n = limitCeiling.value
  if (n) {
    return own
      ? `Set for this machine, up to the server's ${n}. Empty uses the server's.`
      : "Not set for this machine. Set a number to cap it below the server's."
  }
  return own
    ? "Set for this machine. Empty uses the server's default; 0 is no limit."
    : "The server's default. Set a number for this machine; 0 is no limit."
})

async function saveLimit() {
  const raw = String(limitInput.value).trim()
  // The input's min and step keep a fraction or a negative from submitting.
  if (await detail.setMaxSessions(raw === '' ? null : Number(raw))) {
    notifySuccess('Agent limit saved')
  } else {
    notifyError(error.value)
  }
}

async function confirmMine() {
  // Read before the call, which reads the machine again.
  const old = machine.value?.needsUpdate
  if (await detail.confirm()) {
    // Not done yet: the machine has its new login only once it connects with it.
    notifySuccess(
      old ? 'Confirmed. Now update agentrqd there' : 'Confirmed. The new login comes with its next connection'
    )
  } else {
    notifyError(error.value)
  }
}

async function confirmDelete() {
  showDelete.value = false
  if (await detail.remove()) {
    notifySuccess('Machine deleted')
    router.push('/machines')
  } else {
    notifyError(error.value)
  }
}

async function confirmRestart() {
  showRestart.value = false
  // Read before the call: the daemon's next hello clears the offer.
  const doing = updating.value ? 'updating' : 'restarting'
  if (await detail.restart()) {
    notifySuccess(`The machine is ${doing}; its sessions will come back as new terminals`)
  } else {
    notifyError(error.value)
  }
}

async function startAgent() {
  const session = await launcher.launch()
  if (!session) {
    notifyError(launchError.value)
    return
  }
  // Asked, not running: the daemon reports its own state over the event
  // stream, and the session list is already listening for it.
  notifySuccess('Asked the machine to start the agent')
  // Added to the list straight away rather than waiting for the event: the
  // daemon's own report is what makes it accurate, and this is what makes it
  // visible. The two merge, because an unknown session is added and a known
  // one is updated in place.
  detail.handleEvent({
    type: 'session.updated',
    payload: { ...session, machineId: machine.value?.id },
  })
  // Cleared so the form does not sit there inviting the same launch again,
  // which the server would now refuse.
  launchWorkspace.value = ''

  // Then straight to the terminal, which is the ending the workspace's own
  // panel already gives this same launch.
  //
  // An agent's first minute is where it asks the questions that stop it dead
  // — trust this folder, allow this tool, paste a key — and a pseudo-terminal
  // is the only place those appear. Left on this page somebody watches a row
  // say "starting" while the agent sits waiting for an answer to a question
  // nobody can see it asking. The row above is still worth writing for the
  // case where there is nowhere to go.
  const to = terminalPath(session)
  if (to) router.push(to)
}

async function stopSession(id) {
  if (await detail.stop(id)) notifySuccess('Asked the machine to stop that session')
  else notifyError(error.value)
}


// Ends at the new terminal, as a launch from this page does.
async function restartSession(s) {
  const next = await restarter.restart(s)
  if (next) router.push(terminalPath(next))
  else if (restarter.error.value) notifyError(restarter.error.value)
}

// A session's Restart or Stop waits on a confirm (#1832). What it asks about
// outlives the dialog's closing, so its words stay put while it fades out.
const confirmOpen = ref(false)
const confirming = ref(null)
const confirmCopy = computed(() =>
  sessionConfirm(confirming.value?.action, sessionLabel(confirming.value?.session ?? {}))
)

function askSession(action, s) {
  confirming.value = { action, session: s }
  confirmOpen.value = true
}

function confirmSession() {
  confirmOpen.value = false
  const { action, session: s } = confirming.value
  if (action === 'restart') restartSession(s)
  else stopSession(s.id)
}
</script>

<template>
  <div class="flex flex-col h-full w-full overflow-y-auto custom-scrollbar">
    <div class="w-full px-4 py-2 mb-6 shrink-0 flex flex-row items-start justify-between gap-4">
      <div class="flex flex-col min-w-0 flex-1">
        <!-- On a wide window the way back stands beside the name, as a task's does. -->
        <div class="flex flex-col md:flex-row md:items-center md:gap-3 min-w-0">
          <button
            @click="router.push('/machines')"
            class="text-[11px] font-black uppercase tracking-widest text-gray-400 dark:text-zinc-500 hover:text-gray-600 dark:hover:text-zinc-300 text-left md:shrink-0"
          >
            ← Machines
          </button>
          <h1 class="text-lg md:text-2xl font-black text-gray-800 dark:text-zinc-200 truncate leading-tight">
            {{ machine?.name || machine?.hostname || 'Machine' }}
          </h1>
        </div>
        <p v-if="machine" class="text-xs text-gray-500 dark:text-zinc-400 mt-0.5">
          {{ machine.os }}/{{ machine.arch }} ·
          <span :class="{ 'text-red-600 dark:text-red-400 font-bold': outdated }"
            >agentrqd {{ machine.version || '—' }}</span
          >
          · {{ machine.online ? 'online' : 'offline' }}
        </p>
        <!-- With an update on offer, the banner below says it next to the
             button that does it; without one, it is said here. -->
        <p v-if="outdated && !machine.availableVersion" class="text-xs text-red-600 dark:text-red-400 mt-0.5">
          {{ DAEMON_OUTDATED_HINT }}
        </p>
      </div>
    </div>

    <div class="px-4 space-y-6 pb-10">
      <p v-if="error" class="text-xs text-red-500">{{ error }}</p>
      <div v-if="loading" class="text-xs text-gray-400 dark:text-zinc-500">Loading…</div>

      <template v-else-if="machine">
        <!-- Held since somebody left the account: whoever holds a copy of this
             machine's token connects just as it does, so the person says. -->
        <div
          v-if="machine.needsConfirmation"
          data-test="machine-confirm"
          class="border border-red-200 dark:border-red-900 rounded-xl p-4 bg-white dark:bg-zinc-900 flex flex-col sm:flex-row sm:items-start justify-between gap-3 sm:gap-4"
        >
          <div class="min-w-0">
            <p class="text-sm font-bold text-gray-900 dark:text-zinc-100">Confirm this machine</p>
            <p class="text-[11px] text-gray-500 dark:text-zinc-400 mt-1">
              Somebody left this account. New work and terminals are paused until you say this machine is yours. Agents
              that are already running may go on; you can stop them. Do not confirm it if you do not recognise where it
              connects from. If somebody else could have copied this machine's login, delete the machine and add it
              again.
            </p>
            <p v-if="machine.tokenNotKept" data-test="machine-not-kept" class="text-[11px] text-red-600 dark:text-red-400 mt-1">
              It could not save its new login. Free disk space there, or let agentrqd write to its folder, then try again.
            </p>
            <p v-if="machine.needsUpdate" data-test="machine-update-first" class="text-[11px] text-red-600 dark:text-red-400 mt-1">
              This agentrqd is too old to get a new login. Confirm it, then update it now, or it asks again.
            </p>
            <p class="text-[11px] text-gray-900 dark:text-zinc-100 mt-1 break-words">
              {{ machine.name || machine.hostname }} · connects from
              <span class="font-mono">{{ machine.connectedFrom || 'an unknown address' }}</span> ·
              {{ machine.online ? 'online' : offlineLabel(machine) }}
            </p>
          </div>
          <button :disabled="busy || !machine.online" @click="confirmMine" :class="ICON_TEXT_PRIMARY">
            {{ machine.tokenNotKept ? 'Try again' : 'It is mine' }}
          </button>
        </div>
        <p v-else-if="machine.credentialStale" data-test="machine-stale" class="text-xs text-red-600 dark:text-red-400">
          <template v-if="machine.needsUpdate">
            This agentrqd is too old to get a new login. Update it now, or it asks again: with Update daemon here when it
            is offered, or with <code>agentrqd update</code> on that machine.
          </template>
          <template v-else>
            Somebody left this account and this machine still has its old token. It gets a new one at its next report; if
            this stays, update agentrqd there.
          </template>
        </p>

        <!-- Down, usually because the computer restarted: nothing here works
             until the daemon is back, so how to start it leads the page. It
             goes by itself when the daemon's hello arrives. -->
        <div
          v-if="needsServe(machine)"
          data-test="machine-offline"
          class="border border-gray-100 dark:border-zinc-800 rounded-xl p-4 bg-white dark:bg-zinc-900"
        >
          <p class="text-sm font-bold text-gray-900 dark:text-zinc-100">{{ offlineLabel(machine) }}</p>
          <p class="text-[11px] text-gray-500 dark:text-zinc-400 mt-1">
            agentrqd is not running there, or cannot reach this server. On the machine, run this to start it again:
          </p>
          <CopyField
            class="mt-2"
            :value="SERVE_COMMAND"
            label="Start agentrqd"
            wrap
            copy-label="Copy command"
          />
        </div>

        <!-- Update available.
             The button names what it destroys before it is pressed, and the
             confirm says it again: this is the one action in the product that
             deliberately ends work somebody else may be in the middle of. -->
        <div
          v-if="machine.availableVersion"
          class="border border-gray-100 dark:border-zinc-800 rounded-xl p-4 bg-white dark:bg-zinc-900 flex items-start justify-between gap-4"
        >
          <div class="min-w-0">
            <p class="text-sm font-bold text-gray-900 dark:text-zinc-100">
              agentrqd {{ machine.availableVersion }} is available
            </p>
            <p v-if="outdated" class="text-[11px] text-red-600 dark:text-red-400 mt-1">{{ DAEMON_OUTDATED_HINT }}</p>
            <template v-if="canControl">
              <p class="text-[11px] text-gray-500 dark:text-zinc-400 mt-1">{{ updateText }}</p>
              <p class="text-[11px] text-gray-500 dark:text-zinc-400 mt-1">
                Sessions come back as new terminals: same agent, same folder, empty scrollback. Claude Code
                agents resume their conversation.
              </p>
            </template>
            <p v-else class="text-[11px] text-gray-500 dark:text-zinc-400 mt-1">{{ handUpdateText }}</p>
          </div>
          <button
            v-if="canControl"
            :disabled="busy || !machine.online || machine.needsConfirmation"
            @click="showRestart = true"
            aria-label="Update daemon"
            :class="ICON_TEXT_PRIMARY"
          >
            <span class="hidden sm:inline">Update daemon</span>
            <svg class="sm:hidden w-4 h-4" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2" aria-hidden="true">
              <path stroke-linecap="round" stroke-linejoin="round" :d="REFRESH_ICON" />
            </svg>
          </button>
        </div>

        <!-- Tabs, vertical: the same sidebar-nav shape as workspace settings.
             Sessions leads because it is what the page is opened to check;
             New Session defaults to active on a machine that has never run
             one, since the list it would otherwise lead on is empty. -->
        <div class="w-full min-w-0 flex flex-col md:flex-row gap-6">
          <div class="w-full md:w-48 shrink-0">
            <SettingsTabs v-model="activeTab" :tabs="TABS" label="Machine sections" id-prefix="machine-tab" />
          </div>

          <div class="flex-1 min-w-0">
            <div role="tabpanel" :aria-labelledby="`machine-tab-${activeTab}`" class="bg-white dark:bg-zinc-900 border border-gray-100 dark:border-zinc-800 rounded-xl shadow-sm overflow-hidden">
              <div class="p-6 md:p-8">
        <!-- Sessions: what is already running here.

             A card each rather than a full-width row: a busy machine runs
             several at once and the interesting part of one is three short
             lines, so rows spend the page's height on empty space and push
             the fourth session below the fold. -->
        <div v-if="activeTab === 'sessions'">
          <h2 class="text-sm font-bold text-gray-800 dark:text-zinc-200 mb-4">
            Sessions
            <span class="text-gray-400 dark:text-zinc-500 font-medium">({{ liveCount }} running)</span>
          </h2>

          <p v-if="sessions.length === 0 && !restarting" class="text-xs text-gray-400 dark:text-zinc-500">
            No agents have run on this machine yet.
          </p>

          <div v-else class="grid gap-2 sm:grid-cols-2 xl:grid-cols-3">
            <!-- The session being restarted leaves the list once it has
                 stopped; this card is what says it is coming back. -->
            <div
              v-if="restarting && !sessions.some((s) => s.id === restarting.id)"
              class="border border-gray-100 dark:border-zinc-800 rounded-lg p-3 bg-gray-50/60 dark:bg-zinc-800/30 flex items-start gap-2"
            >
              <span class="w-2 h-2 rounded-full shrink-0 mt-1.5" :class="DOTS.pending" />
              <div class="min-w-0 flex-1">
                <p class="text-xs font-bold text-gray-900 dark:text-zinc-100 truncate">{{ sessionLabel(restarting) }}</p>
                <p class="text-[10px] mt-0.5 tabular-nums truncate" :class="TONES.pending">
                  {{ restartLabel(restarting) }}
                </p>
              </div>
            </div>
            <div
              v-for="s in sessions"
              :key="s.id"
              class="border border-gray-100 dark:border-zinc-800 rounded-lg p-3 bg-gray-50/60 dark:bg-zinc-800/30 flex items-start gap-2"
            >
              <!-- The status as a dot: it is the thing being scanned for, and
                   a word in the corner of every card is not scannable. -->
              <span
                class="w-2 h-2 rounded-full shrink-0 mt-1.5"
                :class="DOTS[shownTone(s)]"
                :title="s.status"
              />
              <div class="min-w-0 flex-1">
                <!-- The workspace is the heading, because it is what tells one
                     card from the next: the kind is the same on most of them.
                     And it is the way back to that workspace — this page says
                     what is running, and "what is it working on" is one click
                     away rather than a name to go and search for.

                     A link only where the session names a workspace id. The
                     name alone is not enough: naming is best-effort, so a card
                     can be headed "claude-code" and still belong somewhere
                     worth going. -->
                <button
                  v-if="s.workspaceId"
                  @click="router.push(`/workspaces/${s.workspaceId}`)"
                  class="block max-w-full text-xs font-bold text-gray-900 dark:text-zinc-100 truncate text-left hover:underline decoration-gray-300 dark:decoration-zinc-600 underline-offset-2"
                  title="Open this workspace"
                >
                  {{ sessionLabel(s) }}
                </button>
                <p v-else class="text-xs font-bold text-gray-900 dark:text-zinc-100 truncate">
                  {{ sessionLabel(s) }}
                </p>
                <p
                  class="text-[10px] mt-0.5 tabular-nums truncate"
                  :class="TONES[shownTone(s)]"
                >
                  {{ sessionSummary(s) }}<template v-if="machine.needsConfirmation && isSessionLive(s.status)"> · waits for the machine to be confirmed</template>
                </p>
                <p v-if="s.error" class="text-[10px] text-red-500 mt-0.5">{{ s.error }}</p>
              </div>
              <!-- On the heading row rather than under it, and icons rather
                   than words: two more lines per card is what a list of five
                   costs, and these two actions are the same on every card, so
                   the words are read once and skipped after that. Named for a
                   screen reader and on hover, which a bare glyph is not. -->
              <div v-if="isSessionLive(s.status)" class="flex items-center gap-1 shrink-0">
                <button
                  :disabled="machine.needsConfirmation"
                  @click="router.push(terminalPath(s))"
                  title="Open the terminal"
                  aria-label="Open the terminal"
                  class="w-7 h-7 flex items-center justify-center bg-black dark:bg-white text-white dark:text-black rounded-md hover:opacity-80 transition-all active:scale-95 disabled:opacity-50"
                >
                  <svg
                    class="w-3.5 h-3.5"
                    viewBox="0 0 24 24"
                    fill="none"
                    stroke="currentColor"
                    stroke-width="2.5"
                    stroke-linecap="round"
                    stroke-linejoin="round"
                  >
                    <polyline points="4 17 10 11 4 5" />
                    <line x1="12" y1="19" x2="20" y2="19" />
                  </svg>
                </button>
                <button
                  v-if="canRestart(s)"
                  :disabled="busy || Boolean(restarting) || machine.needsConfirmation"
                  @click="askSession('restart', s)"
                  title="Restart this session"
                  aria-label="Restart this session"
                  class="w-7 h-7 flex items-center justify-center bg-white dark:bg-zinc-800 text-gray-600 dark:text-zinc-300 border border-gray-200 dark:border-zinc-700 rounded-md hover:text-gray-900 dark:hover:text-white hover:border-gray-300 dark:hover:border-zinc-600 transition-all active:scale-95 disabled:opacity-50"
                >
                  <svg
                    class="w-3.5 h-3.5"
                    viewBox="0 0 24 24"
                    fill="none"
                    stroke="currentColor"
                    stroke-width="2.5"
                    stroke-linecap="round"
                    stroke-linejoin="round"
                  >
                    <path d="M21 12a9 9 0 1 1-2.64-6.36" />
                    <polyline points="21 3 21 9 15 9" />
                  </svg>
                </button>
                <button
                  :disabled="busy"
                  @click="askSession('stop', s)"
                  title="Stop this session"
                  aria-label="Stop this session"
                  class="w-7 h-7 flex items-center justify-center bg-white dark:bg-zinc-800 text-gray-600 dark:text-zinc-300 border border-gray-200 dark:border-zinc-700 rounded-md hover:text-red-600 dark:hover:text-red-400 hover:border-red-200 dark:hover:border-red-900/50 transition-all active:scale-95 disabled:opacity-50"
                >
                  <svg class="w-3 h-3" viewBox="0 0 24 24" fill="currentColor">
                    <rect x="5" y="5" width="14" height="14" rx="2" />
                  </svg>
                </button>
              </div>
            </div>
          </div>
        </div>

        <!-- New Session.
             Every reason a launch would be refused is worked out before
             anything is sent and shown next to the button: the backend has
             five of them, and a form that fired and reported whichever it hit
             would make you press the button to find out whether you could
             press the button. -->
        <!-- The whole panel's width, in two rows set well apart: the
             workspace, then the agent. The picker is Start agent's, so the
             two launches still read as one form (#1425). -->
        <div v-if="activeTab === 'new-session'" class="@container space-y-6">
          <div>
            <h2 class="text-sm font-bold text-gray-800 dark:text-zinc-200">Run an agent here</h2>
            <p class="text-[11px] text-gray-500 dark:text-zinc-400 mt-0.5">
              Starts it in the workspace's folder on this machine<template v-if="onlyWorkspace"
                >: <span data-test="launch-only-workspace" class="font-semibold text-gray-900 dark:text-zinc-100">{{ onlyWorkspace.name }}</span>, your only workspace.</template
              ><template v-else>.</template>
            </p>
          </div>

          <!-- Picked as Git Sync's repository is: a field that searches, so
               a long list of workspaces is a few letters away. Each row says,
               before it is picked, why a workspace cannot take an agent. One
               workspace is not a choice, so the line above names it instead. -->
          <div v-if="!onlyWorkspace">
            <p id="launch-workspace-label" :class="FORM_LABEL">Workspace</p>
            <p v-if="!launchChoices.length" class="text-[11px] text-gray-500 dark:text-zinc-400">
              No workspaces yet.
            </p>
            <LaunchTargetInput
              v-else
              v-model="launchWorkspace"
              :items="launchChoices"
              :icon="WORKSPACE_ICON"
              id-prefix="launch-workspace"
              labelled-by="launch-workspace-label"
              list-label="Workspaces"
              placeholder="Search workspaces"
              data-test="launch-workspace"
            />
          </div>

          <!-- As tall as its model list, up to the room the screen has, so a
               long one shows more and a short one leaves no empty box. -->
          <div>
            <p id="launch-agent-label" :class="FORM_LABEL">Agent</p>
            <div role="group" aria-labelledby="launch-agent-label" :style="{ '--launch-rows': launchRows }" data-test="launch-box"
                 class="h-[296px] md:h-[clamp(296px,min(calc(52px_+_29px_*_var(--launch-rows)),calc(100dvh_-_480px)),640px)] border border-gray-200 dark:border-zinc-800 rounded-lg overflow-hidden">
              <AgentPickerPanel
                v-model="launchSelection"
                class="h-full"
                :agents="launchRail"
                :catalogue="launchAcpAgents"
                :models="launchModels"
                :loading="launchModelsLoading"
                :note="launchModelsNote"
                :state="launchAgentState"
                :machine-name="machine?.name ?? ''"
                :autocompacts="launchAutocompacts"
                :recall="recallLaunchAgent"
                :height="0"
                launch
              />
            </div>
            <div v-if="launchModes.length" class="mt-3 border border-gray-200 dark:border-zinc-800 rounded-lg overflow-hidden [&>[data-test=agent-picker-modes]]:border-t-0">
              <AgentModeRow v-model="launchMode" :modes="launchModes" />
            </div>
            <UnverifiedAgentConsent v-if="launchUnverifiedAgent" v-model="launchParams.allowUnverified" class="mt-3" id-prefix="launch" :agent="launchParams.agent" />
          </div>

          <!-- Said before the button rather than after it is pressed, beside
               it, and the button names what it starts. -->
          <div class="flex flex-wrap items-center justify-end gap-x-6 gap-y-3">
            <ul v-if="launchBlockers.length" class="mr-auto min-w-0 space-y-1">
              <li
                v-for="b in launchBlockers"
                :key="b.reason"
                class="text-[11px] text-gray-500 dark:text-zinc-400"
              >
                {{ b.reason }}
                <router-link v-if="b.fix" :to="b.fix.to" class="underline">{{ b.fix.label }}</router-link>
              </li>
            </ul>
            <!-- Full width on a phone, as the folded Start agent is. -->
            <button
              v-if="launchAgentState === 'signInRequired'"
              data-test="launch-sign-in"
              @click="launchSigningIn = true"
              :class="[PRIMARY_BUTTON, 'w-full @lg:w-auto']"
            >
              Sign in
            </button>
            <button
              v-else
              data-test="launch-start"
              :disabled="!canLaunch"
              @click="startAgent"
              :class="[PRIMARY_BUTTON, 'w-full @lg:w-auto']"
            >
              {{ launching ? 'Starting…' : `Start ${launchPicked.name}` }}
            </button>
            <AgentSignInDialog
              v-if="machine"
              :show="launchSigningIn"
              :agent="launchPicked"
              :machine="machine"
              :workspace-id="launchWorkspace ?? ''"
              :allow-unverified="!!launchParams.allowUnverified"
              :start-label="`Start ${launchPicked.name}`"
              @signed-in="launcher.recheck?.()"
              @start="startAgent"
              @close="launchSigningIn = false"
            />
          </div>
        </div>

        <!-- Machine Info: what the machine has left -->
        <div v-if="activeTab === 'info'" class="@container">
          <div class="flex items-baseline justify-between gap-3 mb-4">
            <h2 class="text-sm font-bold text-gray-800 dark:text-zinc-200">Resources</h2>
            <p v-if="machine.metrics" class="text-[11px] text-gray-400 dark:text-zinc-500">
              measured {{ formatAge(machine.metrics.reportedAt) }}
            </p>
          </div>

          <p v-if="!machine.metrics" class="text-xs text-gray-400 dark:text-zinc-500">
            This machine has not reported any readings yet.
          </p>

          <div v-else class="space-y-2">
            <!-- As many columns as tiles: no load average (Windows) is three. -->
            <div
              class="grid grid-cols-2 gap-2"
              :class="formatLoadAvg(machine.metrics.loadAvg) ? '@min-[48rem]:grid-cols-4' : '@min-[48rem]:grid-cols-3'"
            >
              <MachineUsageTiles :metrics="machine.metrics" />
              <div :class="TILE">
                <p :class="TILE_LABEL">Uptime</p>
                <p class="text-base font-bold text-gray-900 dark:text-zinc-100 tabular-nums">
                  {{ formatUptime(machine.metrics.uptimeSec) }}
                </p>
              </div>
              <!-- Windows has no load average. Nothing is shown rather than
                   three zeroes, which would read as a perfectly idle machine. -->
              <div v-if="formatLoadAvg(machine.metrics.loadAvg)" :class="TILE" data-testid="tile-load">
                <p :class="TILE_LABEL">Load</p>
                <p
                  class="text-xs sm:text-sm font-bold font-mono whitespace-pre-wrap text-gray-900 dark:text-zinc-100"
                >{{ formatLoadAvg(machine.metrics.loadAvg) }}</p>
                <p class="text-[11px] text-gray-400 dark:text-zinc-500">1-, 5- and 15-minute</p>
              </div>
            </div>

            <!-- Per mount, never one number: a box can be 2% full and still
                 fail to check out a repository. -->
            <!-- One grid for every mount, so the bars share a start and an end
                 whatever the mount's name or its figures. -->
            <div class="grid grid-cols-[auto_1fr_auto] gap-y-2" data-testid="disks">
              <div
                v-for="disk in machine.metrics.disks || []"
                :key="disk.mount"
                :class="TILE"
                class="grid grid-cols-subgrid col-span-3 items-center gap-x-3 text-[11px]"
              >
                <span class="font-mono text-xs text-gray-700 dark:text-zinc-200 truncate max-w-48">{{ disk.mount }}</span>
                <div
                  v-if="diskUsedPercent(disk) !== null"
                  class="h-1.5 rounded-full bg-gray-200 dark:bg-zinc-700 overflow-hidden"
                  data-testid="disk-bar"
                >
                  <div
                    class="h-full rounded-full"
                    :class="nearlyFull(diskUsedPercent(disk)) ? DISK_FULL : METER_FILL"
                    :style="{ width: `${diskUsedPercent(disk)}%` }"
                  />
                </div>
                <span v-else />
                <span class="text-right text-gray-400 dark:text-zinc-500 tabular-nums">
                  {{ formatBytes(disk.free) }} free of {{ formatBytes(disk.total) }}
                </span>
              </div>
            </div>
          </div>
        </div>

        <!-- Settings: one row instead of a stack, with the danger zone kept
             visually distinct (red, its own background) so sitting beside the
             harmless setting does not make it read as just another neutral
             option.

             The name is not one of them: it is set when the daemon enrols
             (`agentrqd enroll --name`, defaulting to the hostname), and a
             name editable here as well is one that can disagree with the box
             it belongs to. -->
        <div v-if="activeTab === 'custom-agents'" class="space-y-10">
          <MachineCustomAgents :machine-id="machineId" :online="!!machine.online" />
          <MachineAcpGateway :machine-id="machineId" :online="!!machine.online" />
        </div>

        <div v-if="activeTab === 'settings'" class="space-y-6">
          <h2 class="text-sm font-bold text-gray-800 dark:text-zinc-200">Settings</h2>

          <div class="grid gap-4 sm:grid-cols-2">
            <div class="space-y-2">
              <p class="block text-[10px] font-black uppercase tracking-widest text-gray-400 dark:text-zinc-500 ml-1">
                Availability
              </p>
              <div
                class="flex items-center justify-between gap-4 p-4 bg-gray-50 dark:bg-zinc-800/50 border border-gray-100 dark:border-zinc-800 rounded-lg"
              >
                <div class="min-w-0">
                  <p class="text-sm font-bold text-gray-900 dark:text-zinc-100">
                    {{ machine.enabled ? 'Enabled' : 'Disabled' }}
                  </p>
                  <p class="text-[11px] text-gray-500 dark:text-zinc-400 mt-0.5">
                    Disabling closes this machine's connection immediately and refuses the next one.
                  </p>
                </div>
                <button
                  :disabled="busy"
                  @click="toggleEnabled"
                  :class="['max-sm:hidden shrink-0', SECONDARY_BUTTON]"
                >
                  {{ machine.enabled ? 'Disable' : 'Enable' }}
                </button>
                <!-- A phone gets the switch workspace settings uses instead. -->
                <ToggleSwitch :model-value="machine.enabled" aria-label="Enabled" :disabled="busy" @update:model-value="toggleEnabled" class="sm:hidden" />
              </div>
            </div>

            <div class="space-y-2">
              <label
                for="machine-max-sessions"
                class="block text-[10px] font-black uppercase tracking-widest text-gray-400 dark:text-zinc-500 ml-1"
              >
                Agent limit
              </label>
              <!-- Wraps on a phone: the form takes its own line rather than
                   squeezing the text into a column a word wide. -->
              <div
                class="flex flex-wrap items-center justify-between gap-4 p-4 bg-gray-50 dark:bg-zinc-800/50 border border-gray-100 dark:border-zinc-800 rounded-lg"
              >
                <div class="min-w-0 flex-1 basis-48">
                  <p class="text-sm font-bold text-gray-900 dark:text-zinc-100" data-test="machine-limit-text">
                    {{ limitText }}
                  </p>
                  <p class="text-[11px] text-gray-500 dark:text-zinc-400 mt-0.5">
                    {{ limitHint }}
                  </p>
                  <p class="text-[11px] text-gray-500 dark:text-zinc-400 mt-0.5" data-test="machine-limit-sources">
                    {{ limitSources.before }}<span class="whitespace-nowrap">{{ limitSources.setting }}</span
                    >{{ limitSources.after }}
                  </p>
                </div>
                <form class="flex shrink-0 items-center gap-2" @submit.prevent="saveLimit">
                  <input
                    id="machine-max-sessions"
                    v-model="limitInput"
                    type="number"
                    :min="limitCeiling ? 1 : 0"
                    :max="limitCeiling || undefined"
                    step="1"
                    inputmode="numeric"
                    placeholder="Default"
                    :disabled="busy"
                    data-test="machine-limit-input"
                    class="w-24 px-3 py-2 bg-white dark:bg-zinc-900 text-sm text-gray-900 dark:text-zinc-100 border border-gray-200 dark:border-zinc-700 rounded-lg focus:outline-none focus:border-gray-900 dark:focus:border-white disabled:opacity-50"
                  />
                  <button
                    type="submit"
                    :disabled="busy"
                    :class="SECONDARY_BUTTON"
                  >
                    Save
                  </button>
                </form>
              </div>
            </div>

            <div class="space-y-2">
              <p class="block text-[10px] font-black uppercase tracking-widest text-gray-400 dark:text-zinc-500 ml-1">
                Daemon
              </p>
              <div
                class="flex items-center justify-between gap-4 p-4 bg-gray-50 dark:bg-zinc-800/50 border border-gray-100 dark:border-zinc-800 rounded-lg"
              >
                <div class="min-w-0">
                  <p class="text-sm font-bold text-gray-900 dark:text-zinc-100">
                    {{ updating ? `Update agentrqd to ${machine.availableVersion}` : 'Restart agentrqd' }}
                  </p>
                  <p class="text-[11px] text-gray-500 dark:text-zinc-400 mt-0.5">
                    {{ canControl ? updateText : handUpdateText }}
                  </p>
                </div>
                <button
                  v-if="canControl"
                  :disabled="busy || !machine.online || machine.needsConfirmation"
                  @click="showRestart = true"
                  :aria-label="updating ? 'Update daemon' : 'Restart daemon'"
                  :class="ICON_TEXT_BUTTON"
                >
                  <span class="hidden sm:inline">{{ updating ? 'Update daemon' : 'Restart daemon' }}</span>
                  <svg class="sm:hidden w-4 h-4" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2" aria-hidden="true">
                    <path stroke-linecap="round" stroke-linejoin="round" :d="REFRESH_ICON" />
                  </svg>
                </button>
              </div>
            </div>

            <div class="space-y-2">
              <p class="block text-[10px] font-black uppercase tracking-widest text-red-400 dark:text-red-500 ml-1">
                Danger Zone
              </p>
              <div
                class="flex items-center justify-between gap-4 p-4 bg-red-50/40 dark:bg-red-500/5 border border-red-100 dark:border-red-900/30 rounded-lg"
              >
                <div class="min-w-0">
                  <p class="text-sm font-bold text-red-600 dark:text-red-500">Delete this machine</p>
                  <p class="text-[11px] text-gray-600 dark:text-zinc-400 mt-0.5">{{ deleteText }}</p>
                </div>
                <button
                  :disabled="busy"
                  @click="showDelete = true"
                  :class="['shrink-0', QUIET_DANGER_BUTTON]"
                >
                  Delete
                </button>
              </div>
            </div>
          </div>
        </div>
              </div>
            </div>
          </div>
        </div>
      </template>
    </div>

    <DeleteModal
      :show="showDelete"
      title="Delete machine"
      :message="deleteText"
      @close="showDelete = false"
      @confirm="confirmDelete"
    />

    <!-- A bare "Update?" is not consent: the person pressing it is usually not
         the person whose agent is mid-task. One confirm for the one command. -->
    <DeleteModal
      :show="showRestart"
      :title="updating ? `Update agentrqd to ${machine?.availableVersion}` : 'Restart agentrqd'"
      :message="updateText"
      :confirm-label="updating ? 'Update' : 'Restart'"
      @close="showRestart = false"
      @confirm="confirmRestart"
    >
      <template #icon><SessionActionIcon action="restart" /></template>
    </DeleteModal>

    <DeleteModal
      :show="confirmOpen"
      :title="confirmCopy.title"
      :message="confirmCopy.message"
      :confirm-label="confirmCopy.confirmLabel"
      @close="confirmOpen = false"
      @confirm="confirmSession"
    >
      <template #icon><SessionActionIcon :action="confirming?.action" /></template>
    </DeleteModal>

  </div>
</template>
