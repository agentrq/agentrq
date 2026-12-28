// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * The side panel, mounted, with a stand-in for the guest the shell supplies —
 * jsdom has no guest pages, so the stand-in records what it was asked to do and
 * the test plays the events a real one would report.
 */

import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { createApp, h, nextTick } from 'vue'

import SidePanel from '../src/components/SidePanel.vue'
import { registerPanelGuest } from '../src/composables/usePanelGuest'
import {
  MIN_MAIN,
  MIN_WIDTH,
  SIDE_PANEL_STORAGE_KEY,
  resetSidePanelForTests,
  useSidePanel,
} from '../src/composables/useSidePanel'

function fakeGuest() {
  const listeners = new Map()
  const guest = {
    history: { back: false, forward: false },
    host: null,
    url: null,
    on(event, listener) {
      if (!listeners.has(event)) listeners.set(event, new Set())
      listeners.get(event).add(listener)
      return () => listeners.get(event).delete(listener)
    },
    emit(event, payload) {
      for (const listener of listeners.get(event) ?? []) listener(payload)
    },
    mount: vi.fn((host, url) => Object.assign(guest, { host, url })),
    loadURL: vi.fn(),
    goBack: vi.fn(),
    goForward: vi.fn(),
    reload: vi.fn(),
    stop: vi.fn(),
    focus: vi.fn(),
    findInPage: vi.fn(),
    stopFindInPage: vi.fn(),
    setVisible: vi.fn(),
    setDragging: vi.fn(),
    destroy: vi.fn(),
    canGoBack: () => guest.history.back,
    canGoForward: () => guest.history.forward,
  }
  return guest
}

/** Report `event` from `guest`, as the shell's guest would. */
const fire = (guest, event, payload) => guest.emit(event, payload)

let app
let el
let guests = []

registerPanelGuest('fake', () => {
  const guest = fakeGuest()
  guests.push(guest)
  return guest
})

function mount({ url = '', open = true, full = false, width = null, bridge = { openExternal: vi.fn() }, flushTop } = {}) {
  // Every shell names its guest; this one is the stand-in above.
  if (bridge) bridge.guest ??= 'fake'
  localStorage.setItem(SIDE_PANEL_STORAGE_KEY, JSON.stringify({ open, full, width, page: url }))
  resetSidePanelForTests()
  guests = []
  el = document.createElement('div')
  // The row the panel shares with the main column.
  Object.defineProperty(el, 'clientWidth', { configurable: true, value: 1400 })
  document.body.appendChild(el)
  app = createApp({ render: () => h(SidePanel, { bridge, flushTop }) })
  app.mount(el)
  return { bridge, panel: useSidePanel() }
}

const $ = (selector) => el.querySelector(selector)
const click = async (selector) => { $(selector).click(); await nextTick() }

async function type(text) {
  const input = $('[data-side-panel-address]')
  input.value = text
  input.dispatchEvent(new Event('input'))
  input.closest('form').dispatchEvent(new Event('submit'))
  await nextTick()
}

beforeEach(() => localStorage.clear())

afterEach(() => {
  app?.unmount()
  el?.remove()
  app = null
  localStorage.clear()
  resetSidePanelForTests()
})

