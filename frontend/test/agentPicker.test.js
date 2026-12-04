// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * The launch picker's lists and its hold on the launch form: what the rail
 * offers, how a model list reads, and that a pick is the launch's own kind
 * and parameters, nothing copied beside them.
 */

import { afterEach, describe, expect, it, vi } from 'vitest'
import { nextTick, ref } from 'vue'
import {
  CLAUDE_CODE,
  DEFAULT_MODEL,
  RAIL_FIRST,
  RAIL_USED,
  acpAgent,
  acpModelList,
  effortName,
  modelName,
  pickLabel,
  pickerModelGroups,
  railAgents,
  taskRailAgents,
  useLaunchPicker,
} from '../src/composables/useAgentPicker.js'
import { CLAUDE_CODE_AUTOCOMPACTS, CLAUDE_CODE_MODELS, rememberLaunchChoice, useKindParams } from '../src/composables/useAgentLaunch.js'

afterEach(() => localStorage.clear())

describe('railAgents', () => {
  it('leads with Claude Code, then the first few the list has, in their order', () => {
    const rail = railAgents([{ id: 'opencode', name: 'OpenCode' }, { id: 'codex-acp', name: 'Codex' }, { id: 'goose', name: 'goose' }])
    expect(rail.map((a) => a.id)).toEqual(['claude-code', 'codex-acp', 'opencode'])
    expect(rail[0]).toBe(CLAUDE_CODE)
    expect(rail[1]).toEqual({ id: 'codex-acp', kind: 'acp', name: 'Codex', unverified: false })
    expect(RAIL_FIRST).toContain('codex-acp')
    // Google's agent for subscribers since June 2026, in place of Gemini CLI.
    expect(RAIL_FIRST).toContain('antigravity-acp')
    expect(RAIL_FIRST).not.toContain('gemini')
  })

  it('adds those used before, a few of them, and those picked, each once', () => {
    const used = ['goose', 'codex-acp', 'cline', 'junie', 'kiro', 'amp-acp']
    const rail = railAgents([{ id: 'codex-acp', name: 'Codex' }, { id: 'goose', name: 'goose', unverified: true }, null, {}], {
      used,
      picked: ['', 'mine', 'claude-code', 'goose'],
    })
    expect(rail.map((a) => a.id)).toEqual(['claude-code', 'codex-acp', 'goose', 'cline', 'junie', 'mine'])
    expect(used.slice(0, RAIL_USED)).not.toContain('kiro')
    // One the list does not know is named by its id.
    expect(rail.find((a) => a.id === 'mine')).toEqual({ id: 'mine', kind: 'acp', name: 'mine', unverified: false })
    expect(rail.find((a) => a.id === 'goose').unverified).toBe(true)
  })

  it('is Claude Code alone with nothing listed', () => {
    expect(railAgents()).toEqual([CLAUDE_CODE])
  })
})

describe('taskRailAgents', () => {
  it('leads with the agents attached, by the id each was started as, then a launch\'s, each once', () => {
    const attached = [
      { agent: 'gemini', name: 'gemini-cli', title: 'Gemini CLI' },
      { agent: 'goose', name: 'goose' },
      { agent: 'mine' },
      { agent: 'claude-code', name: 'claude-code' },
      { name: 'no id' },
      null,
    ]
    const rail = taskRailAgents(attached, [{ id: 'codex-acp', name: 'Codex' }], { used: ['goose'], picked: ['', 'kilo'] })
    expect(rail.map((a) => a.id)).toEqual(['gemini', 'goose', 'mine', 'claude-code', 'codex-acp', 'kilo'])
    expect(rail[0]).toEqual({ id: 'gemini', kind: 'acp', name: 'Gemini CLI', running: true })
    expect(rail[1].name).toBe('goose')
    expect(rail[2].name).toBe('mine')
    // Claude Code, attached or not, is the terminal agent; attached, it runs.
    expect(rail[3]).toEqual({ ...CLAUDE_CODE, running: true })
    // Only an attached agent is running.
    expect(rail.map((a) => !!a.running)).toEqual([true, true, true, true, false, false])
  })

  it('is a launch\'s rail with nothing attached', () => {
    expect(taskRailAgents()).toEqual([CLAUDE_CODE])
  })
})

describe('acpAgent', () => {
  it('names an agent by its id when it has no name', () => {
    expect(acpAgent({ id: 'x' })).toEqual({ id: 'x', kind: 'acp', name: 'x', unverified: false })
  })
})

