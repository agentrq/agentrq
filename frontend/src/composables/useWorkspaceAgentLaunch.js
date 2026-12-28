// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * Starting an agent from the workspace, rather than from the machine.
 *
 * `useAgentLaunch` answers "this machine is open — which workspace should it
 * run?". This is the same launch from the other end: the workspace is open and
 * offline, and the question is which machine should run it. The pairing is the
 * same one either way, so the eligibility rules are imported rather than
 * rewritten — two copies of "why can't I launch" would eventually disagree,
 * and the one somebody is reading would be the wrong one.
 *
 * What it deliberately cannot answer is whether an agent is already starting
 * elsewhere: this end knows the workspace, not every machine's sessions, and
 * the window between "launched" and "connected" is invisible from here. The
 * server closes that window (`ActiveSessionForWorkspace`), and a refusal from
 * it is shown as it arrives.
 */

import { ref, computed } from 'vue'
import * as api from '../api'
import {
  KINDS,
  launchParamsPayload,
  launchStart,
  paramsEligibility,
  rememberParams,
  rememberLaunchChoice,
  useAcpGatewaySuggestions,
  useKindParams,
  workspaceEligibility,
} from './useAgentLaunch'
import { launchTerminalSize } from './useLaunchTerminalSize'
import { applyMachineEvent } from './useMachines'
import { isSessionLive, needsServe } from './useMachineFormat'
import { freshReads } from './useStreamReconnect'
import { pageAccount } from '../utils/pageAccount'

/**
 * The machines that could take a session right now.
 *
 * Both flags matter and mean different things: `enabled` is somebody's
 * decision, `online` is whether the daemon is there. A machine failing either
 * is not offered, because the point of this panel is a button that works —
 * the machines page is where a broken machine gets explained and fixed.
 * By name, as the pickers list them.
 */
export function launchableMachines(machines) {
  const nameOf = (m) => String(m.name ?? '')
  return (machines ?? [])
    // A held machine takes no session until it is confirmed on its page.
    .filter((m) => m?.enabled && m?.online && !m.needsConfirmation)
    .sort((a, b) => nameOf(a).localeCompare(nameOf(b), undefined, { numeric: true, sensitivity: 'base' }))
}

/**
 * The machine to bring back when none is online: enabled and down, the one
 * heard from last. Somebody with a machine that restarted is told to start it
 * again, never to set up one they already have.
 */
export function offlineMachineToStart(machines) {
  const seen = (m) => new Date(m.lastSeenAt ?? 0).getTime() || 0
  return (machines ?? []).filter(needsServe).reduce((best, m) => (!best || seen(m) > seen(best) ? m : best), null)
}

/** The machine that is here and waits to be confirmed, if there is one. */
export function heldMachine(machines) {
  return (machines ?? []).find((m) => m?.enabled && m?.online && m.needsConfirmation) ?? null
}

/**
 * Whether a machine has been chosen that can actually run this.
 *
 * Kept apart from the workspace's own eligibility because the fixes are in
 * different places: one is a workspace setting, the other is a machine that is
 * off, and telling somebody to edit a workspace when the answer is "turn a
 * computer on" is how a helpful message wastes an afternoon.
 */
export function machineChoiceEligibility(machineId, machines) {
  const available = launchableMachines(machines)
  if (available.length === 0) {
    const held = heldMachine(machines)
    if (held) {
      // Only the account's own person can confirm it.
      if (pageAccount()) return { ok: false, reason: 'The person whose account this is has to confirm a machine first.' }
      return {
        ok: false,
        reason: 'Confirm your machine on its page before an agent can start there.',
        fix: { label: 'Open its page', to: `/machines/${held.id}` },
      }
    }
    return {
      ok: false,
      reason: 'No machine is online to run an agent on.',
      // Nothing to press where the server would refuse a machine.
      ...(!pageAccount() && { fix: { label: 'Set up a machine', to: '/machines' } }),
    }
  }
  if (!machineId) return { ok: false, reason: 'Pick a machine to run on.' }
  if (!available.some((m) => m.id === machineId)) {
    // The list is live, so the machine chosen a moment ago can go offline
    // while the panel is open. Saying so is better than a launch that fails
    // for a reason the page already knew.
    return { ok: false, reason: 'That machine is no longer online. Pick another one.' }
  }
  return { ok: true }
}

