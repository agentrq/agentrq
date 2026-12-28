// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.

// A Stop sharing is remembered until the server of the account that shared the
// site has it.

import assert from 'node:assert/strict'
import { test } from 'node:test'

import { install } from '../src/extension.js'
import { announcing, lastRefusal, listShares, listStops as storedStops, share, STOP_LIFE, unshare } from '../src/shares.js'
import { STOPS_ALARM, STOPS_PERIOD } from '../src/sites.js'
import { BACKOFF, KEEPALIVE, SETTLE } from '../src/socket.js'
import { setServerUrl } from '../src/settings.js'
import { fakeChrome, fakeTimers, fakeWebSocketClass, settle } from './fake-chrome.js'

const SERVER = 'https://app.agentrq.com'
const GH = 'https://github.com'
const B = 'https://b.com'
const hi = { name: 'getGreeting', description: 'Say hi' }
const ANN = { server: SERVER, user: 'ann' }
const owed = [{ origin: GH, ...ANN }]

// When each was pressed is for the test of that alone.
const listStops = async (chrome) => (await storedStops(chrome)).map(({ at, ...stop }) => stop)

const jwt = (claims) => `x.${Buffer.from(JSON.stringify(claims)).toString('base64url')}.y`
const sharedBy = (user, origin = GH) => ({ [origin]: { workspaceId: 'ws1', lastUrl: origin, tools: [hi], alwaysAllow: [], pending: false, accounts: [{ server: SERVER, user }] } })

/**
 * A worker over `local`, the storage an earlier one left. `world` is what it
 * cannot control: whether the network is up, who the cookie signs in as, and
 * the `account` they work on when it is not their own.
 */
const start = async (local = {}, world = { online: true, user: 'ann' }) => {
  const chrome = fakeChrome()
  await chrome.storage.local.set({ browserId: 'b-1', ...local })
  const timers = fakeTimers()
  const WebSocketImpl = fakeWebSocketClass()
  const tickets = []
  let requests = 0
  const fetchImpl = async (url) => {
    requests++
    if (!world.online) throw new Error('Failed to fetch')
    if (url.endsWith('/browser/ticket')) {
      tickets.push(url)
      await world.onTicket?.()
    }
    const status = world.user && !(world.expired && url.endsWith('/auth/user')) ? 200 : 401
    const { user: id, account } = world
    const other = (name) => account && { [name]: account }
    return { status, ok: status === 200, json: async () => ({ id, ...other('accountId'), ticket: world.ticket ?? jwt({ sub: id, ...other('acc') }) }) }
  }
  install(chrome, { error: () => {} }, { fetchImpl, WebSocketImpl, timers })
  await settle()
  const sockets = WebSocketImpl.sockets
  const ws = () => sockets.at(-1)
  const after = async (action) => {
    await action()
    await settle()
  }
  const open = () => after(() => ws().open())
  const advance = (ms) => after(() => timers.advance(ms))
  const alarm = () => after(() => chrome.alarms.onAlarm.fire({ name: STOPS_ALARM }))
  const stop = (origin = GH) => after(() => unshare(chrome, origin))
  const reshare = (workspaceId = 'ws1') => after(() => share(chrome, GH, workspaceId, GH, [hi]))
  const receive = (frame) => after(() => ws().receive(frame))
  // What a server of any version says to an announce of no site, and then the
  // moment the extension waits.
  const answer = async () => {
    await receive({ type: 'refused', error: 'not an origin: want https://host[:port] or http://localhost[:port]' })
    await advance(SETTLE)
  }
  const frames = (socket = ws()) => socket.sent.map((f) => (f.origin ? `${f.type} ${f.origin}` : f.type))
  return { chrome, timers, sockets, ws, open, advance, alarm, stop, reshare, receive, answer, frames, tickets, requests: () => requests, world, stored: () => structuredClone(chrome.storage.local.data) }
}

/** A worker with GitHub shared, and its socket lost to the network. */
const offline = async (local = { shares: sharedBy('ann') }, world) => {
  const run = await start(local, world)
  await run.open()
  run.world.online = false
  run.ws().drop()
  return run
}

