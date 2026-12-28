// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

import { describe, it, expect, vi } from 'vitest'
import {
  useMachines,
  mergeMachine,
  applyMachineEvent,
  applySessionEventToMachines,
} from '../src/composables/useMachines.js'
import { startPageAccount } from '../src/utils/pageAccount.js'

const machine = (over = {}) => ({
  id: 'm1',
  name: 'rpi',
  os: 'linux',
  arch: 'arm64',
  online: true,
  sessions: 0,
  ...over,
})

function harness(over = {}) {
  const fetchMachines = vi.fn().mockResolvedValue({ machines: [machine()] })
  const createEnrolmentCode = vi.fn().mockResolvedValue({ code: 'ABCD-EFGH', expiresAt: 'later' })
  const serverOrigin = vi.fn().mockResolvedValue('https://agentrq.example')
  const fetchUser = vi.fn().mockResolvedValue({ id: 'u1', appOrigins: ['https://agentrq.example'] })
  return {
    fetchMachines,
    createEnrolmentCode,
    serverOrigin,
    m: useMachines({ fetchMachines, createEnrolmentCode, serverOrigin, fetchUser, ...over }),
  }
}

describe('mergeMachine', () => {
  // A heartbeat carries metrics and nothing else. Replacing would blank the
  // name, the OS and everything else the list had, on every heartbeat.
  it('keeps what a partial update does not mention', () => {
    const merged = mergeMachine(machine(), { id: 'm1', metrics: { cpuPercent: 4 } })
    expect(merged.name).toBe('rpi')
    expect(merged.metrics.cpuPercent).toBe(4)
  })

  it('refuses to merge one machine into another', () => {
    const current = machine()
    expect(mergeMachine(current, { id: 'm2', name: 'other' })).toBe(current)
  })

  it('handles an update with no machine and a machine with no update', () => {
    expect(mergeMachine(machine(), {})).toEqual(machine())
    expect(mergeMachine(null, { id: 'm1' })).toBeNull()
  })

  it('ignores fields that carry nothing', () => {
    const merged = mergeMachine(machine(), { id: 'm1', name: null, os: undefined, arch: 'x86' })
    expect(merged.name).toBe('rpi')
    expect(merged.os).toBe('linux')
    expect(merged.arch).toBe('x86')
  })
})

describe('applyMachineEvent', () => {
  it('folds an update into the right row', () => {
    const list = [machine(), machine({ id: 'm2', name: 'other' })]
    const next = applyMachineEvent(list, {
      type: 'machine.updated',
      payload: { id: 'm2', metrics: { cpuPercent: 9 } },
    })
    expect(next[0].metrics).toBeUndefined()
    expect(next[1].metrics.cpuPercent).toBe(9)
  })

  // A row built from a fragment would be a machine with no name. The next load
  // has the whole thing.
  it('ignores a machine the page has never heard of', () => {
    const list = [machine()]
    expect(applyMachineEvent(list, { type: 'machine.updated', payload: { id: 'ghost' } })).toEqual(list)
  })

  it('ignores anything that is not a machine update', () => {
    const list = [machine()]
    expect(applyMachineEvent(list, { type: 'task.updated', payload: { id: 'm1' } })).toBe(list)
    expect(applyMachineEvent(list, { type: 'machine.updated' })).toBe(list)
    expect(applyMachineEvent(list, undefined)).toBe(list)
  })
})

