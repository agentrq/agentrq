// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/** The agent picker folded to one line while its agent signs in. */

import { afterEach, describe, expect, it, vi } from 'vitest'
import { createApp, h } from 'vue'

const { default: AgentPickerSummary } = await import('../src/components/AgentPickerSummary.vue')

let app
function mount(props) {
  const el = document.createElement('div')
  document.body.appendChild(el)
  app = createApp({ render: () => h(AgentPickerSummary, props) })
  app.mount(el)
  return el
}

afterEach(() => {
  app?.unmount()
  document.body.innerHTML = ''
})

describe('AgentPickerSummary', () => {
  it('names the agent, its model and effort, and asks for another', () => {
    const change = vi.fn()
    const el = mount({ agents: [{ id: 'codex-acp', name: 'Codex' }], selection: { agent: 'codex-acp', model: 'gpt-5', effort: 'high' }, onChange: change })
    expect(el.textContent.replace(/\s+/g, ' ')).toContain('Codex · gpt-5 · high effort')
    el.querySelector('[data-test="agent-picker-summary-change"]').click()
    expect(change).toHaveBeenCalled()
  })

  it('goes by its id when the rail does not list it, on its default model', () => {
    const el = mount({ selection: { agent: 'example-agent' } })
    expect(el.textContent.replace(/\s+/g, ' ')).toContain('example-agent · Default model')
  })
})
