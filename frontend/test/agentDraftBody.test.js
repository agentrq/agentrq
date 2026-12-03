// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

import { describe, it, expect, vi, afterEach } from 'vitest'
import { createApp, h, nextTick, ref } from 'vue'
import { createPinia } from 'pinia'

const rendered = []
vi.mock('../src/utils/markdown', async (original) => {
  const real = await original()
  return { ...real, renderMarkdown: (text) => { rendered.push(text); return real.renderMarkdown(text) } }
})

const { default: AgentDraftBody } = await import('../src/components/AgentDraftBody.vue')

let app
afterEach(() => {
  app?.unmount()
  rendered.length = 0
})

function mount(text) {
  const el = document.createElement('div')
  app = createApp({ render: () => h(AgentDraftBody, { text: text.value }) })
  app.mount(el)
  return el
}

describe('AgentDraftBody', () => {
  it('renders each block with the markdown every message uses, in one md-body', () => {
    const el = mount(ref('# Plan\n\nFirst **step**'))
    expect(el.querySelectorAll('.md-body')).toHaveLength(1)
    expect(el.querySelector('h1').textContent).toBe('Plan')
    expect(el.querySelector('strong').textContent).toBe('step')
  })

  it('parses only the block the new text landed in', async () => {
    const text = ref('One\n\nTwo')
    mount(text)
    rendered.length = 0
    text.value = 'One\n\nTwo and more'
    await nextTick()
    expect(rendered).toEqual(['Two and more'])
    text.value = 'One\n\nTwo and more\n\nThree'
    await nextTick()
    expect(rendered).toEqual(['Two and more', 'Three'])
  })
})

describe('AgentDraftBody and built-in drawers', () => {
  it('draws a closed math fence as the stored message does, and leaves an open one as code', () => {
    const el = document.createElement('div')
    const text = ref('Energy:\n\n```math\nE = mc^2\n```\n\n```math\na^2')
    app = createApp({ render: () => h(AgentDraftBody, { text: text.value }) })
    app.use(createPinia())
    app.mount(el)
    expect(rendered).not.toContain('```math\nE = mc^2\n```')
    expect(el.querySelectorAll('pre')).toHaveLength(1)
    expect(el.textContent).toContain('a^2')
  })

  it('leaves a math fence the drawer refuses, an empty one, as the code it is', () => {
    const el = document.createElement('div')
    app = createApp({ render: () => h(AgentDraftBody, { text: 'None:\n\n```math\n```' }) })
    app.use(createPinia())
    app.mount(el)
    expect(rendered).toContain('```math\n```')
    expect(el.querySelectorAll('pre')).toHaveLength(1)
  })
})
