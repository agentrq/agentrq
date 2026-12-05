// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.

import assert from 'node:assert/strict'
import { afterEach, test } from 'node:test'

import { focused, hasText, outline, point, selectAll, viewport } from '../src/page-dom.js'

const LIMITS = { maxElements: 50, maxText: 40, maxLabel: 20 }

// An element: its tag, attributes, children and box; anything else is a property.
const el = (tagName, { attrs = {}, children = [], box = { left: 10, top: 20, width: 100, height: 40 }, ...props } = {}) => ({
  tagName,
  children,
  getAttribute: (name) => attrs[name] ?? null,
  hasAttribute: (name) => name in attrs,
  getBoundingClientRect: () => box,
  ...props,
})

// The page the functions run in: they use its globals, as in the isolated world.
const GLOBALS = ['document', 'location', 'getComputedStyle', 'getSelection']
const saved = Object.fromEntries(GLOBALS.map((name) => [name, globalThis[name]]))
afterEach(() => Object.assign(globalThis, saved))

const inPage = ({ body, title = 'Shop', ids = {}, documentElement } = {}) => {
  globalThis.document = { title, body, documentElement, getElementById: (id) => ids[id] ?? null }
  globalThis.location = { href: 'https://shop.example/cart' }
  globalThis.getComputedStyle = (element) => ({ visibility: element.invisible ? 'hidden' : 'visible' })
}

test('the outline numbers what can be acted on, says what each is, and ends with the visible text', () => {
  const heading = el('SPAN', { textContent: 'Your cart' })
  const shadowButton = el('BUTTON', { textContent: 'Inside a shadow root' })
  const host = el('DIV', { shadowRoot: { children: [shadowButton] } })
  const editable = el('DIV', { isContentEditable: true, parentElement: { isContentEditable: false }, textContent: 'Notes' })
  const editableChild = el('P', { isContentEditable: true, parentElement: editable, textContent: 'inner' })
  editable.children = [editableChild]
  const page = el('BODY', {
    innerText: 'Your cart   has three\n things, and a very long tail of text',
    children: [
      heading,
      el('A', { attrs: { href: '/home' }, textContent: '  Home \n page ' }),
      el('A', { textContent: 'no href, no link' }),
      el('BUTTON', { attrs: { 'aria-label': 'Close the dialog window now please' }, textContent: 'x' }),
      el('BUTTON', { disabled: true, textContent: 'Disabled' }),
      el('BUTTON', { box: { left: 0, top: 0, width: 0, height: 0 }, textContent: 'Zero size' }),
      el('BUTTON', { box: { left: 0, top: 0, width: 5, height: 0 }, textContent: 'Zero height' }),
      el('BUTTON', { invisible: true, textContent: 'Hidden' }),
      el('DIV', { attrs: { role: 'tab', 'aria-labelledby': 'l1 missing' }, textContent: 'ignored' }),
      el('BUTTON', { attrs: { role: 'presentation' }, textContent: 'Still a button' }),
      el('INPUT', { type: 'hidden' }),
      el('INPUT', { type: 'email', value: 'me@example.com', labels: [{ textContent: 'Email' }] }),
      el('INPUT', { type: 'text', value: '', attrs: { placeholder: 'Search' } }),
      el('INPUT', { type: 'password', value: 'hunter2', attrs: { autocomplete: 'current-password' }, labels: [] }),
      el('INPUT', { type: 'text', value: '4111', attrs: { autocomplete: 'billing CC-Number', title: 'Card' } }),
      el('INPUT', { type: 'text', value: 'shown', attrs: { autocomplete: 'current-password', 'aria-label': 'Revealed' } }),
      el('INPUT', { type: 'checkbox', checked: true, attrs: { alt: 'Gift wrap' } }),
      el('INPUT', { type: 'radio', checked: false, textContent: 'Express' }),
      el('INPUT', { type: 'submit', textContent: 'Pay' }),
      el('SELECT', { selectedOptions: [{ textContent: 'Two' }], textContent: 'Quantity' }),
      el('SELECT', { selectedOptions: [], textContent: 'Empty' }),
      el('TEXTAREA', { value: 'Leave it at the door', textContent: '' }),
      el('DIV', { textContent: '' }),
      host,
      editable,
    ],
  })
  inPage({ body: page, ids: { l1: { textContent: 'Reviews' } } })

  const [text, ...elements] = outline(LIMITS)
  assert.equal(
    text,
    [
      'Page: Shop (https://shop.example/cart)',
      '[1] link "Home page"',
      '[2] button "Close the dialog wi…"',
      '[3] tab "Reviews"',
      '[4] button "Still a button"',
      '[5] textbox "Email" value="me@example.com"',
      '[6] textbox "Search"',
      '[7] textbox "" (password)',
      '[8] textbox "Card" (payment)',
      '[9] textbox "Revealed" (password)',
      '[10] checkbox "Gift wrap" checked',
      '[11] radio "Express"',
      '[12] button "Pay"',
      '[13] combobox "Quantity" value="Two"',
      '[14] combobox "Empty" value=""',
      '[15] textbox "" value="Leave it at the door"',
      '[16] button "Inside a shadow root"',
      '[17] textbox "Notes"',
      '',
      'Text:',
      'Your cart has three things, and a very …',
    ].join('\n'),
  )
  assert.equal(elements.length, 17)
  assert.equal(elements[15], shadowButton)
  assert.equal(elements[16], editable)
  // A password's value is never read into the outline.
  assert.doesNotMatch(text, /hunter2|4111|shown/)
})

