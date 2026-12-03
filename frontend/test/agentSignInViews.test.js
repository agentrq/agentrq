// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * The sign-in on screen: the methods under an agent in a launch form or a
 * note's dialog, the link a workspace's agent waits on, and the note's Sign in.
 */

import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { createApp, h, nextTick, ref } from 'vue'
import { createPinia, setActivePinia } from 'pinia'

const push = vi.hoisted(() => vi.fn())
vi.mock('vue-router', () => ({ useRouter: () => ({ push }) }))

const api = vi.hoisted(() => ({
  fetchAcpAuthMethods: vi.fn(),
  saveAcpAgentKeys: vi.fn(),
  startAgentSignIn: vi.fn(),
  answerAgentSignIn: vi.fn(),
  fetchWorkspaceSession: vi.fn(),
  fetchAcpAgents: vi.fn(),
}))
vi.mock('../src/api', () => api)

const { default: AgentSignIn } = await import('../src/components/AgentSignIn.vue')
const { default: AgentSignInCard } = await import('../src/components/AgentSignInCard.vue')
const { default: SignInRequiredNote } = await import('../src/components/SignInRequiredNote.vue')
const { useWorkspaceStore } = await import('../src/stores/workspaceStore')

const TERMINAL = { id: 'device', name: 'Sign in with a device code', description: 'Prints a code to enter.', type: 'terminal' }
const AGENT = { id: 'oauth', type: 'agent' }
const KEY = {
  id: 'api-key',
  name: 'API key',
  type: 'env_var',
  vars: [
    { name: 'EXAMPLE_API_KEY', label: 'Example API key', secret: true, set: true },
    { name: 'EXAMPLE_BASE_URL', optional: true },
  ],
  link: 'https://example.com/keys',
}

const settle = () => new Promise((resolve) => setTimeout(resolve, 0))
const q = (sel) => document.body.querySelector(sel)
const qa = (sel) => [...document.body.querySelectorAll(sel)]
const button = (label) => qa('button').find((b) => b.textContent.trim() === label)

function type(input, value) {
  input.value = value
  input.dispatchEvent(new Event('input'))
}

// What router-link draws, without a router.
const RouterLink = {
  props: ['to'],
  setup: (props, { slots }) => () => h('a', { href: props.to, 'data-test': 'router-link' }, slots.default?.()),
}

let app
function mount(component, props) {
  const el = document.createElement('div')
  document.body.appendChild(el)
  const state = ref(props)
  app = createApp({ render: () => h(component, state.value) })
  app.component('router-link', RouterLink)
  app.mount(el)
  return { el, state }
}

beforeEach(() => {
  setActivePinia(createPinia())
  push.mockReset()
  for (const fn of Object.values(api)) fn.mockReset()
  api.fetchAcpAuthMethods.mockResolvedValue({ agent: 'example-agent', methods: [TERMINAL, AGENT, KEY], listed: true })
  api.startAgentSignIn.mockResolvedValue({ session: { id: 's9', kind: 'acp-login' } })
  api.saveAcpAgentKeys.mockResolvedValue(true)
  api.answerAgentSignIn.mockResolvedValue(true)
  api.fetchWorkspaceSession.mockResolvedValue({ id: 's1', machineId: 'm1', kind: 'acp-gateway' })
  api.fetchAcpAgents.mockResolvedValue({ agents: [] })
})

afterEach(() => {
  app?.unmount()
  document.body.innerHTML = ''
})

const LAUNCH = { idPrefix: 'launch', machineId: 'm1', workspaceId: 'ws1', agent: 'example-agent' }

