// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.

// A Stop sharing is remembered until the server of the account that shared the
// site has it.

import assert from 'node:assert/strict'
import { test } from 'node:test'

import { install } from '../src/extension.js'
import { announcing, listShares, listStops, share, unshare } from '../src/shares.js'
import { STOPS_ALARM, STOPS_PERIOD } from '../src/sites.js'
import { KEEPALIVE, LINGER, TRIES } from '../src/socket.js'
import { setServerUrl } from '../src/settings.js'
import { fakeChrome, fakeTimers, fakeWebSocketClass, settle } from './fake-chrome.js'

const SERVER = 'https://app.agentrq.com'
const GH = 'https://github.com'
const B = 'https://b.com'
const hi = { name: 'getGreeting', description: 'Say hi' }
const owed = [{ origin: GH, server: SERVER, user: 'ann' }]

const ticketFor = (user) => `x.${Buffer.from(JSON.stringify({ sub: user })).toString('base64url')}.y`

const sharedBy = (user, origin = GH) => ({ [origin]: { workspaceId: 'ws1', lastUrl: origin, tools: [hi], alwaysAllow: [], pending: false, account: { server: SERVER, user } } })

/**
 * A worker over `local`, the storage an earlier one left. `world` is what it
 * cannot control: whether the network is up and who the cookie signs in as.
 */
const start = async (local = {}, world = { online: true, user: 'ann' }) => {
  const chrome = fakeChrome()
  await chrome.storage.local.set({ browserId: 'b-1', ...local })
  const timers = fakeTimers()
  const WebSocketImpl = fakeWebSocketClass()
  const tickets = []
  const fetchImpl = async (url) => {
    if (!world.online) throw new Error('Failed to fetch')
    if (url.endsWith('/browser/ticket')) tickets.push(url)
    const status = world.user ? 200 : 401
    return { status, ok: status === 200, json: async () => ({ ticket: world.ticket ?? ticketFor(world.user) }) }
  }
  install(chrome, { error: () => {} }, { fetchImpl, WebSocketImpl, timers })
  await settle()
  const sockets = WebSocketImpl.sockets
  const ws = () => sockets.at(-1)
  const open = async () => {
    ws().open()
    await settle()
  }
  const advance = async (ms) => {
    timers.advance(ms)
    await settle()
  }
  const alarm = async () => {
    chrome.alarms.onAlarm.fire({ name: STOPS_ALARM })
    await settle()
  }
  const stop = async (origin = GH) => {
    await unshare(chrome, origin)
    await settle()
  }
  const reshare = async (workspaceId = 'ws1') => {
    await share(chrome, GH, workspaceId, GH, [hi])
    await settle()
  }
  const frames = (socket = ws()) => socket.sent.map((f) => (f.origin ? `${f.type} ${f.origin}` : f.type))
  return { chrome, timers, sockets, ws, open, advance, alarm, stop, reshare, frames, tickets, world, stored: () => structuredClone(chrome.storage.local.data) }
}

/** A worker with GitHub shared, and its one socket lost to the network. */
const offline = async (local) => {
  const run = await start(local ?? { shares: sharedBy('ann') })
  await run.open()
  run.world.online = false
  run.ws().drop()
  return run
}

/** The same, then `origin` stopped and the retry that was under way run out. */
const stoppedOffline = async (local) => {
  const run = await offline(local)
  await run.stop()
  await run.advance(60e3)
  return run
}

test('the only share stopped while offline reaches the server once the network is back, and is then forgotten', async () => {
  const run = await stoppedOffline()
  assert.deepEqual(await listStops(run.chrome), owed)
  assert.deepEqual(await listShares(run.chrome), {})

  run.world.online = true
  await run.alarm()
  assert.equal(run.sockets.length, 2)
  await run.open()
  assert.deepEqual(run.ws().sent, [{ type: 'withdraw', origin: GH }])
  // Not before the server has answered the close.
  assert.deepEqual(await listStops(run.chrome), owed)
  await run.advance(LINGER)
  assert.equal(run.ws().code, 1000)
  assert.deepEqual(await listStops(run.chrome), [])
  assert.equal(run.chrome.alarms.set.size, 0)
  await run.advance(KEEPALIVE * 3)
  assert.equal(run.sockets.length, 2)
  assert.deepEqual(run.frames(), [`withdraw ${GH}`])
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
  await after.advance(LINGER)
  assert.deepEqual(after.frames(), [`withdraw ${GH}`])
  assert.deepEqual(await listStops(after.chrome), [])
})