describe('pickerModelGroups', () => {
  it('puts the unnamed group first, where the default is, and keeps the rest in order', () => {
    const groups = pickerModelGroups([
      { id: 'a', group: ' OpenAI ' },
      { id: '', name: 'Default' },
      { id: 'b', group: 'Anthropic' },
      { id: 'c', group: 7 },
      { id: 'd', group: 'OpenAI' },
    ])
    expect(groups.map((g) => [g.name, g.models.map((m) => m.id)])).toEqual([
      ['', ['', 'c']],
      ['OpenAI', ['a', 'd']],
      ['Anthropic', ['b']],
    ])
    expect(pickerModelGroups()).toEqual([])
  })
})

describe('acpModelList', () => {
  it('leads with the default, named after the agent\'s own, then what the machine reported', () => {
    const list = acpModelList([
      { id: 'default', name: 'Default (recommended)', description: 'Opus 5.5' },
      { id: 'opus', name: 'Opus 5.5' },
      { id: 'x/y', group: 'Router' },
      { name: 'no id' },
      null,
    ])
    expect(list).toEqual([
      { id: '', name: 'Default (Opus 5.5)' },
      { id: 'opus', name: 'Opus 5.5', group: undefined },
      { id: 'x/y', name: 'x/y', group: 'Router' },
    ])
  })

  it('names the default plainly when the agent\'s says nothing more, and shows a picked model it lacks', () => {
    expect(acpModelList([{ id: 'default' }], 'typed-1')).toEqual([DEFAULT_MODEL, { id: 'typed-1', name: 'typed-1' }])
    expect(acpModelList([{ id: 'm1', name: 'M1' }], 'm1')).toEqual([DEFAULT_MODEL, { id: 'm1', name: 'M1', group: undefined }])
    expect(acpModelList()).toEqual([DEFAULT_MODEL])
  })
})

describe('labels', () => {
  it('names a model, an effort, and a pick as the folded Start line says it', () => {
    expect(modelName(CLAUDE_CODE_MODELS, 'opus')).toBe('Opus')
    expect(modelName(CLAUDE_CODE_MODELS, 'gone')).toBe('gone')
    expect(modelName(CLAUDE_CODE_MODELS, undefined)).toBe('Default')
    expect(modelName([], '')).toBe('Default')
    expect(effortName('xhigh')).toBe('Extra high')
    expect(effortName('turbo')).toBe('turbo')
    expect(effortName(undefined)).toBe('Default')
    expect(pickLabel(CLAUDE_CODE_MODELS, { model: '', effort: '' })).toBe('default model')
    expect(pickLabel(CLAUDE_CODE_MODELS, { model: 'opus', effort: 'high' })).toBe('Opus · High')
    expect(pickLabel(CLAUDE_CODE_MODELS, null)).toBe('default model')
  })
})

/** A launcher as the launch composables return one, reduced to what the picker reads. */
function launcher({ kind: startKind = 'claude-code', workspaceId = 'ws1' } = {}) {
  const ws = ref(workspaceId)
  const kind = ref(startKind)
  const params = useKindParams(kind, () => ws.value)
  const l = {
    kind,
    params,
    acpAgents: ref([{ id: 'codex-acp', name: 'Codex' }, { id: 'goose', name: 'goose' }]),
    acpModels: ref([]),
    modelsLoading: ref(false),
    agentStatus: ref(''),
    claudeModels: ref(CLAUDE_CODE_MODELS),
    pickAcpAgent: vi.fn((id) => {
      params.value.agent = id
    }),
  }
  return { l, ws, picker: useLaunchPicker(l, () => ws.value) }
}

