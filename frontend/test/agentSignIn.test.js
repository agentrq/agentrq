// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * Signing an agent in: the methods a machine lists for it, a login run in a
 * terminal there, an API key saved there, and the link a workspace shows.
 */

import { describe, expect, it, vi } from 'vitest'

const api = vi.hoisted(() => ({
  fetchAcpAuthMethods: vi.fn(),
  saveAcpAgentKeys: vi.fn(),
  startAgentSignIn: vi.fn(),
  answerAgentSignIn: vi.fn(),
}))
vi.mock('../src/api', () => api)

import {
  backPath,
  expiresIn,
  firstMethod,
  isKeyMethod,
  keysSaved,
  methodLabel,
  signInCode,
  signInShown,
  typedKeys,
  useAgentSignIn,
  useAgentSignInCard,
} from '../src/composables/useAgentSignIn'

const TERMINAL = { id: 'device', name: 'Sign in with a device code', type: 'terminal' }
const KEY = {
  id: 'api-key',
  name: 'API key',
  type: 'env_var',
  vars: [
    { name: 'EXAMPLE_API_KEY', secret: true, set: false },
    { name: 'EXAMPLE_BASE_URL', optional: true },
  ],
  link: 'https://example.com/keys',
}

/** A deferred promise, to hold an answer back. */
function later() {
  let resolve
  let reject
  const promise = new Promise((res, rej) => {
    resolve = res
    reject = rej
  })
  return { promise, resolve, reject }
}

function signIn(overrides = {}) {
  const state = { machineId: 'm1', workspaceId: 'ws1', agent: ' example-agent ', allowUnverified: false }
  const deps = {
    fetchAcpAuthMethods: vi.fn().mockResolvedValue({ agent: 'example-agent', methods: [TERMINAL, KEY], listed: true }),
    saveAcpAgentKeys: vi.fn().mockResolvedValue(true),
    startAgentSignIn: vi.fn().mockResolvedValue({ session: { id: 's9', kind: 'acp-login' } }),
    measureTerminalSize: vi.fn().mockResolvedValue({ cols: 100, rows: 30 }),
    ...overrides,
  }
  const s = useAgentSignIn({
    getMachineId: () => state.machineId,
    getWorkspaceId: () => state.workspaceId,
    getAgent: () => state.agent,
    getAllowUnverified: () => state.allowUnverified,
    ...deps,
  })
  return { s, state, deps }
}

describe('methodLabel', () => {
  it('names a way by its kind, unless two share one, and else by its name or id', () => {
    const key = { id: 'k', name: 'Example key', type: 'env_var' }
    const login = { id: 't', name: 'Device login', type: 'terminal' }
    expect(methodLabel(key, [key, login])).toBe('API key')
    expect(methodLabel(login, [key, login])).toBe('Terminal login')
    expect(methodLabel(login, [login, { ...login, id: 't2' }])).toBe('Device login')
    expect(methodLabel({ id: 'oauth', type: 'agent' })).toBe('oauth')
    expect(methodLabel({ id: 'oauth', name: 'Log in', type: 'agent' })).toBe('Log in')
    expect(methodLabel(null)).toBe('')
  })
})

describe('firstMethod', () => {
  it('opens on a saved key, else the first way, else none', () => {
    const saved = { id: 'k', type: 'env_var', vars: [{ name: 'K', set: true }] }
    const login = { id: 't', type: 'terminal' }
    expect(firstMethod([login, saved])).toBe(saved)
    expect(firstMethod([login, { ...saved, vars: [{ name: 'K' }] }])).toBe(login)
    expect(firstMethod([])).toBeNull()
    expect(firstMethod()).toBeNull()
  })
})

describe('signInCode', () => {
  it('finds a device code in the agent\'s words, and nothing in words with none', () => {
    expect(signInCode('Enter code ABCD-1234 at the link')).toBe('ABCD-1234')
    expect(signInCode('Your code: WDJB-MJHT-7F3K')).toBe('WDJB-MJHT-7F3K')
    // Capitals with no digit are words, as a model or company name.
    expect(signInCode('Sign in to OPEN-AI first')).toBe('')
    expect(signInCode('Sign in at the link')).toBe('')
    expect(signInCode(undefined)).toBe('')
  })
})

describe('expiresIn', () => {
  const now = Date.parse('2026-12-04T10:00:00Z')
  it('counts minutes left, rounded up, and says nothing once passed or unknown', () => {
    expect(expiresIn('2026-12-04T10:09:30Z', now)).toBe('Expires in 10 min')
    expect(expiresIn('2026-12-04T10:01:00Z', now)).toBe('Expires in under a minute')
    expect(expiresIn('2026-12-04T10:00:00Z', now)).toBe('')
    expect(expiresIn('soon', now)).toBe('')
    expect(expiresIn(undefined)).toBe('')
  })
})