test('a stop is kept while the server does not confirm it', async () => {
  const run = await stoppedOffline()
  run.world.online = true
  const attempt = async (end) => {
    await run.alarm()
    await run.open()
    await end(run.ws())
    await settle()
    assert.deepEqual(await listStops(run.chrome), owed)
  }
  // The network goes before the close.
  await attempt((ws) => ws.drop())
  // Our close is never answered.
  await attempt(async (ws) => {
    ws.lost = true
    await run.advance(LINGER)
  })
  // The server could not save it.
  await attempt(async (ws) => {
    ws.receive({ type: 'refused', origin: GH, error: 'could not save the share; try again', retry: true })
    await run.advance(LINGER)
  })
  // Something else closes it, however cleanly, before it was read.
  await attempt((ws) => ws.drop({ wasClean: true }))
  assert.deepEqual(run.timers.delays(), [])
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
  await run.advance(LINGER)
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
  assert.deepEqual(run.frames(), [`withdraw ${GH}`])
})

test('a stop pressed while the socket is another account’s is not said there', async () => {
  const run = await start({ shares: { ...sharedBy('ann'), ...sharedBy('bob', B) } }, { online: true, user: 'bob' })
  await run.open()
  // Listed or not, ann's share keeps ann's name until bob's server lists it.
  await run.stop()
  assert.equal(run.frames().includes(`withdraw ${GH}`), false)
  assert.deepEqual(await listStops(run.chrome), owed)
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
  await run.advance(LINGER)
  assert.deepEqual(await listStops(run.chrome), [])
})

test('the site shared again before its stop went out stays shared', async () => {
  const run = await offline({ shares: { [GH]: { ...sharedBy('ann')[GH], alwaysAllow: ['deleteThing'] } } })
  await run.stop()
  await run.advance(60e3)
  run.world.online = true
  await run.reshare()
  await run.alarm()
  await run.open()
  assert.deepEqual(run.frames(), [`withdraw ${GH}`])
  // The list this connection is greeted with still has the old share.
  run.ws().receive({ type: 'shares', shares: [{ origin: GH, workspaceId: 'ws1', alwaysAllow: ['deleteThing'] }] })
  await settle()
  await run.advance(LINGER)
  assert.deepEqual(await listStops(run.chrome), [])

  // The stop first, then the newer share, with none of the old approvals.
  assert.equal(run.sockets.length, 3)
  await run.open()
  run.ws().receive({ type: 'shares', shares: [] })
  await settle()
  assert.deepEqual(run.frames(), [`announce ${GH}`])
  const { alwaysAllow, pending } = (await listShares(run.chrome))[GH]
  assert.deepEqual([alwaysAllow, pending], [[], true])
})

test('a server that never confirms does not keep the other sites from being shared', async () => {
  const run = await offline({ shares: { ...sharedBy('ann'), ...sharedBy('ann', B) } })
  await run.stop()
  await run.reshare()
  await run.stop()
  run.world.online = true
  for (let i = 0; i < TRIES; i++) {
    await run.advance(30e3)
    await run.open()
    assert.deepEqual(run.frames(), [`withdraw ${GH}`])
    run.ws().lost = true
    await run.advance(LINGER)
  }
  await run.advance(30e3)
  await run.open()
  assert.deepEqual(run.frames(), [`announce ${B}`])
  assert.deepEqual(await listStops(run.chrome), owed)

  // Shared again there, the newer wish wins and the stop is dropped.
  await run.reshare()
  assert.deepEqual(await listStops(run.chrome), [])
})

