// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * What a session page says when its agent waits on a sign-in or fails one.
 *
 * The agent's own words point to a terminal on the machine, which is the one
 * place the person usually is not; AgentRQ signs it in from here instead, but
 * only on an agentrqd that can (agentSignIn, from 0.27.2). On an older one
 * the only way forward is updating it, so that is what the page says first.
 */
import { versionAtLeast } from '../composables/useMachineFormat'

/** The first agentrqd that signs agents in from AgentRQ. */
export const AGENT_SIGN_IN_VERSION = '0.27.2'

// The gateway's own notes, as it relays an agent's sign-in: waiting for one,
// or giving up on it.
const AUTH = /\[auth\] (?:The agent requires authentication|Authentication failed)/

/** Whether text an agent printed says it waits on a sign-in, or failed one. */
export function needsAuth(text) {
  return AUTH.test(text ?? '')
}

/**
 * The notice for a machine: `update` when its agentrqd cannot sign agents in.
 * An unknown version (a development build) is taken to be able to.
 */
export function authNotice(machine) {
  const name = (machine?.name ?? '').trim() || 'this machine'
  if (versionAtLeast(machine?.version, AGENT_SIGN_IN_VERSION) === false) {
    return { update: true, text: `Update agentrqd on ${name} to sign this agent in from AgentRQ.` }
  }
  return { update: false, text: `This agent isn't signed in on ${name}. Sign it in from AgentRQ.` }
}

/**
 * A watcher of a terminal's output that calls `found` once, the first time
 * the output says the agent needs a sign-in. A line can arrive in pieces, so
 * the end of what came before is kept to read with the next piece.
 */
export function authWatcher(found) {
  const decoder = new TextDecoder()
  let tail = ''
  let done = false
  return (bytes) => {
    if (done) return
    tail = (tail + decoder.decode(bytes, { stream: true })).slice(-512)
    if (!needsAuth(tail)) return
    done = true
    found()
  }
}
