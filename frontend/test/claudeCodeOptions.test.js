// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * The model and effort of Claude Code running in a workspace's terminal: read
 * from its session, switched by having /model or /effort typed into it.
 */

import { describe, expect, it, vi } from 'vitest'
import { computed, nextTick, ref } from 'vue'

const api = vi.hoisted(() => ({
  fetchWorkspaceSession: vi.fn(async () => null),
  fetchAcpModels: vi.fn(async () => null),
  setAgentModel: vi.fn(async () => ({})),
  setAgentEffort: vi.fn(async () => ({})),
  setAgentMode: vi.fn(async () => ({})),
}))
vi.mock('../src/api', () => api)

const { CLAUDE_DEFAULT_MODEL, eitherOption, useClaudeCodeOptions } = await import('../src/composables/useClaudeCodeOptions')

const settle = () => new Promise((resolve) => setTimeout(resolve, 0))
const RUNNING = { id: 's7', machineId: 'm1', kind: 'claude-code', status: 'running', model: 'opus', effort: 'high' }

function options(ws, deps = {}) {
  const workspace = ref(ws)
  const fetchSession = deps.fetchSession ?? vi.fn(async () => RUNNING)
  const fetchModels = deps.fetchModels ?? vi.fn(async () => null)
  const selectModel = deps.selectModel ?? vi.fn(async () => ({}))
  const selectEffort = deps.selectEffort ?? vi.fn(async () => ({}))
  const o = useClaudeCodeOptions({ workspace: () => workspace.value, fetchSession, fetchModels, selectModel, selectEffort })
  return { o, workspace, fetchSession, fetchModels, selectModel, selectEffort }
}
const CONNECTED = { id: 'ws1', agentConnected: true }

describe('useClaudeCodeOptions', () => {
  it('asks nothing of a workspace that is not there or has no agent connected', async () => {
    for (const ws of [null, { id: 'ws1', agentConnected: false }]) {
      const { o, fetchSession } = options(ws)
      await settle()
      expect(fetchSession).not.toHaveBeenCalled()
      expect(o.available.value).toBe(false)
    }
  })

  it('offers nothing for an agent that is not Claude Code running in a terminal', async () => {
    for (const fetchSession of [
      vi.fn(async () => null),
      vi.fn(async () => ({ ...RUNNING, kind: 'acp-gateway' })),
      vi.fn(async () => ({ ...RUNNING, status: 'starting' })),
      vi.fn(async () => {
        throw new Error('offline')
      }),
      vi.fn(() => {
        throw new Error('not even a promise')
      }),
    ]) {
      const { o, fetchModels } = options(CONNECTED, { fetchSession })
      await settle()
      expect(o.available.value).toBe(false)
      expect(fetchModels).not.toHaveBeenCalled()
    }
  })

  it('reads the model and effort the session runs on, and the machine\'s models for Claude', async () => {
    const fetchModels = vi.fn(async () => ({ models: [{ id: 'default', description: 'Opus 4' }, { id: 'sonnet', name: 'Sonnet' }] }))
    const { o } = options(CONNECTED, { fetchModels })
    await settle()
    expect(o.available.value).toBe(true)
    expect(fetchModels).toHaveBeenCalledWith('ws1', 'm1', 'claude-acp')
    // The launch list's blank Default is what /model calls `default`.
    expect(o.modelList.value.map((m) => m.id)).toEqual([CLAUDE_DEFAULT_MODEL, 'sonnet'])
    expect(o.models.selectedId.value).toBe('opus')
    expect(o.models.selectedName.value).toBe('opus')
    expect(o.efforts.selectedName.value).toBe('High')
    expect(o.efforts.efforts.value.map((e) => e.id)).toEqual(['low', 'medium', 'high', 'xhigh', 'max'])
    expect(o.models.isPending.value).toBe(false)
  })

  it('falls back to Claude Code\'s own list, and to its defaults for a session launched on them', async () => {
    const { o } = options(CONNECTED, {
      fetchSession: vi.fn(async () => ({ ...RUNNING, model: '', effort: '' })),
      fetchModels: vi.fn(async () => {
        throw new Error('no gateway')
      }),
    })
    await settle()
    expect(o.modelList.value[0]).toEqual({ id: CLAUDE_DEFAULT_MODEL, name: 'Default' })
    expect(o.models.selectedId.value).toBe(CLAUDE_DEFAULT_MODEL)
    expect(o.models.selectedName.value).toBe('Default')
    expect(o.efforts.selectedId.value).toBe('')
    expect(o.efforts.selectedName.value).toBe('Default')
  })

  it('keeps an empty list a machine answered as Claude Code\'s own', async () => {
    const { o } = options(CONNECTED, { fetchModels: vi.fn(async () => ({})) })
    await settle()
    expect(o.modelList.value.map((m) => m.id)).toContain('sonnet')
  })

  it('drops the answers to an older ask', async () => {
    let answerSession
    let answerModels
    const fetchSession = vi.fn()
      .mockImplementationOnce(() => new Promise((resolve) => (answerSession = resolve)))
      .mockResolvedValue(RUNNING)
    const fetchModels = vi.fn()
      .mockImplementationOnce(async () => ({ models: [{ id: 'haiku', name: 'Haiku' }] }))
      .mockImplementationOnce(() => new Promise((resolve) => (answerModels = resolve)))
      .mockResolvedValue({ models: [{ id: 'sonnet', name: 'Sonnet' }] })
    const { o, workspace } = options(CONNECTED, { fetchSession, fetchModels })
    workspace.value = { id: 'ws2', agentConnected: true }
    await settle()
    answerSession({ ...RUNNING, id: 'old' })
    await settle()
    expect(o.session.value.id).toBe('s7')
    expect(fetchModels).toHaveBeenCalledTimes(1)

    // A model list that answers after another ask began is dropped too.
    workspace.value = { id: 'ws3', agentConnected: true }
    await nextTick()
    workspace.value = { id: 'ws4', agentConnected: true }
    await settle()
    answerModels({ models: [{ id: 'fable', name: 'Fable' }] })
    await settle()
    expect(o.modelList.value.map((m) => m.id)).not.toContain('fable')
  })

  it('switches the model and the effort, and shows each at once', async () => {
    const { o, selectModel, selectEffort } = options(CONNECTED)
    await settle()
    const sent = o.models.choose('sonnet')
    expect(o.models.sending.value).toBe(true)
    await sent
    expect(selectModel).toHaveBeenCalledWith('ws1', 'sonnet')
    expect(o.models.selectedId.value).toBe('sonnet')
    expect(o.models.sending.value).toBe(false)
    await o.efforts.choose('max')
    expect(selectEffort).toHaveBeenCalledWith('ws1', 'max')
    expect(o.efforts.selectedName.value).toBe('Max')
    o.models.expirePending()
    expect(o.models.error.value).toBe('')
  })

  it('asks for nothing with no session, for what is already chosen, or while one is being sent', async () => {
    const pending = { resolve: null }
    const selectModel = vi.fn(() => new Promise((resolve) => (pending.resolve = resolve)))
    const { o } = options(CONNECTED, { selectModel })
    await o.models.choose('sonnet')
    expect(selectModel).not.toHaveBeenCalled()
    await settle()
    await o.models.choose('opus')
    expect(selectModel).not.toHaveBeenCalled()
    const first = o.models.choose('sonnet')
    await o.models.choose('haiku')
    expect(selectModel).toHaveBeenCalledTimes(1)
    pending.resolve({})
    await first
  })

  it('says why a switch was refused, or that it failed', async () => {
    const selectModel = vi.fn()
      .mockRejectedValueOnce(new Error('no Claude Code runs in a terminal here'))
      .mockRejectedValueOnce(null)
    const { o } = options(CONNECTED, { selectModel })
    await settle()
    await o.models.choose('sonnet')
    expect(o.models.error.value).toBe('no Claude Code runs in a terminal here')
    expect(o.models.selectedId.value).toBe('opus')
    await o.models.choose('sonnet')
    expect(o.models.error.value).toBe('Could not change the model')
  })
})

