// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * One picker for what a launch runs: the agent, its model and effort, and
 * Claude Code's auto-compact window. Every launch form reaches it through
 * `useLaunchPicker`, so they cannot disagree (#1425).
 *
 * Every list in it is a real answer, never a stand-in: the agents are the ACP
 * registry's and the machine's own, Claude Code's models are what the
 * machine's Claude reported (its aliases until then), and an ACP agent's are
 * what the machine's gateway reports for it once it is picked.
 */

import { computed, ref, watch } from 'vue'
import { CLAUDE_CODE_AUTOCOMPACTS, CLAUDE_CODE_EFFORTS, lastAgentParams, usedAcpAgents } from './useAgentLaunch'

/** Claude Code, which the daemon runs in a terminal rather than over ACP. */
export const CLAUDE_CODE = Object.freeze({ id: 'claude-code', kind: 'terminal', name: 'Claude Code' })

/**
 * The ACP agents the rail offers first, after Claude Code, where the registry
 * or the machine has them. Those launched before follow, and + has the rest.
 */
export const RAIL_FIRST = ['claude-acp', 'codex-acp', 'antigravity-acp', 'kilo', 'opencode']

/** How many agents launched before the rail adds after RAIL_FIRST. */
export const RAIL_USED = 4

/** An agent's own default model, the blank one. */
export const DEFAULT_MODEL = Object.freeze({ id: '', name: 'Default' })

/** An ACP agent as the rail and the + list show it: one the list does not know is named by its id. */
export function acpAgent(agent) {
  return { id: agent.id, kind: 'acp', name: agent.name || agent.id, unverified: !!agent.unverified }
}

/**
 * The rail: Claude Code, the first few ACP agents this machine or the
 * registry has, the ones launched before, those picked here, each once.
 */
export function railAgents(acpAgents = [], { used = [], picked = [] } = {}) {
  const known = new Map(acpAgents.filter((a) => a?.id).map((a) => [a.id, a]))
  const rail = [CLAUDE_CODE]
  const add = (id) => {
    if (id && !rail.some((a) => a.id === id)) rail.push(acpAgent(known.get(id) ?? { id }))
  }
  RAIL_FIRST.filter((id) => known.has(id)).forEach(add)
  used.slice(0, RAIL_USED).forEach(add)
  picked.forEach(add)
  return rail
}

/**
 * The agents attached to a workspace, each with what it reports. A server
 * that lists none still names the one it has.
 */
export function attachedAgents(workspace) {
  const listed = (workspace?.agents ?? []).filter((a) => a?.agent)
  if (listed.length) return listed
  const client = workspace?.agentConnected ? workspace.agentClient : null
  const id = client?.agent || client?.name
  return id ? [{ ...client, agent: id, models: workspace.agentModels, effort: workspace.agentEffort }] : []
}

/** Whether the agent a task names, by either of its names, is attached. */
export function isAgentAttached(workspace, agent) {
  return attachedAgents(workspace).some((a) => a.agent === agent || a.name === agent)
}

/** An agent as people know it: Claude Code, the registry's name, else its id. */
export function agentTitle(id, registry = []) {
  if (id === CLAUDE_CODE.id) return CLAUDE_CODE.name
  return registry.find((a) => a?.id === id)?.name || id
}

/**
 * An agent as people know it, by either of its names: the title it reports
 * when it is attached, else agentTitle's; "Agent" for none.
 */
export function agentDisplayName(workspace, agent) {
  if (!agent) return 'Agent'
  return attachedAgents(workspace).find((a) => a.agent === agent || a.name === agent)?.title || agentTitle(agent)
}

/** Who wrote a reply, as its header names it: "Codex · GPT-5 · High", or "Agent". */
export function messageWriter(workspace, message) {
  if (!message.agent) return 'Agent'
  return [agentDisplayName(workspace, message.agent), message.agentModel, message.agentEffort].filter(Boolean).join(' · ')
}

/**
 * Who a task's icon in a list stands for, as its tooltip says it: "Claude Code
 * is working", or "worked" once the task is no longer ongoing, and under it
 * the model and reasoning level it said it ran, "Opus 5.6 · High".
 */
export function taskAgentTip(workspace, task) {
  if (!task.agent) return ''
  const who = `${agentDisplayName(workspace, task.agent)} ${task.status === 'ongoing' ? 'is working' : 'worked'}`
  return [who, [task.agentModel, task.agentEffort].filter(Boolean).join(' · ')].filter(Boolean).join('\n')
}

/**
 * A task's rail: the agents attached to the workspace first, by the id each
 * was started as and marked running, then those a launch offers, each once.
 * Any of them may be the task's, running or not.
 */
export function taskRailAgents(attached = [], acpAgents = [], { used = [], picked = [] } = {}) {
  const rail = attached
    .filter((a) => a?.agent)
    .map((a) => ({ ...(a.agent === CLAUDE_CODE.id ? CLAUDE_CODE : { id: a.agent, kind: 'acp', name: a.title || a.name || a.agent }), running: true }))
  for (const a of railAgents(acpAgents, { used, picked: picked.filter(Boolean) })) {
    if (!rail.some((r) => r.id === a.id)) rail.push(a)
  }
  return rail
}

/**
 * A model list in the agent's own groups: the unnamed group first, where the
 * default lives, then the agent's in the order it gave them.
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

/**
 * The models to offer for an ACP agent: its default, then what the machine
 * reported. The agent's own `default` entry names the default instead of
 * standing beside it, as Claude Code's list does, and a model picked that the
 * list lacks (remembered, or typed) is still shown, so it can be seen chosen.
 */
export function acpModelList(reported = [], picked = '') {
  const listed = reported.filter((m) => typeof m?.id === 'string' && m.id)
  const fallback = listed.find((m) => m.id === 'default')
  const models = listed.filter((m) => m !== fallback).map((m) => ({ id: m.id, name: m.name || m.id, group: m.group }))
  const first = { ...DEFAULT_MODEL, name: fallback?.description ? `Default (${fallback.description})` : DEFAULT_MODEL.name }
  const own = picked && !models.some((m) => m.id === picked) ? [{ id: picked, name: picked }] : []
  return [first, ...own, ...models]
}

/** A model's name in a list, or its id where the list lacks it. */
export function modelName(models, id) {
  return models.find((m) => m.id === (id ?? ''))?.name ?? (id || DEFAULT_MODEL.name)
}

/** An effort level's name. */
export function effortName(id) {
  return CLAUDE_CODE_EFFORTS.find((e) => e.id === (id ?? ''))?.name ?? id
}

/**
 * What a folded launch line says it runs: "GPT-5.6 Sol · High", and "default
 * model" when none is picked, as Start agent has always put it.
 */
export function pickLabel(models, sel) {
  const model = sel?.model ? modelName(models, sel.model) : 'default model'
  return sel?.effort ? `${model} · ${effortName(sel.effort)}` : model
}

/**
 * The picker in a launch form, over the launch's own kind and parameters:
 * nothing is copied, so the form starts exactly what the picker shows, and
 * what the launcher restores (a workspace's last launch) is what it shows.
 *
 * `launcher` is what `useAgentLaunch` or `useWorkspaceAgentLaunch` returns.
 */
export function useLaunchPicker(launcher, getWorkspaceId) {
  const { kind, params, acpAgents, acpModels, acpModes, acpCurrentMode, acpAgentState, modelsLoading, claudeModels, pickAcpAgent } = launcher
  const used = usedAcpAgents()
  // Agents picked here stay on the rail after another is picked.
  const picked = ref([])

  const selection = computed({
    get() {
      const p = params.value
      if (kind.value !== 'acp-gateway') {
        return { agent: CLAUDE_CODE.id, model: p.model ?? '', effort: p.effort ?? '', autocompact: p.autocompact ?? '' }
      }
      return { agent: (p.agent ?? '').trim(), model: p.model ?? '', effort: p.effort ?? '', autocompact: '' }
    },
    set(next) {
      const before = selection.value.agent
      if (next.agent === CLAUDE_CODE.id) {
        kind.value = 'claude-code'
        params.value = { ...params.value, model: next.model ?? '', effort: next.effort ?? '', autocompact: next.autocompact ?? '' }
        return
      }
      kind.value = 'acp-gateway'
      if (next.agent !== before) {
        pickAcpAgent(next.agent)
        if (!picked.value.includes(next.agent)) picked.value.push(next.agent)
      }
      params.value = { ...params.value, agent: next.agent, model: next.model ?? '', effort: next.effort ?? '' }
    },
  })

  const agents = computed(() => railAgents(acpAgents.value, { used, picked: [...picked.value, selection.value.agent] }))
  const agent = computed(() => agents.value.find((a) => a.id === selection.value.agent) ?? CLAUDE_CODE)
  const isClaudeCode = computed(() => agent.value.id === CLAUDE_CODE.id)

  const models = computed(() => (isClaudeCode.value ? claudeModels.value : acpModelList(acpModels.value, selection.value.model)))
  const autocompacts = computed(() => (isClaudeCode.value ? CLAUDE_CODE_AUTOCOMPACTS : null))
  const loading = computed(() => !isClaudeCode.value && modelsLoading.value)

  /** Why an ACP agent's list holds only its default, said under it. */
  // Where the agent stands on the machine; Claude Code's own terminal says
  // nothing here, and an older machine says nothing at all.
  const state = computed(() => (isClaudeCode.value || modelsLoading.value ? '' : acpAgentState?.value ?? ''))

  const modelsNote = computed(() => {
    if (isClaudeCode.value || modelsLoading.value || models.value.length > 1 || state.value === 'signInRequired' || state.value === 'notInstalled') return ''
    return getWorkspaceId() ? 'This machine listed no models for it yet. Type one, or start on its default.' : `Pick a workspace to list ${agent.value.name}'s models.`
  })

  // What each agent was given in this form, so picking it again brings that
  // back before the workspace's stored launch; another workspace starts over.
  const session = new Map()
  watch(getWorkspaceId, () => session.clear(), { flush: 'sync' })
  watch(selection, (sel) => session.set(sel.agent, { model: sel.model, effort: sel.effort, autocompact: sel.autocompact }), { immediate: true })

  /** An agent's own last model and effort here, for the picker to bring back. */
  const recall = (id) => session.get(id) ?? lastAgentParams(getWorkspaceId(), id)

  const label = computed(() => pickLabel(models.value, selection.value))

  // An ACP agent's session modes, as its probe listed them, and the one it
  // starts in: the pick, else the agent's own.
  const modes = computed(() => (isClaudeCode.value ? [] : acpModes.value))
  const mode = computed({
    get: () => params.value.mode || acpCurrentMode.value,
    set: (id) => {
      params.value = { ...params.value, mode: id }
    },
  })

  return { selection, agents, agent, models, autocompacts, loading, modelsNote, state, recall, label, modes, mode }
}
