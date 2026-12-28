// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * Starting the agent a task names when it is not running here. It starts on
 * the machine of an agent already running for the workspace, else the one
 * this workspace last launched on (or the only one online); with none of
 * those the person is asked, since guessing starts an agent on the wrong
 * computer. An agent already starting is left to start: the launch gate
 * would refuse a second, and the wait is the same.
 */

import { computed, ref, watch } from 'vue'
import * as api from '../api'
import { launchStart } from './useAgentLaunch'
import { CLAUDE_CODE, agentTitle, isAgentAttached } from './useAgentPicker'
import { useAcpRegistry } from './useAcpRegistry'
import { launchTerminalSize } from './useLaunchTerminalSize'
import { isSessionLive } from './useMachineFormat'
import { heldMachine, launchableMachines } from './useWorkspaceAgentLaunch'

/**
 * Starts `agent` for the workspace unless it runs or is starting there.
 * Resolves to `{ state }`: running, starting, or ask, with the `reason` to
 * show when the person has to start it themselves.
 */
export async function startTaskAgent(workspace, agent, deps = {}) {
  const {
    // Read when called, so a test's partial mock of the API never trips here.
    fetchSessions = (...a) => api.fetchWorkspaceSessions(...a),
    fetchMachines = () => api.fetchMachines(),
    launchAgent = (...a) => api.launchAgent(...a),
    terminalSize = launchTerminalSize,
    registry = useAcpRegistry().agents.value,
  } = deps
  if (!workspace?.id || !agent || isAgentAttached(workspace, agent)) return { state: 'running' }
  const name = agentTitle(agent, registry)
  try {
    const live = (await fetchSessions(workspace.id)).filter((s) => isSessionLive(s.status))
    if (live.some((s) => s.agent === agent)) return { state: 'starting' }
    const machines = (await fetchMachines())?.machines ?? []
    const online = launchableMachines(machines)
    const beside = live.find((s) => online.some((m) => m.id === s.machineId))
    const machineId = beside?.machineId || launchStart(workspace.id, online).machineId
    if (!machineId) {
      const confirm = !online.length && heldMachine(machines)
      return { state: 'ask', reason: confirm ? `Confirm your machine on its page, then start ${name}.` : `Pick a machine to start ${name} on.` }
    }
    const kind = agent === CLAUDE_CODE.id ? 'claude-code' : 'acp-gateway'
    const { cols, rows } = await terminalSize()
    await launchAgent(workspace.id, { machineId, kind, agent: kind === 'acp-gateway' ? agent : '', cols, rows })
    return { state: 'starting' }
  } catch (e) {
    return { state: 'ask', reason: e?.message || `Could not start ${name}.` }
  }
}

/**
 * A task's agent as its page shows it while that agent is not running here:
 * waiting (with a way to start it), starting, or asking the person to; ''
 * while it runs, or when the task names none.
 */
export function useTaskAgentStart({ workspace, agent, start = startTaskAgent, fetchSessions = (...a) => api.fetchWorkspaceSessions(...a) }) {
  const state = ref('')
  const reason = ref('')
  const registry = useAcpRegistry().agents
  const missing = computed(() => !!workspace()?.id && !!agent() && !isAgentAttached(workspace(), agent()))
  const name = computed(() => agentTitle(agent(), registry.value))

  // Whether it is on its way already, read once as the agent goes missing.
  async function look() {
    reason.value = ''
    if (!missing.value) {
      state.value = ''
      return
    }
    state.value = 'waiting'
    try {
      const sessions = await fetchSessions(workspace().id)
      if (missing.value && sessions.some((s) => s.agent === agent() && isSessionLive(s.status))) state.value = 'starting'
    } catch {
      // Unknown is waiting: Start says the rest.
    }
  }

  async function startNow() {
    state.value = 'starting'
    reason.value = ''
    const result = await start(workspace(), agent())
    if (!missing.value) return
    state.value = result.state === 'ask' ? 'ask' : 'starting'
    reason.value = result.reason ?? ''
  }

  watch(missing, look, { immediate: true })
  return { state, reason, name, start: startNow }
}