describe('applySessionEventToMachines', () => {
  it('steps the count up when an agent starts', () => {
    const next = applySessionEventToMachines(
      [machine({ sessions: 1 })],
      { type: 'session.updated', payload: { id: 's1', machineId: 'm1', status: 'running' } },
      false
    )
    expect(next[0].sessions).toBe(2)
  })

  it('steps it down when one ends', () => {
    const next = applySessionEventToMachines(
      [machine({ sessions: 2 })],
      { type: 'session.updated', payload: { id: 's1', machineId: 'm1', status: 'exited' } },
      true
    )
    expect(next[0].sessions).toBe(1)
  })

  // A second "running" report for a session that was already running would
  // otherwise count the same agent twice.
  it('does not count the same agent twice', () => {
    const list = [machine({ sessions: 1 })]
    const next = applySessionEventToMachines(
      list,
      { type: 'session.updated', payload: { id: 's1', machineId: 'm1', status: 'running' } },
      true
    )
    expect(next).toBe(list)
  })

  it('leaves every other machine alone', () => {
    const next = applySessionEventToMachines(
      [machine({ sessions: 1 }), machine({ id: 'm2', sessions: 5 })],
      { type: 'session.updated', payload: { id: 's1', machineId: 'm1', status: 'running' } },
      false
    )
    expect(next[0].sessions).toBe(2)
    expect(next[1].sessions).toBe(5)
  })

  it('never goes below zero', () => {
    const next = applySessionEventToMachines(
      [machine({ sessions: 0 })],
      { type: 'session.updated', payload: { id: 's1', machineId: 'm1', status: 'exited' } },
      true
    )
    expect(next[0].sessions).toBe(0)
  })

  it('counts from zero for a machine that has never had a count', () => {
    const next = applySessionEventToMachines(
      [{ id: 'm1' }],
      { type: 'session.updated', payload: { id: 's1', machineId: 'm1', status: 'running' } },
      false
    )
    expect(next[0].sessions).toBe(1)
  })

  it('ignores anything that is not a session update', () => {
    const list = [machine()]
    expect(applySessionEventToMachines(list, { type: 'machine.updated' }, false)).toBe(list)
    expect(applySessionEventToMachines(list, { type: 'session.updated', payload: {} }, false)).toBe(list)
    // A sign-in is no agent, so no machine counts it.
    const signIn = { type: 'session.updated', payload: { id: 's1', machineId: 'm1', status: 'running', kind: 'acp-login' } }
    expect(applySessionEventToMachines(list, signIn, false)).toBe(list)
    expect(applySessionEventToMachines(list, undefined, false)).toBe(list)
  })
})

