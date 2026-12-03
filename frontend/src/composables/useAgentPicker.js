// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * PROTOTYPE: one picker for the agent, its model and its effort, in the task
 * composer, the New Task form and Start agent.
 *
 * Claude Code in a terminal uses the launch form's own lists. An ACP agent's
 * models are what it reports; the lists here stand in for that report until
 * the picker asks the machine's gateway (fetchAcpModels). One of them is a
 * model router's whole catalogue, some 350 models: the long list the picker
 * has to stay fast and readable with. Switches and handoffs are kept in this
 * browser only: the server side is the design's section 9.5.
 */
import { computed, ref, watch } from 'vue'
import { CLAUDE_CODE_AUTOCOMPACTS, CLAUDE_CODE_EFFORTS, CLAUDE_CODE_MODELS } from './useAgentLaunch'
import KILO_MODELS from '../prototype/kilo-models.json'

const DEFAULT_MODEL = { id: '', name: 'Default' }
const DEFAULT_ONLY = [DEFAULT_MODEL]

/** The agents the picker's rail starts with, in its order. */
export const PICKER_AGENTS = [
  { id: 'claude-code', kind: 'terminal', name: 'Claude Code', models: CLAUDE_CODE_MODELS, efforts: CLAUDE_CODE_EFFORTS, autocompacts: CLAUDE_CODE_AUTOCOMPACTS },
  { id: 'claude-acp', kind: 'acp', name: 'Claude Agent', models: CLAUDE_CODE_MODELS, efforts: CLAUDE_CODE_EFFORTS },
  {
    id: 'codex-acp', kind: 'acp', name: 'Codex', efforts: CLAUDE_CODE_EFFORTS,
    models: [DEFAULT_MODEL, ...[['gpt-5.6-sol', 'GPT-5.6 Sol'], ['gpt-5.6-terra', 'GPT-5.6 Terra'], ['gpt-5.6-luna', 'GPT-5.6 Luna'], ['gpt-5.5', 'GPT-5.5'], ['gpt-5.3-codex', 'GPT-5.3-Codex']].map(([id, name]) => ({ id, name }))],
  },
  {
    id: 'gemini', kind: 'acp', name: 'Gemini CLI', efforts: CLAUDE_CODE_EFFORTS,
    models: [DEFAULT_MODEL, ...[['gemini-3.8-flash', 'Gemini 3.8 Flash'], ['gemini-3.7-flash', 'Gemini 3.7 Flash'], ['gemini-3.5-flash-lite', 'Gemini 3.5 Flash Lite'], ['gemini-3.1-pro-preview', 'Gemini 3.1 Pro Preview']].map(([id, name]) => ({ id, name }))],
  },
  { id: 'kilo', kind: 'acp', name: 'Kilo', efforts: CLAUDE_CODE_EFFORTS, models: [DEFAULT_MODEL, ...KILO_MODELS] },
  { id: 'opencode', kind: 'acp', name: 'OpenCode', efforts: CLAUDE_CODE_EFFORTS, models: DEFAULT_ONLY },
]

/** The rest of the ACP registry, offered by the rail's + (ids and names as the registry gives them). */
export const MORE_AGENTS = [
  ['amp-acp', 'Amp'], ['antigravity-acp', 'Google Antigravity'], ['auggie', 'Auggie CLI'], ['cline', 'Cline'],
  ['cursor', 'Cursor'], ['factory-droid', 'Factory Droid'], ['github-copilot-cli', 'GitHub Copilot'], ['goose', 'goose'],
  ['junie', 'Junie'], ['kimi-code', 'Kimi Code'], ['kiro', 'Kiro CLI'], ['mistral-vibe', 'Mistral Vibe'],
  ['qwen-code', 'Qwen Code'], ['vtcode', 'VT Code'],
].map(([id, name]) => ({ id, kind: 'acp', name, efforts: CLAUDE_CODE_EFFORTS, models: DEFAULT_ONLY }))

/**
 * A model list in the agent's own groups, for drawing: the unnamed group first
 * (Default lives there), then the agent's in its order, as AgentModelPicker
 * groups the models a connected agent reports.
 */
export function pickerModelGroups(models = []) {
  const groups = []
  const byName = new Map()
  for (const model of models) {
    const name = typeof model.group === 'string' ? model.group.trim() : ''
    let group = byName.get(name)
    if (!group) {
      group = { name, models: [] }
      byName.set(name, group)
      if (name) groups.push(group)
      else groups.unshift(group)
    }
    group.models.push(model)
  }
  return groups
}

export function findAgent(agents, id) {
  return agents.find((a) => a.id === id) ?? [...PICKER_AGENTS, ...MORE_AGENTS].find((a) => a.id === id) ?? null
}

