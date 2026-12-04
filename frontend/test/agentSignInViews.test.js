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
const currentRoute = vi.hoisted(() => ({ value: { fullPath: '/workspaces/ws1/tasks/t1' } }))
vi.mock('vue-router', () => ({ useRouter: () => ({ push, currentRoute }) }))

const api = vi.hoisted(() => ({
  fetchAcpAuthMethods: vi.fn(),
  saveAcpAgentKeys: vi.fn(),
  startAgentSignIn: vi.fn(),
  answerAgentSignIn: vi.fn(),
  fetchWorkspaceSessions: vi.fn(),
  fetchAcpAgents: vi.fn(),
}))
vi.mock('../src/api', () => api)

// The restart is its own composable, tested on its own: here, what the dialog
// does with what it answers.
const restarting = vi.hoisted(() => ({ countdown: null, error: null, restart: vi.fn() }))
vi.mock('../src/composables/useSessionRestart', async () => {
  const { ref } = await import('vue')
  restarting.countdown = ref(0)
  restarting.error = ref('')
  return { useSessionRestart: () => restarting }
})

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
// The same key, not yet on the machine.
const NEW_KEY = { ...KEY, vars: KEY.vars.map((v) => ({ ...v, set: false })) }

const settle = () => new Promise((resolve) => setTimeout(resolve, 0))
const q = (sel) => document.body.querySelector(sel)
const qa = (sel) => [...document.body.querySelectorAll(sel)]
const button = (label) => qa('button').find((b) => b.textContent.trim() === label)
const text = (sel) => q(sel).textContent.replace(/\s+/g, ' ').trim()

function type(input, value) {
  input.value = value
  input.dispatchEvent(new Event('input'))
}

function pick(prefix, id) {
  const radio = q(`[data-test="${prefix}-sign-in-pick-${id}"] input`)
  radio.checked = true
  radio.dispatchEvent(new Event('change'))
}

let app
function mount(component, props) {
  const el = document.createElement('div')
  document.body.appendChild(el)
  const state = ref(props)
  app = createApp({ render: () => h(component, state.value) })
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
  api.fetchWorkspaceSessions.mockResolvedValue([{ id: 's1', machineId: 'm1', kind: 'acp-gateway', agent: 'example-agent' }])
  api.fetchAcpAgents.mockResolvedValue({ agents: [] })
  restarting.restart.mockReset()
  restarting.countdown.value = 0
  restarting.error.value = ''
})

afterEach(() => {
  app?.unmount()
  document.body.innerHTML = ''
  vi.useRealTimers()
})

const LAUNCH = { idPrefix: 'launch', machineId: 'm1', workspaceId: 'ws1', agent: 'example-agent' }

async function opened(props = LAUNCH) {
  const mounted = mount(AgentSignIn, props)
  q(`[data-test="${props.idPrefix}-sign-in-open"]`).click()
  await settle()
  return mounted
}

