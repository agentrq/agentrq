// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.

import assert from 'node:assert/strict'
import { test } from 'node:test'

import { COMMAND_WAIT, IDLE, LOAD_WAIT, MAX_IMAGE, MAX_WAIT, MAX_WIDTH, PAGE_TOOLS, createPage, isPageTool, shareable, withPageTools } from '../src/page.js'
import { fakeChrome, fakeTimers, settle } from './fake-chrome.js'

const SHOP = 'https://shop.example'
const OUTLINE = 'Page: Cart\n[1] button "Pay"\n[2] textbox "Note"'

// The name of the in-page function a command runs, if any.
const fnOf = (source = '') => source.match(/^\(?function (\w+)/)?.[1]

// A browser with one tab of the shop open, whose page answers as `page` says:
// what a snapshot reads, where an element is, what has the focus, and more.
const start = ({ tabs = [{ id: 5, url: `${SHOP}/cart`, title: 'Cart', status: 'complete', active: true, windowId: 1 }] } = {}) => {
  const chrome = fakeChrome()
  chrome.tabs.list.push(...tabs)
  const page = {
    outline: OUTLINE,
    point: { x: 60, y: 40, sensitive: null },
    focus: { inside: true, sensitive: null },
    shows: false,
    view: { x: 0, y: 100, width: 1000, height: 800, dpr: 1 },
    frameUrl: null,
  }
  const urlOf = (tabId) => chrome.tabs.list.find((t) => t.id === tabId)?.url
  Object.assign(chrome.debugger.answers, {
    'Page.getFrameTree': (_, tabId) => ({ frameTree: { frame: { id: 'main', url: page.frameUrl ?? urlOf(tabId) } } }),
    'Page.createIsolatedWorld': { executionContextId: 9 },
    'Runtime.evaluate': ({ expression, objectGroup }) => {
      if (objectGroup) return { result: { objectId: 'outline' } }
      const fn = fnOf(expression)
      const value = fn === 'hasText' ? page.shows : fn === 'focused' ? page.focus : page.view
      return { result: { value: typeof value === 'function' ? value() : value } }
    },
    'Runtime.getProperties': () => ({
      result: [
        { name: '0', value: { type: 'string', value: page.outline } },
        { name: '1', value: { objectId: 'el-1' } },
        { name: '2', value: { objectId: 'el-2' } },
        { name: 'length', value: { value: 3 } },
        { name: '__proto__', value: { objectId: 'proto' } },
      ],
    }),
    'Runtime.callFunctionOn': ({ functionDeclaration }) => {
      const fn = fnOf(functionDeclaration)
      return { result: { value: fn === 'point' ? page.point : fn === 'focused' ? page.focus : undefined } }
    },
    'Page.getLayoutMetrics': { cssLayoutViewport: { clientWidth: 1000, clientHeight: 800 } },
    'Page.captureScreenshot': { data: 'AAAA' },
    'Page.getNavigationHistory': {
      currentIndex: 1,
      entries: [
        { id: 1, url: 'https://search.example/?q=shoes' },
        { id: 2, url: `${SHOP}/cart` },
      ],
    },
  })
  const timers = fakeTimers()
  const engine = createPage(chrome, timers)
  // Run a tool to its end, moving the clock along while it waits.
  const run = async (tool, args, { origin = SHOP, lastUrl, step = 250 } = {}) => {
    let done = false
    let value
    engine.run(origin, tool, args, lastUrl).then((v) => {
      done = true
      value = v
    })
    for (let i = 0; i < 1000 && !done; i++) {
      await settle()
      if (!done) timers.advance(step)
    }
    return value
  }
  const sent = (method) => chrome.debugger.commands.filter(([, m]) => m === method).map(([, , params]) => params)
  const ran = () => chrome.debugger.commands.filter(([, m]) => m === 'Runtime.callFunctionOn').map(([, , p]) => fnOf(p.functionDeclaration))
  const count = (name) => chrome.calls.filter(([n]) => n === name).length
  return { chrome, timers, engine, page, run, sent, ran, count }
}

test('the page tools are known by name, come first, and win a name a site also uses', () => {
  assert.deepEqual(
    PAGE_TOOLS.map((t) => t.name),
    ['page.snapshot', 'page.screenshot', 'page.click', 'page.type', 'page.press', 'page.scroll', 'page.navigate', 'page.waitFor'],
  )
  // What only looks and moves the view runs without asking; the rest asks the human.
  assert.deepEqual(
    PAGE_TOOLS.filter((t) => t.annotations?.readOnlyHint).map((t) => t.name),
    ['page.snapshot', 'page.screenshot', 'page.scroll', 'page.waitFor'],
  )
  for (const t of PAGE_TOOLS) {
    assert.ok(t.description.length <= 1024, t.name)
    assert.equal(t.inputSchema.type, 'object', t.name)
  }
  assert.equal(isPageTool('page.click'), true)
  assert.equal(isPageTool('getGreeting'), false)
  const own = { name: 'getGreeting' }
  assert.deepEqual(withPageTools([{ name: 'page.click', description: 'the site’s own' }, own]), [...PAGE_TOOLS, own])
})

test('a site can be shared from https pages, and from http only on localhost', () => {
  for (const url of [`${SHOP}/`, 'http://localhost:5173/x']) assert.equal(shareable(url), true, url)
  for (const url of ['http://shop.example/', 'chrome://newtab/', 'file:///tmp/a.html', 'not a url', undefined]) assert.equal(shareable(url), false, url)
})

test('a snapshot reads the outline in a world of its own, and numbers its elements for the next calls', async () => {
  const { run, sent, ran, chrome, count } = start()
  assert.deepEqual(await run('page.snapshot'), { text: OUTLINE })
  assert.deepEqual(chrome.calls.find(([name]) => name === 'debugger.attach'), ['debugger.attach', 5, '1.3'])
  assert.deepEqual(sent('Page.createIsolatedWorld'), [{ frameId: 'main', worldName: 'agentrq' }])
  const [evaluated] = sent('Runtime.evaluate')
  assert.equal(evaluated.contextId, 9)
  assert.equal(evaluated.objectGroup, 'agentrq')
  assert.match(evaluated.expression, /^\(function outline\(/)
  assert.match(evaluated.expression, /\{"maxElements":500,"maxText":20000,"maxLabel":80\}\)$/)
  assert.deepEqual(sent('Runtime.getProperties'), [{ objectId: 'outline', ownProperties: true }])

  // Element 2 is the second handle; a number the snapshot did not give is refused.
  assert.deepEqual(await run('page.scroll', { ref: 2 }), { text: 'Element 2 is in view.' })
  assert.equal(sent('Runtime.callFunctionOn').at(-1).objectId, 'el-2')
  assert.deepEqual(ran(), ['point'])
  assert.deepEqual(await run('page.click', { ref: 3 }), { error: 'there is no element 3; take a page.snapshot and use its numbers' })

  // The next snapshot lets the last one's handles go before taking new ones.
  await run('page.snapshot')
  assert.deepEqual(sent('Runtime.releaseObjectGroup'), [{ objectGroup: 'agentrq' }, { objectGroup: 'agentrq' }])
  assert.equal(count('debugger.attach'), 1)
})

test('nothing is read from a page that has left the shared site', async () => {
  const { run, page, sent } = start()
  page.frameUrl = 'https://elsewhere.example/account'
  assert.deepEqual(await run('page.snapshot'), { error: `the page has left ${SHOP}` })
  assert.deepEqual(await run('page.waitFor', { text: 'Balance' }), { error: `the page has left ${SHOP}` })
  assert.deepEqual(sent('Page.createIsolatedWorld'), [])
  assert.deepEqual(sent('Runtime.evaluate'), [])
  page.frameUrl = 'about:blank'
  assert.deepEqual(await run('page.snapshot'), { error: `the page has left ${SHOP}` })
})

test('a page that throws while being read is reported in its own words', async () => {
  const { chrome, run } = start()
  chrome.debugger.answers['Runtime.evaluate'] = { exceptionDetails: { text: 'Uncaught', exception: { description: 'TypeError: boom' } } }
  assert.deepEqual(await run('page.snapshot'), { error: 'the page threw: TypeError: boom' })
  chrome.debugger.answers['Runtime.evaluate'] = { exceptionDetails: { text: 'Uncaught' } }
  assert.deepEqual(await run('page.waitFor', { text: 'Paid' }), { error: 'the page threw: Uncaught' })
})

test('a click lands on the middle of the element, then says where the page is, and never where it left to', async () => {
  const { run, sent, chrome } = start()
  await run('page.snapshot')
  // The click navigates: the tab loads for a moment.
  let loading = 2
  chrome.tabs.get = async (id) => ({ id, url: `${SHOP}/paid`, title: 'Paid', status: loading-- > 0 ? 'complete' : loading > -3 ? 'loading' : 'complete', active: true })
  assert.deepEqual(await run('page.click', { ref: 1 }), { text: `Clicked element 1. Now at ${SHOP}/paid (Paid).` })
  assert.deepEqual(sent('Input.dispatchMouseEvent'), [
    { type: 'mouseMoved', x: 60, y: 40 },
    { type: 'mousePressed', x: 60, y: 40, button: 'left', buttons: 1, clickCount: 1 },
    { type: 'mouseReleased', x: 60, y: 40, button: 'left', buttons: 0, clickCount: 1 },
  ])

  // A link off the site: the agent learns that it left, not the address.
  let clicked = false
  chrome.tabs.get = async (id) => ({ id, status: 'complete', active: true, ...(clicked ? { url: 'https://login.example/cb?code=secret', title: 'Signed in' } : { url: `${SHOP}/paid`, title: 'Paid' }) })
  chrome.debugger.answers['Input.dispatchMouseEvent'] = ({ type }) => void (clicked ||= type === 'mouseReleased')
  assert.deepEqual(await run('page.click', { ref: 1 }), { text: `Clicked element 1. The page has left ${SHOP}.` })
})

test('an element gone, hidden or covered is not clicked', async () => {
  const { run, sent, page } = start()
  await run('page.snapshot')
  page.point = { problem: 'is covered by another element' }
  assert.deepEqual(await run('page.click', { ref: 1 }), { error: 'element 1 is covered by another element; take a new page.snapshot' })
  assert.deepEqual(await run('page.type', { ref: 2, text: 'x' }), { error: 'element 2 is covered by another element; take a new page.snapshot' })
  assert.deepEqual(sent('Input.dispatchMouseEvent'), [])
})

test('typing replaces what the field holds, and can press Enter after', async () => {
  const { run, sent, ran, chrome } = start()
  await run('page.snapshot')
  assert.deepEqual(await run('page.type', { ref: 2, text: 'Leave it at the door' }), { text: 'Typed into element 2.' })
  assert.deepEqual(ran(), ['point', 'focused', 'selectAll'])
  assert.deepEqual(sent('Input.insertText'), [{ text: 'Leave it at the door' }])
  assert.equal(sent('Input.dispatchMouseEvent').length, 3)

  chrome.debugger.commands.length = 0
  assert.deepEqual(await run('page.type', { ref: 2, text: 'shoes', submit: true }), { text: `Typed into element 2 and pressed Enter. Now at ${SHOP}/cart (Cart).` })
  assert.deepEqual(sent('Input.dispatchKeyEvent'), [
    { type: 'keyDown', key: 'Enter', code: 'Enter', windowsVirtualKeyCode: 13, text: '\r' },
    { type: 'keyUp', key: 'Enter', code: 'Enter', windowsVirtualKeyCode: 13 },
  ])

  // Typing nothing empties the field.
  chrome.debugger.commands.length = 0
  assert.deepEqual(await run('page.type', { ref: 2, text: '' }), { text: 'Typed into element 2.' })
  assert.deepEqual(sent('Input.insertText'), [])
  assert.deepEqual(sent('Input.dispatchKeyEvent')[0], { type: 'rawKeyDown', key: 'Delete', code: 'Delete', windowsVirtualKeyCode: 46 })
})

test('nothing is typed into a password or card field, whichever way the focus gets there', async () => {
  const { run, sent, page, chrome } = start()
  await run('page.snapshot')
  for (const kind of ['password', 'payment']) {
    page.point = { x: 1, y: 1, sensitive: kind }
    assert.deepEqual(await run('page.type', { ref: 1, text: 'hunter2' }), { error: `element 1 is a ${kind} field: ask the human to fill it in themselves` })
  }
  // The field was not clicked at all.
  assert.deepEqual(sent('Input.dispatchMouseEvent'), [])

  // The click, or the page, put the focus in a password field.
  page.point = { x: 1, y: 1, sensitive: null }
  page.focus = { inside: false, sensitive: 'password' }
  assert.deepEqual(await run('page.type', { ref: 1, text: 'hunter2' }), { error: 'the focus is on a password field: ask the human to fill it in themselves' })
  // Or somewhere else that is not the field.
  page.focus = { inside: false, sensitive: null }
  assert.deepEqual(await run('page.type', { ref: 1, text: 'hunter2' }), { error: 'clicking element 1 did not put the focus in it; take a new page.snapshot' })
  assert.deepEqual(sent('Input.insertText'), [])

  // Keys that change a field are refused in one; others are not.
  page.focus = { inside: true, sensitive: 'password' }
  for (const key of ['Space', 'Backspace', 'Delete']) {
    assert.deepEqual(await run('page.press', { key }), { error: 'the focus is on a password field: ask the human to edit it themselves' }, key)
  }
  assert.ok((await run('page.press', { key: 'Enter' })).text)
  assert.deepEqual(sent('Input.dispatchKeyEvent').map((e) => e.key), ['Enter', 'Enter'])
  void chrome
})

test('an element the page has since dropped asks for a new snapshot', async () => {
  const { run, chrome } = start()
  await run('page.snapshot')
  chrome.debugger.answers['Runtime.callFunctionOn'] = () => {
    throw new Error('Could not find object with given id')
  }
  assert.deepEqual(await run('page.click', { ref: 1 }), { error: 'the page has changed since the snapshot; take a new page.snapshot' })
})

test('a key is pressed on whatever has the focus; a space is a space', async () => {
  const { run, sent } = start()
  assert.deepEqual(await run('page.press', { key: 'Space' }), { text: `Pressed Space. Now at ${SHOP}/cart (Cart).` })
  assert.deepEqual(sent('Input.dispatchKeyEvent'), [
    { type: 'keyDown', key: ' ', code: 'Space', windowsVirtualKeyCode: 32, text: ' ' },
    { type: 'keyUp', key: ' ', code: 'Space', windowsVirtualKeyCode: 32 },
  ])
})

test('scrolling turns the wheel in the middle of the view, by most of a screen', async () => {
  const { run, sent } = start()
  assert.deepEqual(await run('page.scroll', {}), { text: 'Scrolled down.' })
  assert.deepEqual(await run('page.scroll', { direction: 'up' }), { text: 'Scrolled up.' })
  assert.deepEqual(sent('Input.dispatchMouseEvent'), [
    { type: 'mouseWheel', x: 500, y: 400, deltaX: 0, deltaY: 640 },
    { type: 'mouseWheel', x: 500, y: 400, deltaX: 0, deltaY: -640 },
  ])
})

test('navigating stays on the shared site, back and forward included', async () => {
  const { run, chrome, sent } = start()
  assert.deepEqual(await run('page.navigate', { url: '/orders?page=2' }), { text: `Now at ${SHOP}/orders?page=2 (Cart).` })
  assert.deepEqual(chrome.calls.at(-1), ['tabs.update', 5, { url: `${SHOP}/orders?page=2` }])
  assert.ok((await run('page.navigate', { direction: 'reload' })).text)
  assert.deepEqual(chrome.calls.filter(([name]) => name === 'tabs.reload'), [['tabs.reload', 5]])

  // Back from the site's first page is the search the human came from.
  assert.deepEqual(await run('page.navigate', { direction: 'back' }), { error: `going back would leave ${SHOP}` })
  assert.deepEqual(await run('page.navigate', { direction: 'forward' }), { error: 'there is no page to go forward to' })
  chrome.debugger.answers['Page.getNavigationHistory'] = {
    currentIndex: 1,
    entries: [
      { id: 7, url: `${SHOP}/` },
      { id: 8, url: `${SHOP}/cart` },
      { id: 9, url: `${SHOP}/orders` },
    ],
  }
  for (const direction of ['back', 'forward']) assert.ok((await run('page.navigate', { direction })).text, direction)
  assert.deepEqual(sent('Page.navigateToHistoryEntry'), [{ entryId: 7 }, { entryId: 9 }])
  assert.equal(chrome.calls.some(([name]) => name === 'tabs.goBack' || name === 'tabs.goForward'), false)

  for (const url of ['https://evil.example/', '//evil.example/x', 'http://shop.example/', 'http://[']) {
    assert.deepEqual(await run('page.navigate', { url }), { error: `${url} is not a page of ${SHOP}; ask the human to share that site first` })
  }
  assert.deepEqual(await run('page.navigate', {}), { error: 'give a url, or a direction: back, forward or reload' })
})

test('a screenshot of a background tab brings it forward and gives the front back, and is never too wide', async () => {
  const tabs = [
    { id: 4, url: 'https://mail.example/', status: 'complete', active: true, windowId: 1 },
    { id: 5, url: `${SHOP}/cart`, title: 'Cart', status: 'complete', active: false, windowId: 1 },
  ]
  const { run, sent, chrome, page } = start({ tabs })
  chrome.tabs.query = async (q) => (q.active ? chrome.tabs.list.filter((t) => t.active && t.windowId === q.windowId) : structuredClone(chrome.tabs.list))
  chrome.tabs.update = async (tabId, props) => {
    chrome.calls.push(['tabs.update', tabId, props])
    for (const t of chrome.tabs.list) if (props.active && t.windowId === 1) t.active = t.id === tabId
  }
  assert.deepEqual(await run('page.screenshot', {}, { origin: SHOP }), { text: `Now at ${SHOP}/cart (Cart).`, image: { data: 'AAAA', mimeType: 'image/jpeg' } })
  assert.deepEqual(
    chrome.calls.filter(([name]) => name === 'tabs.update'),
    [
      ['tabs.update', 5, { active: true }],
      ['tabs.update', 4, { active: true }],
    ],
  )
  assert.deepEqual(sent('Page.captureScreenshot'), [{ format: 'jpeg', quality: 70, clip: { x: 0, y: 100, width: 1000, height: 800, scale: 1 } }])
  assert.match(sent('Runtime.evaluate')[0].expression, /devicePixelRatio/)

  // A dense screen is scaled down to MAX_WIDTH pixels, and a front tab stays where it is.
  chrome.tabs.list[1].active = true
  chrome.tabs.list[0].active = false
  chrome.calls.length = 0
  chrome.debugger.commands.length = 0
  page.view = { x: 0, y: 0, width: 1440, height: 900, dpr: 2 }
  await run('page.screenshot')
  assert.equal(sent('Page.captureScreenshot')[0].clip.scale, MAX_WIDTH / 2880)
  assert.equal(chrome.calls.some(([name]) => name === 'tabs.update'), false)

  // Too large at first is taken again, smaller; too large twice gives up.
  chrome.debugger.commands.length = 0
  chrome.debugger.answers['Page.captureScreenshot'] = ({ quality }) => ({ data: quality === 70 ? 'A'.repeat(MAX_IMAGE + 1) : 'BB' })
  assert.deepEqual((await run('page.screenshot')).image, { data: 'BB', mimeType: 'image/jpeg' })
  assert.deepEqual(sent('Page.captureScreenshot').map((p) => p.quality), [70, 40])
  chrome.debugger.answers['Page.captureScreenshot'] = { data: 'A'.repeat(MAX_IMAGE + 1) }
  assert.deepEqual(await run('page.screenshot'), { error: 'the screenshot is too large; use page.snapshot instead' })
})

test('waiting is for text, or for time, and never past its limit', async () => {
  const { run, sent, page } = start()
  assert.deepEqual(await run('page.waitFor', {}), { text: 'Waited 1000 ms.' })
  assert.deepEqual(await run('page.waitFor', { ms: 60_000 }), { text: `Waited ${MAX_WAIT} ms.` })

  let checks = 0
  page.shows = () => ++checks > 2
  assert.deepEqual(await run('page.waitFor', { text: 'Paid "ok"' }), { text: 'The page shows "Paid "ok"".' })
  assert.equal(checks, 3)
  assert.match(sent('Runtime.evaluate').at(-1).expression, /^\(function hasText\(.*\)\("Paid \\"ok\\""\)$/s)
  assert.equal(sent('Runtime.evaluate').at(-1).returnByValue, true)

  page.shows = false
  assert.deepEqual(await run('page.waitFor', { text: 'Never', ms: 1000 }), { error: 'the page did not show "Never" within 1 seconds' })
  assert.deepEqual(await run('page.waitFor', { text: 'Never' }), { error: 'the page did not show "Never" within 10 seconds' })
})

test('the tab used is the site’s front one, else the one used last, else a new one in the background', async () => {
  const other = { id: 1, url: 'https://other.example/', status: 'complete', active: true }
  const odd = { id: 2, url: 'about:blank', status: 'complete' }
  const older = { id: 3, url: `${SHOP}/a`, status: 'complete', lastAccessed: 10 }
  const newer = { id: 4, url: `${SHOP}/b`, status: 'complete', lastAccessed: 20 }
  const never = { id: 6, url: `${SHOP}/c`, status: 'complete' }
  const used = (s) => s.chrome.debugger.commands.at(-1)[0]

  let s = start({ tabs: [other, odd, older, never, newer] })
  await s.run('page.scroll', {})
  assert.equal(used(s), 4)

  s = start({ tabs: [never, older, { ...newer, active: false }, { id: 7, url: `${SHOP}/d`, status: 'complete', active: true }] })
  await s.run('page.scroll', {})
  assert.equal(used(s), 7)

  s = start({ tabs: [never, { id: 8, url: `${SHOP}/e`, status: 'complete' }] })
  await s.run('page.scroll', {})
  assert.equal(used(s), 6)

  // A tab Chrome discarded to save memory comes last, and is reloaded when it is all there is.
  s = start({ tabs: [{ ...newer, discarded: true, lastAccessed: 99 }, older] })
  await s.run('page.scroll', {})
  assert.equal(used(s), 3)
  s = start({ tabs: [{ ...newer, discarded: true }] })
  await s.run('page.scroll', {})
  assert.deepEqual(s.chrome.calls.find(([name]) => name === 'tabs.reload'), ['tabs.reload', 4])

  s = start({ tabs: [other] })
  await s.run('page.scroll', {}, { lastUrl: `${SHOP}/last` })
  assert.deepEqual(s.chrome.calls.find(([name]) => name === 'tabs.create'), ['tabs.create', { url: `${SHOP}/last`, active: false }])
  s = start({ tabs: [] })
  await s.run('page.scroll', {})
  assert.deepEqual(s.chrome.calls.find(([name]) => name === 'tabs.create'), ['tabs.create', { url: SHOP, active: false }])
})

test('a numbered element is used on the tab its snapshot was taken on, whichever tab is in front now', async () => {
  const a = { id: 3, url: `${SHOP}/a`, status: 'complete', active: true }
  const b = { id: 4, url: `${SHOP}/b`, status: 'complete', active: false }
  const { run, chrome, sent } = start({ tabs: [a, b] })
  assert.deepEqual(await run('page.click', { ref: 1 }), { error: 'take a page.snapshot first, and use its numbers' })
  await run('page.snapshot')
  a.active = false
  b.active = true
  await run('page.click', { ref: 1 })
  assert.equal(chrome.debugger.commands.filter(([, m]) => m === 'Input.dispatchMouseEvent').every(([tabId]) => tabId === 3), true)
  assert.equal(sent('Input.dispatchMouseEvent').length, 3)
  // The tab without a ref is the one in front.
  await run('page.scroll', {})
  assert.equal(chrome.debugger.commands.at(-1)[0], 4)

  chrome.tabs.list.splice(0, 1)
  assert.deepEqual(await run('page.click', { ref: 1 }), { error: 'the tab of the latest snapshot was closed; take a new page.snapshot' })
})

test('two calls at once attach the debugger once', async () => {
  const { engine, chrome, timers, count } = start()
  let attach
  chrome.debugger.attach = (target) => {
    chrome.calls.push(['debugger.attach', target.tabId])
    return new Promise((resolve) => (attach = resolve))
  }
  const both = Promise.all([engine.run(SHOP, 'page.snapshot'), engine.run(SHOP, 'page.waitFor', { ms: 0 })])
  await settle()
  attach()
  for (let i = 0; i < 10; i++) {
    await settle()
    timers.advance(250)
  }
  const [snapshot, waited] = await both
  assert.equal(snapshot.text, OUTLINE)
  assert.equal(waited.text, 'Waited 0 ms.')
  assert.equal(count('debugger.attach'), 1)
})

test('a tab another debugger holds, a command that hangs, a tab that never loads, and anything unexpected are each reported', async () => {
  let s = start()
  s.chrome.debugger.refuse = 'Another debugger is already attached to the tab with id: 5.'
  const refused = {
    error: 'could not attach to the tab (Another debugger is already attached to the tab with id: 5.); if its DevTools are open, close them and try again',
  }
  assert.deepEqual(await s.run('page.snapshot'), refused)
  // A failed attach is not remembered: the next call tries again.
  s.chrome.debugger.refuse = null
  assert.equal((await s.run('page.snapshot')).text, OUTLINE)

  s = start()
  s.chrome.debugger.answers['Page.getFrameTree'] = () => new Promise(() => {})
  assert.deepEqual(await s.run('page.snapshot', {}, { step: 1000 }), { error: `Page.getFrameTree took over ${COMMAND_WAIT / 1000} seconds` })

  s = start({ tabs: [{ id: 5, url: `${SHOP}/cart`, status: 'loading' }] })
  assert.deepEqual(await s.run('page.snapshot'), { error: `the page did not finish loading within ${LOAD_WAIT / 1000} seconds` })
  // Found on the shop, it had moved on to another site by the time it loaded.
  let asked = 0
  s.chrome.tabs.get = async (id) => ({ id, status: 'complete', url: asked++ ? 'https://elsewhere.example/' : `${SHOP}/cart` })
  s.chrome.tabs.list[0].status = 'complete'
  assert.deepEqual(await s.run('page.snapshot'), { error: `the tab has left ${SHOP}` })
  assert.equal(s.chrome.debugger.attached.size, 0)

  s = start()
  s.chrome.tabs.query = async () => {
    throw new Error('no windows')
  }
  assert.deepEqual(await s.run('page.snapshot'), { error: 'page.snapshot failed: no windows' })
})

test('the debugger lets go once idle, and an approved click after that finds its element again if the page is unchanged', async () => {
  const { run, timers, chrome, page, count, sent } = start()
  await run('page.snapshot')
  // Each call puts the idle detach off again.
  timers.advance(IDLE - 1000)
  await run('page.scroll', { ref: 1 })
  timers.advance(IDLE - 1000)
  assert.equal(chrome.debugger.attached.has(5), true)
  timers.advance(1000)
  await settle()
  assert.equal(chrome.debugger.attached.has(5), false)

  // The human took their time: the page is read again, and element 1 is still "Pay".
  assert.equal((await run('page.click', { ref: 1 })).text, `Clicked element 1. Now at ${SHOP}/cart (Cart).`)
  assert.equal(count('debugger.attach'), 2)
  assert.equal(sent('Runtime.getProperties').length, 2)

  // Changed meanwhile: nothing is clicked.
  timers.advance(IDLE)
  await settle()
  page.outline = 'Page: Cart\n[1] button "Delete account"\n[2] textbox "Note"'
  const clicks = sent('Input.dispatchMouseEvent').length
  assert.deepEqual(await run('page.click', { ref: 1 }), { error: 'the page has changed since the snapshot; take a new page.snapshot' })
  timers.advance(IDLE)
  await settle()
  page.outline = OUTLINE
  chrome.tabs.list[0].url = `${SHOP}/cart?step=2`
  assert.deepEqual(await run('page.click', { ref: 1 }), { error: 'the page has changed since the snapshot; take a new page.snapshot' })
  assert.equal(sent('Input.dispatchMouseEvent').length, clicks)
  // A number the snapshot never gave stays unknown.
  timers.advance(IDLE)
  await settle()
  assert.deepEqual(await run('page.click', { ref: 9 }), { error: 'there is no element 9; take a page.snapshot and use its numbers' })

  // Detached with no word from Chrome, letting go when idle is no error.
  chrome.debugger.attached.clear()
  timers.advance(IDLE)
  await settle()
})

test('cancelling Chrome’s debugging bar stops page tools on the site until it is shared again', async () => {
  const { run, engine, chrome, count } = start()
  await run('page.snapshot')
  // Chrome detaching for any other reason, or a tab never attached, stops nothing.
  chrome.debugger.onDetach.fire({ tabId: 99 }, 'canceled_by_user')
  chrome.debugger.onDetach.fire({ tabId: 5 }, 'target_closed')
  assert.equal((await run('page.snapshot')).text, OUTLINE)

  chrome.debugger.onDetach.fire({ tabId: 5 }, 'canceled_by_user')
  const stopped = { error: `the human stopped page tools on ${SHOP} from Chrome's debugging bar; ask them, and they can share the site again to allow them` }
  assert.deepEqual(await run('page.snapshot'), stopped)
  assert.equal(count('debugger.attach'), 2)
  // Other sites are not stopped.
  assert.equal((await run('page.waitFor', { ms: 0 }, { origin: 'https://other.example' })).error, undefined)

  engine.resume(SHOP)
  assert.equal((await run('page.snapshot')).text, OUTLINE)
})
