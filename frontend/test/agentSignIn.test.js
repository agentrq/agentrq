// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * Signing an agent in on a machine from this browser: the link and the code
 * are lifted out of the agent's own login, run there, and the code typed here
 * is written back to it; or an API key is kept there.
 */

import { afterEach, describe, expect, it, vi } from 'vitest'
import { createApp, h, nextTick, ref } from 'vue'
import * as api from '../src/api.js'
import { LOGIN_COLS, loginLines, RECONNECTING, readLogin, useAgentSignIn, wayLabel } from '../src/composables/useAgentSignIn.js'
import { decodeFrame, encodeFrame, FrameType } from '../src/composables/useTerminalSession.js'
import AgentSignInDialog from '../src/components/AgentSignInDialog.vue'

// What the agents' own logins print through the gateway, as recorded.
const ANTIGRAVITY = [
  '[acp-gateway] Running terminal login "terminal-login" for antigravity…',
  '\x1b[1mOpen this link in a browser to log in with Google: https://accounts.google.com/o/oauth2/auth?client_id=x&redirect_uri=https%3A%2F%2Fantigravity.google%2Foauth-callback\x1b[0m',
  'Then paste the authorization code, or the full URL of the page you land on, and press Enter:',
].join('\r\n')
const CODEX = [
  '⠋ [auth] Sign in to ChatGPT and enter this code: 7XKY-I1LPY',
  '[auth] Open this URL to continue:',
  '[auth] https://auth.openai.com/codex/device',
  '[auth] Press Enter once you have finished signing in:',
].join('\n')
const BAD_CODE = '\ncouldn\'t log in: token exchange failed: oauth2: "invalid_grant" "Malformed auth code."\n[acp-gateway] Terminal login "terminal-login" failed (code=1)\n'

// The real api is reached only when a dialog is given no stand-ins.
vi.mock('../src/api.js', async (original) => ({
  ...(await original()),
  fetchAgentSignIn: vi.fn().mockResolvedValue({ ways: [{ id: 'terminal-login', kind: 'link' }] }),
  startAgentSignIn: vi.fn().mockResolvedValue({ session: { id: 's2' } }),
  saveAgentKey: vi.fn().mockResolvedValue({ ways: [] }),
  killSession: vi.fn().mockResolvedValue(true),
  terminalSocketUrl: vi.fn().mockResolvedValue('wss://example.test/t'),
}))

// The account's stream, when a dialog is given none.
const accountStream = { onEvent: vi.fn(), connect: vi.fn(), disconnect: vi.fn() }
vi.mock('../src/useEventBus', () => ({ useEventBus: vi.fn(() => accountStream) }))

const LINK = { id: 'terminal-login', kind: 'link', name: 'Google account', saved: false }
const KEY = { id: 'gemini-api-key', kind: 'key', name: 'API key', keyLabel: 'Gemini API key', keyLink: 'https://aistudio.google.com/apikey', saved: false }

const settle = async () => {
  for (let i = 0; i < 6; i++) await new Promise((resolve) => setTimeout(resolve, 0))
}

/** A daemon's login, seen through its terminal socket. */
class FakeSocket {
  constructor() {
    this.sent = []
    this.readyState = 1
    this.binaryType = ''
  }
  send(data) {
    this.sent.push(data)
  }
  close() {
    this.closed = true
  }
  open() {
    this.onopen?.()
  }
  print(text, type = FrameType.OUTPUT) {
    this.onmessage?.({ data: encodeFrame(type, 0, text).buffer })
  }
  /** What was typed into the login. */
  typed() {
    return this.sent
      .map((d) => decodeFrame(d))
      .filter((f) => f?.type === FrameType.INPUT)
      .map((f) => new TextDecoder().decode(f.payload))
  }
}