describe('AgentSignIn in a launch form', () => {
  it('waits behind a button, and asks the machine once opened', async () => {
    mount(AgentSignIn, LAUNCH)
    expect(api.fetchAcpAuthMethods).not.toHaveBeenCalled()
    q('[data-test="launch-sign-in-open"]').click()
    await nextTick()
    expect(q('[data-test="launch-sign-in"]').textContent).toContain('Asking the machine how example-agent signs in')
    await settle()
    expect(api.fetchAcpAuthMethods).toHaveBeenCalledWith('m1', 'example-agent')
    const names = qa('[data-test="launch-sign-in-method"]').map((li) => li.querySelector('p').textContent.replace(/\s+/g, ' ').trim())
    // A method with no name goes by its id; a key already on the machine says so.
    expect(names).toEqual(['Sign in with a device code', 'oauth', 'API key Saved on this machine'])
    expect(q('[data-test="launch-sign-in"]').textContent).toContain('Prints a code to enter.')
  })

  it('cannot be opened with no machine or no agent', () => {
    mount(AgentSignIn, { ...LAUNCH, agent: '  ' })
    expect(q('[data-test="launch-sign-in-open"]').disabled).toBe(true)
    app.unmount()
    mount(AgentSignIn, { ...LAUNCH, machineId: '' })
    expect(q('[data-test="launch-sign-in-open"]').disabled).toBe(true)
  })

  it('runs a login in the machine\'s terminal and opens it', async () => {
    mount(AgentSignIn, { ...LAUNCH, allowUnverified: true })
    q('[data-test="launch-sign-in-open"]').click()
    await settle()
    const [start] = qa('[data-test="launch-sign-in-start"]')
    start.click()
    await nextTick()
    expect(start.textContent.trim()).toBe('Starting…')
    await settle()
    expect(api.startAgentSignIn).toHaveBeenCalledWith('ws1', expect.objectContaining({
      machineId: 'm1', agent: 'example-agent', method: 'device', methodType: 'terminal', allowUnverified: true,
    }))
    expect(push).toHaveBeenCalledWith('/sessions/s9')
  })

  it('opens nothing for a login the machine refused, and says why', async () => {
    api.startAgentSignIn.mockRejectedValue(new Error('that machine is not connected'))
    mount(AgentSignIn, LAUNCH)
    q('[data-test="launch-sign-in-open"]').click()
    await settle()
    q('[data-test="launch-sign-in-start"]').click()
    await settle()
    expect(push).not.toHaveBeenCalled()
    expect(q('[data-test="launch-sign-in-error"]').textContent).toBe('that machine is not connected')
  })

  it('asks for a workspace before a login, since it runs in its folder', async () => {
    mount(AgentSignIn, { ...LAUNCH, workspaceId: '' })
    q('[data-test="launch-sign-in-open"]').click()
    await settle()
    expect(qa('[data-test="launch-sign-in-start"]').every((b) => b.disabled)).toBe(true)
    expect(q('[data-test="launch-sign-in"]').textContent).toContain('Pick a workspace')
  })

  it('saves a typed key on the machine and empties the field', async () => {
    mount(AgentSignIn, LAUNCH)
    q('[data-test="launch-sign-in-open"]').click()
    await settle()
    const key = q('#launch-key-api-key-EXAMPLE_API_KEY')
    expect(key.type).toBe('password')
    expect(key.placeholder).toContain('Saved')
    expect(q('#launch-key-api-key-EXAMPLE_BASE_URL').type).toBe('text')
    expect(q('label[for="launch-key-api-key-EXAMPLE_BASE_URL"]').textContent).toContain('(optional)')
    expect(q('label[for="launch-key-api-key-EXAMPLE_API_KEY"]').textContent).toContain('Example API key')
    expect(q('a[href="https://example.com/keys"]').textContent).toBe('Get a key')

    const save = q('[data-test="launch-sign-in-save"]')
    expect(save.disabled).toBe(true)
    type(key, ' sk-123 ')
    await nextTick()
    expect(save.disabled).toBe(false)
    save.closest('form').dispatchEvent(new Event('submit'))
    await nextTick()
    expect(save.textContent.trim()).toBe('Saving…')
    await settle()
    expect(api.saveAcpAgentKeys).toHaveBeenCalledWith('m1', {
      agent: 'example-agent', method: 'api-key', values: [{ name: 'EXAMPLE_API_KEY', value: 'sk-123' }],
    })
    expect(api.fetchAcpAuthMethods).toHaveBeenCalledTimes(2)
    expect(q('#launch-key-api-key-EXAMPLE_API_KEY').value).toBe('')
  })

  it('keeps a key the machine refused, and says why', async () => {
    api.saveAcpAgentKeys.mockRejectedValue(new Error('the agent declares no such key'))
    mount(AgentSignIn, LAUNCH)
    q('[data-test="launch-sign-in-open"]').click()
    await settle()
    type(q('#launch-key-api-key-EXAMPLE_API_KEY'), 'sk-123')
    await nextTick()
    q('[data-test="launch-sign-in-save"]').closest('form').dispatchEvent(new Event('submit'))
    await settle()
    expect(q('#launch-key-api-key-EXAMPLE_API_KEY').value).toBe('sk-123')
    expect(q('[data-test="launch-sign-in-error"]').textContent).toBe('the agent declares no such key')
  })

  it('follows only a web link to get a key, and marks keys already saved', async () => {
    api.fetchAcpAuthMethods.mockResolvedValue({
      methods: [{ ...KEY, link: 'javascript:alert(1)', vars: [{ name: 'EXAMPLE_API_KEY', set: true }] }],
      listed: true,
    })
    mount(AgentSignIn, LAUNCH)
    q('[data-test="launch-sign-in-open"]').click()
    await settle()
    expect(qa('a').some((a) => a.textContent === 'Get a key')).toBe(false)
    expect(q('[data-test="launch-sign-in-method"]').textContent).toContain('Saved on this machine')
  })

  it('offers nothing to save for a key method that names no variable', async () => {
    api.fetchAcpAuthMethods.mockResolvedValue({ methods: [{ id: 'api-key', name: 'API key', type: 'env_var' }], listed: true })
    mount(AgentSignIn, LAUNCH)
    q('[data-test="launch-sign-in-open"]').click()
    await settle()
    expect(qa('input')).toHaveLength(0)
    expect(q('[data-test="launch-sign-in-save"]').disabled).toBe(true)
  })

  it('tells a machine that could not say from an agent with nothing to sign in with', async () => {
    api.fetchAcpAuthMethods.mockResolvedValue({ agent: 'example-agent' })
    mount(AgentSignIn, LAUNCH)
    q('[data-test="launch-sign-in-open"]').click()
    await settle()
    expect(q('[data-test="launch-sign-in"]').textContent).toContain('could not say how example-agent signs in')
    api.fetchAcpAuthMethods.mockResolvedValue({ agent: 'example-agent', listed: true })
    q('[data-test="launch-sign-in-retry"]').click()
    await settle()
    expect(q('[data-test="launch-sign-in"]').textContent).toContain('example-agent has nothing to sign in with')
  })

  it('says why the machine was not asked', async () => {
    api.fetchAcpAuthMethods.mockRejectedValue(new Error('update agentrqd on this machine to sign an agent in from AgentRQ'))
    mount(AgentSignIn, LAUNCH)
    q('[data-test="launch-sign-in-open"]').click()
    await settle()
    expect(q('[data-test="launch-sign-in-error"]').textContent).toContain('update agentrqd')
    expect(q('[data-test="launch-sign-in"]').textContent).not.toContain('could not say')
  })

  it('folds when another agent is typed, rather than asking at every key', async () => {
    const { state } = mount(AgentSignIn, LAUNCH)
    q('[data-test="launch-sign-in-open"]').click()
    await settle()
    type(q('#launch-key-api-key-EXAMPLE_API_KEY'), 'sk-123')
    state.value = { ...LAUNCH, agent: 'other-agent' }
    await settle()
    expect(q('[data-test="launch-sign-in-open"]')).toBeTruthy()
    expect(api.fetchAcpAuthMethods).toHaveBeenCalledTimes(1)
    state.value = { ...LAUNCH }
    await settle()
    q('[data-test="launch-sign-in-open"]').click()
    await settle()
    expect(q('#launch-key-api-key-EXAMPLE_API_KEY').value).toBe('')
  })
})