/** The same, then `origin` stopped and the retry that was under way run out. */
const stoppedOffline = async (local, world) => {
  const run = await offline(local, world)
  await run.stop()
  await run.advance(60e3)
  return run
}

const SENT = [`withdraw ${GH}`, 'announce']

test('the only share stopped while offline reaches the server once the network is back, and is then forgotten', async () => {
  const run = await stoppedOffline()
  assert.deepEqual(await listStops(run.chrome), owed)
  assert.deepEqual(await listShares(run.chrome), {})

  run.world.online = true
  await run.alarm()
  assert.equal(run.sockets.length, 2)
  await run.open()
  assert.deepEqual(run.frames(), SENT)
  // Not before the server has read it.
  assert.deepEqual(await listStops(run.chrome), owed)
  await run.answer()
  assert.deepEqual(await listStops(run.chrome), [])
  assert.equal(run.ws().closed, true)
  assert.equal(run.chrome.alarms.set.size, 0)
  await run.advance(KEEPALIVE * 3)
  assert.equal(run.sockets.length, 2)
  assert.deepEqual(run.frames(), SENT)
})

test('a worker put to sleep, or a browser closed, still delivers the stop', async () => {
  const before = await stoppedOffline()
  assert.deepEqual(before.chrome.alarms.set.get(STOPS_ALARM), { name: STOPS_ALARM, ...STOPS_PERIOD })

  // Alarms need not outlive the browser: the next worker sets it again.
  const asleep = await start(before.stored(), { online: false, user: 'ann' })
  assert.equal(asleep.chrome.alarms.set.size, 1)
  assert.equal(asleep.chrome.runtime.onStartup.listeners.length, 1)
  asleep.chrome.runtime.onStartup.fire()

  const after = await start(before.stored())
  await after.open()
  assert.deepEqual(after.frames(), SENT)
  await after.answer()
  assert.deepEqual(await listStops(after.chrome), [])
})

test('a stop is kept while the server has not said it read it', async () => {
  const run = await stoppedOffline()
  run.world.online = true
  await run.alarm()
  await run.open()
  run.ws().drop()
  await run.advance(SETTLE)
  assert.deepEqual(await listStops(run.chrome), owed)
  assert.deepEqual(run.timers.delays(), [])

  // The next connection sends it again, and the answer may take its time.
  await run.alarm()
  await run.open()
  assert.deepEqual(run.frames(), SENT)
  await run.advance(10e3)
  assert.deepEqual(await listStops(run.chrome), owed)
  await run.answer()
  assert.deepEqual(await listStops(run.chrome), [])
})

test('a stop the server could not save is sent again, on the same socket, at the alarm', async () => {
  const run = await stoppedOffline()
  run.world.online = true
  await run.alarm()
  await run.open()
  await run.receive({ type: 'refused', origin: GH, error: 'could not save the share; try again', retry: true })
  await run.answer()
  assert.deepEqual(await listStops(run.chrome), owed)
  assert.equal(await lastRefusal(run.chrome, GH), null)

  await run.alarm()
  assert.equal(run.sockets.length, 2)
  assert.deepEqual(run.frames(), [...SENT, ...SENT])
  await run.answer()
  assert.deepEqual(await listStops(run.chrome), [])
})

test('signed out, the stop waits for that account to sign in again', async () => {
  const run = await stoppedOffline()
  run.world.online = true
  run.world.user = null
  await run.alarm()
  assert.equal(run.sockets.length, 1)
  assert.deepEqual(await listStops(run.chrome), owed)

  run.world.user = 'ann'
  await run.alarm()
  await run.open()
  await run.answer()
  assert.deepEqual(await listStops(run.chrome), [])
})

test('signed in as somebody else, the stop is not sent for them', async () => {
  const run = await stoppedOffline()
  run.world.online = true
  run.world.user = 'bob'
  await run.alarm()
  assert.equal(run.sockets.length, 1)

  // Bob shares a site: his socket opens, and says nothing about GitHub.
  await share(run.chrome, B, 'ws2', B)
  await settle()
  await run.open()
  await run.advance(KEEPALIVE)
  assert.deepEqual(run.frames(), [`announce ${B}`, 'ping'])
  assert.deepEqual(await listStops(run.chrome), owed)

  run.world.user = 'ann'
  run.ws().drop()
  await run.advance(1e3)
  await run.open()
  assert.deepEqual(run.ws().sent.filter((f) => f.type === 'withdraw'), [{ type: 'withdraw', origin: GH }])
})

