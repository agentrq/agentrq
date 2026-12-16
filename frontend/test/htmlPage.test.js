// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * An HTML file shown in a sandbox: the two frames, what their policy allows,
 * and how the file's bytes get in.
 */
import { afterEach, describe, expect, it, vi } from 'vitest'
import { createApp, nextTick } from 'vue'
import { HTML_PAGE_CSP, followInPage, framedHtml, htmlPageDocument } from '../src/drawers/htmlPage'
import { isBuiltInDrawer } from '../src/drawers/builtIn'
import { isHtmlFile } from '../src/composables/useAttachmentDownload'
import HtmlPageFrame from '../src/components/HtmlPageFrame.vue'

const settle = () => new Promise((resolve) => setTimeout(resolve, 0))

describe('isHtmlFile', () => {
  it.each([
    [{ mimeType: 'text/html' }, true],
    [{ mimeType: ' Text/HTML; charset=utf-8' }, true],
    [{ mimeType: '', filename: 'report.HTML' }, true],
    [{ mimeType: 'application/octet-stream', filename: 'report.htm' }, true],
    [{ mimeType: 'application/octet-stream', filename: 'report.bin' }, false],
    [{ mimeType: 'text/plain', filename: 'report.html' }, false],
    [{}, false],
    [null, false],
  ])('%o is %s', (att, want) => expect(isHtmlFile(att)).toBe(want))
})

describe('the frame document', () => {
  it('carries its own policy, which allows no network', () => {
    expect(htmlPageDocument()).toContain(`content="${HTML_PAGE_CSP}"`)
    expect(HTML_PAGE_CSP).toContain("default-src 'none'")
    expect(HTML_PAGE_CSP).not.toMatch(/https?:|\*|'self'|connect-src|frame-src/)
  })

  // With allow-same-origin the file would run on the app's origin.
  it('frames the file with scripts and nothing else', () => {
    expect(htmlPageDocument()).toContain("setAttribute('sandbox', 'allow-scripts')")
    expect(htmlPageDocument()).not.toContain('allow-same-origin')
  })

  it('is no drawer, so an html fence in a message stays code', () => {
    expect(isBuiltInDrawer('html')).toBe(false)
  })
})

describe('a link in the file', () => {
  const click = (html, selector) => {
    document.body.innerHTML = html
    const event = { target: document.querySelector(selector), preventDefault: vi.fn() }
    followInPage(event)
    return event.preventDefault
  }
  afterEach(() => { document.body.innerHTML = '' })

  it('scrolls to a place in the page', () => {
    const scrollIntoView = vi.fn()
    Element.prototype.scrollIntoView = scrollIntoView
    expect(click('<a href="#a%20b"><b>Go</b></a><h2 id="a b">There</h2>', 'b')).toHaveBeenCalled()
    expect(scrollIntoView.mock.contexts).toEqual([document.querySelector('h2')])
    delete Element.prototype.scrollIntoView
  })

  it('goes nowhere else', () => {
    expect(click('<a href="https://example.com">Out</a>', 'a')).toHaveBeenCalled()
    expect(click('<a href="#missing">Gone</a>', 'a')).toHaveBeenCalled()
  })

  it('leaves other clicks alone', () => {
    expect(click('<button>Run</button>', 'button')).not.toHaveBeenCalled()
    const preventDefault = vi.fn()
    followInPage({ target: document, preventDefault })
    expect(preventDefault).not.toHaveBeenCalled()
  })

  it('is handled by a script after the file, which keeps its doctype first', () => {
    const html = framedHtml('<!doctype html><p>Hi</p>')
    expect(html.startsWith('<!doctype html><p>Hi</p><script>')).toBe(true)
    expect(html).toContain('preventDefault')
  })
})

describe('HtmlPageFrame', () => {
  let app
  let el
  const mount = async (answer) => {
    vi.stubGlobal('fetch', vi.fn(answer))
    el = document.createElement('div')
    document.body.append(el)
    app = createApp(HtmlPageFrame, { src: '/api/v1/file' })
    app.mount(el)
    await nextTick()
    return el.querySelector('iframe')
  }
  const say = (source, data) => window.dispatchEvent(Object.assign(new Event('message'), { source, data }))

  afterEach(() => {
    app.unmount()
    el.remove()
    vi.unstubAllGlobals()
  })

  it('posts the file to its sandboxed frame once that asks', async () => {
    const frame = await mount(async () => ({ ok: true, text: async () => '<p>Report</p>' }))
    expect(fetch).toHaveBeenCalledWith('/api/v1/file')
    expect(frame.getAttribute('sandbox')).toBe('allow-scripts')
    expect(frame.getAttribute('src')).toBe('/drawers/html.html')
    const post = vi.spyOn(frame.contentWindow, 'postMessage').mockImplementation(() => {})

    say(window, { type: 'ready' })
    say(frame.contentWindow, { type: 'drawn', height: 4 })
    await settle()
    expect(post).not.toHaveBeenCalled()

    say(frame.contentWindow, { type: 'ready' })
    await settle()
    expect(post).toHaveBeenCalledWith({ type: 'draw', html: framedHtml('<p>Report</p>') }, '*')
  })

  it('says so when the file cannot be read', async () => {
    const frame = await mount(async () => ({ ok: false, status: 404 }))
    const post = vi.spyOn(frame.contentWindow, 'postMessage').mockImplementation(() => {})
    say(frame.contentWindow, { type: 'ready' })
    await settle()
    expect(post).not.toHaveBeenCalled()
    expect(el.querySelector('[role=alert]').textContent).toBe('Could not load this file.')
    expect(el.querySelector('iframe')).toBeNull()
  })
})
