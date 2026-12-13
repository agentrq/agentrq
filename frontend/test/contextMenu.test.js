// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * The context menu placing itself: closed again before it was placed, it
 * places nothing and throws nothing.
 */

import { describe, it, expect, afterEach } from 'vitest'
import { createApp, h, reactive, watch } from 'vue'
import ContextMenu from '../src/components/ContextMenu.vue'

const apps = []
afterEach(() => {
  while (apps.length) apps.pop().unmount()
  document.body.innerHTML = ''
})

// A parent that closes the menu as soon as it is drawn, in the same tick.
function mount() {
  const state = reactive({ show: false })
  const errors = []
  const app = createApp({
    setup() {
      watch(() => state.show, (open) => { if (open) state.show = false }, { flush: 'post' })
      return () => h(ContextMenu, { show: state.show, x: 10, y: 10, items: [{ key: 'a', label: 'A' }] })
    },
  })
  app.config.errorHandler = (err) => errors.push(err)
  const el = document.createElement('div')
  document.body.appendChild(el)
  app.mount(el)
  apps.push(app)
  return { state, errors }
}

describe('ContextMenu', () => {
  it('opens and closes within one tick without an error', async () => {
    const { state, errors } = mount()
    state.show = true
    await new Promise((resolve) => setTimeout(resolve, 0))
    expect(state.show).toBe(false)
    expect(document.body.querySelector('[role=menu]')).toBe(null)
    expect(errors).toEqual([])
  })
})
