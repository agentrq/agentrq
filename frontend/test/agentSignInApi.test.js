// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

import { describe, it, expect, vi, afterEach } from 'vitest'
import { answerAgentSignIn, fetchAcpAuthMethods, saveAcpAgentKeys, startAgentSignIn } from '../src/api.js'

const answer = (res) => vi.stubGlobal('fetch', vi.fn().mockResolvedValue(res))
const ok = (body = {}) => ({ ok: true, status: 200, json: async () => body })
const refused = (body) => ({ ok: false, status: 409, json: async () => body })
const sent = () => {
  const [url, init = {}] = fetch.mock.calls[0]
  return { url, method: init.method ?? 'GET', body: init.body ? JSON.parse(init.body) : undefined }
}

afterEach(() => vi.unstubAllGlobals())

describe('fetchAcpAuthMethods', () => {
  it('asks the machine how the agent signs in', async () => {
    answer(ok({ agent: 'gemini', methods: [{ id: 'key', type: 'env_var' }], listed: true }))
    expect(await fetchAcpAuthMethods('m1', 'gemini cli')).toEqual({ agent: 'gemini', methods: [{ id: 'key', type: 'env_var' }], listed: true })
    expect(sent()).toEqual({ url: '/api/v1/machines/m1/acp-auth-methods?agent=gemini+cli', method: 'GET', body: undefined })
  })

  it('throws the server\'s reason, or says what failed', async () => {
    answer(refused({ error: { message: 'the machine is not connected' } }))
    await expect(fetchAcpAuthMethods('m1', 'gemini')).rejects.toThrow('the machine is not connected')
    answer(refused(null))
    await expect(fetchAcpAuthMethods('m1', 'gemini')).rejects.toThrow('Could not ask the machine how the agent signs in')
  })
})

describe('saveAcpAgentKeys', () => {
  it('sends the typed values to the machine', async () => {
    answer({ ok: true, status: 204, json: async () => null })
    const values = [{ name: 'GEMINI_API_KEY', value: 'k' }]
    expect(await saveAcpAgentKeys('m1', { agent: 'gemini', method: 'key', values })).toBe(true)
    expect(sent()).toEqual({ url: '/api/v1/machines/m1/acp-agent-keys', method: 'POST', body: { agent: 'gemini', method: 'key', values } })
  })

  it('throws the machine\'s refusal, or says what failed', async () => {
    answer(refused({ error: { message: 'gemini does not read OTHER' } }))
    await expect(saveAcpAgentKeys('m1', { agent: 'gemini', method: 'key', values: [] })).rejects.toThrow('gemini does not read OTHER')
    answer(refused({}))
    await expect(saveAcpAgentKeys('m1', { agent: 'gemini', method: 'key', values: [] })).rejects.toThrow('Failed to save the keys')
  })
})

describe('startAgentSignIn', () => {
  it('starts the login in a terminal, sending the defaults for what is left out', async () => {
    answer(ok({ session: { id: 's1' } }))
    expect(await startAgentSignIn('ws1', { agent: 'claude', method: 'login' })).toEqual({ session: { id: 's1' } })
    expect(sent()).toEqual({
      url: '/api/v1/workspaces/ws1/agent/sign-in',
      method: 'POST',
      body: { machineId: '', agent: 'claude', method: 'login', methodType: '', allowUnverified: false, cols: 0, rows: 0 },
    })
  })

  it('sends the machine, the method\'s type, the consent and the terminal\'s size', async () => {
    answer(ok({ session: { id: 's1' } }))
    await startAgentSignIn('ws1', { machineId: 'm1', agent: 'x', method: 'login', methodType: 'terminal', allowUnverified: true, cols: 120, rows: 40 })
    expect(sent().body).toEqual({ machineId: 'm1', agent: 'x', method: 'login', methodType: 'terminal', allowUnverified: true, cols: 120, rows: 40 })
  })

  it('throws the server\'s reason, or says what failed', async () => {
    answer(refused({ error: { message: 'the machine is busy' } }))
    await expect(startAgentSignIn('ws1', { agent: 'x', method: 'login' })).rejects.toThrow('the machine is busy')
    answer(refused(null))
    await expect(startAgentSignIn('ws1', { agent: 'x', method: 'login' })).rejects.toThrow('Failed to start the sign-in')
  })
})

describe('answerAgentSignIn', () => {
  it('answers the link the agent waits on', async () => {
    answer({ ok: true, status: 204, json: async () => null })
    expect(await answerAgentSignIn('ws1', 'r1', 'accept')).toBe(true)
    expect(sent()).toEqual({ url: '/api/v1/workspaces/ws1/agent/sign-in/answer', method: 'POST', body: { requestId: 'r1', action: 'accept' } })
  })

  it('throws when the agent no longer waits', async () => {
    answer(refused({ error: { message: 'no sign-in is waiting' } }))
    await expect(answerAgentSignIn('ws1', 'r1', 'cancel')).rejects.toThrow('no sign-in is waiting')
    answer(refused(null))
    await expect(answerAgentSignIn('ws1', 'r1', 'cancel')).rejects.toThrow('The agent is no longer waiting for this sign-in')
  })
})