describe('AgentSignIn in a launch form', () => {
  it('waits behind a button, says it is asking, then where the agent stands', async () => {
    mount(AgentSignIn, LAUNCH)
    expect(api.fetchAcpAuthMethods).not.toHaveBeenCalled()
    q('[data-test="launch-sign-in-open"]').click()
    await nextTick()
    expect(text('[data-test="launch-sign-in-status"]')).toBe('Checking how example-agent signs in…')
    await settle()
    expect(api.fetchAcpAuthMethods).toHaveBeenCalledWith('m1', 'example-agent')
    // A saved key is as signed in as the machine can say.
    expect(text('[data-test="launch-sign-in-status"]')).toBe('example-agent has an API key on this machine')
  })

  it('lists three ways or more in full, and opens on a saved key', async () => {
    await opened()
    const rows = qa('[role="radiogroup"] label').map((l) => l.textContent.replace(/\s+/g, ' ').trim())
    // A method with no name goes by its id; each says what it is.
    expect(rows).toEqual(['Sign in with a device codePrints a code to enter.', 'oauth', 'API key'])
    expect(q('[data-test="launch-sign-in-pick-api-key"] input').checked).toBe(true)
    expect(q('[data-test="launch-sign-in-pick-api-key"]').className).toContain('border-gray-900')
    expect(q('[data-test="launch-sign-in-saved"]')).toBeTruthy()
    // The list says it: no line under it repeats the picked one's.
    expect(q('[data-test="launch-sign-in-description"]')).toBeNull()
  })

  it('switches between two ways by their kind, or by their names when they share one', async () => {
    api.fetchAcpAuthMethods.mockResolvedValue({ methods: [TERMINAL, NEW_KEY], listed: true })
    const { state } = await opened()
    expect(qa('[role="radiogroup"] label').map((l) => l.textContent.trim())).toEqual(['Terminal login', 'API key'])
    expect(text('[data-test="launch-sign-in-status"]')).toBe('Choose how example-agent signs in')
    expect(text('[data-test="launch-sign-in-description"]')).toBe('Prints a code to enter.')
    pick('launch', 'api-key')
    await nextTick()
    expect(q('#launch-key-api-key-EXAMPLE_API_KEY')).toBeTruthy()

    api.fetchAcpAuthMethods.mockResolvedValue({ methods: [TERMINAL, { ...TERMINAL, id: 'browser', name: 'Browser login' }], listed: true })
    state.value = { ...LAUNCH, machineId: 'm2' }
    await settle()
    q('[data-test="launch-sign-in-open"]').click()
    await settle()
    expect(qa('[role="radiogroup"] label').map((l) => l.textContent.trim())).toEqual(['Sign in with a device code', 'Browser login'])
  })

  it('shows one way with no switch', async () => {
    api.fetchAcpAuthMethods.mockResolvedValue({ methods: [{ id: 'oauth', name: 'Log in', type: 'agent' }], listed: true })
    await opened()
    expect(q('[role="radiogroup"]')).toBeNull()
    expect(q('[data-test="launch-sign-in-description"]')).toBeNull()
    expect(q('[data-test="launch-sign-in-steps"]')).toBeTruthy()
  })

  it('says where the agent stands beside the button, before anything is pressed', async () => {
    const { state } = mount(AgentSignIn, LAUNCH)
    // Nothing to say until the launch form has checked.
    expect(q('[data-test="launch-sign-in-state"]')).toBeNull()
    expect(text('[data-test="launch-sign-in-open"]')).toBe('Sign in…')

    for (const [status, words, dot] of [
      ['checking', 'Checking…', 'animate-pulse'],
      ['ready', 'Signed in', 'bg-emerald-500'],
      ['notInstalled', 'Not installed', 'bg-gray-300'],
      ['signInRequired', 'Not signed in', 'bg-red-500'],
    ]) {
      state.value = { ...LAUNCH, status }
      await nextTick()
      expect(text('[data-test="launch-sign-in-state"]')).toBe(words)
      expect(q('[data-test="launch-sign-in-state"]').dataset.state).toBe(status)
      expect(q('[data-test="launch-sign-in-state"] span').className).toContain(dot)
    }
    // Signing in is the thing to do now, so it is the primary button.
    expect(text('[data-test="launch-sign-in-open"]')).toBe('Sign in')
    expect(q('[data-test="launch-sign-in-open"]').className).toContain('bg-black')
    expect(api.fetchAcpAuthMethods).not.toHaveBeenCalled()

    state.value = { ...LAUNCH, status: 'something new' }
    await nextTick()
    expect(q('[data-test="launch-sign-in-state"]')).toBeNull()
  })

  it('folds into the agent box as a row: the agent, where it stands, one button', async () => {
    const { state } = mount(AgentSignIn, { ...LAUNCH, inset: true, label: 'Example', status: 'signInRequired' })
    const row = q('[data-test="launch-sign-in-state"]').parentElement
    expect(row.className).toContain('border-t')
    expect(row.querySelector('img, svg, [aria-hidden]')).toBeTruthy()
    expect(qa('[data-test="launch-sign-in-state"] p').map((p) => p.textContent.trim())).toEqual(['Example', 'Not signed in'])
    // With no name from the picker, the agent's own; with no check yet, only that.
    state.value = { ...LAUNCH, inset: true }
    await nextTick()
    expect(qa('[data-test="launch-sign-in-state"] p').map((p) => p.textContent.trim())).toEqual(['example-agent'])
    expect(q('[data-test="launch-sign-in-state"]').dataset.state).toBe('')
  })

  it('cannot be opened with no machine or no agent', () => {
    mount(AgentSignIn, { ...LAUNCH, agent: '  ' })
    expect(q('[data-test="launch-sign-in-open"]').disabled).toBe(true)
    app.unmount()
    mount(AgentSignIn, { ...LAUNCH, machineId: '' })
    expect(q('[data-test="launch-sign-in-open"]').disabled).toBe(true)
  })

  it('runs a login in the machine\'s terminal, the steps said first, and opens it with the way back', async () => {
    await opened({ ...LAUNCH, allowUnverified: true })
    pick('launch', 'device')
    await nextTick()
    expect(qa('[data-test="launch-sign-in-steps"] li').map((li) => li.textContent.replace(/\s+/g, ' ').trim())).toEqual([
      '1 Opens the machine\'s terminal with the login ready',
      '2 Finish it there, as the login asks',
      '3 Come back and start example-agent',
    ])
    const start = q('[data-test="launch-sign-in-start"]')
    expect(start.textContent.trim()).toBe('Open login terminal')
    start.click()
    await nextTick()
    expect(start.textContent.trim()).toBe('Opening…')
    await settle()
    expect(api.startAgentSignIn).toHaveBeenCalledWith('ws1', expect.objectContaining({
      machineId: 'm1', agent: 'example-agent', method: 'device', methodType: 'terminal', allowUnverified: true,
    }))
    expect(push).toHaveBeenCalledWith({ path: '/sessions/s9', query: { back: '/workspaces/ws1/tasks/t1' } })

    // With no page to go back to, the terminal alone.
    currentRoute.value = undefined
    start.click()
    await settle()
    expect(push).toHaveBeenLastCalledWith('/sessions/s9')
    currentRoute.value = { fullPath: '/workspaces/ws1/tasks/t1' }
  })

  it('installs an agent not on the machine in its terminal, with the way back', async () => {
    mount(AgentSignIn, { ...LAUNCH, status: 'notInstalled', allowUnverified: true })
    // Installing comes first; the install offers the login itself.
    expect(q('[data-test="launch-sign-in-open"]')).toBeNull()
    const install = q('[data-test="launch-sign-in-install"]')
    expect(install.textContent.trim()).toBe('Install')
    expect(install.className).toContain('bg-black')
    install.click()
    await nextTick()
    expect(install.textContent.trim()).toBe('Opening…')
    await settle()
    // No method is what says install.
    expect(api.startAgentSignIn).toHaveBeenCalledWith('ws1', expect.objectContaining({
      machineId: 'm1', agent: 'example-agent', method: '', methodType: 'install', allowUnverified: true,
    }))
    expect(push).toHaveBeenCalledWith({ path: '/sessions/s9', query: { back: '/workspaces/ws1/tasks/t1' } })
    expect(api.fetchAcpAuthMethods).not.toHaveBeenCalled()
  })

  it('says why an install could not start, without opening anything', async () => {
    api.startAgentSignIn.mockRejectedValue(new Error('update agentrqd on this machine to install an agent from AgentRQ'))
    mount(AgentSignIn, { ...LAUNCH, status: 'notInstalled' })
    q('[data-test="launch-sign-in-install"]').click()
    await settle()
    expect(push).not.toHaveBeenCalled()
    expect(text('[data-test="launch-sign-in-folded-error"]')).toBe('update agentrqd on this machine to install an agent from AgentRQ')
    app.unmount()
    // An install needs the workspace whose folder the terminal opens in.
    mount(AgentSignIn, { ...LAUNCH, workspaceId: '', status: 'notInstalled' })
    expect(q('[data-test="launch-sign-in-install"]').disabled).toBe(true)
  })

  it('opens nothing for a login the machine refused, and says why', async () => {
    api.startAgentSignIn.mockRejectedValue(new Error('that machine is not connected'))
    await opened()
    pick('launch', 'device')
    await nextTick()
    q('[data-test="launch-sign-in-start"]').click()
    await settle()
    expect(push).not.toHaveBeenCalled()
    expect(q('[data-test="launch-sign-in-error"]').textContent).toBe('that machine is not connected')
  })

  it('asks for a workspace before a login, since it runs in its folder', async () => {
    await opened({ ...LAUNCH, workspaceId: '' })
    pick('launch', 'oauth')
    await nextTick()
    expect(q('[data-test="launch-sign-in-start"]').disabled).toBe(true)
    expect(q('[data-test="launch-sign-in"]').textContent).toContain('Pick a workspace')
  })

  it('shows a saved key as a check, and Replace opens its form until kept', async () => {
    await opened()
    expect(text('[data-test="launch-sign-in-saved"]')).toBe('Saved on this machine ••••••••Replace')
    expect(q('#launch-key-api-key-EXAMPLE_API_KEY')).toBeNull()
    q('[data-test="launch-sign-in-replace"]').click()
    await nextTick()
    expect(q('#launch-key-api-key-EXAMPLE_API_KEY').placeholder).toBe('Saved; type a new one to replace it')
    button('Keep the saved key').click()
    await nextTick()
    expect(q('[data-test="launch-sign-in-saved"]')).toBeTruthy()

    // Another way, and back, comes back to the check.
    q('[data-test="launch-sign-in-replace"]').click()
    await nextTick()
    pick('launch', 'device')
    await nextTick()
    pick('launch', 'api-key')
    await nextTick()
    expect(q('[data-test="launch-sign-in-saved"]')).toBeTruthy()
  })

  it('saves a typed key on the machine, empties the field, and says it was saved', async () => {
    api.fetchAcpAuthMethods.mockResolvedValue({ methods: [NEW_KEY], listed: true })
    const saved = vi.fn()
    mount({ render: () => h(AgentSignIn, { ...LAUNCH, onSaved: saved }) })
    q('[data-test="launch-sign-in-open"]').click()
    await settle()
    expect(text('[data-test="launch-sign-in-status"]')).toBe('Choose how example-agent signs in')
    const key = q('#launch-key-api-key-EXAMPLE_API_KEY')
    expect(key.type).toBe('password')
    expect(key.placeholder).toBe('Paste it here')
    expect(q('#launch-key-api-key-EXAMPLE_BASE_URL').type).toBe('text')
    expect(q('label[for="launch-key-api-key-EXAMPLE_BASE_URL"]').textContent).toContain('EXAMPLE_BASE_URL (optional)')
    expect(q('label[for="launch-key-api-key-EXAMPLE_API_KEY"]').textContent).toContain('Example API key')
    // Get a key sits by the first field only.
    expect(qa('[data-test="launch-sign-in-get-key"]').map((a) => a.getAttribute('href'))).toEqual(['https://example.com/keys'])
    expect(button('Keep the saved key')).toBeUndefined()

    const save = q('[data-test="launch-sign-in-save"]')
    expect(save.textContent.trim()).toBe('Save key')
    expect(save.disabled).toBe(true)
    type(key, ' sk-123 ')
    await nextTick()
    expect(save.disabled).toBe(false)
    // The machine, asked again, has it.
    api.fetchAcpAuthMethods.mockResolvedValue({ methods: [KEY], listed: true })
    let stored
    api.saveAcpAgentKeys.mockImplementation(() => new Promise((resolve) => { stored = resolve }))
    save.closest('form').dispatchEvent(new Event('submit'))
    await nextTick()
    expect(save.textContent.trim()).toBe('Saving…')
    stored(true)
    await settle()
    expect(api.saveAcpAgentKeys).toHaveBeenCalledWith('m1', {
      agent: 'example-agent', method: 'api-key', values: [{ name: 'EXAMPLE_API_KEY', value: 'sk-123' }],
    })
    expect(saved).toHaveBeenCalledWith(expect.objectContaining({ id: 'api-key' }))
    expect(q('[data-test="launch-sign-in-saved"]')).toBeTruthy()
  })

  it('shows a typed key on Show, and hides it again', async () => {
    api.fetchAcpAuthMethods.mockResolvedValue({ methods: [NEW_KEY], listed: true })
    await opened()
    const reveal = q('[data-test="launch-sign-in-reveal"]')
    expect(reveal.textContent.trim()).toBe('Show')
    expect(reveal.getAttribute('aria-pressed')).toBe('false')
    reveal.click()
    await nextTick()
    expect(q('#launch-key-api-key-EXAMPLE_API_KEY').type).toBe('text')
    expect(reveal.textContent.trim()).toBe('Hide')
    expect(reveal.getAttribute('aria-label')).toBe('Hide')
    reveal.click()
    await nextTick()
    expect(q('#launch-key-api-key-EXAMPLE_API_KEY').type).toBe('password')
    // Only a secret has the button.
    expect(qa('[data-test="launch-sign-in-reveal"]')).toHaveLength(1)
  })

  it('keeps a key the machine refused, and says why', async () => {
    api.saveAcpAgentKeys.mockRejectedValue(new Error('the agent declares no such key'))
    api.fetchAcpAuthMethods.mockResolvedValue({ methods: [NEW_KEY], listed: true })
    await opened()
    type(q('#launch-key-api-key-EXAMPLE_API_KEY'), 'sk-123')
    await nextTick()
    q('[data-test="launch-sign-in-save"]').closest('form').dispatchEvent(new Event('submit'))
    await settle()
    expect(q('#launch-key-api-key-EXAMPLE_API_KEY').value).toBe('sk-123')
    expect(q('[data-test="launch-sign-in-error"]').textContent).toBe('the agent declares no such key')
  })

  it('follows only a web link to get a key', async () => {
    api.fetchAcpAuthMethods.mockResolvedValue({
      methods: [{ ...NEW_KEY, link: 'javascript:alert(1)', vars: [{ name: 'EXAMPLE_API_KEY' }] }],
      listed: true,
    })
    await opened()
    expect(q('[data-test="launch-sign-in-get-key"]')).toBeNull()
    expect(q('[data-test="launch-sign-in-reveal"]')).toBeNull()
  })

  it('offers nothing to save for a key method that names no variable', async () => {
    api.fetchAcpAuthMethods.mockResolvedValue({ methods: [{ id: 'api-key', name: 'API key', type: 'env_var' }], listed: true })
    await opened()
    expect(qa('input')).toHaveLength(0)
    expect(q('[data-test="launch-sign-in-save"]').disabled).toBe(true)
  })

  it('tells a machine that could not say from an agent with nothing to sign in with', async () => {
    api.fetchAcpAuthMethods.mockResolvedValue({ agent: 'example-agent' })
    await opened()
    expect(text('[data-test="launch-sign-in-unlisted"]')).toContain('could not say how example-agent signs in')
    expect(text('[data-test="launch-sign-in-status"]')).toBe('Signing example-agent in')
    api.fetchAcpAuthMethods.mockResolvedValue({ agent: 'example-agent', listed: true })
    q('[data-test="launch-sign-in-retry"]').click()
    await settle()
    expect(q('[data-test="launch-sign-in"]').textContent).toContain('example-agent needs no sign-in: start it as it is.')
  })

  it('says why the machine was not asked', async () => {
    api.fetchAcpAuthMethods.mockRejectedValue(new Error('update agentrqd on this machine to sign an agent in from AgentRQ'))
    await opened()
    expect(q('[data-test="launch-sign-in-error"]').textContent).toContain('update agentrqd')
    expect(q('[data-test="launch-sign-in"]').textContent).not.toContain('could not say')
  })

  it('folds when another agent is typed, rather than asking at every key', async () => {
    api.fetchAcpAuthMethods.mockResolvedValue({ methods: [NEW_KEY], listed: true })
    const { state } = await opened()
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
    expect(qa('[role="radiogroup"] label')).toHaveLength(3)
    state.value = { ...LAUNCH, idPrefix: 'note', open: true, machineId: 'm2' }
    await settle()
    expect(api.fetchAcpAuthMethods).toHaveBeenLastCalledWith('m2', 'example-agent')
  })

})

