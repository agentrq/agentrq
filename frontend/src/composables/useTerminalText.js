// Copyright 2026 Contextual, Inc. https://agentrq.com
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

export const ASKING_POLL = 10_000
export const SCREEN_POLL = 30_000
// The last screen can arrive a moment after the agent is seen gone.
export const AFTER_STOP = 3_000

/**
 * @param {object} deps refs: `workspaceId`, `asking` (a question waits in the
 *   terminal) and, for a page that shows the last screen, `connected`; in
 *   tests, the API function.
 */
export function useTerminalText({
  workspaceId,
  asking,
  connected,
  getTerminalText = (id) => api.getTerminalText(id),
}) {
  const text = ref({})
  let timer
  let run = 0

  const stopped = () => connected !== undefined && connected.value === false

  async function load(again = 0) {
    clearTimeout(timer)
    const mine = ++run
    const id = workspaceId.value
    if (!id || (!asking.value && !stopped())) {
      text.value = {}
      return
    }
    let got = {}
    try {
      got = (await getTerminalText(id)) || {}
    } catch {
      // Nothing to show: the page still says where the question waits.
    }
    if (mine !== run) return
    text.value = got
    const wait = asking.value ? ASKING_POLL : got.screen ? SCREEN_POLL : again
    if (wait) timer = setTimeout(load, wait)
  }

  watch(
    () => [workspaceId.value, asking.value, connected?.value],
    ([id, , up], [wasId, , wasUp] = []) => {
      // Never one workspace's text under another's name.
      if (id !== wasId) text.value = {}
      load(wasUp === true && up === false ? AFTER_STOP : 0)
    },
    { immediate: true },
  )

  onScopeDispose(() => {
    run++
    clearTimeout(timer)
  })

  const question = computed(() => (asking.value ? text.value.question || '' : ''))
  const screen = computed(() => (stopped() ? text.value.screen || '' : ''))
  const screenAt = computed(() => (screen.value ? text.value.screenAt : null))

  return { question, screen, screenAt }
}