test('a stop pressed while the socket is another account’s is not said there', async () => {
  const run = await start({ shares: { ...sharedBy('ann'), ...sharedBy('bob', B) } }, { online: true, user: 'bob' })
  // Stopped before the socket opened, so never announced to bob.
  await run.stop()
  await run.open()
  assert.deepEqual(run.frames(), [`announce ${B}`])
  assert.deepEqual(await listStops(run.chrome), owed)
})

test('one person on two accounts: a stop waits for the account that shared the site', async () => {
  const world = { online: true, user: 'ann', account: 'team' }
  const run = await start({ shares: { [GH]: { workspaceId: 'ws1', lastUrl: GH } } }, world)
  await run.open()
  world.online = false
  run.ws().drop()
  await run.stop()
  await run.advance(60e3)

  // Back on their own account, with a site shared there.
  Object.assign(world, { online: true, account: undefined })
  await share(run.chrome, B, 'ws2', B)
  await settle()
  await run.open()
  await run.advance(KEEPALIVE)
  assert.deepEqual(run.frames(), [`announce ${B}`, 'ping'])
  assert.deepEqual(await listStops(run.chrome), [{ origin: GH, server: SERVER, user: 'team' }])

  world.account = 'team'
  run.ws().drop()
  await run.advance(1e3)
  await run.open()
  assert.deepEqual(run.ws().sent.filter((f) => f.type === 'withdraw'), [{ type: 'withdraw', origin: GH }])
  await run.answer()
  assert.deepEqual(await listStops(run.chrome), [])
})

test('with only stops waiting, the account worked on decides whether to connect', async () => {
  const run = await stoppedOffline({ shares: sharedBy('team') }, { online: true, user: 'ann', account: 'team' })
  Object.assign(run.world, { online: true, account: 'other' })
  const asked = run.tickets.length
  await run.alarm()
  assert.equal(run.tickets.length, asked)
  assert.equal(run.sockets.length, 1)

  run.world.account = 'team'
  await run.alarm()
  await run.open()
  await run.answer()
  assert.equal(run.sockets.length, 2)
  assert.deepEqual(await listStops(run.chrome), [])
})

test('another server is not sent the stop, nor asked for a ticket for it', async () => {
  const run = await stoppedOffline()
  run.world.online = true
  await setServerUrl(run.chrome, 'https://agentrq.example.com')
  await run.alarm()
  assert.equal(run.tickets.length, 1)
  assert.equal(run.sockets.length, 1)
  assert.deepEqual(await listStops(run.chrome), owed)

  await setServerUrl(run.chrome, SERVER)
  await run.alarm()
  await run.open()
  await run.answer()
  assert.deepEqual(await listStops(run.chrome), [])
})

test('the site shared again before its stop went out is announced after it, with none of the old approvals', async () => {
  const run = await stoppedOffline({ shares: { [GH]: { ...sharedBy('ann')[GH], alwaysAllow: ['deleteThing'] }, ...sharedBy('ann', B) } })
  await run.reshare()
  run.world.online = true
  await run.advance(30e3)
  await run.open()
  assert.deepEqual(run.frames(), [...SENT, `announce ${B}`])
  // Lists from before the stop was read, and after, say nothing of the new share.
  await run.receive({ type: 'shares', shares: [{ origin: GH, workspaceId: 'ws1', alwaysAllow: ['deleteThing'] }, { origin: B, workspaceId: 'ws1' }] })
  await run.receive({ type: 'shares', shares: [{ origin: B, workspaceId: 'ws1' }] })
  const waiting = (await listShares(run.chrome))[GH]
  assert.deepEqual([waiting.alwaysAllow, waiting.pending], [[], true])

  // The server takes an announce this soon after the withdraw for an old one.
  await run.receive({ type: 'refused', error: 'not an origin' })
  await run.advance(SETTLE - 1)
  assert.deepEqual(run.frames(), [...SENT, `announce ${B}`])
  assert.ok(SETTLE > 300)
  await run.advance(1)
  assert.deepEqual(await listStops(run.chrome), [])
  assert.deepEqual(run.frames(), [...SENT, `announce ${B}`, `announce ${GH}`])
})