describe('AgentSignIn opened at once', () => {
  it('asks straight away, and again for another machine', async () => {
    const { state } = mount(AgentSignIn, { ...LAUNCH, idPrefix: 'note', open: true })
    await settle()
    expect(q('[data-test="note-sign-in-open"]')).toBeNull()
    expect(qa('[data-test="note-sign-in-method"]')).toHaveLength(3)
    state.value = { ...LAUNCH, idPrefix: 'note', open: true, machineId: 'm2' }
    await settle()
    expect(api.fetchAcpAuthMethods).toHaveBeenLastCalledWith('m2', 'example-agent')
  })
})

const SIGN_IN = { requestId: 'r1', message: 'Enter code ABCD-1234', url: 'https://auth.example/device', expiresAt: '2999-01-01T00:00:00Z' }

describe('AgentSignInCard', () => {
  it('shows the agent\'s link, and Done answers it and takes the card down', async () => {
    const store = useWorkspaceStore()
    store.workspaces = [{ id: 'ws1', agentSignIn: SIGN_IN }]
    mount(AgentSignInCard, { workspaceId: 'ws1', signIn: SIGN_IN })
    expect(q('[data-test="agent-sign-in-message"]').textContent).toBe('Enter code ABCD-1234')
    expect(q('[data-test="agent-sign-in-open"]').getAttribute('href')).toBe('https://auth.example/device')
    expect(q('[data-test="agent-sign-in-open"]').getAttribute('rel')).toBe('noopener noreferrer')

    q('[data-test="agent-sign-in-done"]').click()
    await nextTick()
    expect(q('[data-test="agent-sign-in-done"]').textContent.trim()).toBe('Sending…')
    await settle()
    expect(api.answerAgentSignIn).toHaveBeenCalledWith('ws1', 'r1', 'accept')
    expect(store.getWorkspace('ws1').agentSignIn).toBeUndefined()
  })

  it('cancels, and says why an answer was not taken', async () => {
    api.answerAgentSignIn.mockRejectedValue(new Error('the agent is no longer waiting for this sign-in'))
    mount(AgentSignInCard, { workspaceId: 'ws1', signIn: SIGN_IN })
    q('[data-test="agent-sign-in-cancel"]').click()
    await nextTick()
    expect(q('[data-test="agent-sign-in-cancel"]').textContent.trim()).toBe('Cancelling…')
    await settle()
    expect(api.answerAgentSignIn).toHaveBeenCalledWith('ws1', 'r1', 'cancel')
    expect(q('[data-test="agent-sign-in-error"]').textContent).toBe('the agent is no longer waiting for this sign-in')
  })

  it('offers no way to open a link that is not a web one', () => {
    mount(AgentSignInCard, { workspaceId: 'ws1', signIn: { ...SIGN_IN, url: 'javascript:alert(1)' } })
    expect(q('[data-test="agent-sign-in-card"]')).toBeTruthy()
    expect(q('[data-test="agent-sign-in-open"]')).toBeNull()
  })

  it('shows nothing once the link has expired', () => {
    mount(AgentSignInCard, { workspaceId: 'ws1', signIn: { ...SIGN_IN, expiresAt: '2000-01-01T00:00:00Z' } })
    expect(q('[data-test="agent-sign-in-card"]')).toBeNull()
  })
})

