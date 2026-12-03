// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * Handing a task to another agent from its reply box. Another agent picked on
 * the chip is only staged; the reply box then reads "Hand this task to Codex…",
 * and Send hands the task over with what was typed: the server starts the
 * task over for that agent, which reads the thread, and this starts the agent
 * where it is not running yet.
 */

import * as api from '../api'
import { agentDisplayName, isAgentAttached } from './useAgentPicker'
import { startTaskAgent } from './useTaskAgentStart'

/** The type of the divider a handoff posts in the thread. */
export const HANDOFF_TYPE = 'agent_handoff'

/** Whether a message is the divider a handoff posted. */
export function isHandoffDivider(message) {
  return message.metadata?.type === HANDOFF_TYPE
}

/** The divider as it reads: "Handed off · Claude Code → Codex · gpt-5 · high". */
export function handoffLine(workspace, meta) {
  const to = agentDisplayName(workspace, meta.to)
  const move = meta.from ? `${agentDisplayName(workspace, meta.from)} → ${to}` : `to ${to}`
  return ['Handed off', move, meta.model, meta.effort].filter(Boolean).join(' · ')
}

/** What the reply box says while a handoff is staged. */
export function handoffPlaceholder(workspace, staged) {
  return `Hand this task to ${agentDisplayName(workspace, staged.agent)}… (Cmd ⌘ + Enter to send)`
}

/** What Send will do, said under the reply box while a handoff is staged. */
export function handoffNotice(workspace, staged) {
  const name = agentDisplayName(workspace, staged.agent)
  return isAgentAttached(workspace, staged.agent)
    ? `Send hands this task to ${name}, which starts it over and reads the thread.`
    : `Send starts ${name} and hands it this task, which it starts over, reading the thread.`
}

/**
 * Hands the task to the staged agent with text, then starts that agent if it
 * is not running here. Resolves to the task as handed over, and the reason
 * the agent could not be started, when it could not; rejects with the
 * server's refusal.
 */
export async function sendHandoff(workspace, taskId, staged, text, deps = {}) {
  const {
    // Read when called, so a test's partial mock of the API never trips here.
    handOffTask = (...a) => api.handOffTask(...a),
    start = startTaskAgent,
  } = deps
  const { task } = await handOffTask(workspace.id, taskId, { agent: staged.agent, model: staged.model, effort: staged.effort, text })
  const { reason } = await start(workspace, staged.agent)
  return { task, reason }
}