describe('useLaunchPicker', () => {
  it('shows the launch\'s own kind and parameters, Claude Code or a gateway agent', () => {
    const { l, picker } = launcher()
    expect(picker.selection.value).toEqual({ agent: 'claude-code', model: '', effort: '', autocompact: '' })
    l.params.value = {}
    expect(picker.selection.value).toEqual({ agent: 'claude-code', model: '', effort: '', autocompact: '' })
    l.kind.value = 'acp-gateway'
    l.params.value = { agent: ' codex-acp ', model: 'gpt-5', effort: 'low' }
    expect(picker.selection.value).toEqual({ agent: 'codex-acp', model: 'gpt-5', effort: 'low', autocompact: '' })
    l.params.value = {}
    expect(picker.selection.value).toEqual({ agent: '', model: '', effort: '', autocompact: '' })
    // An agent named by nothing is no agent: the picker falls back to Claude Code's place.
    expect(picker.agent.value).toBe(CLAUDE_CODE)
  })

  it('writes a pick into the launch: the kind, and that kind\'s fields', async () => {
    const { l, picker } = launcher()
    picker.selection.value = { agent: 'codex-acp', model: 'gpt-5', effort: 'high' }
    expect(l.kind.value).toBe('acp-gateway')
    expect(l.params.value).toMatchObject({ agent: 'codex-acp', model: 'gpt-5', effort: 'high' })
    expect(l.pickAcpAgent).toHaveBeenCalledWith('codex-acp')

    // The same agent again is no new pick, and a missing field is blank.
    picker.selection.value = { agent: 'codex-acp' }
    expect(l.pickAcpAgent).toHaveBeenCalledTimes(1)
    expect(l.params.value).toMatchObject({ agent: 'codex-acp', model: '', effort: '' })

    picker.selection.value = { agent: 'claude-code', model: 'opus', effort: 'max', autocompact: '600k' }
    expect(l.kind.value).toBe('claude-code')
    expect(l.params.value).toMatchObject({ model: 'opus', effort: 'max', autocompact: '600k' })
    picker.selection.value = { agent: 'claude-code' }
    expect(l.params.value).toMatchObject({ model: '', effort: '', autocompact: '' })
    await nextTick()
  })

  it('keeps an agent picked here on the rail after another is picked', () => {
    const { picker } = launcher()
    picker.selection.value = { agent: 'goose' }
    picker.selection.value = { agent: 'goose', model: 'm' }
    picker.selection.value = { agent: 'codex-acp' }
    picker.selection.value = { agent: 'goose' }
    picker.selection.value = { agent: 'codex-acp' }
    expect(picker.agents.value.map((a) => a.id)).toEqual(['claude-code', 'codex-acp', 'goose'])
  })

  it('lists Claude Code\'s models with its auto-compact, and a gateway agent\'s without', () => {
    const { l, picker } = launcher()
    expect(picker.models.value).toEqual(CLAUDE_CODE_MODELS)
    expect(picker.autocompacts.value).toEqual(CLAUDE_CODE_AUTOCOMPACTS)
    l.modelsLoading.value = true
    expect(picker.loading.value).toBe(false)

    picker.selection.value = { agent: 'codex-acp', model: '', effort: '' }
    expect(picker.loading.value).toBe(true)
    expect(picker.autocompacts.value).toBeNull()
    l.acpModels.value = [{ id: 'gpt-5', name: 'GPT-5' }]
    expect(picker.models.value.map((m) => m.id)).toEqual(['', 'gpt-5'])
  })

  it('says why a gateway agent\'s list holds only its default', () => {
    const { l, ws, picker } = launcher()
    expect(picker.modelsNote.value).toBe('')
    picker.selection.value = { agent: 'codex-acp' }
    expect(picker.modelsNote.value).toBe('This machine listed no models for it yet. Type one, or start on its default.')
    // Or the reason the machine gave.
    l.agentStatus.value = 'signInRequired'
    expect(picker.modelsNote.value).toBe("Sign in to list Codex's models.")
    l.agentStatus.value = 'notInstalled'
    expect(picker.modelsNote.value).toBe('Install Codex to list its models.')
    l.agentStatus.value = ''
    ws.value = ''
    expect(picker.modelsNote.value).toBe("Pick a workspace to list Codex's models.")
    l.modelsLoading.value = true
    expect(picker.modelsNote.value).toBe('')
    l.modelsLoading.value = false
    l.acpModels.value = [{ id: 'gpt-5' }]
    expect(picker.modelsNote.value).toBe('')
  })

  it('brings an agent\'s own picks back: those made here first, then the workspace\'s last launch', async () => {
    rememberLaunchChoice('ws1', { machineId: 'm1', kind: 'acp-gateway', params: { agent: 'goose', model: 'g-1', effort: 'low' } })
    const { ws, picker } = launcher()
    expect(picker.recall('goose')).toEqual({ model: 'g-1', effort: 'low', autocompact: '' })
    expect(picker.recall('codex-acp')).toBeNull()

    picker.selection.value = { agent: 'codex-acp', model: 'gpt-5', effort: 'high' }
    await nextTick()
    expect(picker.recall('codex-acp')).toEqual({ model: 'gpt-5', effort: 'high', autocompact: '' })

    // Another workspace starts over.
    ws.value = 'ws2'
    await nextTick()
    expect(picker.recall('goose')).toBeNull()
  })

  it('names the pick as the folded Start line does', () => {
    const { picker } = launcher()
    picker.selection.value = { agent: 'claude-code', model: 'opus', effort: 'high' }
    expect(picker.label.value).toBe('Opus · High')
  })
})