describe('backPath', () => {
  it('goes back only within this app', () => {
    expect(backPath('/workspaces/ws1/tasks/t1?x=1')).toBe('/workspaces/ws1/tasks/t1?x=1')
    for (const away of ['//evil.example', '/\\evil.example', 'https://evil.example', '', undefined, ['/a']]) {
      expect(backPath(away)).toBe('')
    }
  })
})

describe('isKeyMethod', () => {
  it('is an API key typed here, and nothing else', () => {
    expect(isKeyMethod(KEY)).toBe(true)
    expect(isKeyMethod(TERMINAL)).toBe(false)
    expect(isKeyMethod({ type: 'agent' })).toBe(false)
    expect(isKeyMethod(undefined)).toBe(false)
  })
})

describe('keysSaved', () => {
  it('is every variable the method needs holding a value on the machine', () => {
    expect(keysSaved(KEY)).toBe(false)
    expect(keysSaved({ ...KEY, vars: [{ name: 'A', set: true }, { name: 'B', optional: true }] })).toBe(true)
    expect(keysSaved({ ...KEY, vars: [{ name: 'A', set: true }, { name: 'B', set: false }] })).toBe(false)
  })

  it('is false for a method with nothing it needs', () => {
    expect(keysSaved({ ...KEY, vars: [{ name: 'B', optional: true, set: true }] })).toBe(false)
    expect(keysSaved({ type: 'env_var' })).toBe(false)
    expect(keysSaved(undefined)).toBe(false)
  })
})

describe('typedKeys', () => {
  it('sends each typed value trimmed, and leaves a blank field out', () => {
    expect(typedKeys({ A: '  sk-1\n', B: '', C: '   ', D: undefined, E: null })).toEqual([{ name: 'A', value: 'sk-1' }])
    expect(typedKeys()).toEqual([])
  })
})

describe('signInShown', () => {
  const now = Date.parse('2026-12-03T10:00:00Z')

  it('is a sign-in until it expires', () => {
    expect(signInShown({ requestId: 'r1', expiresAt: '2026-12-03T10:00:01Z' }, now)).toBe(true)
    expect(signInShown({ requestId: 'r1', expiresAt: '2026-12-03T10:00:00Z' }, now)).toBe(false)
  })

  it('keeps one whose expiry cannot be read, which the server takes down itself', () => {
    expect(signInShown({ requestId: 'r1' }, now)).toBe(true)
    expect(signInShown({ requestId: 'r1', expiresAt: 'soon' })).toBe(true)
  })

  it('is nothing without a request', () => {
    expect(signInShown(null)).toBe(false)
    expect(signInShown({ message: 'sign in' })).toBe(false)
  })
})

describe('useAgentSignIn: the methods', () => {
  it('asks the machine how the agent signs in', async () => {
    const { s, deps } = signIn()
    const loading = s.load()
    expect(s.loading.value).toBe(true)
    await loading
    expect(deps.fetchAcpAuthMethods).toHaveBeenCalledWith('m1', 'example-agent')
    expect(s.methods.value).toEqual([TERMINAL, KEY])
    expect(s.listed.value).toBe(true)
    expect(s.loading.value).toBe(false)
  })

  it('tells a machine that could not say from an agent with nothing to sign in with', async () => {
    const { s } = signIn({ fetchAcpAuthMethods: vi.fn().mockResolvedValue({ agent: 'example-agent' }) })
    await s.load()
    expect(s.methods.value).toEqual([])
    expect(s.listed.value).toBe(false)
  })

  it('asks nothing with no machine or no agent', async () => {
    for (const change of [{ machineId: '' }, { agent: '  ' }, { agent: undefined }]) {
      const { s, state, deps } = signIn()
      Object.assign(state, change)
      await s.load()
      expect(deps.fetchAcpAuthMethods).not.toHaveBeenCalled()
      expect(s.loading.value).toBe(false)
    }
  })

  it('shows why the machine was not asked', async () => {
    const { s } = signIn({ fetchAcpAuthMethods: vi.fn().mockRejectedValue(new Error('update agentrqd on this machine')) })
    await s.load()
    expect(s.error.value).toBe('update agentrqd on this machine')
    expect(s.loading.value).toBe(false)

    const silent = signIn({ fetchAcpAuthMethods: vi.fn().mockRejectedValue(null) }).s
    await silent.load()
    expect(silent.error.value).toBe('Could not ask the machine how the agent signs in')
  })

  it('drops the answer to an ask a newer one replaced', async () => {
    const first = later()
    const second = later()
    const fetchAcpAuthMethods = vi.fn().mockReturnValueOnce(first.promise).mockReturnValueOnce(second.promise)
    const { s } = signIn({ fetchAcpAuthMethods })
    const asked = s.load()
    const again = s.load()
    first.resolve({ methods: [KEY], listed: true })
    await asked
    expect(s.methods.value).toEqual([])
    expect(s.loading.value).toBe(true)
    second.resolve({ methods: [TERMINAL], listed: true })
    await again
    expect(s.methods.value).toEqual([TERMINAL])
    expect(s.loading.value).toBe(false)
  })

  it('drops a failure an ask a newer one replaced ran into', async () => {
    const first = later()
    const fetchAcpAuthMethods = vi.fn().mockReturnValueOnce(first.promise).mockResolvedValueOnce({ methods: [TERMINAL], listed: true })
    const { s } = signIn({ fetchAcpAuthMethods })
    const asked = s.load()
    await s.load()
    first.reject(new Error('too late'))
    await asked
    expect(s.error.value).toBe('')
    expect(s.methods.value).toEqual([TERMINAL])
  })
})

