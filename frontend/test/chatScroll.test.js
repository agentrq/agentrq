// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

import { describe, it, expect, vi } from 'vitest'
import { readFileSync } from 'node:fs'
import { resolve } from 'node:path'

import { scrollToBottom, shouldScrollOnViewChange } from '../src/composables/useChatScroll'

/** A scroll container with the geometry the real one has when full. */
const makeContainer = () => ({ scrollTop: 0, scrollHeight: 4200 })

/** Runs the callback immediately, standing in for Vue's nextTick. */
const runNow = (fn) => {
  fn()
}

describe('scrollToBottom', () => {
  it('moves the container to its newest content', () => {
    const el = makeContainer()

    scrollToBottom(() => el, runNow)

    expect(el.scrollTop).toBe(4200)
  })

  it('looks up the container after the wait, not before it', () => {
    // This is the whole bug. The chat pane is behind a v-if, so at the moment
    // the view switches back from History the ref is still null and the element
    // only exists once Vue has rendered. A guard evaluated before the wait
    // returns early, and the pane opens at the oldest message.
    let el = null
    const schedule = (fn) => {
      el = makeContainer() // the render happens here
      fn()
    }

    scrollToBottom(() => el, schedule)

    expect(el.scrollTop).toBe(4200)
  })

  it('does nothing when the container never appears', () => {
    // Switching away again before the render lands must not throw.
    expect(() => scrollToBottom(() => null, runNow)).not.toThrow()
    expect(() => scrollToBottom(() => undefined, runNow)).not.toThrow()
  })

  it('defers rather than scrolling inline', () => {
    // If it scrolled synchronously it would read a stale scrollHeight, taken
    // before the newest message had been laid out.
    const el = makeContainer()
    const schedule = vi.fn()

    scrollToBottom(() => el, schedule)

    expect(schedule).toHaveBeenCalledOnce()
    expect(el.scrollTop).toBe(0)
  })

  it('hands back what the scheduler returns, so a caller can await it', () => {
    const promise = Promise.resolve()

    expect(scrollToBottom(() => makeContainer(), () => promise)).toBe(promise)
  })
})

describe('the chat scroll container', () => {
  it('does not scroll smoothly, so macOS WebKit keeps clicks in step with the view', () => {
    // A smooth jump to the newest message, interrupted by the next one, leaves
    // the desktop app's hit-testing at the old offset until the reader scrolls.
    const src = readFileSync(resolve(__dirname, '../src/views/TaskDetailView.vue'), 'utf-8')
    const at = src.indexOf('ref="scrollContainer"')
    const tag = src.slice(src.lastIndexOf('<div', at), src.indexOf('>', at))

    expect(tag).toContain('overflow-y-auto')
    expect(tag).not.toContain('scroll-smooth')
  })
})

describe('shouldScrollOnViewChange', () => {
  it('scrolls when the chat pane comes back', () => {
    expect(shouldScrollOnViewChange('chat')).toBe(true)
  })

  it('leaves the history timeline where the reader left it', () => {
    // Being thrown to the end of a timeline you had scrolled through to find a
    // particular tool call would lose your place.
    expect(shouldScrollOnViewChange('history')).toBe(false)
  })
})
