// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.

/**
 * Page tools: what every shared site offers besides its own WebMCP tools, run
 * by the worker through chrome.debugger, so they work on any page. They read
 * and act on the page's top frame only, and only while it is on the shared
 * site: every step checks, and another site's address is never reported.
 */
import { focused, hasText, outline, point, selectAll, viewport } from './page-dom.js'

// How long one debugger command, a page load, and the debugger staying
// attached with nothing to do may take.
export const COMMAND_WAIT = 15_000
export const LOAD_WAIT = 15_000
export const IDLE = 60_000
export const POLL = 250
// After a click or a key, how long a navigation it starts has to show.
export const SETTLE = 500
export const LIMITS = { maxElements: 500, maxText: 20_000, maxLabel: 80 }
// A screenshot's base64, under the server's result limit with room to spare,
// and the widest it is taken, in pixels, whatever the screen's density.
export const MAX_IMAGE = 200 << 10
export const MAX_WIDTH = 1280
export const MAX_WAIT = 15_000

const KEYS = {
  Enter: [13, '\r'],
  Tab: [9],
  Escape: [27],
  Backspace: [8],
  Delete: [46],
  Space: [32, ' '],
  ArrowUp: [38],
  ArrowDown: [40],
  ArrowLeft: [37],
  ArrowRight: [39],
  PageUp: [33],
  PageDown: [34],
  Home: [36],
  End: [35],
}

// Keys that change a field, refused while a password or card field has the focus.
const EDITING = ['Space', 'Backspace', 'Delete']

const ref = { type: 'integer', minimum: 1, description: 'The element\'s number in the latest page.snapshot.' }
const readOnly = { readOnlyHint: true }

export const PAGE_TOOLS = [
  {
    name: 'page.snapshot',
    description:
      'The open page of this site: its title and URL, every element you can act on, each numbered for page.click and page.type, and its visible text. Take one before acting, and again once the page has changed.',
    inputSchema: { type: 'object', properties: {} },
    annotations: readOnly,
  },
  {
    name: 'page.screenshot',
    description: 'A picture of what the page shows now, for when the snapshot\'s text is not enough.',
    inputSchema: { type: 'object', properties: {} },
    annotations: readOnly,
  },
  {
    name: 'page.click',
    description: 'Click an element of the latest page.snapshot, as a person would.',
    inputSchema: { type: 'object', properties: { ref }, required: ['ref'] },
  },
  {
    name: 'page.type',
    description:
      'Type text into a field of the latest page.snapshot, replacing what it holds. Password and card fields are refused: ask the human to fill those in themselves.',
    inputSchema: {
      type: 'object',
      properties: {
        ref,
        text: { type: 'string', maxLength: 10_000 },
        submit: { type: 'boolean', description: 'Press Enter afterwards.' },
      },
      required: ['ref', 'text'],
    },
  },
  {
    name: 'page.press',
    description: 'Press a key in the page, on whatever has the focus.',
    inputSchema: { type: 'object', properties: { key: { type: 'string', enum: Object.keys(KEYS) } }, required: ['key'] },
  },
  {
    name: 'page.scroll',
    description: 'Scroll the page by most of a screen, or bring an element of the latest page.snapshot into view.',
    inputSchema: { type: 'object', properties: { direction: { type: 'string', enum: ['down', 'up'] }, ref } },
    annotations: readOnly,
  },
  {
    name: 'page.navigate',
    description: 'Open another page of this site, by its URL or path, or go back, forward, or reload. Other sites must be shared first.',
    inputSchema: {
      type: 'object',
      properties: { url: { type: 'string', maxLength: 2048 }, direction: { type: 'string', enum: ['back', 'forward', 'reload'] } },
    },
  },
  {
    name: 'page.waitFor',
    description: `Wait until the page shows some text, or for a number of milliseconds; at most ${MAX_WAIT / 1000} seconds.`,
    inputSchema: {
      type: 'object',
      properties: { text: { type: 'string', maxLength: 200 }, ms: { type: 'integer', minimum: 0, maximum: MAX_WAIT } },
    },
    annotations: readOnly,
  },
]