describe('SignInRequiredNote', () => {
  async function open(props = {}) {
    mount(SignInRequiredNote, { workspaceId: 'ws1', agent: 'example-agent', ...props })
    q('[data-test="sign-in-note-open"]').click()
    await nextTick()
  }

  it('opens the agent\'s ways to sign in on the machine running it', async () => {
    await open()
    expect(q('[data-test="sign-in-note-dialog"]').textContent).toContain('Finding the machine running the agent')
    await settle()
    expect(api.fetchWorkspaceSession).toHaveBeenCalledWith('ws1')
    expect(api.fetchAcpAuthMethods).toHaveBeenCalledWith('m1', 'example-agent')
    const dialog = q('[data-test="sign-in-note-dialog"]')
    expect(dialog.textContent).toContain('Sign example-agent in')
    expect(q('[data-test="router-link"]').getAttribute('href')).toBe('/sessions/s1')
    expect(q('#sign-in-note-allow-unverified')).toBeNull()
    expect(qa('[data-test="sign-in-note-sign-in-method"]')).toHaveLength(3)
  })

  it('closes on Done or ✕, or on the way to the agent\'s terminal', async () => {
    await open()
    await settle()
    button('Done').click()
    await nextTick()
    expect(q('[data-test="sign-in-note-dialog"]')).toBeNull()

    q('[data-test="sign-in-note-open"]').click()
    await settle()
    q('[data-test="modal-close"]').click()
    await nextTick()
    expect(q('[data-test="sign-in-note-dialog"]')).toBeNull()

    q('[data-test="sign-in-note-open"]').click()
    await settle()
    q('[data-test="router-link"]').click()
    await nextTick()
    expect(q('[data-test="sign-in-note-dialog"]')).toBeNull()
  })

  it('asks for consent before a login installs an agent with no checksum', async () => {
    api.fetchAcpAgents.mockResolvedValue({ agents: [{ id: 'example-agent', unverified: true }] })
    await open()
    await settle()
    const consent = q('#sign-in-note-allow-unverified')
    consent.click()
    await nextTick()
    q('[data-test="sign-in-note-sign-in-start"]').click()
    await settle()
    expect(api.startAgentSignIn).toHaveBeenCalledWith('ws1', expect.objectContaining({ machineId: 'm1', allowUnverified: true }))
  })

  it('carries on without the machine\'s agent list when it cannot be had', async () => {
    api.fetchAcpAgents.mockRejectedValue(new Error('offline'))
    await open()
    await settle()
    expect(q('#sign-in-note-allow-unverified')).toBeNull()
    expect(qa('[data-test="sign-in-note-sign-in-method"]')).toHaveLength(3)

    api.fetchAcpAgents.mockResolvedValue(null)
    button('Done').click()
    q('[data-test="sign-in-note-open"]').click()
    await settle()
    expect(q('#sign-in-note-allow-unverified')).toBeNull()
  })

  it('says where to sign in an agent no machine of the person\'s runs', async () => {
    api.fetchWorkspaceSession.mockResolvedValue(null)
    await open({ agent: '' })
    await settle()
    expect(q('[data-test="sign-in-note-elsewhere"]').textContent).toContain('The agent is not running on one of your machines')
    expect(q('[data-test="sign-in-note-dialog"]').textContent).toContain('Sign the agent in')
    expect(api.fetchAcpAuthMethods).not.toHaveBeenCalled()
  })

  it('says where the agent signs in, and that a key needs a restart', async () => {
    await open()
    await settle()
    expect(q('[data-test="sign-in-note-where"]').textContent.replace(/\s+/g, ' ').trim()).toBe(
      'It signs in on the machine running it, and reads an API key only when it starts: after saving one, restart it from its terminal.'
    )
  })

  it('says why the machine could not be found', async () => {
    api.fetchWorkspaceSession.mockRejectedValue(new Error('Failed to fetch the workspace session'))
    await open()
    await settle()
    expect(q('[data-test="sign-in-note-failed"]').textContent).toBe('Failed to fetch the workspace session')

    api.fetchWorkspaceSession.mockRejectedValue(null)
    button('Done').click()
    q('[data-test="sign-in-note-open"]').click()
    await settle()
    expect(q('[data-test="sign-in-note-failed"]').textContent).toBe('Could not find the machine running the agent')
  })

  it('cannot be pressed in an archived workspace', () => {
    mount(SignInRequiredNote, { workspaceId: 'ws1', agent: 'example-agent', disabled: true })
    expect(q('[data-test="sign-in-note-open"]').disabled).toBe(true)
  })
})
