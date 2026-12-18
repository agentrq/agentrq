// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * What a session page says when its agent waits on a sign-in: update an
 * agentrqd too old to sign agents in, or sign it in from AgentRQ.
 */
import { describe, it, expect, vi } from 'vitest'
import { AGENT_SIGN_IN_VERSION, authNotice, authWatcher, needsAuth } from '../src/utils/agentAuthNotice'

const WAITING = '[auth] The agent requires authentication (oauth-personal); waiting for sign-in...'
const FAILED = '[auth] Authentication failed (oauth-personal): No browser is available here (this is a remote (SSH) session).'
const bytes = (s) => new TextEncoder().encode(s)

describe('needsAuth', () => {
  it("reads the gateway's notes on a sign-in it waits on or failed", () => {
    expect(needsAuth(WAITING)).toBe(true)
    expect(needsAuth(`npm notice\r\n${FAILED}\r\n`)).toBe(true)
  })

  it('ignores anything else, and nothing at all', () => {
    expect(needsAuth('[auth] Signed in as someone@example.com')).toBe(false)
    expect(needsAuth('The agent requires authentication')).toBe(false)
    expect(needsAuth(undefined)).toBe(false)
  })
})

describe('authNotice', () => {
  it('says to update an agentrqd older than the one that signs agents in', () => {
    expect(AGENT_SIGN_IN_VERSION).toBe('0.27.2')
    expect(authNotice({ name: 'build-box', version: '0.27.1' })).toEqual({
      update: true,
      text: 'Update agentrqd on build-box to sign this agent in from AgentRQ.',
    })
  })

  it('points to Sign in on one that can, or whose version is unknown', () => {
    const signIn = { update: false, text: "This agent isn't signed in on build-box. Sign it in from AgentRQ." }
    expect(authNotice({ name: 'build-box', version: '0.27.2' })).toEqual(signIn)
    expect(authNotice({ name: 'build-box', version: 'dev' })).toEqual(signIn)
  })

  it('names the machine generically when it has no name', () => {
    expect(authNotice({ version: '0.20.0' }).text).toBe('Update agentrqd on this machine to sign this agent in from AgentRQ.')
    expect(authNotice(null).text).toBe("This agent isn't signed in on this machine. Sign it in from AgentRQ.")
  })
})

describe('authWatcher', () => {
  it('tells once, even when the line arrives in pieces', () => {
    const found = vi.fn()
    const watch = authWatcher(found)
    watch(bytes('starting agent\r\n[au'))
    expect(found).not.toHaveBeenCalled()
    watch(bytes('th] The agent requires authentication (oauth-personal)'))
    expect(found).toHaveBeenCalledTimes(1)
    watch(bytes(`\r\n${FAILED}`))
    expect(found).toHaveBeenCalledTimes(1)
  })

  it('stays quiet for an agent that never asks', () => {
    const found = vi.fn()
    const watch = authWatcher(found)
    for (let i = 0; i < 50; i++) watch(bytes('working on it '.repeat(10)))
    expect(found).not.toHaveBeenCalled()
  })
})