const NAMES = new Set(PAGE_TOOLS.map((t) => t.name))
export const isPageTool = (name) => NAMES.has(name)

/** A site's own tools with the page tools first; the page tools win a name. */
export const withPageTools = (tools) => [...PAGE_TOOLS, ...tools.filter((t) => !NAMES.has(t.name))]

// new URL, or null where it throws. URL.canParse needs Chrome 120.
const parse = (url, base) => {
  try {
    return new URL(url, base)
  } catch {
    return null
  }
}

/** Pages whose site can be shared: the origins the server accepts. */
export const shareable = (url) => {
  const parsed = parse(url)
  return parsed?.protocol === 'https:' || (parsed?.protocol === 'http:' && parsed.hostname === 'localhost')
}

const failed = (message) => Object.assign(new Error(message), { page: true })

export function createPage(chrome, timers = globalThis) {
  // tabId → { ready, origin, refs: Map(n → { objectId }), idle }: the session,
  // the latest snapshot's elements, and the timer that detaches once idle.
  const attached = new Map()
  // origin → { tabId, url, lines: Map(n → line) }: the latest snapshot, kept
  // past a detach. A numbered element is looked for only on its tab.
  const snapshots = new Map()
  // Sites whose debugger the human cancelled from Chrome's bar.
  const stopped = new Set()

  chrome.debugger.onDetach.addListener(({ tabId }, reason) => {
    const state = attached.get(tabId)
    if (!state) return
    timers.clearTimeout(state.idle)
    attached.delete(tabId)
    if (reason === 'canceled_by_user') stopped.add(state.origin)
  })

  const sleep = (ms) => new Promise((resolve) => timers.setTimeout(resolve, ms))

  const deadline = (promise, ms, what) =>
    new Promise((resolve, reject) => {
      const timer = timers.setTimeout(() => reject(failed(`${what} took over ${ms / 1000} seconds`)), ms)
      promise.then(resolve, reject).finally(() => timers.clearTimeout(timer))
    })

  const send = (tabId, method, params = {}) => deadline(chrome.debugger.sendCommand({ tabId }, method, params), COMMAND_WAIT, method)

  const detach = (tabId) => {
    attached.delete(tabId)
    return chrome.debugger.detach({ tabId }).catch(() => {})
  }

  // One attach per tab, however many calls arrive while it is under way.
  const attach = async (tabId, origin) => {
    let state = attached.get(tabId)
    if (!state) {
      state = { origin, refs: new Map() }
      state.ready = chrome.debugger.attach({ tabId }, '1.3').catch((err) => {
        attached.delete(tabId)
        throw failed(`could not attach to the tab (${err.message}); if its DevTools are open, close them and try again`)
      })
      attached.set(tabId, state)
    }
    await state.ready
    timers.clearTimeout(state.idle)
    state.idle = timers.setTimeout(() => detach(tabId), IDLE)
    return state
  }

  // A world of our own in the top frame: the page's scripts share no globals
  // with it. Made only while that frame is still on the shared site.
  const world = async (tabId, origin) => {
    const { frameTree } = await send(tabId, 'Page.getFrameTree')
    if (parse(frameTree.frame.url)?.origin !== origin) throw failed(`the page has left ${origin}`)
    const { executionContextId } = await send(tabId, 'Page.createIsolatedWorld', { frameId: frameTree.frame.id, worldName: 'agentrq' })
    return executionContextId
  }

  // Runtime.evaluate in our world; its result, or the page's exception as an error.
  const evaluate = async (tabId, origin, params) => {
    const contextId = await world(tabId, origin)
    const { result, exceptionDetails } = await send(tabId, 'Runtime.evaluate', { contextId, ...params })
    if (exceptionDetails) throw failed(`the page threw: ${exceptionDetails.exception?.description ?? exceptionDetails.text}`)
    return result
  }
  const valueOf = async (tabId, origin, fn, ...args) =>
    (await evaluate(tabId, origin, { expression: `(${fn})(${args.map((a) => JSON.stringify(a)).join(',')})`, returnByValue: true })).value

  // The outline, with a handle on each element as its ref, and each element's line.
  const read = async (tabId, origin, state) => {
    await send(tabId, 'Runtime.releaseObjectGroup', { objectGroup: 'agentrq' })
    state.refs.clear()
    const result = await evaluate(tabId, origin, { expression: `(${outline})(${JSON.stringify(LIMITS)})`, objectGroup: 'agentrq' })
    const { result: items } = await send(tabId, 'Runtime.getProperties', { objectId: result.objectId, ownProperties: true })
    let text = ''
    for (const { name, value } of items) {
      const n = Number(name)
      if (n === 0) text = value.value
      else if (n > 0) state.refs.set(n, { objectId: value.objectId })
    }
    const lines = new Map([...text.matchAll(/^\[(\d+)\] (.*)$/gm)].map(([, n, line]) => [Number(n), line]))
    return { text, lines }
  }

  /**
   * Element n of the latest snapshot. Its handle goes with the debugger, which
   * lets go while the human takes their time to approve: then the page is read
   * again, and the element is used only if the page and its line are unchanged.
   */
  const element = async (tabId, origin, state, n) => {
    if (state.refs.has(n)) return state.refs.get(n)
    const kept = snapshots.get(origin)?.lines.get(n)
    if (!kept) throw failed(`there is no element ${n}; take a page.snapshot and use its numbers`)
    const { lines } = await read(tabId, origin, state)
    const { url } = await chrome.tabs.get(tabId)
    if (lines.get(n) !== kept || url !== snapshots.get(origin).url) throw failed('the page has changed since the snapshot; take a new page.snapshot')
    return state.refs.get(n)
  }

  const callOn = async (tabId, found, fn) => {
    const answer = await send(tabId, 'Runtime.callFunctionOn', { objectId: found.objectId, functionDeclaration: String(fn), returnByValue: true }).catch(() => {
      throw failed('the page has changed since the snapshot; take a new page.snapshot')
    })
    return answer.result.value
  }

  // Where element n is, or why it cannot be used.
  const pointOf = async (tabId, found, n) => {
    const at = await callOn(tabId, found, point)
    if (at.problem) throw failed(`element ${n} ${at.problem}; take a new page.snapshot`)
    return at
  }

  // Where the tab is now; another site's address is not the agent's to know.
  const tabNow = async (tabId, origin) => {
    const tab = await chrome.tabs.get(tabId)
    return parse(tab.url)?.origin === origin ? `Now at ${tab.url} (${tab.title}).` : `The page has left ${origin}.`
  }

  const loaded = async (tabId) => {
    for (let waited = 0; (await chrome.tabs.get(tabId)).status !== 'complete'; waited += POLL) {
      if (waited >= LOAD_WAIT) throw failed(`the page did not finish loading within ${LOAD_WAIT / 1000} seconds`)
      await sleep(POLL)
    }
  }

  // A click or a key may start a navigation: give it a moment to show, then let it load.
  const settled = async (tabId, origin) => {
    await sleep(SETTLE)
    await loaded(tabId)
    return tabNow(tabId, origin)
  }

  const mouse = async (tabId, { x, y }) => {
    await send(tabId, 'Input.dispatchMouseEvent', { type: 'mouseMoved', x, y })
    await send(tabId, 'Input.dispatchMouseEvent', { type: 'mousePressed', x, y, button: 'left', buttons: 1, clickCount: 1 })
    await send(tabId, 'Input.dispatchMouseEvent', { type: 'mouseReleased', x, y, button: 'left', buttons: 0, clickCount: 1 })
  }

  const key = async (tabId, name) => {
    const [code, text] = KEYS[name]
    const event = { key: name === 'Space' ? ' ' : name, code: name, windowsVirtualKeyCode: code }
    // A key that types something is a keyDown with its text; any other a rawKeyDown.
    await send(tabId, 'Input.dispatchKeyEvent', text ? { type: 'keyDown', ...event, text } : { type: 'rawKeyDown', ...event })
    await send(tabId, 'Input.dispatchKeyEvent', { type: 'keyUp', ...event })
  }

  const tools = {
    async 'page.snapshot'(tabId, origin, state) {
      const { text, lines } = await read(tabId, origin, state)
      snapshots.set(origin, { tabId, url: (await chrome.tabs.get(tabId)).url, lines })
      return { text }
    },

    async 'page.screenshot'(tabId, origin) {
      const tab = await chrome.tabs.get(tabId)
      // A tab in the background has nothing painted to capture: it comes to
      // the front for the capture, and the tab the human was on goes back.
      const [front] = tab.active ? [] : await chrome.tabs.query({ active: true, windowId: tab.windowId })
      if (!tab.active) await chrome.tabs.update(tabId, { active: true })
      try {
        const view = await valueOf(tabId, origin, viewport)
        // At most MAX_WIDTH pixels wide, on a dense screen too.
        const scale = Math.min(1, MAX_WIDTH / (view.width * view.dpr))
        const clip = { x: view.x, y: view.y, width: view.width, height: view.height, scale }
        for (const quality of [70, 40]) {
          const { data } = await send(tabId, 'Page.captureScreenshot', { format: 'jpeg', quality, clip })
          if (data.length <= MAX_IMAGE) return { text: await tabNow(tabId, origin), image: { data, mimeType: 'image/jpeg' } }
        }
        throw failed('the screenshot is too large; use page.snapshot instead')
      } finally {
        if (front) await chrome.tabs.update(front.id, { active: true })
      }
    },

    async 'page.click'(tabId, origin, state, { ref: n }) {
      await mouse(tabId, await pointOf(tabId, await element(tabId, origin, state, n), n))
      return { text: `Clicked element ${n}. ${await settled(tabId, origin)}` }
    },

    async 'page.type'(tabId, origin, state, { ref: n, text, submit }) {
      const found = await element(tabId, origin, state, n)
      const at = await pointOf(tabId, found, n)
      if (at.sensitive) throw failed(`element ${n} is a ${at.sensitive} field: ask the human to fill it in themselves`)
      await mouse(tabId, at)
      // The typing goes where the focus is, which the click, or the page, decides.
      const focus = await callOn(tabId, found, focused)
      if (focus.sensitive) throw failed(`the focus is on a ${focus.sensitive} field: ask the human to fill it in themselves`)
      if (!focus.inside) throw failed(`clicking element ${n} did not put the focus in it; take a new page.snapshot`)
      await callOn(tabId, found, selectAll)
      if (text) await send(tabId, 'Input.insertText', { text })
      else await key(tabId, 'Delete')
      if (!submit) return { text: `Typed into element ${n}.` }
      await key(tabId, 'Enter')
      return { text: `Typed into element ${n} and pressed Enter. ${await settled(tabId, origin)}` }
    },

    async 'page.press'(tabId, origin, _state, { key: name }) {
      if (EDITING.includes(name)) {
        const { sensitive } = await valueOf(tabId, origin, focused)
        if (sensitive) throw failed(`the focus is on a ${sensitive} field: ask the human to edit it themselves`)
      }
      await key(tabId, name)
      return { text: `Pressed ${name}. ${await settled(tabId, origin)}` }
    },

    async 'page.scroll'(tabId, origin, state, { direction = 'down', ref: n }) {
      if (n !== undefined) {
        await pointOf(tabId, await element(tabId, origin, state, n), n)
        return { text: `Element ${n} is in view.` }
      }
      const { cssLayoutViewport: view } = await send(tabId, 'Page.getLayoutMetrics')
      const deltaY = (direction === 'up' ? -0.8 : 0.8) * view.clientHeight
      await send(tabId, 'Input.dispatchMouseEvent', { type: 'mouseWheel', x: view.clientWidth / 2, y: view.clientHeight / 2, deltaX: 0, deltaY })
      return { text: `Scrolled ${direction}.` }
    },

    async 'page.navigate'(tabId, origin, _state, { url, direction }) {
      if (url) {
        const to = parse(url, origin)
        if (to?.origin !== origin) throw failed(`${url} is not a page of ${origin}; ask the human to share that site first`)
        await chrome.tabs.update(tabId, { url: to.href })
      } else if (direction === 'reload') await chrome.tabs.reload(tabId)
      else if (direction === 'back' || direction === 'forward') {
        // Back from the site's first page is wherever the human came from.
        const { currentIndex, entries } = await send(tabId, 'Page.getNavigationHistory')
        const entry = entries[currentIndex + (direction === 'back' ? -1 : 1)]
        if (!entry) throw failed(`there is no page to go ${direction} to`)
        if (parse(entry.url)?.origin !== origin) throw failed(`going ${direction} would leave ${origin}`)
        await send(tabId, 'Page.navigateToHistoryEntry', { entryId: entry.id })
      } else throw failed('give a url, or a direction: back, forward or reload')
      return { text: await settled(tabId, origin) }
    },

    async 'page.waitFor'(tabId, origin, _state, { text, ms }) {
      if (!text) {
        await sleep(Math.min(ms ?? 1000, MAX_WAIT))
        return { text: `Waited ${Math.min(ms ?? 1000, MAX_WAIT)} ms.` }
      }
      const limit = Math.min(ms ?? 10_000, MAX_WAIT)
      for (let waited = 0; !(await valueOf(tabId, origin, hasText, text)); waited += POLL) {
        if (waited >= limit) throw failed(`the page did not show "${text}" within ${limit / 1000} seconds`)
        await sleep(POLL)
      }
      return { text: `The page shows "${text}".` }
    },
  }

  // The tab a call runs on. One naming an element runs on its snapshot's tab.
  // Otherwise the site's tab in front, else the one used last (a discarded one
  // last, and reloaded), else a new one in the background on the share's last page.
  const tabOf = async (origin, args, lastUrl) => {
    if (args.ref !== undefined) {
      const snapshot = snapshots.get(origin)
      if (!snapshot) throw failed('take a page.snapshot first, and use its numbers')
      await chrome.tabs.get(snapshot.tabId).catch(() => {
        throw failed('the tab of the latest snapshot was closed; take a new page.snapshot')
      })
      return snapshot.tabId
    }
    const open = (await chrome.tabs.query({})).filter((t) => parse(t.url)?.origin === origin)
    const rank = (t) => [Number(t.active === true), Number(t.discarded !== true), t.lastAccessed ?? 0]
    open.sort((a, b) => {
      const [ra, rb] = [rank(a), rank(b)]
      return rb[0] - ra[0] || rb[1] - ra[1] || rb[2] - ra[2]
    })
    if (open[0]?.discarded) await chrome.tabs.reload(open[0].id)
    if (open.length) return open[0].id
    return (await chrome.tabs.create({ url: lastUrl || origin, active: false })).id
  }

  /**
   * Run page tool `tool` on a tab of origin: { text, image } or { error }. A
   * tab that has left the shared site by the time it loads is not used, nor is
   * one whose site `stillShared` says no longer is.
   */
  const run = async (origin, tool, args, lastUrl, stillShared = async () => true) => {
    args ??= {}
    try {
      if (stopped.has(origin)) {
        throw failed(`the human stopped page tools on ${origin} from Chrome's debugging bar; ask them, and they can share the site again to allow them`)
      }
      const tabId = await tabOf(origin, args, lastUrl)
      await loaded(tabId)
      if (parse((await chrome.tabs.get(tabId)).url)?.origin !== origin) throw failed(`the tab has left ${origin}`)
      if (!(await stillShared())) throw failed(`${origin} is no longer shared`)
      const state = await attach(tabId, origin)
      return await tools[tool](tabId, origin, state, args)
    } catch (err) {
      return { error: err.page ? err.message : `${tool} failed: ${err.message}` }
    }
  }

  /** The human shared origin again: page tools may run there again. */
  const resume = (origin) => stopped.delete(origin)

  return { run, resume }
}
