// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/** An agent's own icon at the picker's sizes, its initial where there is none. */

import { afterEach, describe, expect, it } from 'vitest'
import { createApp, h } from 'vue'
import AgentLogo from '../src/components/AgentLogo.vue'

let app

afterEach(() => {
  app?.unmount()
  document.body.innerHTML = ''
})

function mount(props) {
  const el = document.createElement('div')
  document.body.appendChild(el)
  app = createApp({ render: () => h(AgentLogo, props) })
  app.mount(el)
  return el.querySelector('[data-test=agent-logo]')
}

describe('AgentLogo', () => {
  it('draws an SVG icon inline, a square one smaller so the rail reads even', () => {
    const logo = mount({ name: 'kilo Kilo', size: 20 })
    expect(logo.style.width).toBe('20px')
    const glyph = logo.querySelector('span')
    expect(glyph.innerHTML).toContain('<svg')
    expect(glyph.style.transform).toBe('scale(0.78)')
  })

  it('draws a PNG icon, inverted on the dark theme when it is black on clear', () => {
    const mono = mount({ name: 'codex-acp Codex' }).querySelector('img')
    expect(mono.className).toContain('dark:invert')
    // Its white ground is black then, and blended away.
    expect(mono.className).toContain('dark:mix-blend-screen')
    expect(mono.style.transform).toBe('')
    app.unmount()
    const colour = mount({ name: 'gemini Gemini CLI' }).querySelector('img')
    expect(colour.className).not.toContain('dark:invert')
  })

  it('shows the initial where there is no icon, and a mark where there is no name', () => {
    expect(mount({ name: 'zeta-agent' }).textContent.trim()).toBe('Z')
    app.unmount()
    expect(mount({}).textContent.trim()).toBe('?')
  })

  it('badges Claude Code run in a terminal, ringed in the surface it sits on', () => {
    const logo = mount({ name: 'claude-code', size: 10, terminal: true, ring: 'ring-black' })
    const badge = logo.querySelector('[data-test=agent-logo-terminal]')
    expect(badge.className).toContain('ring-black')
    expect(badge.style.width).toBe('9px')
  })
})
