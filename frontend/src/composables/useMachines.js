// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * The machines page's state, and the rules it needs.
 *
 * All of it lives here rather than in the view: which machine an event
 * belongs to, what an event may and may not overwrite, and what happens when
 * one arrives for a machine the page has never heard of are all decisions,
 * and decisions in a template are decisions nobody tests.
 */

import { ref, computed } from 'vue'
import * as api from '../api'
import { freshReads } from './useStreamReconnect'
import { enrolOrigin } from '../utils/regions'
import { isSignInSession } from './useMachineFormat'
import { pageAccount } from '../utils/pageAccount'

/**
 * Fold a live update into a machine.
 *
 * Merged rather than replaced, and this is the important part: the events a
 * daemon produces are partial by design — a heartbeat carries metrics and
 * nothing else, a session change carries a status. Replacing would blank the
 * name, the OS and everything else the list had, on every heartbeat.
 */
export function mergeMachine(current, incoming) {
  if (!incoming?.id) return current
  if (!current) return null
  if (current.id !== incoming.id) return current
  const merged = { ...current }
  for (const [key, value] of Object.entries(incoming)) {
    if (value !== undefined && value !== null) merged[key] = value
  }
  return merged
}

/**
 * Apply an event to a list of machines.
 *
 * A machine the list does not have is ignored rather than added: the event
 * carries a fragment, and a row built from a fragment would be a machine with
 * no name. The next load has the whole thing.
 */
export function applyMachineEvent(machines, event) {
  if (event?.type !== 'machine.updated') return machines
  const payload = event.payload
  if (!payload?.id) return machines
  return machines.map((m) => (m.id === payload.id ? mergeMachine(m, payload) : m))
}

/**
 * Apply a session event to a list of machines.
 *
 * Only the count moves. The machines page shows how many agents are on each
 * box, and a session starting or ending is exactly when that number changes —
 * but the event does not carry the new total, so it is stepped rather than
 * assigned, and never below zero.
 */
export function applySessionEventToMachines(machines, event, wasLive) {
  if (event?.type !== 'session.updated') return machines
  const payload = event.payload
  if (!payload?.machineId || isSignInSession(payload)) return machines

  const nowLive = payload.status === 'starting' || payload.status === 'running'
  const delta = (nowLive ? 1 : 0) - (wasLive ? 1 : 0)
  if (delta === 0) return machines

  return machines.map((m) =>
    m.id === payload.machineId ? { ...m, sessions: Math.max(0, (m.sessions ?? 0) + delta) } : m
  )
}

/**
 * The machines list.
 *
 * @param {object} [deps] injected for tests; defaults to the real API
 */
