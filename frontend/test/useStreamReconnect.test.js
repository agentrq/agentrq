// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * A view re-reads what it shows each time the stream opens again, and only
 * then: the first open follows the load that just read it, and a drop alone
 * has nothing new to read.
 */

import { describe, it, expect, vi } from 'vitest'
import { effectScope, nextTick, ref } from 'vue'
import { useStreamReconnect } from '../src/composables/useStreamReconnect'

function follow() {
  const isConnected = ref(false)
  const reread = vi.fn()
  const scope = effectScope()
  scope.run(() => useStreamReconnect(isConnected, reread))
  const set = async (value) => {
    isConnected.value = value
    await nextTick()
  }
  return { set, reread, scope }
}

describe('useStreamReconnect', () => {
  it('reads nothing on the first open, nor on a drop', async () => {
    const { set, reread } = follow()
    await set(true)
    await set(false)
    expect(reread).not.toHaveBeenCalled()
  })

  it('reads again on every open after the first', async () => {
    const { set, reread } = follow()
    await set(true)
    await set(false)
    await set(true)
    expect(reread).toHaveBeenCalledTimes(1)
    await set(false)
    await set(true)
    expect(reread).toHaveBeenCalledTimes(2)
  })

  it('stops with the view that used it', async () => {
    const { set, reread, scope } = follow()
    await set(true)
    await set(false)
    scope.stop()
    await set(true)
    expect(reread).not.toHaveBeenCalled()
  })
})
