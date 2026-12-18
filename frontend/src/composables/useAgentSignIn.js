// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * Signing an agent in on a machine, from wherever the person is.
 *
 * The machine is rarely the device in front of them, so a login that opens a
 * browser on the machine cannot work, and the server never offers one. What
 * it offers is the agent's own login run on the machine in a session (a
 * `link` way), whose output carries a link to open here and whose input takes
 * back the code that page shows; or an API key kept on the machine (a `key`
 * way). The person never needs the terminal: the link and the code are lifted
 * out of the login's output, and the code typed here is written to it.
 */
import { computed, ref } from 'vue'
import * as api from '../api'
import { useTerminalSession } from './useTerminalSession'

// The login's own words, as a terminal paints them, without its colours,
// cursor moves and spinners.
// eslint-disable-next-line no-control-regex
const ANSI = /\x1b\[[0-?]*[ -/]*[@-~]|\x1b\][^\x07\x1b]*(?:\x07|\x1b\\)|\x1b[@-_]/g

/**
 * A login's output as plain lines. The gateway relays an agent's own sign-in
 * prompt under "[auth]", which is kept without it; its other notes are not
 * the agent's and are left out, as are agentrqd's notices (the command line
 * among them) and npm's, whose links are never the sign-in page.
 */
export function loginLines(text) {
  return text
    .replace(ANSI, '')
    .split(/\r?\n|\r/)
    .map((l) => l.replace(/^[⠁-⣿\s]+/, '').replace(/^\[auth\]\s*/, '').trim())
    .filter((l) => l && !/^(\[acp-gateway\]|agentrqd: |npm )/.test(l) && !/^(Running terminal login|Complete the login in your terminal|Logging in with)\b/.test(l))
}