/**
 * The launcher for one workspace.
 *
 * @param {object} deps `workspace` (a ref) plus, in tests, the API functions
 */
export function useWorkspaceAgentLaunch(deps = {}) {
  const {
    workspace,
    // The fork's parent, when the workspace is a fork: its folder is what a
    // fork's is made from, so it decides whether the launch can work.
    parent,
    fetchMachines = api.fetchMachines,
    // Read when called, so a test's partial mock of the API never trips here.
    fetchSessions = (...a) => api.fetchWorkspaceSessions(...a),
    launchAgent = api.launchAgent,
    measureTerminalSize = launchTerminalSize,
    fetchAcpAgents,
    fetchAcpModels,
    registryAgents,
    recordTelemetry,
  } = deps

  const machines = ref([])
  const loading = ref(false)
  const loaded = ref(false)
  const error = ref('')
  const launching = ref(false)
  const reads = freshReads()

  const machineId = ref('')
  const kind = ref(KINDS[0].id)
  const params = useKindParams(kind, () => workspace?.value?.id)

  const { acpAgents, agentsLoaded, acpModels, acpModes, acpCurrentMode, acpAgentState, recheck, modelsLoading, claudeModels, pickAcpAgent, unverifiedAgent } = useAcpGatewaySuggestions({
    kind,
    params,
    getMachineId: () => machineId.value,
    getWorkspaceId: () => workspace?.value?.id,
    ...(fetchAcpAgents ? { fetchAcpAgents } : {}),
    ...(fetchAcpModels ? { fetchAcpModels } : {}),
    ...(registryAgents ? { registryAgents } : {}),
    ...(recordTelemetry ? { recordTelemetry } : {}),
  })

  const available = computed(() => launchableMachines(machines.value))
  const selected = computed(() => available.value.find((m) => m.id === machineId.value) ?? null)

  /**
   * Whether to offer this at all.
   *
   * Only once the machines are known, and only with somewhere to run: an
   * offer that resolves to "you have no machines" looks like a way forward
   * and is not; the page offers to set a machine up instead. Gated on
   * `loaded` so the button does not flicker in and out while the list is
   * arriving.
   */
  const offered = computed(
    () =>
      loaded.value &&
      available.value.length > 0 &&
      !!workspace?.value &&
      !workspace.value.agentConnected
  )

  /**
   * Whether there is no machine to run on at all, once the list is known.
   *
   * Not the opposite of `offered`: that one is also false while an agent is
   * connected, and a page that points somebody at setting up a machine should
   * do so only when they have none.
   */
  const noMachine = computed(() => loaded.value && available.value.length === 0)

  /** The machines this workspace's agents run on, read while one waits. */
  const running = ref([])

  async function lookForAgents() {
    const id = workspace?.value?.id
    if (!id || !heldMachine(machines.value)) return
    const sessions = await fetchSessions(id).catch(() => [])
    running.value = sessions.filter((s) => isSessionLive(s.status)).map((s) => s.machineId)
  }

  /**
   * The one to confirm: where this workspace's agent stays until then, and
   * with none to run on, whichever is waiting.
   */
  const toConfirm = computed(
    () =>
      heldMachine(machines.value.filter((m) => running.value.includes(m.id))) ??
      (noMachine.value ? heldMachine(machines.value) : null)
  )

  /** With none online, the one to start again, if there is one to start. */
  const offlineMachine = computed(() =>
    noMachine.value && !toConfirm.value ? offlineMachineToStart(machines.value) : null
  )

  /**
   * Every reason this launch would be refused, worst first.
   *
   * The machine leads: nothing runs on a machine that is off, whatever the
   * workspace's settings say.
   */
  const blockers = computed(() =>
    [
      machineChoiceEligibility(machineId.value, machines.value),
      workspaceEligibility(workspace?.value, parent?.value ?? null),
      paramsEligibility(kind.value, params.value, acpAgents.value),
    ].filter((e) => !e.ok)
  )

  const canLaunch = computed(() => blockers.value.length === 0 && !launching.value)

  /**
   * Whether one click may start without showing the form: only with a single
   * machine, since several are a choice left to the person (see `load`), and
   * only once the machine's agent list is in, so a consent the agent needs is
   * known before anything starts.
   */
  const canQuickLaunch = computed(
    () => canLaunch.value && available.value.length === 1 && agentsLoaded.value
  )

  /**
   * Load the machines, and preselect one when the choice is obvious.
   *
   * One machine is the common case and picking it saves a step. Several is a
   * real decision and is left to the person, because guessing wrong starts an
   * agent on the wrong computer.
   */
  async function load() {
    loading.value = true
    error.value = ''
    try {
      const data = await reads.read(fetchMachines)
      machines.value = data?.machines ?? []
      if (!machineId.value) {
        const start = launchStart(workspace?.value?.id, launchableMachines(machines.value))
        machineId.value = start.machineId
        if (start.kind) kind.value = start.kind
      }
      loaded.value = true
      // Last: a slow read of the sessions holds nothing else up.
      await lookForAgents()
    } catch (e) {
      error.value = e?.message || 'Failed to load machines'
    } finally {
      loading.value = false
    }
  }

  /**
   * Fold a machine event in, so the page follows a machine coming back.
   *
   * A machine that comes online, or one the list has never seen, reads the
   * list again: that is what preselects it, as a page load would. Anything
   * else, a heartbeat's numbers, is merged in place.
   */
  function handleEvent(event) {
    // A held machine sends no heartbeat: an agent stopped there says so alone.
    if (event?.type === 'session.updated' && running.value.includes(event.payload?.machineId)) return lookForAgents()
    const id = event?.type === 'machine.updated' ? event.payload?.id : ''
    if (!id || !loaded.value) return
    const known = machines.value.find((m) => m.id === id)
    reads.changed()
    // No event says a held machine was confirmed, so it is read again.
    if (!known || known.needsConfirmation || (event.payload.online && !known.online)) return load()
    // One that waits now takes no session: chosen anew, as a page load would,
    // and the sessions read say whether the agent is on it.
    if (event.payload.needsConfirmation) {
      if (machineId.value === id) machineId.value = ''
      return load()
    }
    machines.value = applyMachineEvent(machines.value, event)
  }

  /**
   * Ask the machine to start an agent for this workspace.
   *
   * Resolving means the daemon has been asked, not that anything is running —
   * the session reports its own state, and the folder might not even exist on
   * that machine.
   */
  async function launch() {
    if (!canLaunch.value) return null
    launching.value = true
    error.value = ''
    try {
      const extra = launchParamsPayload(kind.value, params.value, acpAgents.value)

      const { cols, rows } = await measureTerminalSize()
      const created = await launchAgent(workspace.value.id, {
        machineId: machineId.value,
        kind: kind.value,
        cols,
        rows,
        ...extra,
      })
      rememberParams(kind.value, extra)
      rememberLaunchChoice(workspace.value.id, { machineId: machineId.value, kind: kind.value, params: extra })
      return created?.session ?? null
    } catch (e) {
      error.value = e?.message || 'Failed to start the agent'
      return null
    } finally {
      launching.value = false
    }
  }

  return {
    machines,
    available,
    selected,
    loading,
    loaded,
    error,
    launching,
    machineId,
    kind,
    params,
    offered,
    noMachine,
    offlineMachine,
    toConfirm,
    blockers,
    canLaunch,
    canQuickLaunch,
    acpAgents,
    acpModels,
    acpModes,
    acpCurrentMode,
    acpAgentState,
    recheck,
    modelsLoading,
    claudeModels,
    pickAcpAgent,
    unverifiedAgent,
    load,
    launch,
    handleEvent,
  }
}
