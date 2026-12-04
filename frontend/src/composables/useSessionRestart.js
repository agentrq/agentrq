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

/** How long a restart waits between stopping and starting. */
export const RESTART_DELAY_SECONDS = 10

const second = () => new Promise((resolve) => setTimeout(resolve, 1000))

/** Whether a session names everything a restart needs to start it again. */
export function canRestart(session) {
  // A sign-in starts again from the agent's sign-in methods, which name the login.
  return Boolean(session?.id && session.workspaceId && session.machineId && session.kind && session.kind !== 'acp-login')
}

/**
 * @param {object} [deps] the API functions and the one-second wait, swapped in tests
 */
export function useSessionRestart(deps = {}) {
  const {
    killSession = (...a) => api.killSession(...a),
    launchAgent = (...a) => api.launchAgent(...a),
    recordTelemetry = (...a) => api.recordTelemetry(...a),
    measureTerminalSize = launchTerminalSize,
    wait = second,
  } = deps

  // The session being restarted, and the seconds left before it starts again.
  const session = ref(null)
  const countdown = ref(0)
  const error = ref('')
  let gone = false

  // A page left mid-countdown starts nothing: nobody is there to see it.
  onUnmounted(() => {
    gone = true
  })

  /** Answers the new session, or null with `error` set. */
  async function restart(target) {
    if (session.value || !canRestart(target)) return null
    session.value = target
    error.value = ''
    try {
      await killSession(target.id)
      for (let left = RESTART_DELAY_SECONDS; left > 0; left--) {
        countdown.value = left
        await wait()
        if (gone) return null
      }
      countdown.value = 0
      const { workspaceId, machineId, kind } = target
      const { cols, rows } = await measureTerminalSize()
      const created = await launchAgent(workspaceId, {
        machineId,
        kind,
        cols,
        rows,
        ...launchParamsPayload(kind, restartParams(target)),
      })
      if (created?.session) {
        recordTelemetry(api.TELEMETRY_UI_SESSION_RESTART, workspaceId)
        return created.session
      }
      error.value = 'Failed to restart the session'
      return null
    } catch (e) {
      error.value = e?.message || 'Failed to restart the session'
      return null
    } finally {
      session.value = null
      countdown.value = 0
    }
  }

  return { session, countdown, error, restart }
}

/**
 * What a session starts again with: what its workspace last launched its kind
 * with, but its own agent. A workspace may run several gateway agents, and the
 * last launch may have been another; that one's model would not be this one's.
 */
export function restartParams({ kind, workspaceId, agent }) {
  const params = initialParams(kind, workspaceId)
  if (kind !== 'acp-gateway' || !agent || params.agent === agent) return params
  return { ...params, agent, model: '', effort: '' }
}

/** What a Restart button says: its name, then the countdown, then that it is starting. */
export function restartLabel(restarting, countdown) {
  if (!restarting) return 'Restart'
  return countdown ? `Restarting in ${countdown}` : 'Restarting…'
}
