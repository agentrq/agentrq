// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.

/**
 * The one socket to the server, open only while something is shared or a stop
 * is waiting to reach it.
 *
 * It opens with a one-minute ticket fetched with the `at` cookie, because a
 * WebSocket from the worker carries no cookie of its own. Chrome keeps a worker
 * alive while its socket is busy, and a ping frame from the server does not
 * count, so the worker sends one of its own.
 *
 * The server does not answer a `withdraw`, but it reads a connection in order:
 * one that sends the waiting stops and nothing else, and whose close the server
 * answers, has delivered them.
 */
import { browserId, forgetStops, listShares, listStops, sameAccount } from './shares.js'

export const BACKOFF = [1e3, 2e3, 5e3, 15e3, 30e3]
export const KEEPALIVE = 20e3
// How long the server has to say it could not save a stop, before the close.
export const LINGER = 2e3
// Connections that may fail to deliver before what is shared goes first.
export const TRIES = 3

// The account a ticket is for, its JWT subject; a stop is sent to no other.
function ticketUser(ticket) {
  try {
    return JSON.parse(atob(ticket.split('.')[1].replace(/-/g, '+').replace(/_/g, '/'))).sub ?? null
  } catch {
    return null
  }
}

async function fetchTicket(fetchImpl, server) {
  const post = (path) => fetchImpl(`${server}/api/v1/${path}`, { method: 'POST', credentials: 'include' })
  let res = await post('browser/ticket')
  // The access token is short-lived; refresh it once, as the web app does.
  if (res.status === 401 && (await post('auth/refresh')).ok) res = await post('browser/ticket')
  if (!res.ok) throw new Error(`the server refused a browser ticket (${res.status})`)
  return (await res.json()).ticket
}

export function createSocket({ chrome, fetchImpl, WebSocketImpl, getServer, onFrame, onOpen, isBusy = () => false, log = console, backoff = BACKOFF, timers = globalThis }) {
  let ws = null
  // Whose ws is: { server, user }, user null for a ticket that names none.
  let account = null
  // Set once ws has sent its stops: { stops, timer, closed, refused }.
  let leaving = null
  let failures = 0
  // Nothing is shared: the socket is for stops alone.
  let onlyStops = false
  let connecting = false
  let retry = null
  let keepalive = null
  let attempt = 0
  // Cleared by close(), so a connect already under way does not open anyway.
  let wanted = false

  const stopKeepalive = () => {
    timers.clearInterval(keepalive)
    keepalive = null
  }

  const schedule = () => {
    // With only stops waiting, the worker's alarm retries: a timer would keep
    // the worker awake for as long as the server stays away.
    if (onlyStops) return
    const delay = backoff[Math.min(attempt++, backoff.length - 1)]
    retry = timers.setTimeout(() => {
      retry = null
      connect()
    }, delay)
  }

  const anyShared = async () => Object.keys(await listShares(chrome)).length > 0

  // The stops to send to `whose`. A server or proxy that never closes cleanly
  // must not keep the shares from being announced.
  const due = async (whose) => {
    const stops = (await listStops(chrome)).filter((s) => sameAccount(s, whose))
    return failures >= TRIES && (await anyShared()) ? [] : stops
  }

  const leave = (stops) => {
    const socket = ws
    stopKeepalive()
    for (const { origin } of stops) socket.send(JSON.stringify({ type: 'withdraw', origin }))
    leaving = { stops }
    leaving.timer = timers.setTimeout(() => {
      leaving.closed = true
      socket.close(1000)
    }, LINGER)
  }

  async function connect() {
    connecting = true
    try {
      const shared = await anyShared()
      const server = await getServer()
      onlyStops = !shared
      if (!shared && !(await listStops(chrome)).some((s) => s.server === server)) {
        attempt = 0
        return
      }
      const ticket = await fetchTicket(fetchImpl, server)
      const whose = { server, user: ticketUser(ticket) }
      const stops = await due(whose)
      // Signed in as somebody else: the stops wait for their own account.
      if (!shared && !stops.length) {
        attempt = 0
        return
      }
      const id = await browserId(chrome)
      if (!wanted) return
      const url = `${server.replace(/^http/, 'ws')}/api/v1/browser/connect?ticket=${encodeURIComponent(ticket)}&browser=${encodeURIComponent(id)}`
      const socket = new WebSocketImpl(url)
      ws = socket
      socket.onopen = () => {
        attempt = 0
        account = whose
        if (stops.length) return leave(stops)
        keepalive = timers.setInterval(() => send({ type: 'ping' }), KEEPALIVE)
        onOpen()
        // One stopped while this was connecting.
        deliver().catch((err) => log.error('AgentRQ: browser socket:', err))
      }
      socket.onmessage = (event) => {
        try {
          const frame = JSON.parse(event.data)
          // A list read now would take a site shared again for the old share.
          if (!leaving) onFrame(frame)
          else if (frame.type === 'refused' && leaving.stops.some((s) => s.origin === frame.origin)) leaving.refused = true
        } catch (err) {
          log.error('AgentRQ: browser socket frame:', err)
        }
      }
      socket.onclose = async (event) => {
        const left = leaving
        ws = account = leaving = null
        stopKeepalive()
        if (!left) return schedule()
        timers.clearTimeout(left.timer)
        if (!left.closed || !event.wasClean || left.refused) {
          failures++
          return schedule()
        }
        failures = 0
        await forgetStops(chrome, left.stops)
        // What is still shared is announced on a new connection.
        if (wanted) await ensure()
      }
    } catch (err) {
      log.error('AgentRQ: browser socket:', err)
      if (wanted) schedule()
    } finally {
      connecting = false
    }
  }

  /**
   * Send the stops waiting for the open socket's account, ending it. Not while
   * a call runs, whose result would be lost.
   */
  const deliver = async () => {
    const socket = ws
    if (socket?.readyState !== 1 || isBusy()) return
    const stops = await due(account)
    if (stops.length && !leaving && ws === socket && socket.readyState === 1) leave(stops)
  }

  /** The alarm's turn: one try at delivering, however many failed before. */
  const again = async () => {
    failures = Math.min(failures, TRIES - 1)
    await ensure()
    await deliver()
  }

  /** Open the socket if there is a use for it and it is not open or on its way. */
  const ensure = async () => {
    wanted = true
    // Shared again since: a failure of the connection under way is to be retried.
    if (onlyStops) onlyStops = !(await anyShared())
    if (ws || connecting || retry) return
    await connect()
  }

  const send = (frame) => {
    if (ws?.readyState !== 1 || leaving) return false
    ws.send(JSON.stringify(frame))
    return true
  }

  const close = () => {
    wanted = false
    timers.clearTimeout(retry)
    retry = null
    timers.clearTimeout(leaving?.timer)
    stopKeepalive()
    attempt = 0
    if (!ws) return
    ws.onclose = null
    ws.close()
    ws = account = leaving = null
  }

  /** Whose the open socket is, or null when that is not known. */
  const openAccount = () => (ws?.readyState === 1 && !leaving && account.user ? account : null)

  return { ensure, again, send, deliver, close, account: openAccount }
}
