// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * A view re-reads what it shows each time the stream opens again, and only
 * then: the first open follows the load that just read it, and a drop alone
 * has nothing new to read.
 */

import { describe, it, expect, vi } from 'vitest'
import { createApp, effectScope, h, nextTick, ref } from 'vue'
import { freshReads, useStreamReconnect } from '../src/composables/useStreamReconnect'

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

  it('stops with a mounted view once it unmounts', async () => {
    const isConnected = ref(false)
    const reread = vi.fn()
    const app = createApp({
      setup() {
        useStreamReconnect(isConnected, reread)
        return () => h('div')
      },
    })
    app.mount(document.createElement('div'))
    isConnected.value = true
    await nextTick()
    isConnected.value = false
    await nextTick()
    app.unmount()
    isConnected.value = true
    await nextTick()
    expect(reread).not.toHaveBeenCalled()
  })
})

describe('freshReads', () => {
  const held = () => {
    const answers = []
    const fetch = vi.fn(() => new Promise((resolve) => answers.push(resolve)))
    return { fetch, answers }
  }

  it('answers with the first read when no event came in meanwhile', async () => {
    const reads = freshReads()
    const { fetch, answers } = held()
    const read = reads.read(fetch)
    answers[0]('first')
    expect(await read).toBe('first')
    expect(fetch).toHaveBeenCalledTimes(1)
  })

  it('reads again while events overtake it, and answers with the read none did', async () => {
    const reads = freshReads()
    const { fetch, answers } = held()
    const read = reads.read(fetch)
    reads.changed()
    answers[0]('before the first event')
    await vi.waitFor(() => expect(fetch).toHaveBeenCalledTimes(2))
    reads.changed()
    answers[1]('before the second')
    await vi.waitFor(() => expect(fetch).toHaveBeenCalledTimes(3))
    answers[2]('after both')
    expect(await read).toBe('after both')
  })

  it('passes a failed read on as it came', async () => {
    const reads = freshReads()
    await expect(reads.read(() => Promise.reject(new Error('offline')))).rejects.toThrow('offline')
  })
})