test('a site shared again while its stop cannot be saved waits for it', async () => {
  const run = await start({ shares: { ...sharedBy('ann'), ...sharedBy('ann', B) } })
  await run.open()
  await run.stop()
  await run.reshare()
  await run.receive({ type: 'refused', origin: GH, error: 'could not save the share; try again' })
  await run.answer()
  assert.equal(run.frames().filter((f) => f === `announce ${GH}`).length, 1)

  await run.alarm()
  await run.answer()
  assert.equal(run.frames().at(-1), `announce ${GH}`)
})

test('with only stops waiting, a server away for days is asked once per alarm', async () => {
  const run = await stoppedOffline()
  assert.deepEqual(run.timers.delays(), [])
  run.world.online = true
  run.world.user = null
  const before = run.tickets.length
  await run.advance(3 * 24 * 3600e3)
  assert.equal(run.tickets.length, before)
  await run.alarm()
  // The ticket, and once more after the refresh is refused.
  assert.equal(run.tickets.length, before + 1)
  assert.deepEqual(run.timers.delays(), [])
  assert.ok(STOPS_PERIOD.periodInMinutes >= 5)
})

test('a stop with other sites shared is delivered on the open socket, which keeps serving them', async () => {
  const run = await start({ shares: { ...sharedBy('ann'), ...sharedBy('ann', B) } })
  await run.open()
  await run.stop()
  assert.deepEqual(run.frames().slice(2), SENT)
  await run.receive({ type: 'call', callId: 'c1', origin: B, tool: 'getGreeting' })
  assert.deepEqual(run.chrome.calls.findLast(([name]) => name === 'tabs.create')[1], { url: B, active: false })
  await run.answer()
  assert.deepEqual(await listStops(run.chrome), [])
  assert.equal(run.ws().closed, undefined)
  assert.equal(run.sockets.length, 1)
})

test('each stop is answered in its turn, and a refusal is of the oldest', async () => {
  const run = await start({ shares: { ...sharedBy('ann'), ...sharedBy('ann', B), ...sharedBy('ann', 'https://c.com') } })
  await run.open()
  await run.stop()
  await run.stop(B)
  assert.equal(run.frames().filter((f) => f === 'announce').length, 2)
  await run.receive({ type: 'refused', origin: GH, error: 'could not save the share; try again' })
  await run.answer()
  assert.deepEqual(await listStops(run.chrome), [...owed, { origin: B, ...ANN }])
  await run.answer()
  assert.deepEqual(await listStops(run.chrome), owed)
})

test('a refusal of another site is shown while a stop is on its way', async () => {
  const run = await start({ shares: sharedBy('ann') })
  await run.open()
  await run.stop()
  await share(run.chrome, B, 'ws-gone', B)
  await settle()
  await run.receive({ type: 'refused', origin: B, error: 'no such workspace' })
  assert.equal(await lastRefusal(run.chrome, B), 'no such workspace')
})

test('a site stopped while the socket is connecting is delivered on it', async () => {
  const run = await start({ shares: sharedBy('ann') })
  await run.stop()
  await run.open()
  assert.deepEqual(run.frames(), SENT)
  await run.answer()
  assert.deepEqual(await listStops(run.chrome), [])
})

test('a site stopped as it is about to be announced is not announced', async () => {
  const run = await start({ shares: { ...sharedBy('ann'), ...sharedBy('ann', B) } })
  run.ws().open()
  await run.stop()
  assert.deepEqual(run.frames().filter((f) => f === `announce ${GH}`), [])
})

test('a share made before accounts were noted is noted when announced', async () => {
  const { accounts, ...old } = sharedBy('ann')[GH]
  const run = await start({ shares: { [GH]: old } })
  assert.equal((await listShares(run.chrome))[GH].accounts, undefined)
  await run.open()
  assert.deepEqual((await listShares(run.chrome))[GH].accounts, accounts)
})

