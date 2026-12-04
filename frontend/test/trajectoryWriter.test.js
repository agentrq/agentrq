// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * A reply that names the agent, model and reasoning level that wrote it shows
 * them in the trajectory: the agent's name in place of "Agent", and the model
 * and effort in its summary.
 */

import { describe, it, expect, afterEach } from 'vitest'
import { createApp, h, nextTick } from 'vue'

import TrajectoryPanel from '../src/components/TrajectoryPanel.vue'

let app
let el

afterEach(() => {
  app?.unmount()
  el?.remove()
})

const at = new Date(Date.UTC(2026, 11, 4, 6, 0, 0)).toISOString()

async function mountWith(message, workspace) {
  el = document.createElement('div')
  document.body.appendChild(el)
  app = createApp({
    render: () => h(TrajectoryPanel, { messages: [{ id: 'm1', sender: 'agent', text: 'Done.', createdAt: at, ...message }], workspace }),
  })
  app.mount(el)
  await nextTick()
  await nextTick()
  el.querySelector('[data-trajectory-id="m-m1"]').click()
  await nextTick()
  // The summary tab: a reply opens on its content.
  ;[...el.querySelectorAll('button')].find((b) => b.textContent.trim().startsWith('Summary')).click()
  await nextTick()
}

const title = () => el.querySelector('h3').textContent.trim()
const text = (id) => el.querySelector(`[data-testid="${id}"]`)?.textContent.trim()

describe('a reply that names its writer', () => {
  it('is titled with its agent, and shows its model and effort', async () => {
    const workspace = { agents: [{ agent: 'codex-acp', title: 'Codex' }] }
    await mountWith({ agent: 'codex-acp', agentModel: 'GPT-5', agentEffort: 'High' }, workspace)
    expect(title()).toBe('Codex')
    expect(text('trajectory-model')).toBe('GPT-5')
    expect(text('trajectory-effort')).toBe('High')
  })

  it('falls back to the agent id with no workspace, and leaves out what it did not say', async () => {
    await mountWith({ agent: 'codex-acp' })
    expect(title()).toBe('codex-acp')
    expect(text('trajectory-model')).toBeUndefined()
    expect(text('trajectory-effort')).toBeUndefined()
  })

  it('is still "Agent" when it names none', async () => {
    await mountWith({})
    expect(title()).toBe('Agent')
    expect(text('trajectory-model')).toBeUndefined()
  })
})