export function useMachines(deps = {}) {
  const {
    fetchMachines = api.fetchMachines,
    createEnrolmentCode = api.createEnrolmentCode,
    serverOrigin = api.serverOrigin,
    fetchUser = api.fetchUser,
    onEnrolled = () => {},
  } = deps

  const machines = ref([])
  const loading = ref(true)
  const error = ref('')
  const enrolmentCode = ref(null)
  // Only the person whose account this is may add a machine to it: the server
  // refuses a code to anyone working on another's. The route guard has read the
  // account before a page is drawn, and switching it reloads the app.
  const mayAdd = !pageAccount()
  const reads = freshReads()
  const origin = ref('')

  // Which sessions this page believes are live, so a session event can step
  // the right machine's count. Without it, a "running" report for a session
  // that was already running would count the same agent twice.
  const liveSessions = new Set()

  /**
   * The command to run on the machine being enrolled.
   *
   * The server address comes from the shell rather than from the page's own
   * origin, because on the desktop build that origin is `app://` — an address
   * no daemon could ever reach. Printing it would give somebody a command that
   * cannot work and no clue why.
   */
  const enrolCommand = computed(() => {
    if (!enrolmentCode.value?.code) return ''
    const server = origin.value || ''
    return `agentrqd enroll --server ${server} --code ${enrolmentCode.value.code}`
  })

  // `quiet` re-reads without the loading line, for a refresh the person did not ask for.
  async function load({ quiet = false } = {}) {
    if (!quiet) loading.value = true
    error.value = ''
    try {
      const data = await reads.read(fetchMachines)
      machines.value = data?.machines ?? []
    } catch (e) {
      error.value = e?.message || 'Failed to load machines'
    } finally {
      loading.value = false
    }
  }

  // The machines that existed when the code was minted, read after minting it.
  // Every machine sends machine.updated on each heartbeat, so an id the list
  // lacks proves nothing — the list may have failed to load, or the machine
  // came from another tab. Only one missing from this read enrolled since.
  // null when that read failed: then nothing is taken for the enrolment.
  let baseline = null
  const checking = new Set()

  async function requestCode() {
    if (!mayAdd) return null
    error.value = ''
    try {
      // The address first: a code shown beside a command with no server in it
      // is a command somebody will copy and then have to debug.
      // In a region, the region's own address: the one with no region may
      // be the home region's today and still not the account's tomorrow.
      origin.value = enrolOrigin(await serverOrigin(), await fetchUser().catch(() => null))
      enrolmentCode.value = await createEnrolmentCode()
    } catch (e) {
      error.value = e?.message || 'Failed to create an enrolment code'
      return null
    }
    const code = enrolmentCode.value
    baseline = null
    try {
      const data = await fetchMachines()
      if (enrolmentCode.value === code) {
        machines.value = data?.machines ?? []
        baseline = new Set(machines.value.map((m) => m.id))
      }
    } catch {
      // The code is still good; it just cannot open the machine by itself.
    }
    return code
  }

  function dismissCode() {
    enrolmentCode.value = null
  }

  // An unknown id while a code is on screen: re-read the list, and open the
  // machine only if it is there now and was not when the code was minted.
  async function checkEnrolled(id) {
    if (checking.has(id)) return
    checking.add(id)
    const code = enrolmentCode.value
    try {
      const list = (await fetchMachines())?.machines ?? []
      if (enrolmentCode.value !== code) return
      machines.value = list
      if (baseline && !baseline.has(id) && list.some((m) => m.id === id)) {
        enrolmentCode.value = null
        onEnrolled(id)
      }
    } catch {
      // The next event for it asks again.
    } finally {
      checking.delete(id)
    }
  }

  function handleEvent(event) {
    if (event?.type === 'machine.updated') {
      const id = event.payload?.id
      // No code is ever on screen where none may be added, so there a machine
      // the account's own person adds is read at its first heartbeat.
      if (id && (enrolmentCode.value || !mayAdd) && !machines.value.some((m) => m.id === id)) {
        return checkEnrolled(id)
      }
      // No event says a held machine was confirmed, so the list is read again.
      const held = machines.value.some((m) => m.id === id && m.needsConfirmation)
      machines.value = applyMachineEvent(machines.value, event)
      reads.changed()
      // Not while a code is on screen: a machine read here would never be
      // noticed as the one that enrolled.
      if (held && !enrolmentCode.value) return load({ quiet: true })
      return
    }
    if (event?.type === 'session.updated') {
      // The id first, and nothing without it. The count is stepped rather than
      // assigned, so an event this page cannot remember having seen would step
      // a number it can never step back — and the machine's agent count would
      // drift upwards for the rest of the session.
      const id = event.payload?.id
      if (!id || isSignInSession(event.payload)) return

      const wasLive = liveSessions.has(id)
      const next = applySessionEventToMachines(machines.value, event, wasLive)
      if (next !== machines.value) reads.changed()
      machines.value = next

      if (event.payload?.status === 'starting' || event.payload?.status === 'running') {
        liveSessions.add(id)
      } else {
        liveSessions.delete(id)
      }
    }
  }

  return {
    machines,
    loading,
    error,
    enrolmentCode,
    enrolCommand,
    mayAdd,
    load,
    requestCode,
    dismissCode,
    handleEvent,
  }
}