test('a share announced to two accounts is stopped for each, on its own socket alone', async () => {
  const run = await start({ shares: { [GH]: { ...sharedBy('ann')[GH], pending: true } } })
  await run.open()
  run.world.user = 'bob'
  run.ws().drop()
  await run.advance(1e3)
  // Bob's server takes the announce, and the socket goes before it says so.
  await run.open()
  run.world.online = false
  run.ws().drop()
  await run.stop()
  assert.deepEqual(await listStops(run.chrome), [...owed, { origin: GH, server: SERVER, user: 'bob' }])

  run.world.online = true
  await run.advance(60e3)
  await run.alarm()
  await run.open()
  await run.answer()
  assert.deepEqual(run.frames(), SENT)
  assert.deepEqual(await listStops(run.chrome), owed)
})

test('an account that lists a share is noted on it beside the others', async () => {
  const run = await start({ shares: sharedBy('ann') }, { online: true, user: 'bob' })
  await run.open()
  await run.receive({ type: 'shares', shares: [{ origin: GH, workspaceId: 'ws1' }] })
  assert.deepEqual((await listShares(run.chrome))[GH].accounts.map((a) => a.user), ['ann', 'bob'])
})

test('a site shared while somebody else’s ticket is on its way is not left for the alarm', async () => {
  const run = await stoppedOffline()
  run.world.online = true
  run.world.user = 'bob'
  // Its access token has run out, so only the ticket says whose it is.
  run.world.expired = true
  // Written, but Chrome has yet to tell the worker.
  run.world.onTicket = () => {
    run.chrome.storage.local.data.shares = sharedBy('bob', B)
  }
  await run.alarm()
  assert.equal(run.sockets.length, 2)
  await run.open()
  assert.deepEqual(run.frames(), [`announce ${B}`])
})

test('signed in as somebody else, no ticket is asked for only to be thrown away', async () => {
  const run = await stoppedOffline()
  run.world.online = true
  run.world.user = 'bob'
  const before = run.tickets.length
  await run.alarm()
  await run.alarm()
  assert.equal(run.tickets.length, before)

  // With an access token that has run out, only a ticket can tell.
  run.world.expired = true
  await run.alarm()
  assert.equal(run.tickets.length, before + 1)
  assert.equal(run.sockets.length, 1)
})

test('a site shared again while its stop is refused stays shared, and is announced once the server saves it', async () => {
  const run = await start({ shares: { ...sharedBy('ann'), ...sharedBy('ann', B) } })
  await run.open()
  await run.stop()
  await run.reshare('ws2')
  const refusal = { type: 'refused', origin: GH, error: 'could not save the share; try again', retry: true }
  // One for each withdraw sent.
  for (const f of run.frames().filter((f) => f === `withdraw ${GH}`)) await run.receive({ ...refusal, f })
  await run.answer()
  assert.equal((await listShares(run.chrome))[GH].workspaceId, 'ws2')
  assert.equal(await lastRefusal(run.chrome, GH), null)

  // Tried again without the alarm.
  await run.advance(BACKOFF[0])
  assert.deepEqual(run.frames().slice(-2), SENT)
  await run.answer()
  assert.equal(run.frames().at(-1), `announce ${GH}`)
})

test('a server that keeps failing to save stops is left to the alarm', async () => {
  const run = await start({ shares: { ...sharedBy('ann'), ...sharedBy('ann', B) } })
  await run.open()
  await run.stop()
  const refuse = () => run.receive({ type: 'refused', origin: GH, error: 'could not save the share; try again' })
  const withdraws = () => run.frames().filter((f) => f === `withdraw ${GH}`).length
  for (const delay of BACKOFF) {
    await refuse()
    await run.answer()
    await run.advance(delay)
  }
  assert.equal(withdraws(), 1 + BACKOFF.length)
  await refuse()
  await run.answer()
  await run.advance(3600e3)
  assert.equal(withdraws(), 1 + BACKOFF.length)
  await run.alarm()
  assert.equal(withdraws(), 2 + BACKOFF.length)
})

