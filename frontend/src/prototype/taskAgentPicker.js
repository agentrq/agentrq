// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * PROTOTYPE, not for merging: the task side of the agent picker, its chip in
 * the task composer and the New Task form. Its model lists are fixed
 * stand-ins (one of them a model router's whole catalogue), and switches and
 * handoffs are kept in this browser only, until the server knows which agent
 * and model a task uses (design: Pano 0mz71gOQbjY, section 9.5). The launch
 * forms' picker is `useAgentPicker`, on real lists.
 */
import { computed, ref, watch } from 'vue'
import { CLAUDE_CODE_AUTOCOMPACTS, CLAUDE_CODE_EFFORTS, CLAUDE_CODE_MODELS } from '../composables/useAgentLaunch'
import KILO_MODELS from './kilo-models.json'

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

/** An agent's entry: from the rail, else one added from the registry, with its default model only. */
export function findAgent(agents, id) {
  return agents.find((a) => a.id === id) ?? (id ? { id, kind: 'acp', name: id, efforts: CLAUDE_CODE_EFFORTS, models: DEFAULT_ONLY } : null)
}

/** A registry agent added from +, as the rail holds one. */
export function agentEntry(agent) {
  return { ...findAgent([], agent.id), name: agent.name || agent.id }
}

export function modelName(agent, modelId) {
  return agent?.models?.find((m) => m.id === (modelId ?? ''))?.name ?? (modelId || 'Default')
}

export function effortName(agent, effort) {
  return agent?.efforts?.find((e) => e.id === (effort ?? ''))?.name ?? (effort || 'Default')
}

/** "Opus · High", or just "Opus" when the effort is the agent's own default. */
export function selectionLabel(agent, sel) {
  const model = sel?.modelId ? modelName(agent, sel.modelId) : 'Default model'
  return sel?.effort ? `${model} · ${effortName(agent, sel.effort)}` : model
}

export function sameSelection(a, b) {
  return a?.agentId === b?.agentId && (a?.modelId ?? '') === (b?.modelId ?? '') && (a?.effort ?? '') === (b?.effort ?? '') &&
    (a?.autocompact ?? '') === (b?.autocompact ?? '')
}

/** The launch picker's shape, `{ agent, model, effort, autocompact }`, from this file's. */
export function toPanel(sel) {
  return { agent: sel?.agentId ?? '', model: sel?.modelId ?? '', effort: sel?.effort ?? '', autocompact: sel?.autocompact ?? '' }
}

/** This file's shape back from the launch picker's. */
export function fromPanel(sel) {
  return { agentId: sel.agent, modelId: sel.model, effort: sel.effort, autocompact: sel.autocompact }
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

const PICKS_KEY = 'agentrq.proto.picks'

function readPicks() {
  const all = load(PICKS_KEY, {})
  return all && typeof all === 'object' && !Array.isArray(all) ? all : {}
}

/** The workspace's last pick in a task, or null. */
export function lastPick(workspaceId) {
  const ws = readPicks()[String(workspaceId)]
  const own = ws?.last ? ws.agents?.[ws.last] : null
  return own ? { agentId: ws.last, ...own } : null
}

/** An agent's own last pick in a task in the workspace, or null. */
export function recallPick(workspaceId, agentId) {
  const own = readPicks()[String(workspaceId)]?.agents?.[agentId]
  return own ? { model: own.modelId ?? '', effort: own.effort ?? '', autocompact: own.autocompact ?? '' } : null
}

/** Remembers a pick switched to or handed a task. */
export function rememberPick(workspaceId, sel) {
  if (!workspaceId || !sel?.agentId) return
  const all = readPicks()
  const ws = all[String(workspaceId)] ?? {}
  const own = { modelId: sel.modelId ?? '', effort: sel.effort ?? '', autocompact: sel.autocompact ?? '' }
  all[String(workspaceId)] = { last: sel.agentId, agents: { ...(ws.agents ?? {}), [sel.agentId]: own } }
  save(PICKS_KEY, all)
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
        rememberPick(workspace.value?.id, sel)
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
    rememberPick(workspace.value?.id, s.running)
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
    if (!agents.value.some((a) => a.id === agent.id)) agents.value.push(agentEntry(agent))
  }

  const recall = (agentId) => recallPick(workspace.value?.id, agentId)

  return { agents, running, staged, shown, runningAgent, stagedAgent, events, pick, beforeSend, agentAt, addAgent, recall }
}
