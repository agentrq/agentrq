// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

import { ref } from 'vue'

import * as api from '../api'
import { launchTerminalSize } from './useLaunchTerminalSize'

/**
 * Signing an agent in from AgentRQ, however it signs in.
 *
 * The machine says how. An `agent` or `terminal` method is a login run in the
 * machine's terminal, which the person finishes there. An `env_var` method is
 * an API key typed here, which the machine keeps and the server never stores.
 */

/** Whether a method is an API key typed here rather than a login in a terminal. */
export function isKeyMethod(method) {
  return method?.type === 'env_var'
}

/** Whether every variable a key method needs holds a value on the machine. */
export function keysSaved(method) {
  const needed = (method?.vars ?? []).filter((v) => !v.optional)
  return needed.length > 0 && needed.every((v) => v.set)
}

/** What a method's switch reads: its kind, unless two share one. */
export function methodLabel(method, methods = []) {
  const kind = { env_var: 'API key', terminal: 'Terminal login' }[method?.type]
  const shared = kind && methods.filter((m) => m?.type === method.type).length > 1
  return (!shared && kind) || method?.name || method?.id || ''
}

/** The method a sign-in opens on: a saved key's, else the first. */
export function firstMethod(methods = []) {
  return methods.find((m) => isKeyMethod(m) && keysSaved(m)) ?? methods[0] ?? null
}

/**
 * The code a device sign-in asks for, out of the agent's message: groups of
 * capitals and digits joined by dashes, as ABCD-1234. Empty when there is none.
 */
export function signInCode(message) {
  const match = String(message ?? '').match(/\b[A-Z0-9]{3,}(?:-[A-Z0-9]{3,})+\b/)
  return match && /\d/.test(match[0]) ? match[0] : ''
}

/** How long a sign-in link lasts, as a phrase, or '' once it has expired or says nothing. */
export function expiresIn(expiresAt, now = Date.now()) {
  const left = Date.parse(expiresAt) - now
  if (Number.isNaN(left) || left <= 0) return ''
  const minutes = Math.ceil(left / 60000)
  return minutes <= 1 ? 'Expires in under a minute' : `Expires in ${minutes} min`
}

/**
 * Where a page opened from elsewhere goes back to: a path in this app only,
 * never another site's address a link could carry.
 */
export function backPath(back) {
  const path = typeof back === 'string' ? back : ''
  return path.startsWith('/') && !path.startsWith('//') && !path.startsWith('/\\') ? path : ''
}

/**
 * What a key form sends: each typed value trimmed, as a pasted key often
 * carries a space or a newline, and only those typed. An empty value removes
 * a saved key on the machine, so a field left blank must not be sent.
 */
export function typedKeys(typed = {}) {
  return Object.entries(typed)
    .map(([name, value]) => ({ name, value: String(value ?? '').trim() }))
    .filter((v) => v.value)
}

/**
 * One agent's sign-in methods on one machine, and what is done with them.
 *
 * @param {object} deps
 * @param {() => string} deps.getMachineId
 * @param {() => string} deps.getWorkspaceId the workspace a terminal login
 *        runs in, as its folder is where the agent runs
 * @param {() => string} deps.getAgent
 * @param {() => boolean} [deps.getAllowUnverified] the person's consent to an
 *        agent with no checksum, which its login installs as a launch would
 */
