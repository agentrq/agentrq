// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * Restarting an agent's session: one call, which the server answers once the
 * old agent has ended and the new one is on its way.
 *
 * The server does the stopping and the starting, as the old session was
 * started, so that a restart is not taken for a new agent: a stop and then a
 * launch were refused where a limit had been lowered below what runs, after
 * the agent was already gone.
 */

import { ref, onUnmounted } from 'vue'
import * as api from '../api'
import { launchTerminalSize } from './useLaunchTerminalSize'
import { personEpoch } from '../utils/personState'

/** Whether a session names everything a restart needs to start it again. */
export function canRestart(session) {
  return Boolean(session?.id && session.workspaceId && session.machineId && session.kind)
}

/**
 * @param {object} [deps] the API functions and the terminal's size, swapped in
 *   tests; `leaveEnds: false` is told how it went though the page is left
 */
export function useSessionRestart(deps = {}) {
  const {
    restartSession = (...a) => api.restartSession(...a),
    recordTelemetry = (...a) => api.recordTelemetry(...a),
    measureTerminalSize = launchTerminalSize,
    leaveEnds = true,
  } = deps

  // The session being restarted.
  const session = ref(null)
  const error = ref('')
  let gone = false

  // A page left meanwhile is taken nowhere, and told nothing: the restart goes
  // on without it.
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
      const { cols, rows } = await measureTerminalSize()
      // Nothing is stopped yet: somebody signed out meanwhile restarts nothing.
      if (personEpoch() !== epoch) return null
      const created = await restartSession(target.id, { cols, rows })
      if (!created?.session) {
        error.value = 'Failed to restart the session'
        return null
      }
      if (personEpoch() === epoch) recordTelemetry(api.TELEMETRY_UI_SESSION_RESTART, target.workspaceId)
      return over() ? null : created.session
    } catch (e) {
      if (!over()) error.value = e?.message || 'Failed to restart the session'
      return null
    } finally {
      session.value = null
    }
  }

  return { session, error, restart }
}

/** What a Restart button says. */
export function restartLabel(restarting) {
  return restarting ? 'Restarting…' : 'Restart'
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
      message: `${label} stops now and starts again as a new session. ${cutOff}`,
      confirmLabel: 'Restart',
    }
  }
  return {
    title: 'Stop this session',
    message: `${label} stops now. ${cutOff}`,
    confirmLabel: 'Stop',
  }
}
