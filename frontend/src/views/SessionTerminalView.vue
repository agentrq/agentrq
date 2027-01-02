<!--
  Copyright 2027 Contextual, Inc. https://agentrq.com
  This notice may not be modified or removed.
  SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial
-->

<script setup>
/**
 * A full-height terminal for one agent session.
 *
 * The page never scrolls: the terminal fills whatever is left after the header
 * and scrolls its own contents, which is what a terminal is supposed to do.
 * Before this it sized itself to its output and pushed the page down forever.
 */
import { computed, onMounted, onUnmounted, ref, watch } from 'vue'
import { PRIMARY_BUTTON, SECONDARY_BUTTON, QUIET_DANGER_COLORS, SECONDARY_COLORS, ICON_BUTTON } from '../utils/formStyles'
import { useRoute, useRouter } from 'vue-router'
import SessionTerminal from '../components/SessionTerminal.vue'
import {
  useTerminalView,
  statusLabel,
  statusTone,
  endedReason,
  terminalPath,
} from '../composables/useTerminalView'
import { useEventBus } from '../useEventBus'
import { useStreamReconnect } from '../composables/useStreamReconnect'
import { useToasts } from '../composables/useToasts'
import { getMachine, killSession } from '../api'
import AgentSignInDialog from '../components/AgentSignInDialog.vue'
import { authNotice, needsAuth } from '../utils/agentAuthNotice'
import { useSessionRestart, canRestart, restartLabel, sessionConfirm } from '../composables/useSessionRestart'
import DeleteModal from '../components/DeleteModal.vue'
import SessionActionIcon from '../components/SessionActionIcon.vue'

const route = useRoute()
const router = useRouter()
const { notifySuccess, notifyError } = useToasts()

const sessionId = String(route.params.id ?? '')
const view = useTerminalView({ sessionId })
const { session, loading, others, ended, shownStatus, title, subtitle, titleIsWorkspaceName, machineLabel } =
  view

// An explicit setter rather than an inline assignment in the template: `status`
// here is a ref destructured out of a composable, and the compiler cannot know
// that, so `status = s` would quietly rebind a local instead of the ref.
function onStatus(next) {
  view.status.value = next
}

// The agent waits on a sign-in or failed one: its output says so while it
// runs, or why it failed to start says so after. Its own words point to a
// terminal on the machine; the notice points here instead, or, on an
// agentrqd too old to sign agents in, to updating it.
const authSeen = ref(false)
const wantsAuth = computed(() => authSeen.value || needsAuth(session.value?.error))
const authMachine = ref(null)
watch(wantsAuth, async (yes) => {
  const id = session.value?.machineId
  if (!yes || !id) return
  try {
    authMachine.value = (await getMachine(id))?.machine ?? null
  } catch {
    authMachine.value = null
  }
  // Unread, the version is unknown: Sign in, whose dialog says so itself
  // when the machine cannot.
  authMachine.value ??= { id, name: machineLabel.value }
})
const notice = computed(() => (wantsAuth.value && authMachine.value ? authNotice(authMachine.value) : null))
const signingIn = ref(false)

const { connect, disconnect, onEvent, isConnected } = useEventBus(undefined, { buffer: false })
useStreamReconnect(isConnected, view.load)

const TONES = {
  good: 'bg-emerald-500',
  pending: 'bg-amber-400',
  bad: 'bg-red-500',
  muted: 'bg-zinc-400 dark:bg-zinc-600',
}

const machineHref = computed(() =>
  session.value?.machineId ? `/machines/${session.value.machineId}` : '/machines'
)

/**
 * The way back to the work this agent is doing.
 *
 * Empty when the session names no workspace, which is the one case where there
 * is nowhere to go — and an id is what decides it, not the name: naming is
 * best-effort on the server, so a session can be headed by its kind and still
 * belong to a workspace.
 */
const workspaceHref = computed(() =>
  session.value?.workspaceId ? `/workspaces/${session.value.workspaceId}` : ''
)

onMounted(() => {
  view.load()
  onEvent(view.handleEvent)
  connect()
})
onUnmounted(disconnect)

async function stop() {
  try {
    await killSession(sessionId)
    notifySuccess('Asked the machine to stop this session')
  } catch (e) {
    notifyError(e?.message || 'Failed to stop the session')
  }
}

const restarter = useSessionRestart()
const { session: restarting } = restarter

