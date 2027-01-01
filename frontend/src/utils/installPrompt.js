// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

// What the account menu's "Install app" does. A computer is offered the native
// desktop app, by the command that installs it. A phone has no native app, so
// it gets the browser's own install: Chrome offers it through
// `beforeinstallprompt`, kept here for the menu, and never fires it inside the
// installed app.

import { ref } from 'vue'

import { isAppleMobile, isHomeScreenApp } from './iosHomeScreen'

// As in docs/DESKTOP.md. Each quits a running AgentRQ, so it updates one too.
export const INSTALL_COMMANDS = {
  unix: 'curl -fsSL https://agentrq.com/install.sh | sh -s -- --quit',
  windows: "$env:AGENTRQ_QUIT = '1'; irm https://agentrq.com/install.ps1 | iex",
}

// Which of the commands this computer runs; '' where there is no native app:
// a phone, a tablet or a Chromebook.
export function desktopInstallOs(nav = window.navigator) {
  if (isAppleMobile(nav) || /Android|CrOS|Mobile/.test(nav.userAgent)) return ''
  if (/Windows/.test(nav.userAgent)) return 'windows'
  return /Macintosh|Linux/.test(nav.userAgent) ? 'unix' : ''
}

let deferred = null

export const canInstall = ref(false)

function hold(event) {
  deferred = event
  canInstall.value = event !== null
}

// Called before mount: Chrome can fire the event before the app renders.
export function captureInstallPrompt(win = window) {
  if (isHomeScreenApp(win)) return
  win.addEventListener('beforeinstallprompt', (event) => {
    event.preventDefault()
    hold(event)
  })
  win.addEventListener('appinstalled', () => hold(null))
}

// A prompt can be shown once, so the event is spent whatever the answer.
export async function promptInstall() {
  const event = deferred
  if (!event) return
  hold(null)
  await event.prompt()
}
