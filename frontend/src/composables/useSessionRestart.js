// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * Restarting an agent's session: stop it, count down, start it again.
 *
 * Two calls the page already makes, stop and launch, with nothing new on the
 * server or the daemon. The countdown gives the old agent time to end, since
 * a workspace whose agent is still running refuses a launch. It starts the
 * same kind in the same workspace on the same machine, with what that
 * workspace last launched with, as the launch form would open on.
 */

import { ref, onUnmounted } from 'vue'
import * as api from '../api'
import { launchTerminalSize } from './useLaunchTerminalSize'
import { initialParams, launchParamsPayload } from './useAgentLaunch'
import { personEpoch } from '../utils/personState'

/** How long a restart waits between stopping and starting. */
export const RESTART_DELAY_SECONDS = 10

const second = () => new Promise((resolve) => setTimeout(resolve, 1000))

/** Whether a session names everything a restart needs to start it again. */
export function canRestart(session) {
  return Boolean(session?.id && session.workspaceId && session.machineId && session.kind)
}

/**
 * @param {object} [deps] the API functions and the one-second wait, swapped in
 *   tests; `leaveEnds: false` starts the agent again though the page is left
 */
export function useSessionRestart(deps = {}) {
  const {
    killSession = (...a) => api.killSession(...a),
    launchAgent = (...a) => api.launchAgent(...a),
    recordTelemetry = (...a) => api.recordTelemetry(...a),
    measureTerminalSize = launchTerminalSize,
    wait = second,
    leaveEnds = true,
  } = deps

  // The session being restarted, and the seconds left before it starts again.
  const session = ref(null)
  const countdown = ref(0)
  const error = ref('')
  let gone = false

  // A page left mid-countdown starts nothing: nobody is there to see it.
  onUnmounted(() => {
    gone = leaveEnds
  })

  /** Answers the new session, or null with `error` set. */
  async function restart(target) {
    if (session.value || !canRestart(target)) return null
    session.value = target
    error.value = ''
    // Signed out meanwhile, it starts nothing: the session was another person's.
    const epoch = personEpoch()
    const over = () => gone || personEpoch() !== epoch
    try {
      await killSession(target.id)
      for (let left = RESTART_DELAY_SECONDS; left > 0; left--) {
        countdown.value = left
        await wait()
        if (over()) return null
      }
      countdown.value = 0
      const { workspaceId, machineId, kind } = target
      const { cols, rows } = await measureTerminalSize()
      if (over()) return null
      const created = await launchAgent(workspaceId, {
        machineId,
        kind,
        cols,
        rows,
        ...launchParamsPayload(kind, initialParams(kind, workspaceId)),
      })
      if (created?.session) {
        recordTelemetry(api.TELEMETRY_UI_SESSION_RESTART, workspaceId)
        return created.session
      }
      error.value = 'Failed to restart the session'
      return null
    } catch (e) {
      if (!over()) error.value = e?.message || 'Failed to restart the session'
      return null
    } finally {
      session.value = null
      countdown.value = 0
    }
  }

  return { session, countdown, error, restart }
}

/** What a Restart button says: its name, then the countdown, then that it is starting. */
export function restartLabel(restarting, countdown) {
  if (!restarting) return 'Restart'
  return countdown ? `Restarting in ${countdown}` : 'Restarting…'
}

/**
 * What the confirm before a session's Restart or Stop says.
 *
 * Both cut off whatever the agent is doing, and the buttons sit where a click
 * meant for something else lands (#1832), so neither acts on one click.
 *
 * @param {'restart'|'stop'} action
 * @param {string} label the session's name, as the page shows it
 */
export function sessionConfirm(action, label) {
  const cutOff = 'Whatever it is doing is cut off, and its terminal is not kept.'
  if (action === 'restart') {
    return {
      title: 'Restart this session',
      message: `${label} stops now and starts again in ${RESTART_DELAY_SECONDS} seconds as a new session. ${cutOff}`,
      confirmLabel: 'Restart',
    }
  }
  return {
    title: 'Stop this session',
    message: `${label} stops now. ${cutOff}`,
    confirmLabel: 'Stop',
  }
}
