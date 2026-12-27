<!--
  Copyright 2026 Contextual, Inc. https://agentrq.com
  This notice may not be modified or removed.
  SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial
-->
<script setup>
/**
 * An agent with a task that has shown no sign of life for some minutes, and
 * what a person can do about it. Nothing is done by itself.
 *
 * Kept mounted by its page and shown by `since`: a Start again counts down
 * here while the old agent ends, and one unmounted would start nothing.
 */
import { computed, onUnmounted, ref, watch } from 'vue'
import * as api from '../api'
import { useToasts } from '../composables/useToasts'
import { canRestart, restartLabel, sessionConfirm, useSessionRestart } from '../composables/useSessionRestart'
import { CHAT_SECONDARY_BUTTON } from '../utils/formStyles'
import { personEpoch } from '../utils/personState'
import DeleteModal from './DeleteModal.vue'
import SessionActionIcon from './SessionActionIcon.vue'

const props = defineProps({
  workspaceId: { type: String, default: '' },
  // Since when the agent has not answered; empty while it does.
  since: { type: String, default: null },
  // The session of that agent: a workspace may run several.
  sessionId: { type: String, default: '' },
})

const { notifySuccess, notifyError } = useToasts()
// Confirmed, it goes through though the page is left: the old agent is
// stopped by then.
const restarter = useSessionRestart({ leaveEnds: false })
const { countdown, session: restarting } = restarter

// This workspace's: the view stays when another one is opened.
const here = computed(() => (restarting.value?.workspaceId === props.workspaceId ? restarting.value : null))

// Read for Start again alone, which needs its machine and kind.
const session = ref(null)
const now = ref(Date.now())
const minutes = computed(() => Math.floor((now.value - Date.parse(props.since)) / 60_000))
let timer

async function read() {
  const id = props.sessionId
  const found = await api.fetchWorkspaceSessions(props.workspaceId)
    .then((all) => all.find((s) => s.id === id)).catch(() => null)
  if (props.since && props.sessionId === id) session.value = found ?? null
}

watch(() => [props.since, props.workspaceId, props.sessionId], ([since, workspaceId, sessionId]) => {
  clearInterval(timer)
  session.value = null
  if (!since || !workspaceId || !sessionId) return
  now.value = Date.now()
  timer = setInterval(() => {
    now.value = Date.now()
    // A read that failed, as while the server restarts, is tried again.
    if (!session.value) read()
  }, 30_000)
  read()
}, { immediate: true })
onUnmounted(() => clearInterval(timer))

async function act(call, done, failed) {
  const epoch = personEpoch()
  // Said to the person who asked, not to whoever signed in since.
  const say = (toast, text) => { if (personEpoch() === epoch) toast(text) }
  try {
    await call(props.sessionId)
    say(notifySuccess, done)
  } catch (e) {
    say(notifyError, e?.message || failed)
  }
}
const interrupt = () => act(api.interruptSession, 'Asked the machine to send Esc', 'Failed to interrupt the agent')
const stop = () => act(api.killSession, 'Asked the machine to stop this agent', 'Failed to stop the agent')

async function restart() {
  if (!(await restarter.restart(session.value)) && restarter.error.value) notifyError(restarter.error.value)
}

const confirmOpen = ref(false)
// Outlives the dialog's closing, so its words stay put while it fades out.
const confirming = ref('stop')
// The dialog asks about one agent: another one, or none, closes it.
watch(() => [props.sessionId, !props.since], () => { confirmOpen.value = false })
const copy = computed(() => {
  // Named: a workspace may run several.
  const said = sessionConfirm(confirming.value, session.value?.kind === 'claude-code' ? 'Claude Code' : 'The agent')
  if (confirming.value !== 'restart') return said
  return {
    ...said,
    title: 'Start the agent again',
    confirmLabel: 'Start again',
    message: `${said.message} The task and its messages are kept; what the agent had in its head is not.`,
  }
})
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
  <div v-if="since || here" data-testid="no-answer" role="status"
       class="shrink-0 flex flex-wrap items-center gap-x-3 gap-y-1.5 px-4 py-2 border-b border-yellow-200 dark:border-yellow-900 bg-yellow-50 dark:bg-yellow-950/30 text-[11px] font-medium text-yellow-700 dark:text-yellow-400">
    <span class="flex items-center gap-2 min-w-0">
      <span class="w-1.5 h-1.5 shrink-0 rounded-full bg-yellow-500" aria-hidden="true"></span>
      <span v-if="here" data-testid="no-answer-text">{{ restartLabel(here, countdown) }}</span>
      <span v-else data-testid="no-answer-text">No answer for {{ minutes }} minutes</span>
    </span>
    <span v-if="!here" class="flex flex-wrap items-center gap-2">
      <button type="button" data-testid="no-answer-interrupt" :disabled="!sessionId" :class="CHAT_SECONDARY_BUTTON" @click="interrupt">Interrupt (Esc)</button>
      <button type="button" data-testid="no-answer-stop" :disabled="!sessionId" :class="CHAT_SECONDARY_BUTTON" @click="ask('stop')">Stop</button>
      <button type="button" data-testid="no-answer-restart" :disabled="!canRestart(session) || !!restarting" :class="CHAT_SECONDARY_BUTTON" @click="ask('restart')">Start again</button>
    </span>
  </div>
  <DeleteModal :show="confirmOpen" :title="copy.title" :message="copy.message" :confirm-label="copy.confirmLabel"
               @close="confirmOpen = false" @confirm="confirmAction">
    <template #icon><SessionActionIcon :action="confirming" /></template>
  </DeleteModal>
</template>
