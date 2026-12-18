// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

import { describe, expect, it, vi } from 'vitest'

import { prefetchPages } from '../src/utils/prefetchPages'
import { mainPages } from '../src/app'

// A window whose idle callback, or timer, runs only when the test says so.
function fakeWindow({ navigator = {}, idle = true } = {}) {
  const queued = []
  const win = { navigator, setTimeout: vi.fn((fn) => queued.push(fn)) }
  if (idle) win.requestIdleCallback = vi.fn((fn) => queued.push(fn))
  return { win, run: () => queued.splice(0).forEach((fn) => fn()) }
}

describe('prefetchPages', () => {
  it('fetches every page once the browser is idle, and not before', () => {
    const { win, run } = fakeWindow()
    const loaders = [vi.fn(() => Promise.resolve()), vi.fn(() => Promise.resolve())]

    expect(prefetchPages(loaders, { win })).toBe(true)
    expect(win.requestIdleCallback).toHaveBeenCalledWith(expect.any(Function), { timeout: 2000 })
    expect(loaders[0]).not.toHaveBeenCalled()

    run()
    expect(loaders[0]).toHaveBeenCalledOnce()
    expect(loaders[1]).toHaveBeenCalledOnce()
  })

  // Safari has no requestIdleCallback.
  it('waits a fixed delay where there is no idle callback', () => {
    const { win, run } = fakeWindow({ idle: false })
    const load = vi.fn(() => Promise.resolve())

    expect(prefetchPages([load], { win, delayMs: 50 })).toBe(true)
    expect(win.setTimeout).toHaveBeenCalledWith(expect.any(Function), 50)
    run()
    expect(load).toHaveBeenCalledOnce()
  })

  // Opening the page fetches it again, and reports a failure then.
  it('keeps a failed fetch silent', async () => {
    const { win, run } = fakeWindow()
    const failed = Promise.reject(new Error('Failed to fetch dynamically imported module'))
    const load = vi.fn(() => failed)
    const after = vi.fn(() => Promise.resolve())

    prefetchPages([load, after], { win })
    run()
    await expect(failed.catch(() => 'handled')).resolves.toBe('handled')
    expect(after).toHaveBeenCalledOnce()
  })

  it('leaves it to a service worker that already holds every file', () => {
    const { win } = fakeWindow({ navigator: { serviceWorker: { controller: {} } } })
    const load = vi.fn()

    expect(prefetchPages([load], { win })).toBe(false)
    expect(win.requestIdleCallback).not.toHaveBeenCalled()
  })

  it('fetches nothing when the browser asks to save data', () => {
    const { win } = fakeWindow({ navigator: { serviceWorker: { controller: null }, connection: { saveData: true } } })

    expect(prefetchPages([vi.fn()], { win })).toBe(false)
    expect(win.requestIdleCallback).not.toHaveBeenCalled()
  })

  it('uses the real window by default', () => {
    const idle = vi.fn()
    vi.stubGlobal('requestIdleCallback', idle)
    try {
      expect(prefetchPages([])).toBe(!navigator.serviceWorker?.controller)
    } finally {
      vi.unstubAllGlobals()
    }
  })
})

describe('mainPages', () => {
  it('are the Workspaces, Task list and Task detail pages', async () => {
    const names = (await Promise.all(mainPages.map((load) => load()))).map((m) => m.default.__name)
    expect(names).toEqual(['WorkspaceView', 'TaskListView', 'TaskDetailView'])
  })
})