test('an outline stops at its element limit and says so, and a page with no body is read from its root', () => {
  const buttons = Array.from({ length: 5 }, (_, i) => el('BUTTON', { textContent: `B${i}` }))
  inPage({ body: null, title: null, documentElement: el('HTML', { children: [el('DIV', { children: buttons })] }) })
  const [text, ...elements] = outline({ ...LIMITS, maxElements: 2 })
  assert.equal(elements.length, 2)
  assert.equal(text, ['Page:  (https://shop.example/cart)', '[1] button "B0"', '[2] button "B1"', '(only the first 2 elements)', '', 'Text:', ''].join('\n'))
})

// A field in a page whose top element at any point is `hit` (the field itself by default).
const field = (type, autocomplete, { connected = true, box = { left: 10, top: 20, width: 100, height: 40 }, hit } = {}) => {
  const f = {
    type,
    isConnected: connected,
    scrolled: [],
    scrollIntoView: (options) => f.scrolled.push(options),
    getAttribute: (name) => (name === 'autocomplete' ? autocomplete : null),
    getBoundingClientRect: () => box,
    contains: (node) => node === f || node?.parent === f,
    getRootNode: () => ({ elementFromPoint: (x, y) => (f.asked = [x, y]) && (hit === undefined ? f : hit) }),
  }
  return f
}

test('a point is the middle of the element once in view, and names a password or card field', () => {
  const plain = field('text', null)
  assert.deepEqual(point.call(plain), { x: 60, y: 40, sensitive: null })
  assert.deepEqual(plain.scrolled, [{ block: 'center', inline: 'center' }])
  assert.deepEqual(plain.asked, [60, 40])
  assert.equal(point.call(field('password', null)).sensitive, 'password')
  assert.equal(point.call(field('text', 'New-Password')).sensitive, 'password')
  assert.equal(point.call(field('text', 'shipping CC-exp')).sensitive, 'payment')
  assert.equal(point.call(field('text', 'email')).sensitive, null)
})