// A link the login asks somebody to open, without the full stop or bracket a
// sentence ends it with. Never one on the machine itself: that is the
// redirect this flow exists to avoid.
const LINK = /https?:\/\/[^\s"'<>]*[^\s"'<>.,;:!?)\]}]/
// A device code: letters and digits in two dashed groups, as "WDJB-MJ7K".
const DEVICE_CODE = /\b([A-Z0-9]{4,5}-[A-Z0-9]{4,5})\b/
// A login that waits for a code to be pasted back.
const ASKS_FOR_CODE = /\b(paste|enter)\b[^.]*\bcode\b/i
// The states a session ends in.
const ENDED = new Set(['exited', 'failed', 'killed'])
// How wide the login's terminal is. A login drawn as a full-screen page wraps
// a long link at the terminal's edge with a real line break, which would cut
// the link short; nothing reads this terminal but the dialog, so it is wide
// enough that no sign-in link is wrapped.
export const LOGIN_COLS = 1000
// A login that waits for Enter once the person has signed in on the page.
const ASKS_FOR_ENTER = /\bpress enter once\b/i
// Why a code or an Enter was not sent: the login's terminal is reconnecting,
// and what is typed meanwhile never reaches it.
export const RECONNECTING = 'Reconnecting to the machine. Try again in a moment.'

/**
 * What a login has said so far: the link to open, the device code to enter
 * there, whether it waits for a code pasted back, and its last line, which
 * says why when it fails.
 */
export function readLogin(text) {
  const lines = loginLines(text)
  let link = ''
  let code = ''
  let asksForCode = false
  let asksForEnter = false
  for (const line of lines) {
    const url = line.match(LINK)?.[0]
    if (url && !link && !/^https?:\/\/(localhost|127\.0\.0\.1|\[::1\])[:/]/.test(url)) link = url
    const device = line.match(DEVICE_CODE)?.[1]
    if (device && !url) code = device
    if (ASKS_FOR_CODE.test(line)) asksForCode = true
    if (ASKS_FOR_ENTER.test(line)) asksForEnter = true
  }
  return { link, code, asksForCode: asksForCode && !code, asksForEnter, last: lines.at(-1) ?? '' }
}

/** A way's button label, said the way people say it. */
export function wayLabel(way) {
  return way?.name || (way?.kind === 'key' ? 'API key' : 'Account')
}

/**
 * One sign-in, for one agent on one machine.
 *
 * `step` is where it stands: 'loading', 'choose' (the ways are shown),
 * 'starting' (the machine was asked for a login), 'link' (the link, and a
 * code to paste back or to enter there), 'checking' (a code was sent),
 * 'done' or 'failed'.
 */
export function useAgentSignIn({ getMachineId, getWorkspaceId, getAgent, getAllowUnverified = () => false, deps = {} }) {
  // Read when called, not here: a page whose tests replace the api module
  // without these must still mount with the dialog closed.
  const {
    fetchAgentSignIn = (...a) => api.fetchAgentSignIn(...a),
    startAgentSignIn = (...a) => api.startAgentSignIn(...a),
    saveAgentKey = (...a) => api.saveAgentKey(...a),
    killSession = (...a) => api.killSession(...a),
    socketUrl = (...a) => api.terminalSocketUrl(...a),
    openSocket = (url) => new WebSocket(url),
  } = deps

  const ways = ref([])
  const wayId = ref('')
  const way = computed(() => ways.value.find((w) => w.id === wayId.value) ?? null)
  const step = ref('loading')
  const error = ref('')
  const busy = ref(false)
  const output = ref('')
  const login = computed(() => readLogin(output.value))
  let session = null
  let terminal = null
  // Ends heard while the machine was still answering the start: a login
  // refused at once can end before its id is known here.
  const endedEarly = new Map()
  // Bumped by every stop: an answer that arrives after one belongs to a
  // sign-in already left, and a login it started is stopped at once.
  let turn = 0

  function stop() {
    turn++
    endedEarly.clear()
    terminal?.close()
    terminal = null
    if (session && step.value !== 'done' && step.value !== 'failed') killSession(session.id).catch(() => {})
    session = null
    output.value = ''
  }

  async function load() {
    stop()
    const mine = turn
    step.value = 'loading'
    error.value = ''
    try {
      const data = await fetchAgentSignIn(getMachineId(), getAgent())
      if (mine !== turn) return
      ways.value = data?.ways ?? []
      if (!ways.value.some((w) => w.id === wayId.value)) wayId.value = ways.value[0]?.id ?? ''
      step.value = 'choose'
    } catch (err) {
      if (mine !== turn) return
      ways.value = []
      error.value = err.message
      step.value = 'failed'
    }
  }

  /** Runs the picked link way's login on the machine and follows its output. */
  async function start() {
    stop()
    if (way.value?.kind !== 'link') return
    const mine = turn
    step.value = 'starting'
    error.value = ''
    try {
      const data = await startAgentSignIn(getWorkspaceId(), {
        machineId: getMachineId(),
        agent: getAgent(),
        way: way.value.id,
        allowUnverified: !!getAllowUnverified(),
        cols: LOGIN_COLS,
        rows: 40,
      })
      // Closed or switched away while the machine started it: a login
      // nobody follows must not keep running there.
      if (mine !== turn) {
        if (data?.session?.id) killSession(data.session.id).catch(() => {})
        return
      }
      session = data?.session
      // A server that answers without a session started nothing to follow.
      if (!session?.id) throw new Error('The machine did not start a sign-in.')
    } catch (err) {
      if (mine !== turn) return
      error.value = err.message
      step.value = 'failed'
      return
    }
    const early = endedEarly.get(session.id)
    endedEarly.clear()
    if (early) {
      ended(early)
      return
    }
    const decoder = new TextDecoder()
    terminal = useTerminalSession({
      sessionId: 0,
      connect: async () => openSocket(await socketUrl(session.id)),
      onOutput: (bytes) => {
        output.value += decoder.decode(bytes, { stream: true })
        if (step.value === 'starting' && login.value.link) step.value = 'link'
      },
      onReplay: () => {
        output.value = ''
      },
    })
    terminal.open()
  }

  /**
   * Folds in a live session update: the login's end arrives as its session's
   * state, exited 0 when it signed the agent in.
   */
  function handleEvent(event) {
    const payload = event?.type === 'session.updated' ? event.payload : null
    if (!ENDED.has(payload?.status)) return
    if (!session) {
      if (step.value === 'starting') endedEarly.set(payload.id, payload)
      return
    }
    if (payload.id === session.id) ended(payload)
  }

  /** Where a login that ended leaves the sign-in: done, or failed and why. */
  function ended(payload) {
    if (step.value === 'done' || step.value === 'failed') return
    terminal?.close()
    terminal = null
    if (payload.status === 'exited' && payload.exitCode === 0) {
      step.value = 'done'
      return
    }
    // The agent's own last words say why; the machine's line for it is the
    // gateway's note after them, kept for a login that printed nothing.
    error.value = login.value.last || payload.error || ''
    step.value = 'failed'
  }

  /**
   * Types input into the login, and checks it once it got there. Input sent
   * while the terminal reconnects is lost, so it stays to be sent again.
   */
  function send(input) {
    if (!terminal.sendInput(input)) {
      error.value = RECONNECTING
      return false
    }
    error.value = ''
    step.value = 'checking'
    return true
  }

  /** Tells a login that waits for Enter that the person has signed in. */
  function confirm() {
    return !!terminal && send('\r')
  }

  /** Sends the code the sign-in page showed back to the login. */
  function sendCode(code) {
    const typed = code.trim()
    return !!typed && !!terminal && send(`${typed}\r`)
  }

  /**
   * Keeps the typed key on the machine, or removes the one kept with an
   * empty one. The machine answers its ways as they now stand.
   */
  async function saveKey(key) {
    const typed = key.trim()
    busy.value = true
    error.value = ''
    try {
      const data = await saveAgentKey(getMachineId(), { agent: getAgent(), way: way.value.id, key: typed })
      if (data?.ways?.length) ways.value = data.ways
      // Removed, though the machine could not ask the agent again: the key
      // is gone all the same.
      else if (!typed) ways.value = ways.value.map((w) => (w.id === way.value.id ? { ...w, saved: false } : w))
      if (typed) step.value = 'done'
      return true
    } catch (err) {
      error.value = err.message
      return false
    } finally {
      busy.value = false
    }
  }

  return { ways, wayId, way, step, error, busy, login, sessionId: () => session?.id ?? '', load, start, stop, sendCode, confirm, saveKey, handleEvent }
}
