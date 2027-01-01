// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * What a workspace's agent terminal showed: the question waiting there, and the
 * last screen of an agent that stopped.
 *
 * Asked for on its own, never read from the workspace: only who may open the
 * terminal gets it. Asked again while it is shown, so that it leaves the page
 * once it is gone or the right to it is.
 */

import { computed, onScopeDispose, ref, watch } from 'vue'
import * as api from '../api'
import { useEventBus } from '../useEventBus'
import { isSessionLive } from './useMachineFormat'
import { terminalPath } from './useTerminalView'

export const ASKING_POLL = 10_000
export const SCREEN_POLL = 30_000
// The last screen can arrive after the agent is seen gone: looked for again
// after each of these.
export const AFTER_STOP = [3_000, 10_000, 30_000]

/**
 * @param {object} deps refs: `workspaceId`, `asking` (a question waits in the
 *   terminal) and, for a page that shows the last screen, `connected`; in
 *   tests, the API function and the stream of the account's events.
 */
export function useTerminalText({
  workspaceId,
  asking,
  connected,
  getTerminalText = (id) => api.getTerminalText(id),
  accountEvents = () => useEventBus(undefined, { buffer: false }),
}) {
  const text = ref({})
  let timer
  let run = 0

  const stopped = () => connected !== undefined && connected.value === false

  async function load(later = []) {
    clearTimeout(timer)
    const mine = ++run
    const id = workspaceId.value
    if (!id || (!asking.value && !stopped())) {
      text.value = {}
      return
    }
    let got = {}
    let away = false
    try {
      got = (await getTerminalText(id)) || {}
    } catch (err) {
      // A refusal takes the text with it; a server that did not answer says
      // nothing about it.
      away = !(err?.status >= 400 && err.status < 500)
      if (away && mine === run) got = text.value
    }
    if (mine !== run) return
    text.value = got
    let [wait, ...rest] = later
    if (asking.value) wait = ASKING_POLL
    else if (got.screen || away) wait = SCREEN_POLL
    if (wait) timer = setTimeout(() => load(rest), wait)
  }

  watch(
    () => [workspaceId.value, asking.value, connected?.value],
    ([id, , up], [wasId, , wasUp] = []) => {
      // Never one workspace's text under another's name.
      if (id !== wasId) text.value = {}
      load(wasUp === true && up === false ? AFTER_STOP : [])
    },
    { immediate: true },
  )

  // An agent that failed before it connected changes nothing watched above:
  // the end of its session is what says there is a screen to read.
  if (connected !== undefined) {
    const bus = accountEvents()
    bus.onEvent((event) => {
      const status = event?.type === 'session.updated' ? event.payload?.status : ''
      if (status && !isSessionLive(status) && stopped()) load(AFTER_STOP)
    })
    bus.connect()
    onScopeDispose(() => bus.disconnect())
  }

  onScopeDispose(() => {
    run++
    clearTimeout(timer)
  })

  const question = computed(() => (asking.value ? text.value.question || '' : ''))
  const screen = computed(() => (stopped() ? text.value.screen || '' : ''))
  const screenAt = computed(() => (screen.value ? text.value.screenAt : null))

  // The terminal the shown question waits in.
  const questionPath = computed(() => (question.value ? terminalPath({ id: text.value.questionSessionId }) : ''))

  return { question, questionPath, screen, screenAt }
}