test('an element gone, hidden or covered has no point', () => {
  assert.deepEqual(point.call(field('text', null, { connected: false })), { problem: 'is no longer on the page' })
  assert.deepEqual(point.call(field('text', null, { box: { left: 0, top: 0, width: 0, height: 0 } })), { problem: 'is no longer shown' })
  assert.deepEqual(point.call(field('text', null, { box: { left: 0, top: 0, width: 9, height: 0 } })), { problem: 'is no longer shown' })
  const dialog = { closest: () => null }
  assert.deepEqual(point.call(field('text', null, { hit: dialog })), { problem: 'is covered by another element' })
  // What is on top may be inside it, its own label, or nothing the page reports.
  const inner = field('text', null)
  const child = { parent: inner, closest: () => null }
  assert.equal(point.call(Object.assign(inner, { getRootNode: () => ({ elementFromPoint: () => child }) })).x, 60)
  const labelled = field('checkbox', null)
  const label = { closest: () => ({ control: labelled }) }
  assert.equal(point.call(Object.assign(labelled, { getRootNode: () => ({ elementFromPoint: () => label }) })).x, 60)
  assert.equal(point.call(field('text', null, { hit: null })).x, 60)
})

test('the focus is found through shadow roots, and said to be in the field or not, and sensitive or not', () => {
  const at = (activeElement) => (globalThis.document = { activeElement })
  const input = (type, autocomplete = null) => ({ type, getAttribute: () => autocomplete })
  const target = { nodeType: 1, contains: (node) => node === inside, shadowRoot: null }
  const inside = input('text')

  inPage()
  at(target)
  assert.deepEqual(focused.call(target), { inside: true, sensitive: null })
  at(inside)
  assert.deepEqual(focused.call(target), { inside: true, sensitive: null })
  const hostField = input('password')
  const host = { shadowRoot: { activeElement: { shadowRoot: { activeElement: hostField } } } }
  at(host)
  assert.deepEqual(focused.call(target), { inside: false, sensitive: 'password' })
  // Inside the target's own shadow root.
  const shadowed = { nodeType: 1, contains: () => false, shadowRoot: { contains: (node) => node === hostField } }
  assert.deepEqual(focused.call(shadowed), { inside: true, sensitive: 'password' })
  at(input('text', 'cc-csc'))
  assert.deepEqual(focused.call(target).sensitive, 'payment')
  at(input('text', 'Current-Password'))
  assert.deepEqual(focused.call(target).sensitive, 'password')
  // Called on the window, only whether the focus is sensitive matters.
  at(null)
  assert.deepEqual(focused.call(globalThis), { inside: true, sensitive: null })
  at({})
  assert.deepEqual(focused.call(undefined), { inside: true, sensitive: null })
})

test('selecting a field selects its value, or its contents when it has no select()', () => {
  let selected = 0
  selectAll.call({ select: () => selected++ })
  assert.equal(selected, 1)

  const calls = []
  const range = { selectNodeContents: (node) => calls.push(['contents', node]) }
  inPage()
  globalThis.document.createRange = () => range
  globalThis.getSelection = () => ({ removeAllRanges: () => calls.push(['clear']), addRange: (r) => calls.push(['add', r]) })
  const editable = { tagName: 'DIV' }
  selectAll.call(editable)
  assert.deepEqual(calls, [['contents', editable], ['clear'], ['add', range]])
})

test('the viewport is where the page is scrolled to, its size, and the screen density', () => {
  const VIEW = ['scrollX', 'scrollY', 'innerWidth', 'innerHeight', 'devicePixelRatio']
  const before = Object.fromEntries(VIEW.map((name) => [name, globalThis[name]]))
  Object.assign(globalThis, { scrollX: 0, scrollY: 120, innerWidth: 1440, innerHeight: 900, devicePixelRatio: 2 })
  try {
    assert.deepEqual(viewport(), { x: 0, y: 120, width: 1440, height: 900, dpr: 2 })
  } finally {
    Object.assign(globalThis, before)
  }
})

test('the page has text when its body shows it', () => {
  inPage({ body: { innerText: 'Order placed' } })
  assert.equal(hasText('placed'), true)
  assert.equal(hasText('failed'), false)
  inPage({ body: null })
  assert.equal(hasText('placed'), false)
})
