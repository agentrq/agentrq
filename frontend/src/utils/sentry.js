// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

import { API_BASE_URL, apiFetch } from '../api'
import { namePageAccount } from './pageAccount'
import { isReloadingForStaleChunk } from './staleChunk'

/**
 * Reports a signed-in user's errors to Sentry when the server says so:
 * GET /sentry names the DSN, or is null when off, and then no SDK is loaded. Events are posted to that
 * same route, which relays them: the desktop app's CSP lets the page reach no
 * other origin. Resolves whether it started; it never throws, as the app runs
 * the same without it. Only exceptions are sent: no sessions (one per page
 * load), and no tracing or replay, which are off unless asked for; nor a
 * missing lazy file the tab is already reloading for.
 */
export async function startSentry(app, { load = () => import('@sentry/vue') } = {}) {
  try {
    const res = await apiFetch(`${API_BASE_URL}/sentry`)
    if (!res.ok) return false
    const cfg = await res.json()
    if (!cfg?.dsn) return false
    const Sentry = await load()
    Sentry.init({
      app,
      dsn: cfg.dsn,
      environment: cfg.environment,
      release: __APP_VERSION__,
      tunnel: `${API_BASE_URL}/sentry`,
      // Named, but on its own: a relay Sentry refuses must not hold the app's calls back.
    transport: (options) => Sentry.makeFetchTransport(options, namePageAccount((input, init) => fetch(input, init), API_BASE_URL)),
      integrations: (defaults) => defaults.filter((i) => i.name !== 'BrowserSession'),
      beforeSend: (event, hint) => (isReloadingForStaleChunk(hint.originalException) ? null : event),
    })
    return true
  } catch {
    return false
  }
}
