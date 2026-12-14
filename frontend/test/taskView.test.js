// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/** Board or list, the last pick in the task view switcher, where this browser keeps it. */

import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'

const load = async () => (await import('../src/composables/useTaskView')).useTaskView

describe('useTaskView', () => {
  beforeEach(() => {
    vi.resetModules()
    localStorage.clear()
  })
  afterEach(() => {
    vi.unstubAllGlobals()
  })

  it('is the list unless this browser kept the board', async () => {
    expect((await load())().prefersBoard.value).toBe(false)
    vi.resetModules()
    localStorage.setItem('agentrq:tasks:view', 'kanban')
    expect((await load())().prefersBoard.value).toBe(true)
  })

  it('keeps the board, and forgets it on picking a list', async () => {
    const { prefersBoard, rememberBoard } = (await load())()
    rememberBoard(true)
    expect(prefersBoard.value).toBe(true)
    expect(localStorage.getItem('agentrq:tasks:view')).toBe('kanban')
    rememberBoard(false)
    expect(prefersBoard.value).toBe(false)
    expect(localStorage.getItem('agentrq:tasks:view')).toBeNull()
  })

  it('still follows the pick where storage is refused', async () => {
    const refused = { getItem() { throw new Error('denied') }, setItem() { throw new Error('denied') }, removeItem() {} }
    vi.stubGlobal('localStorage', refused)
    const { prefersBoard, rememberBoard } = (await load())(refused)
    expect(prefersBoard.value).toBe(false)
    rememberBoard(true)
    expect(prefersBoard.value).toBe(true)
  })

  it('works with no storage at all', async () => {
    vi.stubGlobal('localStorage', undefined)
    const { prefersBoard, rememberBoard } = (await load())(null)
    expect(prefersBoard.value).toBe(false)
    rememberBoard(true)
    rememberBoard(false)
    expect(prefersBoard.value).toBe(false)
  })
})