export function modelName(agent, modelId) {
  return agent?.models.find((m) => m.id === (modelId ?? ''))?.name ?? (modelId || 'Default')
}

export function effortName(agent, effort) {
  return agent?.efforts.find((e) => e.id === (effort ?? ''))?.name ?? (effort || 'Default')
}

/**
 * "Opus · High", or just "Opus" when the effort is the agent's own default.
 * The default model reads "Default model", as Start agent has always put it:
 * "Default" alone, beside an agent's icon, says nothing.
 */
export function selectionLabel(agent, sel) {
  const model = sel?.modelId ? modelName(agent, sel.modelId) : 'Default model'
  return sel?.effort ? `${model} · ${effortName(agent, sel.effort)}` : model
}

export function sameSelection(a, b) {
  return a?.agentId === b?.agentId && (a?.modelId ?? '') === (b?.modelId ?? '') && (a?.effort ?? '') === (b?.effort ?? '') &&
    (a?.autocompact ?? '') === (b?.autocompact ?? '')
}

function load(key, fallback) {
  try {
    const raw = localStorage.getItem(key)
    return raw ? JSON.parse(raw) : fallback
  } catch {
    return fallback
  }
}

function save(key, value) {
  try {
    localStorage.setItem(key, JSON.stringify(value))
  } catch {
    // Private mode: the prototype forgets on reload.
  }
}

/** The agent a connected client is, as the picker names it. */
export function agentIdOfClient(workspace) {
  const name = String(workspace?.agentClient?.name ?? '').toLowerCase()
  if (!name) return null
  if (name.includes('claude-code')) return 'claude-code'
  return PICKER_AGENTS.find((a) => name.includes(a.id.replace(/-acp$/, '')))?.id ?? null
}

/**
 * The picker's state for one task: what runs it, a different agent picked
 * but not yet handed the task (it takes over with the next message), and the
 * switches so far, which the thread draws as dividers.
 */
export function useTaskAgentPicker({ taskId, workspace }) {
  const key = computed(() => `agentrq.proto.picker.${taskId.value}`)
  const state = ref(load(key.value, null))

  function initial() {
    const agentId = agentIdOfClient(workspace.value) ?? 'claude-code'
    return { running: { agentId, modelId: 'opus', effort: 'high' }, staged: null, events: [] }
  }

  watch(key, (k) => { state.value = load(k, null) })
  watch([state, () => workspace.value?.agentClient?.name], () => {
    if (!state.value && workspace.value) state.value = initial()
  }, { immediate: true })
  watch(state, (s) => { if (s) save(key.value, s) }, { deep: true })

  const agents = ref([...PICKER_AGENTS])
  const running = computed(() => state.value?.running ?? null)
  const staged = computed(() => state.value?.staged ?? null)
  /** What the composer's chip shows: the agent the next message goes to. */
  const shown = computed(() => staged.value ?? running.value)
  const runningAgent = computed(() => findAgent(agents.value, running.value?.agentId))
  const stagedAgent = computed(() => (staged.value ? findAgent(agents.value, staged.value.agentId) : null))

  /** A pick from the picker: the same agent switches now, another waits for the next message. */
  function pick(sel) {
    if (!state.value || !sel) return
    const s = state.value
    if (sel.agentId === s.running.agentId) {
      s.staged = null
      if (!sameSelection(sel, s.running)) {
        s.events.push({ id: `switch-${Date.now()}`, type: 'model', from: s.running, to: sel, at: new Date().toISOString() })
        s.running = sel
      }
      return
    }
    s.staged = sel
  }

  /** Called as a message is sent: a staged agent takes the task over. */
  function beforeSend() {
    const s = state.value
    if (!s?.staged) return
    s.events.push({ id: `handoff-${Date.now()}`, type: 'handoff', from: s.running, to: s.staged, at: new Date().toISOString() })
    s.running = s.staged
    s.staged = null
  }

  /** The agent that wrote a message: whoever ran the task when it was written. */
  function agentAt(createdAt) {
    const at = Date.parse(createdAt ?? '')
    let agentId = state.value?.events.find((e) => e.type === 'handoff')?.from.agentId ?? running.value?.agentId
    for (const e of state.value?.events ?? []) {
      if (e.type === 'handoff' && Date.parse(e.at) <= at) agentId = e.to.agentId
    }
    return findAgent(agents.value, agentId)
  }

  const events = computed(() => state.value?.events ?? [])

  function addAgent(agent) {
    if (!agents.value.some((a) => a.id === agent.id)) agents.value.push(agent)
  }

  return { agents, running, staged, shown, runningAgent, stagedAgent, events, pick, beforeSend, agentAt, addAgent }
}
