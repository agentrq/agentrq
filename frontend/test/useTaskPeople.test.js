// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

import { describe, it, expect, vi, beforeEach } from 'vitest'
import { effectScope, ref } from 'vue'
import { fetchUser, getTaskPeople } from '../src/api'
import { useTaskPeople } from '../src/composables/useTaskPeople'

vi.mock('../src/api', () => ({ fetchUser: vi.fn(), getTaskPeople: vi.fn() }))

const flushPromises = () => new Promise((resolve) => setTimeout(resolve))

const taskBy = (id, ...writers) => ({ id, workspaceId: 'ws1', messages: writers.map((byUserId) => ({ byUserId })) })

beforeEach(() => {
  fetchUser.mockReset().mockResolvedValue({ id: 'me' })
  getTaskPeople.mockReset()
})

describe('useTaskPeople', () => {
  it('asks again on the next task after a read that failed', async () => {
    getTaskPeople.mockRejectedValueOnce(new Error('away')).mockResolvedValue({ people: [{ id: 'u2', name: 'Ada' }] })
    const task = ref(taskBy('t1', 'u2'))
    const scope = effectScope()
    const { otherPerson } = scope.run(() => useTaskPeople(task, ref([])))
    await flushPromises()
    expect(otherPerson('u2').name).toBe('Member')

    task.value = taskBy('t2', 'u2')
    await flushPromises()

    expect(otherPerson('u2').name).toBe('Ada')
    scope.stop()
  })

  it('names only the owner of a task shown in a page mode, and asks for no names', async () => {
    const owner = ref(null)
    const scope = effectScope()
    const { otherPerson } = scope.run(() => useTaskPeople(ref(taskBy('t1', 'u2', 'u3')), ref([]), { inMode: ref(true), owner }))
    await flushPromises()
    expect(otherPerson('u2').name).toBe('Member')

    owner.value = { userId: 'u2', name: 'Ada', picture: 'a.png' }

    expect(otherPerson('u2')).toEqual({ name: 'Ada', picture: 'a.png' })
    expect(otherPerson('u3').name).toBe('Member')
    expect(getTaskPeople).not.toHaveBeenCalled()
    scope.stop()
  })

  it('asks for the names once the task turns out to be one\'s own', async () => {
    getTaskPeople.mockResolvedValue({ people: [{ id: 'u2', name: 'Ada' }] })
    const inMode = ref(true)
    const scope = effectScope()
    const { otherPerson } = scope.run(() => useTaskPeople(ref(taskBy('t1', 'u2')), ref([]), { inMode, owner: ref(null) }))
    await flushPromises()

    inMode.value = false
    await flushPromises()

    expect(otherPerson('u2').name).toBe('Ada')
    scope.stop()
  })
})