describe('useMachines', () => {
  it('loads the list', async () => {
    const h = harness()
    await h.m.load()
    expect(h.m.machines.value).toHaveLength(1)
    expect(h.m.loading.value).toBe(false)
    expect(h.m.error.value).toBe('')
  })

  it('re-reads quietly when asked, so a refresh does not blank the page', async () => {
    let resolve
    const h = harness()
    h.fetchMachines.mockImplementationOnce(() => Promise.resolve({ machines: [] }))
    await h.m.load()
    h.fetchMachines.mockImplementation(() => new Promise((r) => { resolve = r }))
    const pending = h.m.load({ quiet: true })
    expect(h.m.loading.value).toBe(false)
    resolve({ machines: [] })
    await pending
    expect(h.m.machines.value).toEqual([])
  })

  it('says what went wrong rather than showing an empty page', async () => {
    const h = harness({ fetchMachines: vi.fn().mockRejectedValue(new Error('server is down')) })
    await h.m.load()
    expect(h.m.error.value).toBe('server is down')
    expect(h.m.loading.value).toBe(false)
  })

  it('falls back to a message when the failure has none', async () => {
    const h = harness({ fetchMachines: vi.fn().mockRejectedValue({}) })
    await h.m.load()
    expect(h.m.error.value).toBe('Failed to load machines')
  })

  it('copes with a response carrying no machines', async () => {
    const h = harness({ fetchMachines: vi.fn().mockResolvedValue({}) })
    await h.m.load()
    expect(h.m.machines.value).toEqual([])
  })

  it('asks for an enrolment code and can put it away', async () => {
    const h = harness()
    const code = await h.m.requestCode()
    expect(code.code).toBe('ABCD-EFGH')
    expect(h.m.enrolmentCode.value.code).toBe('ABCD-EFGH')
    h.m.dismissCode()
    expect(h.m.enrolmentCode.value).toBeNull()
  })

  // On the desktop build the page's own origin is `app://`, which no daemon
  // could ever reach. Printing it would hand somebody a command that cannot
  // work and no clue why.
  it('builds the command against the server, not the page', async () => {
    const h = harness()
    expect(h.m.enrolCommand.value).toBe('')
    await h.m.requestCode()
    expect(h.m.enrolCommand.value).toBe(
      'agentrqd enroll --server https://agentrq.example --code ABCD-EFGH'
    )
    expect(h.serverOrigin).toHaveBeenCalled()
    h.m.dismissCode()
    expect(h.m.enrolCommand.value).toBe('')
  })

  // At the home region's address with no region, the daemon still gets the
  // region's own, which is the account's wherever the bare one points later.
  it('enrols with the region\'s own address in a region', async () => {
    const h = harness({
      serverOrigin: vi.fn().mockResolvedValue('https://app.example.com'),
      fetchUser: vi.fn().mockResolvedValue({ region: { id: 'us', name: 'United States', appUrl: 'https://us.app.example.com/team' } }),
    })
    await h.m.requestCode()
    expect(h.m.enrolCommand.value).toBe('agentrqd enroll --server https://us.app.example.com --code ABCD-EFGH')
  })

  it('enrols with the server it talks to when the user can\'t be read', async () => {
    const h = harness({ fetchUser: vi.fn().mockRejectedValue(new Error('offline')) })
    await h.m.requestCode()
    expect(h.m.enrolCommand.value).toBe('agentrqd enroll --server https://agentrq.example --code ABCD-EFGH')
  })

  it('still shows the code when the address could not be resolved', async () => {
    const h = harness({ serverOrigin: vi.fn().mockResolvedValue('') })
    await h.m.requestCode()
    expect(h.m.enrolCommand.value).toContain('ABCD-EFGH')
  })

  it('reports a code that could not be minted', async () => {
    const h = harness({ createEnrolmentCode: vi.fn().mockRejectedValue(new Error('rate limited')) })
    expect(await h.m.requestCode()).toBeNull()
    expect(h.m.error.value).toBe('rate limited')
  })

  it('falls back to a message when minting fails silently', async () => {
    const h = harness({ createEnrolmentCode: vi.fn().mockRejectedValue({}) })
    await h.m.requestCode()
    expect(h.m.error.value).toBe('Failed to create an enrolment code')
  })

  // A new daemon announces itself the moment it connects, but every machine
  // also sends machine.updated on each heartbeat. So an unknown id is checked:
  // it is the one just enrolled only if a re-read lists it and the read taken
  // when the code was minted did not.
  it('hands over a machine enrolled while the code is on screen', async () => {
    const onEnrolled = vi.fn()
    const h = harness({ onEnrolled })
    await h.m.load()
    await h.m.requestCode()
    h.fetchMachines.mockResolvedValue({ machines: [machine(), machine({ id: 'm2' })] })
    await h.m.handleEvent({ type: 'machine.updated', payload: { id: 'm2', version: '0.9.3' } })
    expect(onEnrolled).toHaveBeenCalledWith('m2')
    expect(h.m.enrolmentCode.value).toBeNull()
    expect(h.m.machines.value).toHaveLength(2)
  })

  it('does not hand over a listed machine, or any machine with no code on screen', async () => {
    const onEnrolled = vi.fn()
    const h = harness({ onEnrolled })
    await h.m.load()
    h.m.handleEvent({ type: 'machine.updated', payload: { id: 'm2' } })
    await h.m.requestCode()
    h.m.handleEvent({ type: 'machine.updated', payload: { id: 'm1', version: '0.9.3' } })
    h.m.handleEvent({ type: 'machine.updated', payload: {} })
    expect(onEnrolled).not.toHaveBeenCalled()
    expect(h.m.enrolmentCode.value).not.toBeNull()
    expect(h.m.machines.value[0].version).toBe('0.9.3')
  })

  // The first load failed, so the list is empty: an existing machine's
  // heartbeat must not be taken for the enrolment.
  it("stays put for an existing machine's heartbeat when the first load failed", async () => {
    const onEnrolled = vi.fn()
    const h = harness({ onEnrolled })
    h.fetchMachines.mockRejectedValueOnce(new Error('down'))
    await h.m.load()
    expect(h.m.machines.value).toEqual([])
    await h.m.requestCode()
    await h.m.handleEvent({ type: 'machine.updated', payload: { id: 'm1', metrics: {} } })
    expect(onEnrolled).not.toHaveBeenCalled()
    expect(h.m.enrolmentCode.value).not.toBeNull()
    expect(h.m.machines.value).toHaveLength(1)
  })

  // Still loading: the list is empty, and the code's own read lists it.
  it("stays put for an existing machine's heartbeat while the list is loading", async () => {
    const onEnrolled = vi.fn()
    const h = harness({ onEnrolled })
    await h.m.requestCode()
    h.m.machines.value = []
    await h.m.handleEvent({ type: 'machine.updated', payload: { id: 'm1', metrics: {} } })
    expect(onEnrolled).not.toHaveBeenCalled()
    expect(h.m.enrolmentCode.value).not.toBeNull()
  })

  // Enrolled from another tab before this code was minted: in the baseline.
  it('stays put for a machine enrolled elsewhere before the code', async () => {
    const onEnrolled = vi.fn()
    const h = harness({ onEnrolled })
    await h.m.load()
    h.fetchMachines.mockResolvedValue({ machines: [machine(), machine({ id: 'm3' })] })
    await h.m.requestCode()
    h.m.machines.value = [machine()]
    await h.m.handleEvent({ type: 'machine.updated', payload: { id: 'm3' } })
    expect(onEnrolled).not.toHaveBeenCalled()
    expect(h.m.machines.value).toHaveLength(2)
  })

  it('stays put for an unknown id the re-read does not list', async () => {
    const onEnrolled = vi.fn()
    const h = harness({ onEnrolled })
    await h.m.load()
    await h.m.requestCode()
    await h.m.handleEvent({ type: 'machine.updated', payload: { id: 'm4' } })
    expect(onEnrolled).not.toHaveBeenCalled()
    expect(h.m.enrolmentCode.value).not.toBeNull()
  })

  // With no read at minting there is nothing to tell new from old.
  it('opens nothing when the read at minting failed', async () => {
    const onEnrolled = vi.fn()
    const h = harness({ onEnrolled })
    await h.m.load()
    h.fetchMachines.mockRejectedValueOnce(new Error('down'))
    expect(await h.m.requestCode()).toEqual({ code: 'ABCD-EFGH', expiresAt: 'later' })
    h.fetchMachines.mockResolvedValue({ machines: [machine(), machine({ id: 'm2' })] })
    await h.m.handleEvent({ type: 'machine.updated', payload: { id: 'm2' } })
    expect(onEnrolled).not.toHaveBeenCalled()
    expect(h.m.machines.value).toHaveLength(2)
  })

  it('keeps the code when the re-read fails, and asks again on the next event', async () => {
    const onEnrolled = vi.fn()
    const h = harness({ onEnrolled })
    await h.m.load()
    await h.m.requestCode()
    h.fetchMachines.mockRejectedValueOnce(new Error('down'))
    await h.m.handleEvent({ type: 'machine.updated', payload: { id: 'm2' } })
    expect(onEnrolled).not.toHaveBeenCalled()
    h.fetchMachines.mockResolvedValue({ machines: [machine(), machine({ id: 'm2' })] })
    await h.m.handleEvent({ type: 'machine.updated', payload: { id: 'm2' } })
    expect(onEnrolled).toHaveBeenCalledWith('m2')
  })

  it('reads once for a burst of events about the same id', async () => {
    const onEnrolled = vi.fn()
    const h = harness({ onEnrolled })
    await h.m.load()
    await h.m.requestCode()
    h.fetchMachines.mockClear()
    h.fetchMachines.mockResolvedValue({ machines: [machine(), machine({ id: 'm2' })] })
    const first = h.m.handleEvent({ type: 'machine.updated', payload: { id: 'm2' } })
    await h.m.handleEvent({ type: 'machine.updated', payload: { id: 'm2' } })
    await first
    expect(h.fetchMachines).toHaveBeenCalledTimes(1)
    expect(onEnrolled).toHaveBeenCalledTimes(1)
  })

  // Dismissed (or replaced) while a read was out: its answer is stale.
  it('ignores a read that comes back after the code was put away', async () => {
    const onEnrolled = vi.fn()
    const h = harness({ onEnrolled })
    await h.m.load()
    await h.m.requestCode()
    h.fetchMachines.mockResolvedValue({ machines: [machine(), machine({ id: 'm2' })] })
    const pending = h.m.handleEvent({ type: 'machine.updated', payload: { id: 'm2' } })
    h.m.dismissCode()
    await pending
    expect(onEnrolled).not.toHaveBeenCalled()
    expect(h.m.machines.value).toHaveLength(1)
  })

  it('keeps no baseline from a minting read that lands after the code was put away', async () => {
    const onEnrolled = vi.fn()
    const h = harness({ onEnrolled })
    await h.m.load()
    let resolve
    h.fetchMachines.mockReturnValueOnce(new Promise((r) => (resolve = r)))
    const minting = h.m.requestCode()
    await new Promise((r) => setTimeout(r, 0))
    h.m.dismissCode()
    resolve({ machines: [machine(), machine({ id: 'm9' })] })
    await minting
    expect(h.m.machines.value).toHaveLength(1)
  })

  it('ignores an enrolment when nobody asked to hear about it', async () => {
    const h = harness()
    await h.m.load()
    await h.m.requestCode()
    h.fetchMachines.mockResolvedValue({ machines: [machine(), machine({ id: 'm2' })] })
    await h.m.handleEvent({ type: 'machine.updated', payload: { id: 'm2' } })
    expect(h.m.enrolmentCode.value).toBeNull()
  })

  it('reads an empty answer as no machines', async () => {
    const onEnrolled = vi.fn()
    const h = harness({ onEnrolled })
    h.fetchMachines.mockResolvedValue(null)
    await h.m.requestCode()
    await h.m.handleEvent({ type: 'machine.updated', payload: { id: 'm2' } })
    expect(h.m.machines.value).toEqual([])
    expect(onEnrolled).not.toHaveBeenCalled()
  })

  it('folds live metrics into the row', async () => {
    const h = harness()
    await h.m.load()
    h.m.handleEvent({ type: 'machine.updated', payload: { id: 'm1', metrics: { cpuPercent: 4.4 } } })
    expect(h.m.machines.value[0].metrics.cpuPercent).toBe(4.4)
    expect(h.m.machines.value[0].name).toBe('rpi')
  })

  // The count is stepped rather than assigned, so the page has to remember
  // which sessions it already believes are live.
  it('tracks a session through its whole life without double counting', async () => {
    const h = harness()
    await h.m.load()
    const running = { type: 'session.updated', payload: { id: 's1', machineId: 'm1', status: 'running' } }

    h.m.handleEvent({ type: 'session.updated', payload: { id: 's1', machineId: 'm1', status: 'starting' } })
    expect(h.m.machines.value[0].sessions).toBe(1)

    h.m.handleEvent(running)
    expect(h.m.machines.value[0].sessions).toBe(1)

    h.m.handleEvent({ type: 'session.updated', payload: { id: 's1', machineId: 'm1', status: 'exited' } })
    expect(h.m.machines.value[0].sessions).toBe(0)

    // And an exit reported twice does not go negative.
    h.m.handleEvent({ type: 'session.updated', payload: { id: 's1', machineId: 'm1', status: 'exited' } })
    expect(h.m.machines.value[0].sessions).toBe(0)
  })

  it('ignores a session event with no session on it', async () => {
    const h = harness()
    await h.m.load()
    h.m.handleEvent({ type: 'session.updated', payload: { machineId: 'm1', status: 'running' } })
    expect(h.m.machines.value[0].sessions).toBe(0)
  })

  it('never counts a sign-in as a running agent', async () => {
    const h = harness()
    await h.m.load()
    h.m.handleEvent({ type: 'session.updated', payload: { id: 's9', machineId: 'm1', status: 'running', kind: 'acp-login' } })
    expect(h.m.machines.value[0].sessions).toBe(0)
  })

  // Every dependency defaults to the real API, so a view supplies none.
  it('reaches for the real API when nothing is injected', async () => {
    const m = useMachines()
    await m.load()
    expect(m.error.value).not.toBe('')
  })

  it('ignores an event it does not understand', async () => {
    const h = harness()
    await h.m.load()
    h.m.handleEvent({ type: 'task.updated', payload: {} })
    h.m.handleEvent(undefined)
    expect(h.m.machines.value[0]).toEqual(machine())
  })
})

describe('useMachines on another account', () => {
  // No code is ever on screen there, so a machine its own person adds is
  // taken from its first heartbeat.
  it('reads the list again for a machine it lacks', async () => {
    startPageAccount('ada')
    const h = harness()
    startPageAccount(null)
    await h.m.requestCode()
    expect(h.createEnrolmentCode).not.toHaveBeenCalled()
    await h.m.handleEvent({ type: 'machine.updated', payload: { id: 'm1' } })
    expect(h.m.machines.value.map((m) => m.id)).toEqual(['m1'])
    await h.m.handleEvent({ type: 'machine.updated', payload: { id: 'm1' } })
    expect(h.fetchMachines).toHaveBeenCalledTimes(1)
  })
})