describe('SidePanel', () => {
  it('opens empty, with the address field ready, when nothing was showing', async () => {
    mount()
    await nextTick()
    expect($('[data-side-panel-empty]')).not.toBeNull()
    expect(document.activeElement).toBe($('[data-side-panel-address]'))
    expect(guests).toHaveLength(0)
    expect($('[data-side-panel-reload]').disabled).toBe(true)
    expect($('[data-side-panel-external]').disabled).toBe(true)
  })

  it('keeps its top level with the page: flush under the title bar\'s tabs, spaced otherwise', () => {
    mount()
    expect($('[data-side-panel]').classList).toContain('pt-[var(--page-top,1rem)]')
    app.unmount()
    el.remove()
    mount({ flushTop: true })
    expect($('[data-side-panel]').classList).not.toContain('pt-[var(--page-top,1rem)]')
    expect($('[data-side-panel]').classList).toContain('pb-4')
  })

  it('reopens the page it was showing, at the width it was left', async () => {
    mount({ url: 'https://example.com/', width: 520 })
    expect(guests).toHaveLength(1)
    expect(guests[0].url).toBe('https://example.com/')
    expect(guests[0].host).toBe($('[data-side-panel-host]'))
    expect($('[data-side-panel]').style.width).toBe('520px')
    expect($('[data-side-panel-address]').value).toBe('https://example.com/')
  })

  it('loads what is typed into the address field', async () => {
    const { panel } = mount()
    await type('example.com')
    expect(guests[0].url).toBe('https://example.com/')

    await type('https://example.org/next')
    expect(guests).toHaveLength(1)
    expect(guests[0].loadURL).toHaveBeenCalledWith('https://example.org/next')
    expect(panel.state.url).toBe('')
  })

  it('refuses an address the panel will not show, and says so', async () => {
    mount()
    await type('javascript:alert(1)')
    expect(guests).toHaveLength(0)
    expect($('[data-side-panel-address]').className).toContain('ring-red-300')

    await type('example.com')
    expect($('[data-side-panel-address]').className).not.toContain('ring-red-300')
  })

  it('follows the guest as it navigates, and remembers where it went', async () => {
    const { panel } = mount({ url: 'https://example.com/' })
    const guest = guests[0]
    guest.history.back = true

    fire(guest, 'loading', true)
    await nextTick()
    expect($('[data-side-panel-reload]').title).toBe('Stop')

    fire(guest, 'navigate', { url: 'https://example.com/next', inPage: false })
    fire(guest, 'loading', false)
    await nextTick()

    expect($('[data-side-panel-address]').value).toBe('https://example.com/next')
    expect(panel.state.url).toBe('https://example.com/next')
    expect(JSON.parse(localStorage.getItem(SIDE_PANEL_STORAGE_KEY)).page).toBe('https://example.com/next')
    expect($('[data-side-panel-back]').disabled).toBe(false)
    expect($('[data-side-panel-forward]').disabled).toBe(true)
    expect($('[data-side-panel-reload]').title).toBe('Reload')
  })

  it('never remembers a download, which loads no page, for the next launch', async () => {
    const { panel } = mount({ url: 'https://example.com/' })
    const guest = guests[0]
    fire(guest, 'loading', true)
    fire(guest, 'navigate', { url: 'https://example.com/', inPage: false })
    fire(guest, 'loading', false)

    // A link to a file: the guest is sent there, and no document commits.
    panel.open('https://storage.example.com/file')
    await nextTick()
    expect(guest.loadURL).toHaveBeenCalledWith('https://storage.example.com/file')
    fire(guest, 'navigate', { url: 'https://storage.example.com/file', inPage: false })
    fire(guest, 'loading', false)
    await nextTick()

    expect(JSON.parse(localStorage.getItem(SIDE_PANEL_STORAGE_KEY)).page).toBe('https://example.com/')
  })

  it('never remembers a page that failed to load', async () => {
    mount({ url: 'https://example.com/' })
    const guest = guests[0]
    fire(guest, 'loading', true)
    fire(guest, 'navigate', { url: 'https://example.org/', inPage: false })
    fire(guest, 'fail', { code: -105, description: 'Not found' })
    fire(guest, 'loading', false)
    await nextTick()
    expect(JSON.parse(localStorage.getItem(SIDE_PANEL_STORAGE_KEY)).page).toBe('https://example.com/')
  })

  it('does not overwrite an address somebody is typing', async () => {
    mount({ url: 'https://example.com/' })
    const input = $('[data-side-panel-address]')
    input.focus()
    input.value = 'half-typ'
    input.dispatchEvent(new Event('input'))
    fire(guests[0], 'navigate', { url: 'https://example.com/next', inPage: false })
    await nextTick()
    expect(input.value).toBe('half-typ')
  })

  it('follows a navigation inside the page', async () => {
    mount({ url: 'https://example.com/' })
    fire(guests[0], 'navigate', { url: 'https://example.com/#section', inPage: true })
    await nextTick()
    expect($('[data-side-panel-address]').value).toBe('https://example.com/#section')
    expect(JSON.parse(localStorage.getItem(SIDE_PANEL_STORAGE_KEY)).page).toBe('https://example.com/#section')
  })

  it('drives the guest from the toolbar', async () => {
    const { bridge } = mount({ url: 'https://example.com/' })
    const guest = guests[0]
    guest.history = { back: true, forward: true }
    fire(guest, 'loading', false)
    await nextTick()

    await click('[data-side-panel-back]')
    await click('[data-side-panel-forward]')
    await click('[data-side-panel-reload]')
    expect(guest.goBack).toHaveBeenCalled()
    expect(guest.goForward).toHaveBeenCalled()
    expect(guest.reload).toHaveBeenCalled()

    fire(guest, 'loading', true)
    await nextTick()
    await click('[data-side-panel-reload]')
    expect(guest.stop).toHaveBeenCalled()

    await click('[data-side-panel-external]')
    expect(bridge.openExternal).toHaveBeenCalledWith('https://example.com/')
  })

  it('offers no browser for a page that is not on the web', async () => {
    const { bridge } = mount({ url: 'agentrq-ext://notes/panel/index.html' })
    expect($('[data-side-panel-external]').disabled).toBe(true)
    // Disabled buttons still dispatch a programmatic click in jsdom.
    $('[data-side-panel-external]').click()
    expect(bridge.openExternal).not.toHaveBeenCalled()
  })

  it('expands to the whole window, where it has no edge to drag, and collapses back', async () => {
    const { panel } = mount({ url: 'https://example.com/', width: 500 })
    const expand = $('[data-side-panel-full]')
    expect(expand.title).toBe('Expand to the whole window')
    expect(expand.getAttribute('aria-pressed')).toBe('false')

    await click('[data-side-panel-full]')
    expect(panel.state.full).toBe(true)
    expect($('[data-side-panel]').dataset.full).toBe('true')
    expect($('[data-side-panel]').className).toContain('flex-1')
    expect($('[data-side-panel]').style.width).toBe('')
    expect($('[data-side-panel-handle]')).toBeNull()
    expect($('[data-side-panel-full]').title).toBe('Collapse to the side')

    await click('[data-side-panel-full]')
    expect(panel.state.full).toBe(false)
    expect($('[data-side-panel]').style.width).toBe('500px')
    expect($('[data-side-panel-handle]')).not.toBeNull()
  })

  it('reopens expanded when it was left expanded', () => {
    mount({ url: 'https://example.com/', full: true })
    expect($('[data-side-panel]').dataset.full).toBe('true')
  })

  it('closes', async () => {
    const { panel } = mount({ url: 'https://example.com/' })
    await click('[data-side-panel-close]')
    expect(panel.state.open).toBe(false)
  })

  it('shows a failed load with a way to retry', async () => {
    mount({ url: 'https://example.com/' })
    const guest = guests[0]

    fire(guest, 'fail', { code: -105, description: 'ERR_NAME_NOT_RESOLVED' })
    await nextTick()
    expect($('[data-side-panel-error]').textContent).toContain('ERR_NAME_NOT_RESOLVED')

    await click('[data-side-panel-retry]')
    expect(guest.reload).toHaveBeenCalled()
    expect($('[data-side-panel-error]')).toBeNull()
  })

  it('names the error code when the guest gives no description', async () => {
    mount({ url: 'https://example.com/' })
    fire(guests[0], 'fail', { code: -7 })
    await nextTick()
    expect($('[data-side-panel-error]').textContent).toContain('Error -7')
    expect($('[data-side-panel-error]').textContent).toContain('Open in browser')
  })

  it('opens a page the app asks for while it is already showing', async () => {
    const { panel } = mount({ url: 'https://example.com/' })
    panel.open('https://example.org/linked')
    await nextTick()
    expect(guests[0].loadURL).toHaveBeenCalledWith('https://example.org/linked')
    expect($('[data-side-panel-address]').value).toBe('https://example.org/linked')
  })

  describe('resizing', () => {
    function drag(fromX, toX) {
      const handle = $('[data-side-panel-handle]')
      handle.setPointerCapture = vi.fn()
      handle.dispatchEvent(new MouseEvent('pointerdown', { button: 0, clientX: fromX, bubbles: true }))
      return {
        handle,
        move: (x) => window.dispatchEvent(new MouseEvent('pointermove', { clientX: x })),
        end: () => window.dispatchEvent(new MouseEvent('pointerup')),
        toX,
      }
    }

    it('shows a grip on the edge before anyone hovers it', () => {
      mount()
      expect(el.querySelector('[data-side-panel-handle] [data-resize-grip]').className).toContain('bg-gray-300')
    })

    it('fills the room the main column leaves, until somebody drags it', async () => {
      mount()
      await nextTick()
      expect($('[data-side-panel]').style.width).toBe(`${1400 - MIN_MAIN}px`)
    })

    it('widens as the edge is dragged left, and lets the page ignore the pointer meanwhile', async () => {
      const { panel } = mount({ url: 'https://example.com/', width: 440 })
      const gesture = drag(1000, 900)
      await nextTick()
      expect(gesture.handle.setPointerCapture).toHaveBeenCalled()
      expect(guests[0].host.className).toContain('pointer-events-none')
      expect(guests[0].setDragging).toHaveBeenLastCalledWith(true)
      expect(el.querySelector('[data-side-panel-handle] [data-resize-grip]').className).toContain('bg-gray-500')

      gesture.move(900)
      await nextTick()
      expect(panel.state.width).toBe(540)
      expect($('[data-side-panel]').style.width).toBe(`${540}px`)

      gesture.end()
      await nextTick()
      expect(guests[0].host.className).not.toContain('pointer-events-none')
      expect(guests[0].setDragging).toHaveBeenLastCalledWith(false)
      // Moves after the drag ended change nothing.
      window.dispatchEvent(new MouseEvent('pointermove', { clientX: 100 }))
      expect(panel.state.width).toBe(540)
    })

    it('never narrower than its minimum', async () => {
      const { panel } = mount({ width: 440 })
      const gesture = drag(500, 0)
      gesture.move(1400)
      gesture.end()
      expect(panel.state.width).toBe(MIN_WIDTH)
    })

    it('ignores anything but the primary button', async () => {
      mount()
      const handle = $('[data-side-panel-handle]')
      handle.dispatchEvent(new MouseEvent('pointerdown', { button: 2, clientX: 500, bubbles: true }))
      await nextTick()
      expect(el.querySelector('[data-side-panel-handle] [data-resize-grip]').className).not.toContain('bg-gray-500')
    })

    it('goes back to filling the window on a double-click', async () => {
      const { panel } = mount({ width: 700 })
      $('[data-side-panel-handle]').dispatchEvent(new MouseEvent('dblclick', { bubbles: true }))
      await nextTick()
      expect(panel.state.width).toBeNull()
      expect($('[data-side-panel]').style.width).toBe(`${1400 - MIN_MAIN}px`)
    })

    it('gives way when the window becomes too narrow for it, without forgetting what was chosen', async () => {
      const { panel } = mount({ width: 900 })
      Object.defineProperty(el, 'clientWidth', { configurable: true, value: 1000 })
      window.dispatchEvent(new Event('resize'))
      await nextTick()
      expect($('[data-side-panel]').style.width).toBe('520px')
      expect(panel.state.width).toBe(900)
    })

    it('measures the window when the row has no width yet', async () => {
      mount({ width: 900 })
      Object.defineProperty(el, 'clientWidth', { configurable: true, value: 0 })
      window.dispatchEvent(new Event('resize'))
      await nextTick()
      expect($('[data-side-panel]').style.width).toBe(`${Math.max(MIN_WIDTH, Math.min(900, window.innerWidth - MIN_MAIN))}px`)
    })
  })

  describe('measuring the room it shares with the main column', () => {
    const widths = { MAIN: 900, ASIDE: 440 }
    let restore

    beforeEach(() => {
      const descriptor = Object.getOwnPropertyDescriptor(HTMLElement.prototype, 'offsetWidth')
      Object.defineProperty(HTMLElement.prototype, 'offsetWidth', { configurable: true, get() { return widths[this.tagName] ?? 0 } })
      restore = () => Object.defineProperty(HTMLElement.prototype, 'offsetWidth', descriptor)
    })

    afterEach(() => {
      restore()
      delete globalThis.ResizeObserver
    })

    function mountBesideMain() {
      localStorage.setItem(SIDE_PANEL_STORAGE_KEY, JSON.stringify({ open: true, width: null, page: '' }))
      resetSidePanelForTests()
      const observer = { targets: [], disconnect: vi.fn(), fire: null }
      globalThis.ResizeObserver = class {
        constructor(callback) { observer.fire = callback }
        observe(target) { observer.targets.push(target) }
        disconnect() { observer.disconnect() }
      }
      el = document.createElement('div')
      document.body.appendChild(el)
      app = createApp({ render: () => h('div', [h('main'), h(SidePanel, { bridge: { guest: 'fake' } })]) })
      app.mount(el)
      return observer
    }

    it('counts the main column and itself, never the sidebar beside them', async () => {
      mountBesideMain()
      await nextTick()
      expect($('[data-side-panel]').style.width).toBe(`${900 + 440 - MIN_MAIN}px`)
    })

    it('follows the main column as the sidebar collapses, and stops when it closes', async () => {
      const observer = mountBesideMain()
      expect(observer.targets.map((t) => t.tagName)).toEqual(['MAIN'])

      widths.MAIN = 1092
      observer.fire()
      await nextTick()
      expect($('[data-side-panel]').style.width).toBe(`${1092 + 440 - MIN_MAIN}px`)
      widths.MAIN = 900

      app.unmount()
      app = null
      expect(observer.disconnect).toHaveBeenCalledOnce()
    })
  })

  it('reaches the shell bridge by default', async () => {
    window.agentrq = { sidePanel: { guest: 'fake', openExternal: vi.fn() } }
    guests = []
    localStorage.setItem(SIDE_PANEL_STORAGE_KEY, JSON.stringify({ open: true, width: 440, page: 'https://example.com/' }))
    resetSidePanelForTests()
    el = document.createElement('div')
    document.body.appendChild(el)
    app = createApp({ render: () => h(SidePanel) })
    app.mount(el)
    expect(guests[0].url).toBe('https://example.com/')
    await click('[data-side-panel-external]')
    expect(window.agentrq.sidePanel.openExternal).toHaveBeenCalledWith('https://example.com/')
    delete window.agentrq
  })

  describe('finding in the page', () => {
    function findBridge() {
      let onFind = null
      const stop = vi.fn()
      const bridge = { openExternal: vi.fn(), onFind: vi.fn((cb) => { onFind = cb; return stop }) }
      return { bridge, stop, press: async () => { await onFind(); await nextTick() } }
    }

    async function find(text) {
      const input = $('[data-side-panel-find-input]')
      input.value = text
      input.dispatchEvent(new Event('input'))
      await nextTick()
    }

    const key = (target, fields) => target.dispatchEvent(new KeyboardEvent('keydown', { bubbles: true, cancelable: true, ...fields }))

    it('opens the find bar when the shell says Cmd/Ctrl+F was pressed in the page', async () => {
      const { bridge, press } = findBridge()
      mount({ url: 'https://example.com/', bridge })
      expect($('[data-side-panel-find]')).toBeNull()

      await press()
      expect($('[data-side-panel-find]')).not.toBeNull()
      expect(document.activeElement).toBe($('[data-side-panel-find-input]'))
    })

    it('searches as it is typed, and steps through the matches', async () => {
      const { bridge, press } = findBridge()
      mount({ url: 'https://example.com/', bridge })
      const guest = guests[0]
      await press()
      expect($('[data-side-panel-find-next]').disabled).toBe(true)

      await find('agent')
      expect(guest.findInPage).toHaveBeenLastCalledWith('agent', { findNext: true })
      fire(guest, 'found', { active: 1, total: 4 })
      await nextTick()
      expect($('[data-side-panel-find-count]').textContent).toBe('1/4')

      await click('[data-side-panel-find-next]')
      expect(guest.findInPage).toHaveBeenLastCalledWith('agent', { forward: true, findNext: false })
      await click('[data-side-panel-find-previous]')
      expect(guest.findInPage).toHaveBeenLastCalledWith('agent', { forward: false, findNext: false })

      key($('[data-side-panel-find-input]'), { key: 'Enter' })
      expect(guest.findInPage).toHaveBeenLastCalledWith('agent', { forward: true, findNext: false })
      key($('[data-side-panel-find-input]'), { key: 'Enter', shiftKey: true })
      expect(guest.findInPage).toHaveBeenLastCalledWith('agent', { forward: false, findNext: false })
    })

    it('counts no matches as 0/0, and none once the page navigates away', async () => {
      const { bridge, press } = findBridge()
      mount({ url: 'https://example.com/', bridge })
      const guest = guests[0]
      await press()
      await find('agent')
      fire(guest, 'found', { active: 0, total: 0 })
      await nextTick()
      expect($('[data-side-panel-find-count]').textContent).toBe('0/0')

      fire(guest, 'found', { active: 2, total: 3 })
      fire(guest, 'navigate', { url: 'https://example.com/next', inPage: false })
      await nextTick()
      expect($('[data-side-panel-find-count]').textContent).toBe('0/0')
    })

    it('clears the highlights when the text is emptied, and steps nowhere', async () => {
      const { bridge, press } = findBridge()
      mount({ url: 'https://example.com/', bridge })
      const guest = guests[0]
      await press()
      await find('agent')
      fire(guest, 'found', { active: 1, total: 2 })
      await find('')

      expect(guest.stopFindInPage).toHaveBeenCalledWith('clearSelection')
      expect($('[data-side-panel-find-count]').textContent).toBe('')
      guest.findInPage.mockClear()
      key($('[data-side-panel-find-input]'), { key: 'Enter' })
      expect(guest.findInPage).not.toHaveBeenCalled()
    })

    it('closes with Escape or its button, leaving the match selected and the page focused', async () => {
      const { bridge, press } = findBridge()
      mount({ url: 'https://example.com/', bridge })
      const guest = guests[0]
      await press()
      key($('[data-side-panel-find-input]'), { key: 'Escape' })
      await nextTick()
      expect($('[data-side-panel-find]')).toBeNull()
      expect(guest.stopFindInPage).toHaveBeenCalledWith('keepSelection')
      expect(guest.focus).toHaveBeenCalled()

      await press()
      await click('[data-side-panel-find-close]')
      expect($('[data-side-panel-find]')).toBeNull()
    })

    it('searches again for the text it kept when it is reopened', async () => {
      const { bridge, press } = findBridge()
      mount({ url: 'https://example.com/', bridge })
      const guest = guests[0]
      await press()
      await find('agent')
      await click('[data-side-panel-find-close]')
      guest.findInPage.mockClear()

      await press()
      expect($('[data-side-panel-find-input]').value).toBe('agent')
      expect(guest.findInPage).toHaveBeenCalledWith('agent', { findNext: true })
    })

    it('opens on Cmd/Ctrl+F in the panel itself, and not on another key', async () => {
      mount({ url: 'https://example.com/' })
      const address = $('[data-side-panel-address]')

      key(address, { key: 'f', shiftKey: true, metaKey: true })
      key(address, { key: 'f', altKey: true, ctrlKey: true })
      key(address, { key: 'f', metaKey: true, ctrlKey: true })
      key(address, { key: 'g', metaKey: true })
      key(address, { key: 'f' })
      await nextTick()
      expect($('[data-side-panel-find]')).toBeNull()

      const event = new KeyboardEvent('keydown', { key: 'F', ctrlKey: true, bubbles: true, cancelable: true })
      address.dispatchEvent(event)
      await nextTick()
      expect(event.defaultPrevented).toBe(true)
      expect($('[data-side-panel-find]')).not.toBeNull()
    })

    it('has nothing to find with no page, or a page that failed to load', async () => {
      const { bridge, press } = findBridge()
      mount({ bridge })
      await press()
      expect($('[data-side-panel-find]')).toBeNull()

      $('[data-side-panel-address]').value = 'https://example.com/'
      await type('https://example.com/')
      fire(guests[0], 'fail', { code: -105, description: 'Not found' })
      await nextTick()
      await press()
      expect($('[data-side-panel-find]')).toBeNull()
    })

    it('stops listening for the shortcut when it goes away', () => {
      const { bridge, stop } = findBridge()
      mount({ url: 'https://example.com/', bridge })
      app.unmount()
      app = null
      expect(stop).toHaveBeenCalled()
    })
  })

  describe('asking before a page uses something', () => {
    /** The shell's side of the permission bridge, driven by the test. */
    function permissionBridge(initialSites = []) {
      let sites = initialSites
      const listeners = { request: null, settled: null }
      const bridge = {
        openExternal: vi.fn(),
        onPermissionRequest: vi.fn((cb) => { listeners.request = cb; return vi.fn() }),
        onPermissionSettled: vi.fn((cb) => { listeners.settled = cb; return vi.fn() }),
        answerPermission: vi.fn(async () => true),
        permissions: vi.fn(async () => sites),
        removePermission: vi.fn(async (origin, permission) => {
          sites = sites
            .map((site) => site.origin !== origin ? site : { ...site, permissions: permission ? site.permissions.filter((p) => p.permission !== permission) : [] })
            .filter((site) => site.permissions.length)
          return sites
        }),
        setSites: (next) => { sites = next },
      }
      return { bridge, listeners }
    }

    const settle = () => new Promise((r) => setTimeout(r, 0))

    it('shows the question under the toolbar, and sends the answer', async () => {
      const { bridge, listeners } = permissionBridge()
      mount({ url: 'https://meet.example/room', bridge })
      listeners.request({ id: 3, guestId: 1, origin: 'https://meet.example', permissions: ['camera', 'microphone'] })
      await nextTick()

      const bar = $('[data-side-panel-permission]')
      expect(bar.textContent).toContain('meet.example wants to use your camera and microphone')
      expect(bar.getAttribute('aria-label')).toBe('meet.example wants to use your camera and microphone')

      bridge.setSites([{ origin: 'https://meet.example', permissions: [{ permission: 'camera', decision: 'allow' }] }])
      await click('[data-side-panel-permission-allow]')
      await settle()
      expect(bridge.answerPermission).toHaveBeenCalledWith(3, 'allow')
      expect($('[data-side-panel-permission]')).toBeNull()
      // The shield lights for a site that now has something remembered.
      expect($('[data-side-panel-permissions-toggle]').title).toBe('Site permissions · this site has some')
    })

    it('sends a Block', async () => {
      const { bridge, listeners } = permissionBridge()
      mount({ url: 'https://maps.example/', bridge })
      listeners.request({ id: 4, guestId: 1, origin: 'https://maps.example', permissions: ['geolocation'] })
      await nextTick()
      await click('[data-side-panel-permission-block]')
      expect(bridge.answerPermission).toHaveBeenCalledWith(4, 'block')
    })

    it('takes the bar down when the shell settles the question without it', async () => {
      const { bridge, listeners } = permissionBridge()
      mount({ url: 'https://meet.example/', bridge })
      listeners.request({ id: 5, guestId: 1, origin: 'https://meet.example', permissions: ['notifications'] })
      await nextTick()

      listeners.settled(99)
      await nextTick()
      expect($('[data-side-panel-permission]')).not.toBeNull()

      listeners.settled(5)
      await nextTick()
      expect($('[data-side-panel-permission]')).toBeNull()
    })

    it('lists what every site was answered, and takes a decision back', async () => {
      const { bridge } = permissionBridge([
        { origin: 'https://meet.example', permissions: [{ permission: 'camera', decision: 'allow' }, { permission: 'microphone', decision: 'block' }] },
        { origin: 'agentrq-ext://notes', permissions: [{ permission: 'notifications', decision: 'allow' }] },
      ])
      mount({ url: 'https://elsewhere.example/', bridge })
      await settle()
      expect($('[data-side-panel-permissions-toggle]').title).toBe('Site permissions')

      await click('[data-side-panel-permissions-toggle]')
      await settle()
      const list = $('[data-site-permissions]')
      expect([...list.querySelectorAll('[data-site] p')].map((p) => p.textContent.trim())).toEqual(['meet.example', 'The notes extension'])
      expect(list.querySelector('[data-site-permission]').textContent).toContain('Camera')
      expect(list.querySelector('[data-site-permission]').textContent).toContain('Allowed')
      expect(list.querySelectorAll('[data-site-permission]')[1].textContent).toContain('Blocked')

      list.querySelector('[data-site-remove]').click()
      await settle()
      expect(bridge.removePermission).toHaveBeenCalledWith('https://meet.example', 'camera')
      expect($('[data-site-permissions]').querySelectorAll('[data-site-permission]')).toHaveLength(2)

      $('[data-site-remove-all]').click()
      await settle()
      expect(bridge.removePermission).toHaveBeenLastCalledWith('https://meet.example', undefined)

      $('[data-site-remove-all]').click()
      await settle()
      expect($('[data-site-permissions-empty]').textContent).toContain('No site has asked for anything yet.')

      await click('[data-site-permissions-close]')
      expect($('[data-site-permissions]')).toBeNull()
    })

    it('opens and closes the list from the shield', async () => {
      const { bridge } = permissionBridge()
      mount({ bridge })
      await click('[data-side-panel-permissions-toggle]')
      expect($('[data-site-permissions]')).not.toBeNull()
      await click('[data-side-panel-permissions-toggle]')
      expect($('[data-site-permissions]')).toBeNull()
    })

    it('stops listening when it closes', async () => {
      const { bridge } = permissionBridge()
      mount({ bridge })
      const stopRequest = bridge.onPermissionRequest.mock.results[0].value
      const stopSettled = bridge.onPermissionSettled.mock.results[0].value
      app.unmount()
      app = null
      expect(stopRequest).toHaveBeenCalled()
      expect(stopSettled).toHaveBeenCalled()
    })

    it('copes with a shell that has no permissions bridge', async () => {
      mount({ bridge: {}, url: 'https://meet.example/' })
      await settle()
      await click('[data-side-panel-permissions-toggle]')
      await settle()
      expect($('[data-site-permissions-empty]')).not.toBeNull()
      $('[data-site-remove-all]')?.click()
    })

    it('copes with no bridge at all', async () => {
      mount({ bridge: null })
      await settle()
      await click('[data-side-panel-permissions-toggle]')
      expect($('[data-site-permissions-empty]')).not.toBeNull()
    })
  })

  describe('extension pages', () => {
    const PAGES = [
      { owner: 'notes', extension: 'Notes', id: 'board', label: 'Board', url: 'agentrq-ext://notes/panel/index.html' },
      { owner: 'digest', extension: 'Digest', id: 'today', label: 'Today', url: 'agentrq-ext://digest/panel/today.html' },
    ]
    const settle = () => new Promise((r) => setTimeout(r, 0))

    it('lists the installed extensions’ pages and opens one', async () => {
      mount({ bridge: { pages: async () => PAGES } })
      await settle()
      await click('[data-side-panel-pages-toggle]')
      const items = [...el.querySelectorAll('[data-side-panel-page]')]
      expect(items.map((item) => [...item.querySelectorAll('span')].map((span) => span.textContent.trim()))).toEqual([['Board', 'Notes'], ['Today', 'Digest']])

      items[1].click()
      await nextTick()
      expect(guests[0].url).toBe('agentrq-ext://digest/panel/today.html')
      expect($('[data-side-panel-pages]')).toBeNull()
      // Named beside the address, by the name it was installed as.
      expect($('[data-side-panel-extension]').textContent.trim()).toBe('Digest')
    })

    it('offers no menu when nothing installed has a page', async () => {
      mount({ bridge: { pages: async () => [] } })
      await settle()
      expect($('[data-side-panel-pages-toggle]')).toBeNull()
    })

    it('names an extension page even when its extension is not in the list', async () => {
      mount({ url: 'agentrq-ext://gone/panel/index.html', bridge: {} })
      await settle()
      expect($('[data-side-panel-extension]').textContent.trim()).toBe('gone')
    })

    it('names nothing for a web page', async () => {
      mount({ url: 'https://example.com/', bridge: { pages: async () => PAGES } })
      await settle()
      expect($('[data-side-panel-extension]')).toBeNull()
    })
  })
})

