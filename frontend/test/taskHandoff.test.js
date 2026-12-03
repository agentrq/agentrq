// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * Handing a task to another agent from its reply box: the divider the thread
 * shows, what the reply box says, and Send handing the task over and starting
 * the agent that is not running.
 */

import { describe, expect, it, vi } from 'vitest'

const api = vi.hoisted(() => ({ handOffTask: vi.fn() }))
vi.mock('../src/api', () => api)

const { HANDOFF_TYPE, handoffLine, handoffNotice, handoffPlaceholder, isHandoffDivider, sendHandoff } = await import('../src/composables/useTaskHandoff')

const WS = { id: 'ws1', agents: [{ agent: 'codex-acp', name: 'codex', title: 'Codex' }] }

describe('the handoff divider', () => {
  it('is the message a handoff posted', () => {
    expect(isHandoffDivider({ metadata: { type: HANDOFF_TYPE } })).toBe(true)
    expect(isHandoffDivider({ metadata: { followUp: true } })).toBe(false)
    expect(isHandoffDivider({ text: 'hi' })).toBe(false)
  })

  it('names the agents as people know them, and the model and level', () => {
    expect(handoffLine(WS, { from: 'claude-code', to: 'codex-acp', model: 'gpt-5', effort: 'high' })).toBe('Handed off · Claude Code → Codex · gpt-5 · high')
    expect(handoffLine(WS, { to: 'codex' })).toBe('Handed off · to Codex')
  })
})

describe('the reply box with a handoff staged', () => {
  it('says whom Send hands the task to, and that one not running starts first', () => {
    expect(handoffPlaceholder(WS, { agent: 'codex-acp' })).toBe('Hand this task to Codex… (Cmd ⌘ + Enter to send)')
    expect(handoffNotice(WS, { agent: 'codex-acp' })).toBe('Send hands this task to Codex, which starts it over and reads the thread.')
    expect(handoffNotice(WS, { agent: 'claude-code' })).toBe('Send starts Claude Code and hands it this task, which it starts over, reading the thread.')
  })
})

describe('sendHandoff', () => {
  const staged = { agent: 'gemini', model: 'g3', effort: '' }

  it('hands the task over with the text, then starts the agent, saying why it could not', async () => {
    const handOffTask = vi.fn().mockResolvedValue({ task: { id: 't1', status: 'notstarted' } })
    const start = vi.fn().mockResolvedValue({ state: 'ask', reason: 'Start Gemini CLI from Machines.' })
    const res = await sendHandoff(WS, 't1', staged, 'Pick it up', { handOffTask, start })
    expect(handOffTask).toHaveBeenCalledWith('ws1', 't1', { agent: 'gemini', model: 'g3', effort: '', text: 'Pick it up' })
    expect(start).toHaveBeenCalledWith(WS, 'gemini')
    expect(res).toEqual({ task: { id: 't1', status: 'notstarted' }, reason: 'Start Gemini CLI from Machines.' })
  })

  it('starts nothing when the server refuses', async () => {
    const start = vi.fn()
    await expect(sendHandoff(WS, 't1', staged, '', { handOffTask: vi.fn().mockRejectedValue(new Error('the task is already gemini\'s')), start }))
      .rejects.toThrow("the task is already gemini's")
    expect(start).not.toHaveBeenCalled()
  })

  it('calls the API, and finds a running agent running', async () => {
    api.handOffTask.mockResolvedValue({ task: { id: 't1' } })
    const res = await sendHandoff(WS, 't1', { agent: 'codex-acp', model: '', effort: '' }, 'go')
    expect(api.handOffTask).toHaveBeenCalledWith('ws1', 't1', { agent: 'codex-acp', model: '', effort: '', text: 'go' })
    expect(res).toEqual({ task: { id: 't1' }, reason: undefined })
  })
})
