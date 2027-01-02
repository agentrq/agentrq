// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

import { describe, it, expect, vi, beforeEach } from 'vitest'
import { readFileSync } from 'node:fs'
import { resolve } from 'node:path'

import { INSTALL_COMMANDS, canInstall, captureInstallPrompt, desktopInstallOs, promptInstall } from '../src/utils/installPrompt'

function fakeWindow({ standalone = false } = {}) {
  const target = new EventTarget()
  target.navigator = {}
  target.matchMedia = () => ({ matches: standalone })
  return target
}

function installEvent() {
  const event = new Event('beforeinstallprompt', { cancelable: true })
  event.prompt = vi.fn(async () => {})
  return event
}

describe('installPrompt', () => {
  let win
  beforeEach(() => {
    win = fakeWindow()
    captureInstallPrompt(win)
    win.dispatchEvent(new Event('appinstalled'))
  })

  it('keeps the browser prompt for the menu instead of letting it show', () => {
    const event = installEvent()
    win.dispatchEvent(event)
    expect(event.defaultPrevented).toBe(true)
    expect(canInstall.value).toBe(true)
  })

  it('shows the prompt once, then hides the menu item', async () => {
    const event = installEvent()
    win.dispatchEvent(event)
    await promptInstall()
    expect(event.prompt).toHaveBeenCalledTimes(1)
    expect(canInstall.value).toBe(false)
    await promptInstall()
    expect(event.prompt).toHaveBeenCalledTimes(1)
  })

  it('hides the menu item once the app is installed', () => {
    win.dispatchEvent(installEvent())
    win.dispatchEvent(new Event('appinstalled'))
    expect(canInstall.value).toBe(false)
  })

  it('listens for nothing inside the installed app', () => {
    const installed = fakeWindow({ standalone: true })
    captureInstallPrompt(installed)
    const event = installEvent()
    installed.dispatchEvent(event)
    expect(event.defaultPrevented).toBe(false)
    expect(canInstall.value).toBe(false)
  })

  it('tells a computer, which has a native app, from a phone or tablet', () => {
    const os = (userAgent, rest = {}) => desktopInstallOs({ userAgent, ...rest })
    const MAC = 'Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7)'
    expect(os(MAC, { platform: 'MacIntel', maxTouchPoints: 0 })).toBe('unix')
    expect(os('Mozilla/5.0 (X11; Linux x86_64)')).toBe('unix')
    expect(os('Mozilla/5.0 (Windows NT 10.0; Win64; x64)')).toBe('windows')
    // An iPad says it is a Mac.
    expect(os(MAC, { platform: 'MacIntel', maxTouchPoints: 5 })).toBe('')
    expect(os('Mozilla/5.0 (iPhone; CPU iPhone OS 18_0 like Mac OS X)')).toBe('')
    expect(os('Mozilla/5.0 (Linux; Android 15; Pixel 9) Mobile')).toBe('')
    expect(os('Mozilla/5.0 (X11; CrOS x86_64 14541.0.0)')).toBe('')
    expect(os('Something else')).toBe('')
  })

  it('reads this browser when given none', () => {
    vi.stubGlobal('navigator', { userAgent: 'Windows NT 10.0' })
    expect(desktopInstallOs()).toBe('windows')
    vi.unstubAllGlobals()
  })

  it('offers the commands the docs give', () => {
    const docs = readFileSync(resolve(__dirname, '../../docs/DESKTOP.md'), 'utf-8')
    for (const command of Object.values(INSTALL_COMMANDS)) expect(docs).toContain(`\n${command}\n`)
  })

  it('is offered only in the web build, from the account menu', () => {
    const app = readFileSync(resolve(__dirname, '../src/App.vue'), 'utf-8')
    expect(app).toMatch(/v-if="platformStore\.isWeb && \(installOs \|\| canInstall\)" @click="installApp"/)
    expect(app).toMatch(/if \(installOs\) openOverlay\('install'\)\n\s*else promptInstall\(\)/)
    const main = readFileSync(resolve(__dirname, '../src/main.js'), 'utf-8')
    expect(main).toMatch(/captureInstallPrompt\(\)\n[\s\S]*app\.mount/)
  })
})