describe('eitherOption', () => {
  const picker = (name) => ({
    available: computed(() => name === 'first'),
    selectedId: computed(() => `${name}-id`),
    selectedName: computed(() => name),
    isPending: computed(() => name === 'second'),
    sending: computed(() => false),
    error: computed(() => ''),
    choose: vi.fn(),
    expirePending: vi.fn(),
  })

  it('reads and asks the first while it holds, else the second', () => {
    const useFirst = ref(true)
    const first = picker('first')
    const second = picker('second')
    const o = eitherOption(useFirst, first, second)
    expect([o.available.value, o.selectedId.value, o.selectedName.value, o.isPending.value, o.sending.value, o.error.value])
      .toEqual([true, 'first-id', 'first', false, false, ''])
    o.choose('x')
    o.expirePending()
    expect(first.choose).toHaveBeenCalledWith('x')
    expect(first.expirePending).toHaveBeenCalled()

    useFirst.value = false
    expect(o.selectedName.value).toBe('second')
    expect(o.isPending.value).toBe(true)
    o.choose('y')
    o.expirePending()
    expect(second.choose).toHaveBeenCalledWith('y')
    expect(second.expirePending).toHaveBeenCalled()
  })
})

describe('the default dependencies', () => {
  it('reach the API', async () => {
    api.fetchWorkspaceSession.mockResolvedValue(RUNNING)
    const o = useClaudeCodeOptions({ workspace: () => CONNECTED })
    await settle()
    await o.models.choose('sonnet')
    await o.efforts.choose('low')
    expect(api.fetchWorkspaceSession).toHaveBeenCalledWith('ws1')
    expect(api.fetchAcpModels).toHaveBeenCalledWith('ws1', 'm1', 'claude-acp')
    expect(api.setAgentModel).toHaveBeenCalledWith('ws1', 'sonnet')
    expect(api.setAgentEffort).toHaveBeenCalledWith('ws1', 'low')
  })
})
