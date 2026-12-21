// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * An add-on's keyboard shortcuts (addOnFixture.js's "boards", on), and the
 * tooltip its rows show.
 */

import { describe, it, expect, vi, afterEach } from 'vitest'
import { createApp, h, nextTick } from 'vue'
import { createPinia, setActivePinia } from 'pinia'

vi.mock('../src/api', async (importOriginal) => ({
  ...(await importOriginal()),
  fetchUser: vi.fn(async () => ({ id: 'me', addons: ['boards'] })),
}))
vi.mock('../addons/index.js', async () => ({ default: [(await import('./addOnFixture.js')).boards] }))

import { useTooltipStore } from '../src/stores/tooltipStore'
import ShortcutsHelp from '../src/components/ShortcutsHelp.vue'

const flush = async () => {
  for (let i = 0; i < 6; i += 1) {
    await new Promise((resolve) => setTimeout(resolve, 0))
    await nextTick()
  }
}

let app

async function mount(component, { props = {} } = {}) {
  const el = document.createElement('div')
  document.body.append(el)
  setActivePinia(createPinia())
  app = createApp({ render: () => h(component, props) })
  app.mount(el)
  await flush()
  return el
}

afterEach(() => {
  app?.unmount()
  app = null
  document.body.innerHTML = ''
})

const $ = (sel) => document.body.querySelector(sel)

describe('an add-on\'s keyboard shortcuts', () => {
  it('are on the ? sheet under their own heading, after core\'s', async () => {
    await mount(ShortcutsHelp, { props: { show: true } })
    const sheet = $('[data-test=shortcuts-help]')
    expect([...sheet.querySelectorAll('h4')].map((x) => x.textContent.trim())).toEqual(['Anywhere', 'In a task', 'On Events, Hooks and Workflows', "On a team's boards"])
    expect([...sheet.querySelectorAll('section')].at(-1).textContent).toContain('New board')
  })
})

describe('the tooltip', () => {
  it('sits left of what is at a row\'s end, and on any other side asked for', () => {
    setActivePinia(createPinia())
    const tip = useTooltipStore()
    const at = { currentTarget: { getBoundingClientRect: () => ({ top: 100, bottom: 120, left: 200, right: 260, width: 60, height: 20 }) } }
    tip.show(at, 'left of it', 'left')
    expect(tip.style).toEqual({ top: '110px', left: '188px', transform: 'translate(-100%, -50%)' })
    tip.show(at, 'over it', 'top')
    expect(tip.style).toEqual({ top: '92px', left: '230px', transform: 'translate(-50%, -100%)' })
    tip.show(at, 'under it', 'bottom')
    expect(tip.style).toEqual({ top: '128px', left: '230px', transform: 'translateX(-50%)' })
    tip.show(at, 'beside it')
    expect(tip.style).toEqual({ top: '110px', left: '272px', transform: 'translateY(-50%)' })
    expect(tip.text).toBe('beside it')
    tip.hide()
    expect(tip.visible).toBe(false)
  })
})