describe('useAgentSignIn: a login in a terminal', () => {
  it('starts the method on the machine, sized to the page, and answers the session to open', async () => {
    const { s, state, deps } = signIn()
    state.allowUnverified = true
    const started = s.signIn(TERMINAL)
    expect(s.busy.value).toBe('device')
    expect(await started).toEqual({ id: 's9', kind: 'acp-login' })
    expect(deps.startAgentSignIn).toHaveBeenCalledWith('ws1', {
      machineId: 'm1', agent: 'example-agent', method: 'device', methodType: 'terminal', allowUnverified: true, cols: 100, rows: 30,
    })
    expect(s.busy.value).toBe('')
  })

  it('starts nothing without a workspace to run in, or while another is on its way', async () => {
    const { s, state, deps } = signIn()
    state.workspaceId = ''
    expect(await s.signIn(TERMINAL)).toBeNull()

    state.workspaceId = 'ws1'
    const first = s.signIn(TERMINAL)
    expect(await s.signIn(TERMINAL)).toBeNull()
    await first
    expect(deps.startAgentSignIn).toHaveBeenCalledTimes(1)
  })

  it('answers no session for a start that named none', async () => {
    const { s } = signIn({ startAgentSignIn: vi.fn().mockResolvedValue(null) })
    expect(await s.signIn(TERMINAL)).toBeNull()
  })

  it('says why a start was refused', async () => {
    const { s } = signIn({ startAgentSignIn: vi.fn().mockRejectedValue(new Error('that machine is not connected')) })
    expect(await s.signIn(TERMINAL)).toBeNull()
    expect(s.error.value).toBe('that machine is not connected')
    expect(s.busy.value).toBe('')

    const silent = signIn({ startAgentSignIn: vi.fn().mockRejectedValue(undefined) }).s
    await silent.signIn(TERMINAL)
    expect(silent.error.value).toBe('Failed to start the sign-in')
  })
})

describe('useAgentSignIn: an API key', () => {
  it('saves what was typed on the machine, then asks it again', async () => {
    const { s, deps } = signIn()
    const saved = s.saveKeys(KEY, { EXAMPLE_API_KEY: ' sk-123 ', EXAMPLE_BASE_URL: '' })
    expect(s.busy.value).toBe('api-key')
    expect(await saved).toBe(true)
    expect(deps.saveAcpAgentKeys).toHaveBeenCalledWith('m1', {
      agent: 'example-agent', method: 'api-key', values: [{ name: 'EXAMPLE_API_KEY', value: 'sk-123' }],
    })
    expect(deps.fetchAcpAuthMethods).toHaveBeenCalledTimes(1)
    expect(s.busy.value).toBe('')
  })

  it('sends nothing when nothing was typed, or while another is on its way', async () => {
    const { s, deps } = signIn()
    expect(await s.saveKeys(KEY, { EXAMPLE_API_KEY: '  ' })).toBe(false)

    const first = s.saveKeys(KEY, { EXAMPLE_API_KEY: 'sk-1' })
    expect(await s.saveKeys(KEY, { EXAMPLE_API_KEY: 'sk-2' })).toBe(false)
    await first
    expect(deps.saveAcpAgentKeys).toHaveBeenCalledTimes(1)
  })

  it('says why the machine refused the keys, and keeps the list as it was', async () => {
    const { s, deps } = signIn({ saveAcpAgentKeys: vi.fn().mockRejectedValue(new Error('the agent declares no EXAMPLE_API_KEY')) })
    expect(await s.saveKeys(KEY, { EXAMPLE_API_KEY: 'sk-1' })).toBe(false)
    expect(s.error.value).toBe('the agent declares no EXAMPLE_API_KEY')
    expect(deps.fetchAcpAuthMethods).not.toHaveBeenCalled()

    const silent = signIn({ saveAcpAgentKeys: vi.fn().mockRejectedValue(null) }).s
    await silent.saveKeys(KEY, { EXAMPLE_API_KEY: 'sk-1' })
    expect(silent.error.value).toBe('Failed to save the keys')
  })
})