// The new session is a new terminal, so the page moves to it.
async function restart() {
  const next = await restarter.restart(session.value)
  if (next) router.push(terminalPath(next))
  else if (restarter.error.value) notifyError(restarter.error.value)
}

// Both wait on a confirm: they sit where a click meant for the agent terminal
// icon lands (#1832). The action outlives the dialog's closing, so its words
// stay put while it fades out.
const confirmOpen = ref(false)
const confirming = ref('stop')
const confirmCopy = computed(() => sessionConfirm(confirming.value, title.value))

function ask(action) {
  confirming.value = action
  confirmOpen.value = true
}

function confirmAction() {
  confirmOpen.value = false
  if (confirming.value === 'restart') restart()
  else stop()
}
</script>

<template>
  <!-- h-full and min-h-0 all the way down: the terminal is the only thing that
       scrolls, and it scrolls inside itself. The phone padding lifts its key
       row clear of the floating Menu pill. -->
  <!-- md:px-4 is the 16px side inset every page has on a wide window, here on
       the page so the notice, the terminal and its end share it; the heading
       drops its own px-4 there to stay on the terminal's edge. A phone keeps
       the terminal as wide as it can be. useLaunchTerminalSize counts it. -->
  <div class="flex flex-col h-full min-h-0 gap-3 pb-6 md:pb-0 md:px-4">
    <div class="shrink-0 px-4 md:px-0 pt-2 flex items-center md:items-start justify-between gap-4">
      <div class="min-w-0">
        <!-- Both ways out, because a terminal is reached from either: from the
             machine that is running it, and from the workspace it is working
             in. Arriving from one and being offered only the other is how
             somebody loses their place. -->
        <!-- On a wide window the ways out stand beside the name, as a task's does. -->
        <div class="min-w-0 md:h-8 md:flex md:items-center md:gap-3">
          <!-- The machine's link is named after it, which is also how the page
               says where this terminal is running. -->
          <div class="flex items-center gap-2 min-w-0 md:shrink-0 md:max-w-[50%]">
            <button
              @click="router.push(machineHref)"
              class="min-w-0 truncate text-[11px] font-black uppercase tracking-widest text-gray-400 dark:text-zinc-500 hover:text-gray-600 dark:hover:text-zinc-300"
              :title="`Running on ${machineLabel}`"
            >
              ← {{ machineLabel }}
            </button>
            <!-- Only when the heading cannot carry the link itself. A session
                 can have a workspace id while its heading is the kind — naming
                 is best-effort on the server — and dropping this outright would
                 lose the way out in exactly that case. -->
            <template v-if="workspaceHref && !titleIsWorkspaceName">
              <span class="text-gray-300 dark:text-zinc-700 text-[11px]">·</span>
              <button
                @click="router.push(workspaceHref)"
                class="text-[11px] font-black uppercase tracking-widest text-gray-400 dark:text-zinc-500 hover:text-gray-600 dark:hover:text-zinc-300 truncate"
              >
                Workspace
              </button>
            </template>
          </div>
          <!-- The heading is the link when it is the workspace's own name: the
               name is already on screen, and a second control saying "Workspace"
               beside it was two things for one destination. -->
          <h1
            class="text-lg md:text-xl font-black tracking-tight text-gray-900 dark:text-zinc-100 truncate"
          >
            <button
              v-if="workspaceHref && titleIsWorkspaceName"
              @click="router.push(workspaceHref)"
              class="max-w-full truncate hover:underline underline-offset-4 decoration-2 decoration-gray-300 dark:decoration-zinc-600 transition-all"
              :title="`Open ${title}`"
            >
              {{ title }}
            </button>
            <template v-else>{{ title }}</template>
          </h1>
        </div>
        <p v-if="subtitle" class="text-[11px] text-gray-500 dark:text-zinc-400 truncate">
          {{ subtitle }}
        </p>
      </div>

      <!-- Icons, as the session's row on the machine page and the confirms
           they open: the arrow restarts, the square stops. What the
           restart says stays on screen after the old session has ended: it is
           what says another one is on its way. -->
      <div class="shrink-0 flex items-center gap-2 md:h-8">
        <button
          v-if="restarting || (!ended && !loading && canRestart(session))"
          :disabled="Boolean(restarting)"
          @click="ask('restart')"
          :class="[ICON_BUTTON, SECONDARY_COLORS, restarting && 'pr-3']"
          :title="restarting ? restartLabel(restarting) : 'Restart this session'"
          aria-label="Restart this session"
        >
          <SessionActionIcon action="restart" />
          <span v-if="restarting">{{ restartLabel(restarting) }}</span>
        </button>
        <button
          v-if="!ended && !loading && !restarting"
          @click="ask('stop')"
          :class="[ICON_BUTTON, QUIET_DANGER_COLORS]"
          title="Stop this session"
          aria-label="Stop this session"
        >
          <!-- The square is drawn smaller than the arrow; its box is the
               arrow's, so the two buttons are one size. -->
          <span class="h-5 w-5 grid place-items-center"><SessionActionIcon action="stop" /></span>
        </button>
      </div>
    </div>

    <!-- Above the terminal and above its end alike: a failed sign-in usually
         ends the session, and the way forward outlives it. -->
    <div
      v-if="notice"
      role="status"
      data-test="agent-auth-notice"
      class="shrink-0 flex flex-wrap items-center justify-between gap-3 rounded-xl border border-amber-200 dark:border-amber-900/60 bg-amber-50 dark:bg-amber-950/30 px-4 py-3"
    >
      <p class="text-sm font-bold text-amber-900 dark:text-amber-200">{{ notice.text }}</p>
      <button v-if="notice.update" data-test="agent-auth-update" @click="router.push(machineHref)" :class="PRIMARY_BUTTON">
        Update daemon
      </button>
      <button v-else-if="session?.agent" data-test="agent-auth-sign-in" @click="signingIn = true" :class="PRIMARY_BUTTON">
        Sign in
      </button>
    </div>
    <AgentSignInDialog
      v-if="notice && !notice.update && session?.agent"
      :show="signingIn"
      :agent="{ id: session.agent }"
      :machine="authMachine"
      :workspace-id="session.workspaceId ?? ''"
      @close="signingIn = false"
    />

    <!-- A terminal that has ended says so. A blank rectangle is the worst
         version of this: it looks exactly like one that is simply quiet. -->
    <div
      v-if="ended"
      class="flex-1 min-h-0 grid place-items-center border border-gray-100 dark:border-zinc-800 rounded-xl bg-white dark:bg-zinc-900"
    >
      <div class="text-center px-6">
        <p class="text-sm font-bold text-gray-800 dark:text-zinc-200">{{ endedReason(session) }}</p>
        <p class="text-[11px] text-gray-500 dark:text-zinc-400 mt-1">
          Its terminal is gone with it — what an agent had on screen is not kept.
        </p>
        <!-- The session is gone, so both offers are about where to go next —
             and the workspace is usually the more useful of the two, since
             whatever this agent was doing is still there. -->
        <div class="mt-4 flex items-center justify-center gap-2">
          <button
            @click="router.push(machineHref)"
            :class="PRIMARY_BUTTON"
          >
            Back to the machine
          </button>
          <button
            v-if="workspaceHref"
            @click="router.push(workspaceHref)"
            :class="SECONDARY_BUTTON"
          >
            Open workspace
          </button>
        </div>
      </div>
    </div>

    <SessionTerminal
      v-else
      :session-id="sessionId"
      :ended="ended"
      @status="onStatus"
      @control="view.handleControl"
      @auth="authSeen = true"
    >
      <template #title>
        <span class="flex items-center gap-2 min-w-0">
          <span class="h-2 w-2 rounded-full shrink-0" :class="TONES[statusTone(shownStatus)]" />
          <span class="text-[11px] font-black uppercase tracking-widest text-zinc-500 dark:text-zinc-400">
            {{ statusLabel(shownStatus) }}
          </span>
        </span>
      </template>

      <template #actions>
        <!-- Two browsers on one terminal is allowed — it is how one person
             shows another what is happening — but never left implicit. -->
        <span
          v-if="others.length"
          class="text-[11px] font-black uppercase tracking-widest text-amber-600 dark:text-amber-400 truncate"
        >
          Shared with {{ others.join(', ') }}
        </span>
      </template>
    </SessionTerminal>

    <DeleteModal
      :show="confirmOpen"
      :title="confirmCopy.title"
      :message="confirmCopy.message"
      :confirm-label="confirmCopy.confirmLabel"
      @close="confirmOpen = false"
      @confirm="confirmAction"
    >
      <template #icon><SessionActionIcon :action="confirming" /></template>
    </DeleteModal>
  </div>
</template>
