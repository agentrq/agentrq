// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

import { afterEach, describe, expect, it, vi } from 'vitest'

import { registerPanelGuest, usePanelGuest } from '../src/composables/usePanelGuest'

describe('choosing the guest', () => {
  afterEach(() => {
    delete window.agentrq
  })

  it('is whichever the shell declares', () => {
    const native = { mount: vi.fn() }
    const factory = vi.fn(() => native)
    registerPanelGuest('native', factory)
    expect(usePanelGuest({ bridge: { guest: 'native' }, options: { a: 1 } })).toBe(native)
    expect(factory).toHaveBeenCalledWith({ a: 1 })
  })

  it('reads the bridge of the window by default', () => {
    const native = { mount: vi.fn() }
    registerPanelGuest('window', () => native)
    window.agentrq = { sidePanel: { guest: 'window' } }
    expect(usePanelGuest()).toBe(native)
  })

  it('refuses a shell that names no guest rather than guessing', () => {
    expect(() => usePanelGuest({ bridge: {} })).toThrow('The shell names no side panel guest')
    expect(() => usePanelGuest({ bridge: undefined })).toThrow('The shell names no side panel guest')
  })

  it('refuses a guest nobody registered', () => {
    expect(() => usePanelGuest({ bridge: { guest: 'nope' } })).toThrow('Unknown side panel guest: nope')
  })
})