export function useAgentSignIn({
  getMachineId,
  getWorkspaceId,
  getAgent,
  getAllowUnverified = () => false,
  fetchAcpAuthMethods = (...a) => api.fetchAcpAuthMethods(...a),
  saveAcpAgentKeys = (...a) => api.saveAcpAgentKeys(...a),
  startAgentSignIn = (...a) => api.startAgentSignIn(...a),
  measureTerminalSize = launchTerminalSize,
}) {
  const methods = ref([])
  // False for a machine that could not say, told apart from an agent that
  // has nothing to sign in with.
  const listed = ref(false)
  const loading = ref(false)
  const error = ref('')
  // The method being started or saved; one at a time.
  const busy = ref('')

  const agent = () => (getAgent() ?? '').trim()

  let asked = 0
  /** Asks the machine; the answer to an older ask is dropped. */
  async function load() {
    const ask = ++asked
    methods.value = []
    listed.value = false
    error.value = ''
    const machineId = getMachineId()
    loading.value = Boolean(machineId && agent())
    if (!loading.value) return
    try {
      const data = await fetchAcpAuthMethods(machineId, agent())
      if (ask !== asked) return
      methods.value = Array.isArray(data?.methods) ? data.methods : []
      listed.value = data?.listed === true
    } catch (err) {
      if (ask !== asked) return
      error.value = err?.message || 'Could not ask the machine how the agent signs in'
    }
    loading.value = false
  }

  /** Opens a terminal on the machine for the agent: the session to open, or null. */
  async function inTerminal(how, mark) {
    const workspaceId = getWorkspaceId()
    if (!workspaceId || busy.value) return null
    error.value = ''
    busy.value = mark
    try {
      const { cols, rows } = await measureTerminalSize()
      const created = await startAgentSignIn(workspaceId, {
        machineId: getMachineId(),
        agent: agent(),
        ...how,
        allowUnverified: getAllowUnverified(),
        cols,
        rows,
      })
      return created?.session ?? null
    } catch (err) {
      error.value = err?.message || 'Failed to start the sign-in'
      return null
    } finally {
      busy.value = ''
    }
  }

  /** Runs a login method in a terminal on the machine. */
  const signIn = (method) => inTerminal({ method: method.id, methodType: method.type }, method.id)
  /**
   * Installs the agent in a terminal on the machine: its download shown, a
   * login offered if it asks for one. No method is what says install.
   */
  const install = () => inTerminal({ method: '', methodType: 'install' }, 'install')

  /** Saves a key method's typed values on the machine, then asks it again. */
  async function saveKeys(method, typed) {
    const values = typedKeys(typed)
    if (!values.length || busy.value) return false
    error.value = ''
    busy.value = method.id
    try {
      await saveAcpAgentKeys(getMachineId(), { agent: agent(), method: method.id, values })
    } catch (err) {
      error.value = err?.message || 'Failed to save the keys'
      return false
    } finally {
      busy.value = ''
    }
    await load()
    return true
  }

  return { methods, listed, loading, error, busy, load, signIn, install, saveKeys }
}

/**
 * Whether a sign-in link the workspace shows is still waited on. The server
 * takes it down when it expires; this hides one a page loaded just before.
 */
export function signInShown(signIn, now = Date.now()) {
  if (!signIn?.requestId) return false
  const expires = Date.parse(signIn.expiresAt)
  return Number.isNaN(expires) || expires > now
}

/**
 * The card a workspace shows while its agent waits for the person to sign in
 * at a link: Done once they have, Cancel to give up. Either way the agent is
 * answered and the card is taken down.
 *
 * @param {object} deps
 * @param {() => string} deps.getWorkspaceId
 * @param {() => object|undefined} deps.getSignIn the workspace's `agentSignIn`
 * @param {() => void} deps.clear takes the card down once answered
 */
export function useAgentSignInCard({ getWorkspaceId, getSignIn, clear, answerAgentSignIn = (...a) => api.answerAgentSignIn(...a) }) {
  // The action being sent, '' for none.
  const sending = ref('')
  const error = ref('')

  async function answer(action) {
    const signIn = getSignIn()
    if (!signIn?.requestId || sending.value) return
    sending.value = action
    error.value = ''
    try {
      await answerAgentSignIn(getWorkspaceId(), signIn.requestId, action)
      clear()
    } catch (err) {
      error.value = err?.message || 'The agent is no longer waiting for this sign-in'
    } finally {
      sending.value = ''
    }
  }

  return { sending, error, answer }
}