test('two sites refused at once are tried again together', async () => {
  const run = await start({ stops: [...owed, { origin: B, ...ANN, at: Date.now() }].map((s) => ({ at: Date.now(), ...s })) })
  await run.open()
  for (const origin of [GH, B]) await run.receive({ type: 'refused', origin, error: 'could not save the share; try again' })
  await run.answer()
  await run.advance(BACKOFF[0])
  assert.deepEqual(run.frames().slice(3), [`withdraw ${GH}`, `withdraw ${B}`, 'announce'])
})

test('a socket that opens for an account with nothing shared and no stop is closed', async () => {
  const run = await start({ shares: sharedBy('ann') }, { online: true, user: 'bob' })
  await run.stop()
  const socket = run.ws()
  await run.open()
  assert.equal(socket.closed, true)
  assert.deepEqual(run.frames(socket), [])
  assert.deepEqual(await listStops(run.chrome), owed)
})

test('a stop that could not be forgotten is sent again at the next alarm', async () => {
  const run = await stoppedOffline()
  run.world.online = true
  await run.alarm()
  await run.open()
  const { set } = run.chrome.storage.local
  run.chrome.storage.local.set = async () => {
    throw new Error('storage is full')
  }
  await run.answer()
  run.chrome.storage.local.set = set
  await run.alarm()
  assert.deepEqual(run.frames(), [...SENT, ...SENT])
  await run.answer()
  assert.deepEqual(await listStops(run.chrome), [])
})

test('a call of the stopped share is not run on the site shared again', async () => {
  const run = await start({ shares: { ...sharedBy('ann'), ...sharedBy('ann', B) } })
  await run.open()
  await run.stop()
  await run.reshare('ws2')
  await run.receive({ type: 'call', callId: 'c1', origin: GH, tool: 'getGreeting' })
  assert.equal(run.chrome.calls.some(([name]) => name === 'tabs.create'), false)
  assert.deepEqual(run.ws().sent.at(-1), { type: 'result', callId: 'c1', error: `${GH} is no longer shared` })
  assert.equal(run.frames().filter((f) => f === `withdraw ${GH}`).length, 1)
})

test('a stop delivered while a call of it is looked at does not withdraw the new share', async () => {
  const run = await start({ shares: { ...sharedBy('ann'), ...sharedBy('ann', B) } })
  await run.open()
  await run.stop()
  await run.reshare('ws2')
  // The stop is forgotten right after it was read.
  const { get } = run.chrome.storage.local
  let reads = 0
  run.chrome.storage.local.get = async (key) => {
    const got = await get(key)
    if (key === 'stops' && ++reads === 1) run.chrome.storage.local.data.stops = []
    return got
  }
  const withdraws = () => run.ws().sent.filter((f) => f.type === 'withdraw').length
  const before = withdraws()
  await run.receive({ type: 'call', callId: 'c1', origin: GH, tool: 'getGreeting' })
  assert.equal(withdraws(), before)
})

test('a ticket that names no account records no stop', async () => {
  for (const ticket of ['opaque', jwt({})]) {
    const run = await start({ shares: { [GH]: { workspaceId: 'ws1', lastUrl: GH } } }, { online: true, user: 'ann', ticket })
    await run.open()
    const socket = run.ws()
    await run.stop()
    assert.deepEqual(await listStops(run.chrome), [])
    assert.deepEqual(run.frames(socket), [`announce ${GH}`, `withdraw ${GH}`])
    assert.equal(socket.closed, true)
  }
})

test('a share stored again keeps its account, and one no longer there is not announced', async () => {
  const run = await start({ shares: sharedBy('ann') })
  await run.reshare('ws2')
  assert.deepEqual((await listShares(run.chrome))[GH].accounts, [ANN])
  assert.equal(await announcing(run.chrome, B, ANN), false)
  assert.deepEqual(Object.keys(await listShares(run.chrome)), [GH])
})

test('a site shared while a stop’s connection fails is retried without waiting for the alarm', async () => {
  const run = await stoppedOffline()
  run.world.online = true
  await run.alarm()
  await run.open()
  await share(run.chrome, B, 'ws2', B)
  await settle()
  run.ws().drop()
  await run.advance(30e3)
  await run.open()
  assert.deepEqual(run.frames(), [...SENT, `announce ${B}`])
})

