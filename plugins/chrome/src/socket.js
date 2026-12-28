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
 * The server says nothing to a `withdraw`. It reads in order and refuses an
 * announce of no site, so that refusal, which names no origin, says it has
 * read what was sent before it.
 */
import { browserId, forgetStops, listShares, listStops, sameAccount } from './shares.js'

export const BACKOFF = [1e3, 2e3, 5e3, 15e3, 30e3]
export const KEEPALIVE = 20e3
// Longer than the server takes an announce after a withdraw to be from before
// it (300 ms), so a site shared again is announced no sooner.
export const SETTLE = 500

// The account a ticket is for, as `user` in what is stored; a stop is sent to
// no other. `acc` names one that is not the person's own, `sub` the person.
function ticketUser(ticket) {
  try {
    const { sub, acc } = JSON.parse(atob(ticket.split('.')[1].replace(/-/g, '+').replace(/_/g, '/')))
    return acc ?? sub ?? null
  } catch {
    return null
  }
}

// The account the cookie's session is on, or null when that is not known.
async function signedInAs(fetchImpl, server) {
  const res = await fetchImpl(`${server}/api/v1/auth/user`, { credentials: 'include' })
  if (!res.ok) return null
  const { id, accountId } = await res.json()
  return accountId ?? id
}

async function fetchTicket(fetchImpl, server) {
  const post = (path) => fetchImpl(`${server}/api/v1/${path}`, { method: 'POST', credentials: 'include' })
  let res = await post('browser/ticket')
  // The access token is short-lived; refresh it once, as the web app does.
  if (res.status === 401 && (await post('auth/refresh')).ok) res = await post('browser/ticket')
  if (!res.ok) throw new Error(`the server refused a browser ticket (${res.status})`)
  return (await res.json()).ticket
}

export function createSocket({ chrome, fetchImpl, WebSocketImpl, getServer, onFrame, onOpen, log = console, backoff = BACKOFF, timers = globalThis }) {
  let ws = null
  // Whose ws is: { server, user }, user null for a ticket that names none.
  let account = null
  // The stops sent on ws and not answered, a batch per question, oldest first.
  let asked = []
  // Their origins, until forgotten: none is sent twice on one connection.
  const sent = new Set()
  // Nothing is shared: the socket is for stops alone.
  let onlyStops = false
  let connecting = false
  let retry = null
  let keepalive = null
  let attempt = 0
  // The next try of the stops the server could not save, and how many it had.
  let resend = null
  let resends = 0
  // Cleared by close(), so a connect already under way does not open anyway.
  let wanted = false

  const reset = () => {
    timers.clearInterval(keepalive)
    keepalive = null
    timers.clearTimeout(resend)
    resend = null
    resends = 0
    account = null
    asked = []
    sent.clear()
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

  const forget = async (stops) => {
    try {
      await forgetStops(chrome, stops)
      resends = 0
    } finally {
      // Not forgotten, they are sent again at the alarm.
      for (const { origin } of stops) sent.delete(origin)
    }
  }

  const tryDeliver = () => deliver().catch((err) => log.error('AgentRQ: browser socket:', err))

  // A site shared again waits for its stop, so not for the alarm alone; but a
  // server that keeps failing is left to it.
  const sendAgain = () => {
    if (resend || resends === backoff.length) return
    resend = timers.setTimeout(() => {
      resend = null
      tryDeliver()
    }, backoff[resends++])
  }

  // Whether this refusal is the server's word on the stops sent.
  const answered = ({ origin }) => {
    if (!asked.length) return false
    if (!origin) {
      const stops = asked.shift()
      // None left when the server could save none of them.
      if (stops.length) timers.setTimeout(() => forget(stops).catch((err) => log.error('AgentRQ: browser socket:', err)), SETTLE)
      return true
    }
    // One it could not save stays, for another try.
    const read = asked[0].filter((s) => s.origin !== origin)
    if (read.length === asked[0].length) return false
    asked[0] = read
    sent.delete(origin)
    sendAgain()
    return true
  }

  async function connect() {
    connecting = true
    try {
      const server = await getServer()
      const stopped = (await listStops(chrome)).some((s) => s.server === server)
      onlyStops = !(await anyShared())
      if (onlyStops && !stopped) {
        attempt = 0
        return
      }
      if (onlyStops) {
        // Asked first: a ticket is a credential, and each is put on record.
        const user = await signedInAs(fetchImpl, server)
        const theirs = !user || (await listStops(chrome)).some((s) => sameAccount(s, { server, user }))
        onlyStops = !(await anyShared())
        if (onlyStops && !theirs) {
          attempt = 0
          return
        }
      }
      const ticket = await fetchTicket(fetchImpl, server)
      const whose = { server, user: ticketUser(ticket) }
      const owed = (await listStops(chrome)).some((s) => sameAccount(s, whose))
      // Read again: a site may have been shared while the ticket was on its way.
      onlyStops = !(await anyShared())
      // On another account: the stops wait for their own.
      if (onlyStops && !owed) {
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
        keepalive = timers.setInterval(() => send({ type: 'ping' }), KEEPALIVE)
        onOpen()
        tryDeliver()
      }
      socket.onmessage = (event) => {
        try {
          const frame = JSON.parse(event.data)
          // The answer goes to whoever asked: the next connection may be another
          // account's. The server still waits for it on the same one's.
          if (frame.type !== 'refused' || !answered(frame)) onFrame(frame, (answer) => (ws === socket || sameAccount(whose, openAccount())) && send(answer))
        } catch (err) {
          log.error('AgentRQ: browser socket frame:', err)
        }
      }
      socket.onclose = () => {
        ws = null
        reset()
        schedule()
      }
    } catch (err) {
      log.error('AgentRQ: browser socket:', err)
      if (wanted) schedule()
    } finally {
      connecting = false
    }
  }

  /** Send the open socket's account the stops it has not been sent. */
  const deliver = async () => {
    const socket = ws
    if (socket?.readyState !== 1) return
    const stops = (await listStops(chrome)).filter((s) => sameAccount(s, account) && !sent.has(s.origin))
    if (!stops.length || ws !== socket || socket.readyState !== 1) return
    for (const { origin } of stops) {
      sent.add(origin)
      send({ type: 'withdraw', origin })
    }
    send({ type: 'announce' })
    asked.push(stops)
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
    if (ws?.readyState !== 1) return false
    ws.send(JSON.stringify(frame))
    return true
  }

  const close = () => {
    wanted = false
    timers.clearTimeout(retry)
    retry = null
    reset()
    attempt = 0
    if (!ws) return
    ws.onclose = null
    ws.close()
    ws = null
  }

  /** Whose the open socket is, or null when that is not known. */
  const openAccount = () => (ws?.readyState === 1 && account.user ? account : null)

  return { ensure, send, deliver, close, account: openAccount }
}