const SIGN_IN = { requestId: 'r1', message: 'Enter code ABCD-1234 at the link', url: 'https://auth.example/device', expiresAt: '2999-01-01T00:00:00Z' }

describe('AgentSignInCard', () => {
  it('shows the agent\'s link and code, and I\'ve signed in answers it and takes the card down', async () => {
    const store = useWorkspaceStore()
    store.workspaces = [{ id: 'ws1', agentSignIn: SIGN_IN }]
    mount(AgentSignInCard, { workspaceId: 'ws1', signIn: SIGN_IN })
    expect(q('[data-test="agent-sign-in-message"]').textContent).toBe('Enter code ABCD-1234 at the link')
    expect(text('[data-test="agent-sign-in-code"]')).toBe('CodeABCD-1234Copy')
    expect(q('[data-test="agent-sign-in-open"]').getAttribute('href')).toBe('https://auth.example/device')
    expect(q('[data-test="agent-sign-in-open"]').getAttribute('rel')).toBe('noopener noreferrer')
    expect(q('[data-test="agent-sign-in-expiry"]').textContent).toMatch(/^Expires in \d+ min$/)

    const done = q('[data-test="agent-sign-in-done"]')
    expect(done.textContent.trim()).toBe('I\'ve signed in')
    done.click()
    await nextTick()
    expect(q('[data-test="agent-sign-in-done"]').textContent.trim()).toBe('Telling the agent…')
    await settle()
    expect(api.answerAgentSignIn).toHaveBeenCalledWith('ws1', 'r1', 'accept')
    expect(store.getWorkspace('ws1').agentSignIn).toBeUndefined()
  })

  it('copies the code and the link, through the desktop bridge when there is one', async () => {
    const writeText = vi.fn().mockResolvedValue()
    Object.defineProperty(navigator, 'clipboard', { value: { writeText }, configurable: true })
    mount(AgentSignInCard, { workspaceId: 'ws1', signIn: SIGN_IN })
    q('[data-test="agent-sign-in-copy-code"]').click()
    await settle()
    expect(writeText).toHaveBeenCalledWith('ABCD-1234')
    expect(q('[data-test="agent-sign-in-copy-code"]').textContent.trim()).toBe('Copied')

    const write = vi.fn().mockResolvedValue()
    window.agentrq = { clipboard: { write } }
    q('[data-test="agent-sign-in-copy-link"]').click()
    await settle()
    expect(write).toHaveBeenCalledWith('https://auth.example/device')
    expect(q('[data-test="agent-sign-in-copy-link"]').textContent.trim()).toBe('Link copied')
    expect(q('[data-test="agent-sign-in-copy-code"]').textContent.trim()).toBe('Copy')

    // A refused copy says nothing was copied.
    write.mockRejectedValue(new Error('denied'))
    q('[data-test="agent-sign-in-copy-code"]').click()
    await settle()
    expect(q('[data-test="agent-sign-in-copy-link"]').textContent.trim()).toBe('Copy link')
    delete window.agentrq
  })

  it('counts the expiry down, and takes the card down once it has passed', async () => {
    vi.useFakeTimers({ now: Date.parse('2026-12-04T10:00:00Z') })
    mount(AgentSignInCard, { workspaceId: 'ws1', signIn: { ...SIGN_IN, expiresAt: '2026-12-04T10:00:50Z' } })
    expect(q('[data-test="agent-sign-in-expiry"]').textContent).toBe('Expires in under a minute')
    vi.advanceTimersByTime(60000)
    await nextTick()
    expect(q('[data-test="agent-sign-in-card"]')).toBeNull()
  })

  it('shows no code or expiry the agent did not give', () => {
    mount(AgentSignInCard, { workspaceId: 'ws1', signIn: { ...SIGN_IN, message: 'Sign in at the link', expiresAt: 'soon' } })
    expect(q('[data-test="agent-sign-in-code"]')).toBeNull()
    expect(q('[data-test="agent-sign-in-expiry"]')).toBeNull()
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

  it('offers no way to open or copy a link that is not a web one', () => {
    mount(AgentSignInCard, { workspaceId: 'ws1', signIn: { ...SIGN_IN, url: 'javascript:alert(1)' } })
    expect(q('[data-test="agent-sign-in-card"]')).toBeTruthy()
    expect(q('[data-test="agent-sign-in-open"]')).toBeNull()
    expect(q('[data-test="agent-sign-in-copy-link"]')).toBeNull()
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

  // Saves a key in the dialog, which then offers the restart.
  async function saveKey() {
    api.fetchAcpAuthMethods.mockResolvedValue({ methods: [NEW_KEY], listed: true })
    await open()
    await settle()
    type(q('#sign-in-note-key-api-key-EXAMPLE_API_KEY'), 'sk-123')
    await nextTick()
    q('[data-test="sign-in-note-sign-in-save"]').closest('form').dispatchEvent(new Event('submit'))
    await settle()
  }

  it('opens the agent\'s ways to sign in on the machine running it', async () => {
    api.fetchWorkspaceSessions.mockResolvedValue([
      { id: 's0', machineId: 'm0', kind: 'acp-gateway', agent: 'other-agent' },
      { id: 's1', machineId: 'm1', kind: 'acp-gateway', agent: 'example-agent' },
    ])
    await open()
    expect(q('[data-test="sign-in-note-dialog"] .animate-pulse')).toBeTruthy()
    await settle()
    expect(api.fetchWorkspaceSessions).toHaveBeenCalledWith('ws1')
    expect(api.fetchAcpAuthMethods).toHaveBeenCalledWith('m1', 'example-agent')
    expect(q('[data-test="sign-in-note-dialog"]').textContent).toContain('Sign example-agent in')
    expect(q('#sign-in-note-allow-unverified')).toBeNull()
    expect(qa('[role="radiogroup"] label')).toHaveLength(3)
  })

  it('signs in on a session from before sessions named their agent', async () => {
    api.fetchWorkspaceSessions.mockResolvedValue([{ id: 's1', machineId: 'm2', kind: 'acp-gateway' }])
    await open()
    await settle()
    expect(api.fetchAcpAuthMethods).toHaveBeenCalledWith('m2', 'example-agent')
  })

  it('closes on Close or ✕', async () => {
    await open()
    await settle()
    button('Close').click()
    await nextTick()
    expect(q('[data-test="sign-in-note-dialog"]')).toBeNull()

    q('[data-test="sign-in-note-open"]').click()
    await settle()
    q('[data-test="modal-close"]').click()
    await nextTick()
    expect(q('[data-test="sign-in-note-dialog"]')).toBeNull()
  })

  it('asks for consent before a login installs an agent with no checksum', async () => {
    api.fetchAcpAgents.mockResolvedValue({ agents: [{ id: 'example-agent', unverified: true }] })
    await open()
    await settle()
    q('#sign-in-note-allow-unverified').click()
    await nextTick()
    pick('sign-in-note', 'device')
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
    expect(qa('[role="radiogroup"] label')).toHaveLength(3)

    api.fetchAcpAgents.mockResolvedValue(null)
    button('Close').click()
    q('[data-test="sign-in-note-open"]').click()
    await settle()
    expect(q('#sign-in-note-allow-unverified')).toBeNull()
  })

  it('says where to sign in an agent no machine of the person\'s runs', async () => {
    api.fetchWorkspaceSessions.mockResolvedValue([{ id: 's0', machineId: 'm0', kind: 'acp-gateway', agent: 'other-agent' }])
    await open({ agent: '' })
    await settle()
    expect(q('[data-test="sign-in-note-elsewhere"]').textContent).toContain('The agent is not running on one of your machines')
    expect(q('[data-test="sign-in-note-dialog"]').textContent).toContain('Sign the agent in')
    expect(api.fetchAcpAuthMethods).not.toHaveBeenCalled()
  })

  it('offers to restart once a key is saved, counts down, and says when it is starting', async () => {
    let started
    restarting.restart.mockImplementation(() => new Promise((resolve) => { started = resolve }))
    await saveKey()
    expect(text('[data-test="sign-in-note-next-title"]')).toBe('Key saved on the machine')
    expect(q('[data-test="sign-in-note-next"]').textContent).toContain('example-agent reads it when it starts.')
    const restart = q('[data-test="sign-in-note-restart"]')
    expect(restart.textContent.trim()).toBe('Restart example-agent now')

    restart.click()
    restarting.countdown.value = 7
    await nextTick()
    expect(restarting.restart).toHaveBeenCalledWith(expect.objectContaining({ id: 's1', machineId: 'm1', workspaceId: 'ws1' }))
    expect(text('[data-test="sign-in-note-next-title"]')).toBe('Restarting example-agent in 7s…')
    expect(q('[data-test="sign-in-note-restart"]')).toBeNull()
    restarting.countdown.value = 0
    await nextTick()
    expect(text('[data-test="sign-in-note-next-title"]')).toBe('Starting example-agent…')

    started({ id: 's2', machineId: 'm1', workspaceId: 'ws1' })
    await settle()
    expect(text('[data-test="sign-in-note-next-title"]')).toBe('example-agent is starting with the key')
    expect(q('[data-test="sign-in-note-next"]').textContent).toContain('Send your message again')
    expect(button('Done')).toBeTruthy()
  })

  it('offers the restart again when it fails, and says why', async () => {
    restarting.restart.mockImplementation(async () => {
      restarting.error.value = 'that machine is not connected'
      return null
    })
    api.fetchWorkspaceSessions.mockResolvedValue([{ id: 's1', machineId: 'm1', workspaceId: 'ws1', kind: 'acp-gateway', agent: 'example-agent' }])
    await saveKey()
    q('[data-test="sign-in-note-restart"]').click()
    await settle()
    expect(q('[data-test="sign-in-note-restart-error"]').textContent).toBe('that machine is not connected')
    expect(q('[data-test="sign-in-note-restart"]')).toBeTruthy()
  })

  it('names the agent it does not know as the agent', async () => {
    api.fetchAcpAuthMethods.mockResolvedValue({ methods: [NEW_KEY], listed: true })
    api.fetchWorkspaceSessions.mockResolvedValue([{ id: 's1', machineId: 'm1', kind: 'acp-gateway' }])
    await open({ agent: '' })
    await settle()
    expect(api.fetchAcpAuthMethods).not.toHaveBeenCalled()
    expect(q('[data-test="sign-in-note-dialog"]').textContent).toContain('Sign the agent in')
  })

  it('says why the machine could not be found', async () => {
    api.fetchWorkspaceSessions.mockRejectedValue(new Error('Failed to fetch the workspace sessions'))
    await open()
    await settle()
    expect(q('[data-test="sign-in-note-failed"]').textContent).toBe('Failed to fetch the workspace sessions')

    api.fetchWorkspaceSessions.mockRejectedValue(null)
    button('Close').click()
    q('[data-test="sign-in-note-open"]').click()
    await settle()
    expect(q('[data-test="sign-in-note-failed"]').textContent).toBe('Could not find the machine running the agent')
  })

  it('cannot be pressed in an archived workspace', () => {
    mount(SignInRequiredNote, { workspaceId: 'ws1', agent: 'example-agent', disabled: true })
    expect(q('[data-test="sign-in-note-open"]').disabled).toBe(true)
  })
})