test('a stop whose account never signs in again is kept, but no longer a reason to ask the server', async () => {
  const old = { ...owed[0], at: Date.now() - STOP_LIFE }
  const recent = { ...old, at: old.at + 60e3 }
  assert.equal((await start({ stops: [recent] }, { online: true, user: 'bob' })).chrome.alarms.set.size, 1)
  assert.equal((await start({ stops: [old] }, { online: true, user: 'bob' })).chrome.alarms.set.size, 0)

  // The browser stays open past its time.
  const run = await start({ stops: [recent] }, { online: true, user: 'bob' })
  run.chrome.storage.local.data.stops = [old]
  await run.alarm()
  assert.equal(run.chrome.alarms.set.size, 0)
  assert.equal(run.sockets.length, 0)
  assert.deepEqual(await listStops(run.chrome), owed)
})

test('with only an old stop, a worker that starts asks the server nothing', async () => {
  const stops = [{ ...owed[0], at: Date.now() - STOP_LIFE }]
  for (const world of [{ online: true, user: null }, { online: true, user: 'bob', expired: true }, { online: true, user: 'ann' }]) {
    const run = await start({ stops }, world)
    await run.alarm()
    assert.equal(run.requests(), 0)
  }
})

test('an old stop the server cannot save keeps the alarm while the site shared again waits for it', async () => {
  const run = await start({ shares: { [GH]: { ...sharedBy('ann')[GH], pending: true, accounts: undefined } }, stops: [{ ...owed[0], at: Date.now() - STOP_LIFE }] })
  await run.open()
  for (const delay of BACKOFF) {
    await run.receive({ type: 'refused', origin: GH, error: 'could not save the share; try again' })
    await run.answer()
    await run.advance(delay)
  }
  await run.receive({ type: 'refused', origin: GH, error: 'could not save the share; try again' })
  await run.answer()
  assert.equal(run.chrome.alarms.set.size, 1)
  await run.alarm()
  await run.answer()
  assert.equal(run.frames().at(-1), `announce ${GH}`)
  assert.equal(run.chrome.alarms.set.size, 0)
})

test('a call of the stopped share is not run when the socket is lost as it comes', async () => {
  const run = await start({ shares: { ...sharedBy('ann'), ...sharedBy('ann', B) } })
  await run.open()
  run.chrome.runtime.onMessage.fire({ type: 'site-tools', tools: [hi] }, { tab: { id: 7 }, frameId: 0, url: GH, documentId: 'd7' })
  await run.stop()
  await run.reshare('ws2')
  run.world.online = false
  run.ws().receive({ type: 'call', callId: 'c1', origin: GH, tool: 'getGreeting' })
  run.ws().drop()
  await settle()
  assert.deepEqual(run.chrome.tabs.sent, [])
})

test('a call that ends after the site was stopped sends nothing of it', async () => {
  const run = await start({ shares: { ...sharedBy('ann'), ...sharedBy('ann', B) } })
  await run.open()
  run.chrome.runtime.onMessage.fire({ type: 'site-tools', tools: [hi] }, { tab: { id: 7 }, frameId: 0, url: GH, documentId: 'd7' })
  await settle()
  await run.receive({ type: 'call', callId: 'c1', origin: GH, tool: 'getGreeting' })
  assert.equal(run.chrome.tabs.sent.length, 1)
  await run.stop()
  run.chrome.runtime.onMessage.fire({ type: 'site-result', callId: 'c1', text: 'private' }, { tab: { id: 7 }, frameId: 0 })
  await settle()
  assert.deepEqual(run.ws().sent.findLast((f) => f.type === 'result'), { type: 'result', callId: 'c1', error: `${GH} is no longer shared` })
})

for (const [user, ticket, results] of [['bob', undefined, 0], ['ann', undefined, 1], ['ann', 'opaque', 0]]) {
  test(`what a call returns goes to ${results ? 'the same account' : 'no other account'} connected since (${ticket ?? user})`, async () => {
    const run = await start({ shares: sharedBy('ann') }, { online: true, user: 'ann', ticket })
    await run.open()
    run.chrome.runtime.onMessage.fire({ type: 'site-tools', tools: [hi] }, { tab: { id: 7 }, frameId: 0, url: GH, documentId: 'd7' })
    await settle()
    await run.receive({ type: 'call', callId: 'c1', origin: GH, tool: 'getGreeting' })
    assert.equal(run.chrome.tabs.sent.length, 1)
    run.world.user = user
    run.ws().drop()
    await run.advance(1e3)
    await run.open()
    run.chrome.runtime.onMessage.fire({ type: 'site-result', callId: 'c1', text: 'private' }, { tab: { id: 7 }, frameId: 0 })
    await settle()
    assert.equal(run.sockets.length, 2)
    assert.equal(run.ws().sent.filter((f) => f.type === 'result').length, results)
  })
}

