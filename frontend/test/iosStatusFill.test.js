// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

// @vitest-environment node

import { readFileSync } from 'node:fs'
import { resolve } from 'node:path'
import { describe, expect, it } from 'vitest'
import { JSDOM } from 'jsdom'

const html = readFileSync(resolve(__dirname, '../index.html'), 'utf-8')
const css = readFileSync(resolve(__dirname, '../src/style.css'), 'utf-8')

const rule = (selector) => {
  const start = css.indexOf(`${selector} {`)
  expect(start, selector).toBeGreaterThan(-1)
  return css.slice(start, css.indexOf('}', start))
}

// WebKit hides the status-bar blur only for a fixed box it hit-tests 4px down
// at the top centre: at least 90% wide, over 10px tall so its colour is read
// from CSS, and visible (it has a background colour).
describe('the strip that stops the iOS status-bar blur', () => {
  it('is in the HTML, ahead of the app, so it is there on the first paint', () => {
    const body = new JSDOM(html).window.document.body
    const strip = body.firstElementChild
    expect(strip.className).toBe('ios-status-fill')
    expect(strip.getAttribute('aria-hidden')).toBe('true')
    expect(strip.nextElementSibling.id).toBe('app')
  })

  it('is fixed full width at the top, above everything, and never takes a tap', () => {
    const r = rule('.ios-status-fill')
    for (const decl of ['position: fixed;', 'top: 0;', 'left: 0;', 'right: 0;', 'height: 11px;', 'z-index: 2147483647;', 'pointer-events: none;']) {
      expect(r).toContain(decl)
    }
  })

  it('declares the colour under the bar but paints nothing', () => {
    const r = rule('.ios-status-fill')
    expect(r).toContain('-webkit-background-clip: text;')
    expect(r).toContain('background-clip: text;')
    expect(r).not.toMatch(/backdrop-filter|opacity|visibility/)
  })

  it('takes the colour of the page under the status bar in every theme and width', () => {
    // The same colours the body and the phone page card use (earlyTheme.test.js).
    expect(rule('.ios-status-fill')).toContain('background-color: var(--color-white);')
    expect(css).toMatch(/@media \(min-width: 768px\) \{\s*\.ios-status-fill \{ background-color: var\(--color-zinc-100\); \}/)
    expect(css).toContain('.dark .ios-status-fill { background-color: var(--color-zinc-950); }')
  })

  it('keeps the status-bar style that leaves a strip for iOS to fill', () => {
    // black-translucent runs the page under the status bar, and the blur stays.
    expect(html).toContain('<meta name="apple-mobile-web-app-status-bar-style" content="default" />')
    expect(html).not.toContain('black-translucent')
  })
})
