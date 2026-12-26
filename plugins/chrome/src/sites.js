// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.

/**
 * Site tools in the worker: which pages offer tools, telling the server about
 * the shared ones, and running the calls it sends.
 */
import { ALL_SITES, getServerUrl } from './settings.js'
import { announcing, clearRefusal, clearRefusalIfChanged, isOwed, isRecent, lastRefusal, listShares, listStops, mayRetry, reconcile, refused, remember, sameAccount } from './shares.js'
import { createPage, isPageTool, shareable, withPageTools } from './page.js'
import { createSocket } from './socket.js'
import { createTabs } from './tabs.js'

export { ALL_SITES }
export const TOOL_WAIT = 20_000
// Wakes a sleeping worker while a stop has not reached its server.
export const STOPS_ALARM = 'agentrq-stops'
export const STOPS_PERIOD = { delayInMinutes: 1, periodInMinutes: 5 }
const MATCHES = ['https://*/*', 'http://localhost/*']
const SCRIPT_IDS = ['agentrq-bridge', 'agentrq-observer']

export function installSites(chrome, { run, log, fetchImpl, WebSocketImpl, timers }) {
  const tabs = createTabs(chrome, timers)
  const page = createPage(chrome, timers)
  // The tools last announced per site, kept with a refusal of them.
  const announced = new Map()

  const announce = (origin, share) => {
    const live = tabs.entry(tabs.bestTab(origin))
    const { url: lastUrl, tools } = live ?? { url: share.lastUrl, tools: share.tools ?? [] }
    // Cleared before it is sent, so a refusal of this announce cannot be wiped.
    run(async () => {
      await clearRefusal(chrome, origin)
      announced.set(origin, tools)
      // Noted before it is sent: a stop from here on is owed to this account.
      const account = socket.account()
      if (account && !(await announcing(chrome, origin, account))) return
      socket.send({ type: 'announce', origin, workspaceId: share.workspaceId, lastUrl, tools: withPageTools(tools) })
    })
  }

  // Whether share is still what the site is shared as: not stopped since, nor
  // shared again or moved, for a call that has waited for its tab.
  const stillShared = async (origin, share) => {
    const now = (await listShares(chrome))[origin]
    return !!now && now.id === share.id && now.workspaceId === share.workspaceId
  }

  // A page's own WebMCP tool, run by its observer.
  const siteCall = async ({ callId, origin, tool, arguments: args }, share) => {
    try {
      let tabId = tabs.bestTab(origin, tool)
      if (tabId === null) {
        await chrome.tabs.create({ url: share.lastUrl || origin, active: false })
        tabId = await tabs.waitForTool(origin, tool, TOOL_WAIT)
        // Stop sharing may have been pressed while it loaded.
        if (!(await stillShared(origin, share))) throw new Error(`${origin} is no longer shared`)
      }
      const answer = tabs.expect(callId, tabId)
      chrome.tabs
        .sendMessage(tabId, { type: 'site-call', callId, tool, arguments: args })
        .catch((err) => tabs.deliver(callId, tabId, { error: err.message }))
      return await answer
    } catch (err) {
      return { error: err.message }
    }
  }

  // A call runs only on a site this browser still shares, whatever the server
  // asks: a Stop sharing pressed while offline has yet to reach it.
  const runCall = async (frame, account, reply) => {
    const { callId, origin, tool } = frame
    // While a stop is owed there is no share to call: the server's calls are the
    // stopped one's, even when the site is shared again.
    const owed = isOwed(await listStops(chrome), origin, account)
    const share = owed ? undefined : (await listShares(chrome))[origin]
    // The server still lists it, so withdraw again now that it can hear; a stop
    // it is owed is the socket's to send.
    if (!share && !owed) reply({ type: 'withdraw', origin })
    let result = !share
      ? { error: `${origin} is no longer shared` }
      : isPageTool(tool)
        ? await page.run(origin, tool, frame.arguments, share.lastUrl, () => stillShared(origin, share))
        : await siteCall(frame, share)
    // Stopped while it ran: nothing of the site is sent any more.
    if (share && !(await stillShared(origin, share))) result = { error: `${origin} is no longer shared` }
    reply(result.error ? { type: 'result', callId, error: result.error } : { type: 'result', callId, text: result.text ?? '', image: result.image })
  }

  const onFrame = (frame, reply) => {
    const account = socket.account()
    if (frame.type === 'shares') run(() => reconcile(chrome, frame.shares, account))
    else if (frame.type === 'call') run(() => runCall(frame, account, reply))
    else if (frame.type === 'refused') {
      log.error(`AgentRQ: the server refused ${frame.origin}: ${frame.error}`)
      run(() => refused(chrome, frame.origin, frame.error, announced.get(frame.origin), frame.retry))
    }
  }

  // Every open re-announces every share: after a worker restart or a reconnect
  // the server's record names another socket, or none.
  const onOpen = () =>
    run(async () => {
      for (const [origin, share] of Object.entries(await listShares(chrome))) announce(origin, share)
      // Only now is it known whose stops this socket can deliver. Never opened
      // from here: a server that closes at once would be asked again at once.
      if (!(await inUse())) socket.close()
      await arm()
    })

  const socket = createSocket({ chrome, fetchImpl, WebSocketImpl, timers, log, onFrame, onOpen, getServer: () => getServerUrl(chrome) })

  const arm = async () => {
    // An old one too while its account is here: the site may be shared again,
    // and waits for it.
    const waiting = (await listStops(chrome)).some((s) => isRecent(s) || sameAccount(s, socket.account()))
    if (!waiting) await chrome.alarms.clear(STOPS_ALARM)
    else if (!(await chrome.alarms.get(STOPS_ALARM))) await chrome.alarms.create(STOPS_ALARM, STOPS_PERIOD)
  }

  const onSiteTools = async (tabId, url, tools, documentId) => {
    const origin = new URL(url).origin
    tabs.set(tabId, origin, url, tools, documentId)
    await clearRefusalIfChanged(chrome, origin, tools)
    if (!(await remember(chrome, origin, url, tools))) return
    announce(origin, (await listShares(chrome))[origin])
  }

  // What the popup's strip shows: the front tab's site, its own tools, and the
  // workspace it is shared with. A site that can be shared is reported even
  // while its page offers no tools, so the strip never hides a share.
  const popupState = async () => {
    const [front] = await chrome.tabs.query({ active: true, lastFocusedWindow: true })
    const origin = front?.url ? new URL(front.url).origin : null
    const share = origin && (await listShares(chrome))[origin]
    const sharedWith = share?.workspaceId ?? null
    let entry = front && tabs.entry(front.id)
    // After a worker restart the badge still stands, while the tab's tools live
    // only in its bridge until the popup asks for them.
    if (origin && (!entry?.tools.length || origin !== entry.origin)) {
      const offered = await chrome.tabs.sendMessage(front.id, { type: 'site-tools' }).catch(() => null)
      if (offered?.tools?.length) {
        await onSiteTools(front.id, front.url, offered.tools)
        entry = tabs.entry(front.id)
      }
    }
    const refusal = origin && (await lastRefusal(chrome, origin))
    const retry = refusal && (await mayRetry(chrome, origin)) ? { retry: true } : {}
    // A tab that has moved to another site keeps the old one's entry until
    // that page says something; it offers no tools of its own yet. Any page
    // the server accepts can still be shared, for its page tools.
    if (!entry?.tools.length || origin !== entry.origin) {
      if (sharedWith || shareable(front?.url)) return { origin, url: front.url, tools: [], toolCount: 0, sharedWith, refusal, ...retry }
      return { origin: null, url: null, tools: [], toolCount: 0, sharedWith: null, refusal: null }
    }
    return { origin, url: entry.url, tools: entry.tools, toolCount: entry.tools.length, sharedWith, refusal, ...retry }
  }

  chrome.runtime.onMessage.addListener((message, sender, sendResponse) => {
    // Only the extension's own pages ask; a page's scripts send from its URL.
    if (message?.type === 'popup-state' && sender.url?.startsWith(chrome.runtime.getURL(''))) {
      popupState().then(sendResponse, (err) => {
        log.error('AgentRQ: popup state:', err)
        sendResponse(null)
      })
      return true
    }
    const tabId = sender.tab?.id
    if (tabId === undefined) return
    // A page left behind by a cross-site navigation is no longer frame 0.
    if (message?.type === 'site-gone') return void tabs.gone(tabId, sender.documentId)
    if (sender.frameId !== 0) return
    if (message?.type === 'site-tools') run(() => onSiteTools(tabId, sender.url, message.tools ?? [], sender.documentId))
    else if (message?.type === 'site-result') tabs.deliver(message.callId, tabId, { text: message.text, error: message.error })
  })
  chrome.tabs.onActivated.addListener(({ tabId }) => tabs.touch(tabId))
  chrome.tabs.onRemoved.addListener((tabId) => tabs.remove(tabId))

  // A site shared again while its stop was on the way is announced once the
  // server has the stop.
  const release = async (before, after) => {
    const account = socket.account()
    const had = before.filter((s) => sameAccount(s, account) && !after.some((a) => a.origin === s.origin && sameAccount(a, s)))
    const shares = await listShares(chrome)
    for (const { origin } of had) if (shares[origin]) announce(origin, shares[origin])
  }

  const sharesChanged = ({ oldValue: before = {}, newValue: after = {} }, stops) => {
    const account = socket.account()
    for (const [origin, share] of Object.entries(before)) {
      // Never told to another account than those the share was announced to. A
      // stop the account is owed is the socket's to send: said twice, a second
      // refusal would be taken for one of the site shared again.
      if (!after[origin] && !isOwed(stops, origin, account) && (!share.accounts || share.accounts.some((a) => sameAccount(a, account)))) socket.send({ type: 'withdraw', origin })
    }
    for (const [origin, share] of Object.entries(after)) {
      if (before[origin]?.workspaceId !== share.workspaceId) announce(origin, share)
      // Shared again after its debugger was cancelled: page tools may run there again.
      if (!before[origin]) page.resume(origin)
    }
  }

  // Read now, not from the change: there may have been another since.
  const inUse = async () => {
    const account = socket.account()
    const owed = (await listStops(chrome)).some((s) => (account ? sameAccount(s, account) : isRecent(s)))
    return owed || Object.keys(await listShares(chrome)).length > 0
  }
  const openOrClose = async () => {
    if (await inUse()) await socket.ensure()
    else socket.close()
  }

  // A share added, moved or removed, from the popup or by reconcile, and a
  // stop recorded or delivered.
  chrome.storage.onChanged.addListener(({ shares, stops }, area) => {
    if (area !== 'local' || !(shares || stops)) return
    if (stops) {
      run(arm)
      run(socket.deliver)
      run(() => release(stops.oldValue ?? [], stops.newValue ?? []))
    }
    run(async () => {
      // A site stopped twice may have its stop from the first time.
      if (shares) sharesChanged(shares, stops?.newValue ?? (await listStops(chrome)))
      await openOrClose()
    })
  })

  // The observer and its bridge run on every site, and so only while the
  // all-sites access is granted. Bridge first: Chrome orders them by id.
  let scripts = Promise.resolve()
  const syncScripts = () =>
    // One at a time, and one failure does not stop the next.
    (scripts = scripts.catch(() => {}).then(async () => {
      const registered = await chrome.scripting.getRegisteredContentScripts({ ids: SCRIPT_IDS })
      if (registered.length) await chrome.scripting.unregisterContentScripts({ ids: SCRIPT_IDS })
      if (!(await chrome.permissions.contains({ origins: ALL_SITES }))) return
      // The server's own app included: its WebMCP is shared like any site's.
      // The popup's frame of it stays unobserved, being no top frame.
      const script = (id, file, world) => ({ id, js: [file], matches: MATCHES, runAt: 'document_start', allFrames: false, world })
      await chrome.scripting.registerContentScripts([
        script(SCRIPT_IDS[0], 'src/bridge.js', 'ISOLATED'),
        script(SCRIPT_IDS[1], 'src/observer.js', 'MAIN'),
      ])
    }))
  chrome.permissions.onAdded.addListener(() => run(syncScripts))
  chrome.permissions.onRemoved.addListener(() => run(syncScripts))

  chrome.alarms.onAlarm.addListener(({ name }) => {
    if (name !== STOPS_ALARM) return
    run(arm)
    run(async () => {
      await openOrClose()
      await socket.deliver()
    })
  })
  // Only so that the browser's start wakes the worker, and with it what is below.
  chrome.runtime.onStartup.addListener(() => {})

  run(syncScripts)
  run(arm)
  run(openOrClose)
  return { tabs, socket }
}