function fakeDeps(over = {}) {
  const sockets = []
  const deps = {
    fetchAgentSignIn: vi.fn().mockResolvedValue({ agent: 'antigravity-acp', ways: [LINK, KEY] }),
    startAgentSignIn: vi.fn().mockResolvedValue({ session: { id: 's1', kind: 'acp-login' } }),
    saveAgentKey: vi.fn(async (_m, { key }) => ({ agent: 'antigravity-acp', ways: [LINK, { ...KEY, saved: !!key }] })),
    killSession: vi.fn().mockResolvedValue(true),
    socketUrl: vi.fn().mockResolvedValue('wss://example.test/terminal?ticket=t'),
    openSocket: vi.fn(() => {
      const s = new FakeSocket()
      sockets.push(s)
      return s
    }),
    useEventBus: vi.fn(() => bus),
    ...over,
  }
  const bus = {
    handlers: [],
    connected: 0,
    disconnected: 0,
    onEvent: (fn) => bus.handlers.push(fn),
    connect: () => bus.connected++,
    disconnect: () => bus.disconnected++,
    /** The login's session ends, as the account's stream says it. */
    end: (status, exitCode, error = '') =>
      bus.handlers.forEach((fn) => fn({ type: 'session.updated', payload: { id: 's1', status, exitCode, error, kind: 'acp-login' } })),
  }
  return { deps, sockets, bus, socket: () => sockets.at(-1) }
}