test('with only stops waiting, a server away for days is asked once per alarm', async () => {
  const run = await stoppedOffline()
  // The retry under way when it was stopped was the last timer.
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

test('a stop with other sites shared ends its connection, and they are announced on the next', async () => {
  const run = await start({ shares: { ...sharedBy('ann'), ...sharedBy('ann', B) } })
  await run.open()
  await run.stop()
  // Said at once, and again where the server's answer to the close covers it.
  assert.deepEqual(run.frames(), [`announce ${GH}`, `announce ${B}`, `withdraw ${GH}`, `withdraw ${GH}`])
  await run.advance(LINGER)
  assert.deepEqual(await listStops(run.chrome), [])
  await run.open()
  assert.deepEqual(run.frames(), [`announce ${B}`])
})

test('a call under way ends before the stop ends its connection', async () => {
  const run = await start({ shares: { ...sharedBy('ann'), ...sharedBy('ann', B) } })
  await run.open()
  run.ws().receive({ type: 'call', callId: 'c1', origin: B, tool: 'getGreeting' })
  await settle()
  await run.stop()
  const busy = run.ws()
  await run.advance(LINGER)
  assert.equal(busy.closed, undefined)

  const tab = run.chrome.calls.findLast(([name]) => name === 'tabs.create')
  assert.equal(tab[1].url, B)
  run.chrome.runtime.onMessage.fire({ type: 'site-tools', tools: [hi] }, { tab: { id: run.chrome.tabs.list[0].id }, frameId: 0, url: B })
  await settle()
  run.chrome.runtime.onMessage.fire({ type: 'site-result', callId: 'c1', text: 'hello' }, { tab: { id: run.chrome.tabs.list[0].id }, frameId: 0 })
  await settle()
  assert.equal(busy.sent.find((f) => f.type === 'result').text, 'hello')
  await run.advance(LINGER)
  assert.equal(busy.closed, true)
  assert.deepEqual(await listStops(run.chrome), [])
})

test('a site stopped while the socket is connecting is delivered on it', async () => {
  const run = await start({ shares: sharedBy('ann') })
  await run.stop()
  await run.open()
  await run.advance(LINGER)
  assert.deepEqual(run.frames(), [`withdraw ${GH}`])
  assert.deepEqual(await listStops(run.chrome), [])
})

test('a share made before accounts were noted is noted when announced or listed', async () => {
  const { account, ...old } = sharedBy('ann')[GH]
  const run = await start({ shares: { [GH]: old } })
  assert.equal((await listShares(run.chrome))[GH].account, undefined)
  await run.open()
  assert.deepEqual((await listShares(run.chrome))[GH].account, account)

  run.world.user = 'bob'
  run.ws().drop()
  await run.advance(1e3)
  await run.open()
  assert.deepEqual((await listShares(run.chrome))[GH].account, account)
  run.ws().receive({ type: 'shares', shares: [{ origin: GH, workspaceId: 'ws1' }] })
  await settle()
  assert.equal((await listShares(run.chrome))[GH].account.user, 'bob')
})

test('a ticket that names no account records no stop', async () => {
  const run = await start({ shares: { [GH]: { workspaceId: 'ws1', lastUrl: GH } } }, { online: true, user: 'ann', ticket: 'opaque' })
  await run.open()
  const socket = run.ws()
  await run.stop()
  assert.deepEqual(await listStops(run.chrome), [])
  assert.deepEqual(run.frames(socket), [`announce ${GH}`, `withdraw ${GH}`])
  assert.equal(socket.closed, true)
})

test('after connections that failed, the alarm tries the stop once more', async () => {
  const run = await start({ shares: { ...sharedBy('ann'), ...sharedBy('ann', B) } })
  await run.open()
  await run.stop()
  for (let i = 0; i < TRIES; i++) {
    run.ws().lost = true
    await run.advance(LINGER)
    await run.advance(30e3)
    await run.open()
  }
  assert.deepEqual(run.frames(), [`announce ${B}`])
  await run.alarm()
  assert.deepEqual(run.frames(), [`announce ${B}`, `withdraw ${GH}`])
  await run.advance(LINGER)
  assert.deepEqual(await listStops(run.chrome), [])
})

test('a site shared while a failing stop was being sent is announced without waiting for the alarm', async () => {
  const run = await stoppedOffline()
  run.world.online = true
  await run.alarm()
  await run.open()
  await share(run.chrome, B, 'ws2', B)
  await settle()
  run.ws().drop()
  await run.advance(30e3)
  await run.open()
  await run.advance(LINGER)
  await run.open()
  assert.deepEqual(run.frames(), [`announce ${B}`])
})

test('a refusal of another site does not hold the stop back', async () => {
  const run = await stoppedOffline()
  run.world.online = true
  await run.alarm()
  await run.open()
  run.ws().receive({ type: 'refused', origin: B, error: 'no such workspace' })
  await run.advance(LINGER)
  assert.deepEqual(await listStops(run.chrome), [])
})

test('a ticket with no subject names no account, and is told of no other’s stop', async () => {
  const ticket = `x.${Buffer.from('{}').toString('base64url')}.y`
  const run = await start({ shares: sharedBy('ann') }, { online: true, user: 'ann', ticket })
  await run.open()
  run.ws().sent.length = 0
  await run.stop()
  assert.deepEqual(run.frames(), [])
  assert.deepEqual(await listStops(run.chrome), owed)
})

test('a share stored again keeps its account, and one stopped before its announce notes none', async () => {
  const run = await start({ shares: sharedBy('ann') })
  await run.reshare('ws2')
  assert.deepEqual((await listShares(run.chrome))[GH].account, { server: SERVER, user: 'ann' })

  await announcing(run.chrome, B, { server: SERVER, user: 'ann' })
  assert.deepEqual(Object.keys(await listShares(run.chrome)), [GH])
})

test('storage emptied altogether closes the socket', async () => {
  const run = await start({ shares: sharedBy('ann') })
  await run.open()
  const socket = run.ws()
  await run.chrome.storage.local.remove('shares')
  await settle()
  assert.equal(socket.closed, true)
  assert.deepEqual(run.frames(socket).slice(1), [`withdraw ${GH}`])
})