test('an old stop still goes ahead of the site shared again, or its approvals would come back', async () => {
  const run = await start({ shares: { [GH]: { ...sharedBy('ann')[GH], pending: true, accounts: undefined } }, stops: [{ ...owed[0], at: Date.now() - 2 * STOP_LIFE }] })
  await run.open()
  assert.deepEqual(run.frames(), SENT)
  await run.answer()
  assert.deepEqual(run.frames(), [...SENT, `announce ${GH}`])
})

test('a server that closes the socket as it opens is left to the alarm', async () => {
  const run = await stoppedOffline()
  run.world.online = true
  await run.alarm()
  run.ws().open()
  run.ws().drop()
  await settle()
  assert.equal(run.sockets.length, 2)
  assert.deepEqual(run.timers.delays(), [])
})

test('a site stopped, shared and stopped again is withdrawn once', async () => {
  const run = await start({ shares: { ...sharedBy('ann'), ...sharedBy('ann', B) } })
  await run.open()
  await run.stop()
  await run.reshare()
  await run.stop()
  await run.reshare()
  assert.deepEqual(run.frames().slice(2), SENT)
})

// What a call that waits for its tab finds the site shared as by then.
const whileItWaits = {
  'shared again elsewhere once the stop is delivered': async (run) => {
    await run.stop()
    await run.answer()
    await run.reshare('ws2')
  },
  'shared again with the same workspace': async (run) => {
    await run.stop()
    await run.reshare()
  },
  'shared again, and the socket lost': async (run) => {
    await run.stop()
    await run.reshare('ws2')
    run.world.online = false
    run.ws().drop()
  },
}
for (const [what, act] of Object.entries(whileItWaits)) {
  test(`a call waiting for its tab does not run on the site ${what}`, async () => {
    const run = await start({ shares: { ...sharedBy('ann'), ...sharedBy('ann', B) } })
    await run.open()
    await run.receive({ type: 'call', callId: 'c1', origin: GH, tool: 'getGreeting' })
    await act(run)
    run.chrome.runtime.onMessage.fire({ type: 'site-tools', tools: [hi] }, { tab: { id: 7 }, frameId: 0, url: GH, documentId: 'd7' })
    await settle()
    assert.deepEqual(run.chrome.tabs.sent, [])
  })

  test(`nor does a page tool, ${what}`, async () => {
    const run = await start({ shares: { ...sharedBy('ann'), ...sharedBy('ann', B) } })
    await run.open()
    const tab = { id: 7, url: `${GH}/`, status: 'loading', active: true }
    run.chrome.tabs.list.push(tab)
    const socket = run.ws()
    await run.receive({ type: 'call', callId: 'p1', origin: GH, tool: 'page.snapshot' })
    await act(run)
    tab.status = 'complete'
    await run.advance(1e3)
    assert.equal(run.chrome.debugger.attached.size, 0)
    if (run.world.online) assert.deepEqual(socket.sent.findLast((f) => f.type === 'result'), { type: 'result', callId: 'p1', error: `${GH} is no longer shared` })
  })
}

test('storage emptied altogether closes the socket', async () => {
  const run = await start({ shares: sharedBy('ann') })
  await run.open()
  const socket = run.ws()
  await run.chrome.storage.local.remove('shares')
  await settle()
  assert.equal(socket.closed, true)
  assert.deepEqual(run.frames(socket).slice(1), [`withdraw ${GH}`])

  await run.chrome.storage.local.set({ stops: owed })
  await run.chrome.storage.local.remove('stops')
  run.chrome.alarms.onAlarm.fire({ name: 'another' })
  await settle()
  assert.equal(run.chrome.alarms.set.size, 0)
})