describe('reading a login', () => {
  it('keeps the agent\'s own words, without colours, spinners or the gateway\'s notes', () => {
    expect(loginLines(ANTIGRAVITY)).toEqual([
      'Open this link in a browser to log in with Google: https://accounts.google.com/o/oauth2/auth?client_id=x&redirect_uri=https%3A%2F%2Fantigravity.google%2Foauth-callback',
      'Then paste the authorization code, or the full URL of the page you land on, and press Enter:',
    ])
    expect(loginLines(CODEX)[0]).toBe('Sign in to ChatGPT and enter this code: 7XKY-I1LPY')
  })

  it('finds the link and that a code is wanted back', () => {
    const login = readLogin(ANTIGRAVITY)
    expect(login.link).toMatch(/^https:\/\/accounts\.google\.com\//)
    expect(login).toMatchObject({ code: '', asksForCode: true, asksForEnter: false })
  })

  it('finds a device code to enter on the page, and the Enter it waits for', () => {
    expect(readLogin(CODEX)).toMatchObject({ link: 'https://auth.openai.com/codex/device', code: '7XKY-I1LPY', asksForCode: false, asksForEnter: true })
  })

  // A redirect to the machine itself is the login this flow exists to avoid.
  it('never offers a link to the machine itself', () => {
    expect(readLogin('Open http://localhost:1455/auth then https://example.test/x').link).toBe('')
    expect(readLogin('go to http://127.0.0.1:8080/cb').link).toBe('')
    expect(readLogin('').last).toBe('')
  })

  // What reaches the login's terminal before the agent speaks: agentrqd's
  // command line (a custom agent's may carry a link) and npm's notes.
  it('takes no link from agentrqd\'s notices or npm\'s, and none of a sentence\'s last stop', () => {
    const before = '\x1b[33magentrqd: $ cd /w && npx -y @agentrq/acp-gateway@latest --login x -- my-agent --base https://api.example.test/v1\x1b[0m\r\n' +
      'npm warn deprecated glob@7.2.3: see https://github.com/isaacs/node-glob\n' +
      'npm notice Changelog: https://github.com/npm/cli/releases/tag/v11.0.0\n'
    expect(readLogin(before + ANTIGRAVITY).link).toMatch(/^https:\/\/accounts\.google\.com\//)
    expect(loginLines(before)).toEqual([])
    expect(readLogin('Open https://example.test/login.').link).toBe('https://example.test/login')
    expect(readLogin('(see https://example.test/a?b=c)').link).toBe('https://example.test/a?b=c')
    expect(readLogin('at https://example.test/x/, then').link).toBe('https://example.test/x/')
  })

  it('names a way as people say it', () => {
    expect(wayLabel(LINK)).toBe('Google account')
    expect(wayLabel({ kind: 'key' })).toBe('API key')
    expect(wayLabel({ kind: 'link' })).toBe('Account')
    expect(wayLabel(null)).toBe('Account')
  })
})

describe('useAgentSignIn', () => {
  const make = (over) => {
    const f = fakeDeps(over)
    const s = useAgentSignIn({ getMachineId: () => 'm1', getWorkspaceId: () => 'ws1', getAgent: () => 'antigravity-acp', getAllowUnverified: () => true, deps: f.deps })
    return { ...f, s }
  }

  it('lists the ways, the first picked, and keeps a pick still offered', async () => {
    const { s, deps } = make()
    await s.load()
    expect(deps.fetchAgentSignIn).toHaveBeenCalledWith('m1', 'antigravity-acp')
    expect(s.step.value).toBe('choose')
    expect(s.wayId.value).toBe('terminal-login')
    s.wayId.value = 'gemini-api-key'
    await s.load()
    expect(s.wayId.value).toBe('gemini-api-key')
    deps.fetchAgentSignIn.mockResolvedValueOnce({})
    await s.load()
    expect(s.ways.value).toEqual([])
    expect(s.wayId.value).toBe('')
  })

  it('fails with the machine\'s reason', async () => {
    const { s } = make({ fetchAgentSignIn: vi.fn().mockRejectedValue(new Error('studio is offline. Start agentrqd there, then sign in.')) })
    await s.load()
    expect(s.step.value).toBe('failed')
    expect(s.error.value).toBe('studio is offline. Start agentrqd there, then sign in.')
  })

  it('runs the login, shows its link, writes the code back and finishes when it exits cleanly', async () => {
    const { s, deps, socket } = make()
    await s.load()
    s.start()
    await settle()
    expect(deps.startAgentSignIn).toHaveBeenCalledWith('ws1', { machineId: 'm1', agent: 'antigravity-acp', way: 'terminal-login', allowUnverified: true, cols: LOGIN_COLS, rows: 40 })
    expect(deps.socketUrl).toHaveBeenCalledWith('s1')
    expect(s.sessionId()).toBe('s1')
    socket().open()
    socket().print(ANTIGRAVITY)
    expect(s.step.value).toBe('link')
    expect(s.sendCode('   ')).toBe(false)
    expect(s.sendCode(' 4/0Ab-code ')).toBe(true)
    expect(socket().typed()).toEqual(['4/0Ab-code\r'])
    expect(s.step.value).toBe('checking')
    s.handleEvent({ type: 'session.updated', payload: { id: 's1', status: 'running', kind: 'acp-login' } })
    s.handleEvent({ type: 'session.updated', payload: { id: 'other', status: 'exited', exitCode: 1 } })
    s.handleEvent({ type: 'machine.updated', payload: { id: 's1' } })
    expect(s.step.value).toBe('checking')
    s.handleEvent({ type: 'session.updated', payload: { id: 's1', status: 'exited', exitCode: 0, kind: 'acp-login' } })
    expect(s.step.value).toBe('done')
    expect(socket().closed).toBe(true)
    // An update after the end changes nothing.
    s.handleEvent({ type: 'session.updated', payload: { id: 's1', status: 'killed' } })
    expect(s.step.value).toBe('done')
    // Finished: nothing left to stop.
    s.stop()
    expect(deps.killSession).not.toHaveBeenCalled()
  })

  it('says why a login failed, in its last words', async () => {
    const { s, socket } = make()
    await s.load()
    s.start()
    await settle()
    socket().open()
    socket().print(ANTIGRAVITY)
    s.sendCode('bad')
    socket().print(BAD_CODE)
    s.handleEvent({ type: 'session.updated', payload: { id: 's1', status: 'exited', exitCode: 1, error: '[acp-gateway] Terminal login "terminal-login" failed (code=1, signal=null).' } })
    expect(s.step.value).toBe('failed')
    expect(s.error.value).toContain('Malformed auth code')
    // A login that could not even start says why in its update.
    await s.start()
    await settle()
    s.handleEvent({ type: 'session.updated', payload: { id: 's1', status: 'failed', error: 'agent "x" is not in the registry' } })
    expect(s.error.value).toBe('agent "x" is not in the registry')
    // And one that said nothing at all leaves the failure's title alone.
    await s.start()
    await settle()
    s.handleEvent({ type: 'session.updated', payload: { id: 's1', status: 'killed' } })
    expect(s.error.value).toBe('')
  })

  it('keeps a code or an Enter the login could not be sent while its terminal reconnects', async () => {
    const { s, socket } = make()
    await s.load()
    s.start()
    await settle()
    socket().open()
    socket().print(ANTIGRAVITY)
    const dropped = socket()
    dropped.readyState = 3
    dropped.onclose()
    expect(s.sendCode('4/0Ab-code')).toBe(false)
    expect(s.confirm()).toBe(false)
    expect(dropped.typed()).toEqual([])
    expect(s.step.value).toBe('link')
    expect(s.error.value).toBe(RECONNECTING)
    // Back: the same code goes through, and the note is gone.
    dropped.readyState = 1
    expect(s.sendCode('4/0Ab-code')).toBe(true)
    expect(dropped.typed()).toEqual(['4/0Ab-code\r'])
    expect(s.step.value).toBe('checking')
    expect(s.error.value).toBe('')
  })

  it('presses Enter for a login that waits for it, and starts over from a redraw', async () => {
    const { s, socket } = make({ fetchAgentSignIn: vi.fn().mockResolvedValue({ ways: [{ id: 'chat-gpt-device-code', kind: 'link', name: 'ChatGPT account' }] }) })
    expect(s.confirm()).toBe(false)
    expect(s.sendCode('x')).toBe(false)
    await s.load()
    s.start()
    await settle()
    socket().open()
    socket().print('old screen')
    socket().print(CODEX, FrameType.REPLAY)
    expect(s.login.value.last).toBe('Press Enter once you have finished signing in:')
    expect(s.confirm()).toBe(true)
    expect(socket().typed()).toEqual(['\r'])
    expect(s.step.value).toBe('checking')
  })

  it('stops a login it leaves, and says why one could not start', async () => {
    const { s, deps, socket } = make()
    await s.load()
    s.start()
    await settle()
    s.stop()
    expect(deps.killSession).toHaveBeenCalledWith('s1')
    expect(socket().closed).toBe(true)
    expect(s.sessionId()).toBe('')

    deps.startAgentSignIn.mockResolvedValueOnce({})
    await s.start()
    expect(s.error.value).toBe('The machine did not start a sign-in.')
    expect(s.sessionId()).toBe('')

    deps.startAgentSignIn.mockRejectedValueOnce(new Error('could not reach that machine'))
    await s.start()
    expect(s.step.value).toBe('failed')
    expect(s.error.value).toBe('could not reach that machine')

    // A key way has no login to run.
    s.wayId.value = 'gemini-api-key'
    await s.start()
    expect(deps.startAgentSignIn).toHaveBeenCalledTimes(3)
  })

  it('stops a login the machine started after it was left, and drops answers that come late', async () => {
    let answer
    // The machine may not be reachable to stop it either: still dropped quietly.
    const { s, deps } = make({ startAgentSignIn: vi.fn(() => new Promise((resolve) => (answer = resolve))), killSession: vi.fn().mockRejectedValue(new Error('gone')) })
    await s.load()
    s.start()
    s.stop()
    answer({ session: { id: 's9' } })
    await settle()
    expect(deps.killSession).toHaveBeenCalledWith('s9')
    expect(deps.openSocket).not.toHaveBeenCalled()
    expect(s.sessionId()).toBe('')

    // Left with nothing started: nothing to stop.
    deps.killSession.mockClear()
    s.start()
    s.stop()
    answer({})
    await settle()
    expect(deps.killSession).not.toHaveBeenCalled()

    // A refusal for a sign-in already left is not shown.
    let refuse
    deps.startAgentSignIn.mockImplementationOnce(() => new Promise((_, reject) => (refuse = reject)))
    s.start()
    s.stop()
    refuse(new Error('could not reach that machine'))
    await settle()
    expect(s.error.value).toBe('')

    // Nor are ways, or a failure to list them, that arrive after a stop.
    let list
    deps.fetchAgentSignIn.mockImplementationOnce(() => new Promise((resolve) => (list = resolve)))
    s.load()
    s.stop()
    list({ ways: [] })
    await settle()
    expect(s.ways.value).not.toEqual([])
    deps.fetchAgentSignIn.mockImplementationOnce(() => new Promise((_, reject) => (list = reject)))
    s.load()
    s.stop()
    list(new Error('studio is offline.'))
    await settle()
    expect(s.error.value).toBe('')
  })

  it('hears a login that ended before the machine answered the start', async () => {
    let answer
    const { s, deps } = make({ startAgentSignIn: vi.fn(() => new Promise((resolve) => (answer = resolve))) })
    await s.load()
    // Before any start, an end is nobody's.
    s.handleEvent({ type: 'session.updated', payload: { id: 's1', status: 'exited', exitCode: 0 } })
    expect(s.step.value).toBe('choose')
    s.start()
    // Refused at once on the machine: its end arrives first, beside another
    // session's and an update that is no end.
    s.handleEvent({ type: 'session.updated', payload: { id: 's7', status: 'exited', exitCode: 0 } })
    s.handleEvent({ type: 'session.updated', payload: { id: 's1', status: 'running' } })
    s.handleEvent({ type: 'session.updated', payload: { id: 's1', status: 'failed', error: 'unknown sign-in method', kind: 'acp-login' } })
    answer({ session: { id: 's1' } })
    await settle()
    expect(s.step.value).toBe('failed')
    expect(s.error.value).toBe('unknown sign-in method')
    expect(deps.openSocket).not.toHaveBeenCalled()

    // An end heard while not starting is nobody's.
    s.handleEvent({ type: 'session.updated', payload: { id: 's2', status: 'exited', exitCode: 0 } })
    deps.startAgentSignIn.mockResolvedValueOnce({ session: { id: 's2' } })
    await s.start()
    expect(s.step.value).toBe('starting')
    expect(deps.openSocket).toHaveBeenCalledTimes(1)
  })

  it('keeps a key, removes it, and says why the machine refused one', async () => {
    const { s, deps } = make()
    await s.load()
    s.wayId.value = 'gemini-api-key'
    expect(await s.saveKey(' AIza ')).toBe(true)
    expect(deps.saveAgentKey).toHaveBeenCalledWith('m1', { agent: 'antigravity-acp', way: 'gemini-api-key', key: 'AIza' })
    expect(s.way.value.saved).toBe(true)
    expect(s.step.value).toBe('done')

    s.step.value = 'choose'
    expect(await s.saveKey('')).toBe(true)
    expect(s.way.value.saved).toBe(false)
    expect(s.step.value).toBe('choose')

    deps.saveAgentKey.mockResolvedValueOnce(null)
    expect(await s.saveKey('')).toBe(true)
    expect(s.ways.value).toHaveLength(2)

    // Removed, though the machine could not ask the agent again: no ways
    // come back, and the key is shown gone, the other way left as it was.
    expect(await s.saveKey('AIza')).toBe(true)
    expect(s.way.value.saved).toBe(true)
    const before = s.ways.value.find((w) => w.id !== 'gemini-api-key')
    deps.saveAgentKey.mockResolvedValueOnce({ agent: 'antigravity-acp', ways: [] })
    expect(await s.saveKey('')).toBe(true)
    expect(s.ways.value).toHaveLength(2)
    expect(s.way.value.saved).toBe(false)
    expect(s.ways.value.find((w) => w.id !== 'gemini-api-key')).toBe(before)
    // A key kept with no ways answered leaves the ways as they were.
    deps.saveAgentKey.mockResolvedValueOnce({ ways: [] })
    const kept = s.ways.value
    expect(await s.saveKey('AIza')).toBe(true)
    expect(s.ways.value).toBe(kept)

    deps.saveAgentKey.mockRejectedValueOnce(new Error('studio refused: not a key this agent reads: that is not a key'))
    expect(await s.saveKey('a b')).toBe(false)
    expect(s.error.value).toContain('that is not a key')
    expect(s.busy.value).toBe(false)
  })

  it('reads the api only when called, and needs no consent getter', async () => {
    const sockets = []
    vi.stubGlobal('WebSocket', class extends FakeSocket {
      constructor(url) {
        super()
        this.url = url
        sockets.push(this)
      }
    })
    const s = useAgentSignIn({ getMachineId: () => 'm9', getWorkspaceId: () => 'ws9', getAgent: () => 'a' })
    expect(s.step.value).toBe('loading')
    await s.load()
    await s.start()
    await settle()
    expect(api.startAgentSignIn).toHaveBeenCalledWith('ws9', expect.objectContaining({ machineId: 'm9', way: 'terminal-login' }))
    expect(sockets[0].url).toBe('wss://example.test/t')
    s.stop()
    expect(api.killSession).toHaveBeenCalledWith('s2')
    await s.saveKey('')
    expect(api.saveAgentKey).toHaveBeenCalledWith('m9', { agent: 'a', way: 'terminal-login', key: '' })
    vi.unstubAllGlobals()

    const f = fakeDeps()
    const t = useAgentSignIn({ getMachineId: () => 'm1', getWorkspaceId: () => 'ws1', getAgent: () => 'a', deps: f.deps })
    await t.load()
    await t.start()
    expect(f.deps.startAgentSignIn.mock.calls[0][1].allowUnverified).toBe(false)
  })
})

const autofill = (el) => ['autocomplete', 'data-1p-ignore', 'data-lpignore', 'data-form-type'].map((a) => el.getAttribute(a))

describe('AgentSignInDialog', () => {
  let app
  afterEach(() => {
    app?.unmount()
    app = null
    document.body.innerHTML = ''
  })

  function mount(over = {}, props = {}) {
    const f = fakeDeps(over)
    const show = ref(true)
    const events = []
    const el = document.createElement('div')
    document.body.appendChild(el)
    app = createApp({
      render: () =>
        h(AgentSignInDialog, {
          show: show.value,
          agent: { id: 'antigravity-acp', name: 'Antigravity' },
          machine: { id: 'm1', name: 'studio' },
          workspaceId: 'ws1',
          startLabel: 'Start Antigravity',
          deps: f.deps,
          onClose: () => events.push('close'),
          onSignedIn: (w) => events.push(`signed-in:${w.id}`),
          onStart: () => events.push('start'),
          ...props,
        }),
    })
    app.mount(el)
    const q = (s) => document.body.querySelector(s)
    const click = async (s) => {
      q(s).click()
      await settle()
    }
    const type = async (s, value) => {
      q(s).value = value
      q(s).dispatchEvent(new Event('input'))
      await settle()
    }
    const submit = async () => {
      q('[data-test=agent-sign-in] form').dispatchEvent(new Event('submit', { cancelable: true }))
      await settle()
    }
    return { ...f, show, events, q, click, type, submit }
  }

  it('starts the account\'s login at once, and finishes with the code pasted here', async () => {
    const d = mount()
    expect(d.q('[data-test=agent-sign-in-where]').textContent).toContain('On studio, for every workspace that runs Antigravity there.')
    await settle()
    expect(d.q('[data-test=agent-sign-in-link]').textContent).toContain('Getting a sign-in link from studio…')
    d.socket().open()
    d.socket().print(ANTIGRAVITY)
    await settle()
    expect(d.q('[data-test=agent-sign-in-open]').getAttribute('href')).toMatch(/^https:\/\/accounts\.google\.com\//)
    expect(document.activeElement).toBe(d.q('[data-test=agent-sign-in-code]'))
    // A one-time code is no field for the browser's form history.
    expect(autofill(d.q('[data-test=agent-sign-in-code]'))).toEqual(['off', '', 'true', 'other'])
    expect(d.q('[data-test=agent-sign-in-submit]').disabled).toBe(true)
    await d.type('[data-test=agent-sign-in-code]', '4/0Ab')
    await d.submit()
    expect(d.socket().typed()).toEqual(['4/0Ab\r'])
    expect(d.q('[data-test=agent-sign-in-submit]').textContent).toContain('Signing in…')
    expect(d.bus.connected).toBe(1)
    d.bus.end('exited', 0)
    await settle()
    expect(d.q('[data-test=agent-sign-in-done]').textContent).toContain('Antigravity is signed in on studio.')
    expect(d.events).toContain('signed-in:terminal-login')
    expect(d.q('[data-test=agent-sign-in-cancel]').textContent).toBe('Close')
    await d.click('[data-test=agent-sign-in-finish]')
    expect(d.events.slice(-2)).toEqual(['start', 'close'])
  })

  it('keeps the pasted code to send again while the login\'s terminal reconnects', async () => {
    const d = mount()
    await settle()
    d.socket().open()
    d.socket().print(ANTIGRAVITY)
    await settle()
    d.socket().readyState = 3
    d.socket().onclose()
    await d.type('[data-test=agent-sign-in-code]', '4/0Ab')
    await d.submit()
    expect(d.q('[data-test=agent-sign-in-error]').textContent).toBe(RECONNECTING)
    expect(d.q('[data-test=agent-sign-in-code]').disabled).toBe(false)
    expect(d.q('[data-test=agent-sign-in-code]').value).toBe('4/0Ab')
    expect(d.q('[data-test=agent-sign-in-submit]').disabled).toBe(false)
  })

  it('shows a device code to enter on the page, then the Enter the login waits for', async () => {
    const d = mount({ fetchAgentSignIn: vi.fn().mockResolvedValue({ ways: [{ id: 'chat-gpt-device-code', kind: 'link', name: 'ChatGPT account' }] }) },
      { agent: { id: 'codex-acp', name: 'Codex' }, startLabel: '' })
    await settle()
    d.socket().open()
    d.socket().print('[auth] Sign in to ChatGPT and enter this code: 7XKY-I1LPY\n[auth] https://auth.openai.com/codex/device\n')
    await settle()
    expect(d.q('[data-test=agent-sign-in-device-code]').value).toBe('7XKY-I1LPY')
    expect(d.q('[data-test=agent-sign-in-link]').textContent).toContain('Codex finishes here on its own once you have.')
    expect(d.q('[data-test=modal-actions] button:last-child').textContent).toContain('Waiting for you…')
    d.socket().print('[auth] Press Enter once you have finished signing in:\n')
    await settle()
    expect(d.q('[data-test=agent-sign-in-link]').textContent).not.toContain('finishes here on its own')
    await d.click('[data-test=agent-sign-in-confirm]')
    expect(d.socket().typed()).toEqual(['\r'])
    expect(d.q('[data-test=agent-sign-in-submit]').disabled).toBe(true)
    expect(d.q('[data-test=agent-sign-in-submit]').textContent).toContain('Signing in…')
    d.bus.end('exited', 0)
    await settle()
    // No start to offer: the last button only closes.
    expect(d.q('[data-test=agent-sign-in-finish]').textContent).toBe('Done')
    await d.click('[data-test=agent-sign-in-finish]')
    expect(d.events).toEqual(['signed-in:chat-gpt-device-code', 'close'])
  })

  it('keeps a key on the machine, shown or hidden as typed', async () => {
    const d = mount()
    await settle()
    d.q('[data-test=sign-in-way-gemini-api-key]').click()
    await settle()
    expect(d.deps.killSession).toHaveBeenCalledWith('s1')
    expect(d.q('label[for=agent-sign-in-key]').textContent).toBe('Gemini API key')
    expect(d.q('[data-test=agent-sign-in-get-key]').getAttribute('href')).toBe('https://aistudio.google.com/apikey')
    expect(d.q('[data-test=agent-sign-in-key]').textContent).toContain('Kept on studio in a file only you can read.')
    const field = d.q('[data-test=agent-sign-in-key-field]')
    expect(field.type).toBe('password')
    // No browser or password manager keeps or fills the key: new-password is
    // the one value Chrome honours on a hidden one.
    expect(autofill(field)).toEqual(['new-password', '', 'true', 'other'])
    await d.click('[aria-label="Show key"]')
    expect(field.type).toBe('text')
    expect(autofill(field)).toEqual(['off', '', 'true', 'other'])
    await d.click('[aria-label="Hide key"]')
    expect(d.q('[data-test=agent-sign-in-save]').disabled).toBe(true)
    await d.submit()
    expect(d.deps.saveAgentKey).not.toHaveBeenCalled()
    await d.type('[data-test=agent-sign-in-key-field]', 'AIza')
    await d.submit()
    expect(d.deps.saveAgentKey).toHaveBeenCalledWith('m1', { agent: 'antigravity-acp', way: 'gemini-api-key', key: 'AIza' })
    expect(d.q('[data-test=agent-sign-in-done]').textContent).toContain('Antigravity uses this key from its next start.')
    expect(d.events).toContain('signed-in:gemini-api-key')
  })

  it('offers to remove or replace a key already kept, and says why one was refused', async () => {
    const d = mount({ fetchAgentSignIn: vi.fn().mockResolvedValue({ ways: [{ ...KEY, saved: true }] }) })
    await settle()
    expect(d.q('[data-test=agent-sign-in-key-saved]').textContent).toContain('A key is saved on studio.')
    expect(d.q('[data-test=agent-sign-in-save]').disabled).toBe(true)
    await d.click('[data-test=agent-sign-in-key-remove]')
    expect(d.deps.saveAgentKey).toHaveBeenCalledWith('m1', { agent: 'antigravity-acp', way: 'gemini-api-key', key: '' })
    expect(d.q('[data-test=agent-sign-in-key-field]')).toBeTruthy()

    d.deps.saveAgentKey.mockRejectedValueOnce(new Error('studio refused: that is not a key'))
    await d.type('[data-test=agent-sign-in-key-field]', 'a b')
    await d.submit()
    expect(d.q('[data-test=agent-sign-in-error]').textContent).toBe('studio refused: that is not a key')
    expect(d.q('[data-test=agent-sign-in-key-field]').value).toBe('a b')
  })

  it('replaces a kept key', async () => {
    const d = mount({ fetchAgentSignIn: vi.fn().mockResolvedValue({ ways: [{ ...KEY, keyLabel: '', keyLink: 'javascript:alert(1)', saved: true }] }) })
    await settle()
    await d.click('[data-test=agent-sign-in-key-replace]')
    expect(d.q('label[for=agent-sign-in-key]').textContent).toBe('API key')
    expect(d.q('[data-test=agent-sign-in-get-key]')).toBeNull()
  })

  it('says what failed, and tries the login again', async () => {
    const d = mount()
    await settle()
    d.socket().open()
    d.socket().print(ANTIGRAVITY + BAD_CODE)
    d.bus.end('exited', 1)
    await settle()
    expect(d.q('[data-test=agent-sign-in-failed]').textContent).toContain('The sign-in did not finish.')
    expect(d.q('[data-test=agent-sign-in-failed]').textContent).toContain('Malformed auth code')
    await d.click('[data-test=agent-sign-in-retry]')
    expect(d.deps.startAgentSignIn).toHaveBeenCalledTimes(2)
  })

  it('says when the machine cannot be asked, and asks again', async () => {
    const d = mount({ fetchAgentSignIn: vi.fn().mockRejectedValueOnce(new Error('studio is offline. Start agentrqd there, then sign in.')).mockResolvedValue({ ways: [KEY] }) })
    await settle()
    expect(d.q('[data-test=agent-sign-in-failed]').textContent.trim()).toBe('studio is offline. Start agentrqd there, then sign in.')
    await d.click('[data-test=agent-sign-in-retry]')
    expect(d.q('[data-test=agent-sign-in-key]')).toBeTruthy()
  })

  it('says when no way works from another device', async () => {
    const d = mount({ fetchAgentSignIn: vi.fn().mockResolvedValue({ ways: [] }) })
    expect(d.q('[role=status]').textContent).toContain('Asking studio how Antigravity signs in…')
    await settle()
    expect(d.q('[data-test=agent-sign-in-none]').textContent).toContain('Antigravity has no sign-in that can be finished from another device. Sign it in on studio itself.')
    await d.submit()
    expect(d.deps.saveAgentKey).not.toHaveBeenCalled()
  })

  it('closes from Cancel and from its corner', async () => {
    const d = mount()
    await settle()
    await d.click('[data-test=agent-sign-in-cancel]')
    await d.click('[data-test=modal-close]')
    expect(d.events).toEqual(['close', 'close'])
  })

  it('stops the login when closed, even if the machine cannot be told, and names an agent by its id when it has no name', async () => {
    const d = mount({ killSession: vi.fn().mockRejectedValue(new Error('gone')) }, { agent: { id: 'antigravity-acp' } })
    await settle()
    expect(d.q('[data-test=agent-sign-in]').textContent).toContain('Sign in to antigravity-acp')
    d.show.value = false
    await settle()
    expect(d.deps.killSession).toHaveBeenCalledWith('s1')
    expect(d.bus.disconnected).toBe(1)
    app.unmount()
    app = null
    expect(d.bus.disconnected).toBe(2)
    await nextTick()
  })
})

describe('AgentSignInDialog on its own', () => {
  it('follows its login on the account stream', async () => {
    const f = fakeDeps()
    delete f.deps.useEventBus
    const el = document.createElement('div')
    document.body.appendChild(el)
    const app = createApp({
      render: () => h(AgentSignInDialog, { show: true, agent: { id: 'antigravity-acp', name: 'Antigravity' }, machine: { id: 'm1', name: 'studio' }, workspaceId: 'ws1', deps: f.deps }),
    })
    app.mount(el)
    await settle()
    expect(accountStream.onEvent).toHaveBeenCalledTimes(1)
    expect(accountStream.connect).toHaveBeenCalledTimes(1)
    // Unmounted while open, as when the page around it goes: the login stops.
    app.unmount()
    expect(accountStream.disconnect).toHaveBeenCalledTimes(1)
    expect(f.deps.killSession).toHaveBeenCalledWith('s1')
    document.body.innerHTML = ''
  })
})
