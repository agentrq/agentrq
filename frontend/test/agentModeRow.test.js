// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

import { describe, it, expect } from 'vitest'
import { createApp, h, nextTick, ref } from 'vue'
import AgentModeRow from '../src/components/AgentModeRow.vue'

function mount(modes, picked) {
  const value = ref(picked)
  const el = document.createElement('div')
  createApp({
    render: () => h(AgentModeRow, { modes, modelValue: value.value, 'onUpdate:modelValue': (v) => (value.value = v) }),
  }).mount(el)
  return { el, value }
}

describe('AgentModeRow', () => {
  it('names a mode by its id when it has no name, and says nothing of one with no description', () => {
    const { el } = mount([{ id: 'agent' }, { id: 'plan', name: 'Plan' }], 'agent')
    expect([...el.querySelectorAll('label')].map((l) => l.textContent.trim())).toEqual(['agent', 'Plan'])
    expect(el.querySelector('[data-test=agent-picker-mode-note]')).toBeNull()
  })

  it('says what the picked mode does, and a pick is the model value', async () => {
    const { el, value } = mount([{ id: 'agent' }, { id: 'plan', name: 'Plan', description: 'Plans only' }], 'agent')
    const plan = el.querySelector('[data-test=agent-picker-mode-plan] input')
    plan.checked = true
    plan.dispatchEvent(new Event('change', { bubbles: true }))
    await nextTick()
    expect(value.value).toBe('plan')
    expect(el.querySelector('[data-test=agent-picker-mode-note]').textContent).toBe('Plans only')
  })
})