describe('useAgentSignInCard', () => {
  const SIGN_IN = { requestId: 'r1', message: 'Enter code ABCD-1234', url: 'https://auth.example/device' }

  function card(overrides = {}) {
    const state = { signIn: SIGN_IN }
    const clear = vi.fn()
    const answerAgentSignIn = vi.fn().mockResolvedValue(true)
    const c = useAgentSignInCard({ getWorkspaceId: () => 'ws1', getSignIn: () => state.signIn, clear, answerAgentSignIn, ...overrides })
    return { c, state, clear, answerAgentSignIn: overrides.answerAgentSignIn ?? answerAgentSignIn }
  }

  it('answers the agent, then takes the card down', async () => {
    const { c, clear, answerAgentSignIn } = card()
    const sent = c.answer('accept')
    expect(c.sending.value).toBe('accept')
    await sent
    expect(answerAgentSignIn).toHaveBeenCalledWith('ws1', 'r1', 'accept')
    expect(clear).toHaveBeenCalled()
    expect(c.sending.value).toBe('')
  })

  it('sends nothing with no sign-in shown, or while an answer is on its way', async () => {
    const { c, state, answerAgentSignIn } = card()
    state.signIn = null
    await c.answer('accept')
    expect(answerAgentSignIn).not.toHaveBeenCalled()

    state.signIn = SIGN_IN
    const first = c.answer('cancel')
    await c.answer('accept')
    await first
    expect(answerAgentSignIn).toHaveBeenCalledTimes(1)
    expect(answerAgentSignIn).toHaveBeenCalledWith('ws1', 'r1', 'cancel')
  })

  it('says why an answer was not taken, and leaves the card up', async () => {
    const { c, clear } = card({ answerAgentSignIn: vi.fn().mockRejectedValue(new Error('the agent is no longer waiting for this sign-in')) })
    await c.answer('accept')
    expect(c.error.value).toBe('the agent is no longer waiting for this sign-in')
    expect(clear).not.toHaveBeenCalled()

    const silent = card({ answerAgentSignIn: vi.fn().mockRejectedValue(null) }).c
    await silent.answer('cancel')
    expect(silent.error.value).toBe('The agent is no longer waiting for this sign-in')
  })
})

describe('the API by default', () => {
  it('lists, starts and saves through it, sized to the page', async () => {
    api.fetchAcpAuthMethods.mockResolvedValue({ methods: [TERMINAL], listed: true })
    api.startAgentSignIn.mockResolvedValue({ session: { id: 's1' } })
    api.saveAcpAgentKeys.mockResolvedValue(true)
    const s = useAgentSignIn({ getMachineId: () => 'm1', getWorkspaceId: () => 'ws1', getAgent: () => 'example-agent' })

    await s.load()
    expect(api.fetchAcpAuthMethods).toHaveBeenCalledWith('m1', 'example-agent')
    expect(await s.signIn(TERMINAL)).toEqual({ id: 's1' })
    // No page to measure here: the launch size's own fallback, and no consent.
    expect(api.startAgentSignIn).toHaveBeenCalledWith('ws1', expect.objectContaining({ allowUnverified: false, cols: 120, rows: 40 }))
    await s.saveKeys(KEY, { EXAMPLE_API_KEY: 'sk-1' })
    expect(api.saveAcpAgentKeys).toHaveBeenCalledWith('m1', expect.objectContaining({ method: 'api-key' }))
  })

  it('answers the card through it', async () => {
    api.answerAgentSignIn.mockResolvedValue(true)
    const clear = vi.fn()
    const c = useAgentSignInCard({ getWorkspaceId: () => 'ws1', getSignIn: () => ({ requestId: 'r1' }), clear })
    await c.answer('accept')
    expect(api.answerAgentSignIn).toHaveBeenCalledWith('ws1', 'r1', 'accept')
    expect(clear).toHaveBeenCalled()
  })
})
