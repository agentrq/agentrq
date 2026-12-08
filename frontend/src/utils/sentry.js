// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

import { API_BASE_URL } from '../api'
import { isReloadingForStaleChunk } from './staleChunk'

/**
 * Reports a signed-in user's errors to Sentry when the server says so:
 * GET /sentry names the DSN, or is null when off, and then no SDK is loaded. Events are posted to that
 * same route, which relays them: the desktop app's CSP lets the page reach no
 * other origin. Resolves whether it started; it never throws, as the app runs
 * the same without it. Only exceptions are sent: no sessions (one per page
 * load), and no tracing or replay, which are off unless asked for; nor a
 * missing lazy file the tab is already reloading for. A secret request's
 * token never leaves: its page's URL and API calls read `:token`.
 */
export async function startSentry(app, { load = () => import('@sentry/vue') } = {}) {
  try {
    const res = await fetch(`${API_BASE_URL}/sentry`)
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
      integrations: (defaults) => defaults.filter((i) => i.name !== 'BrowserSession'),
      beforeSend: (event, hint) => (isReloadingForStaleChunk(hint.originalException) ? null : withoutTokens(event)),
      beforeBreadcrumb: withoutTokens,
    })
    return true
  } catch {
    return false
  }
}

// A secret request's link and its API route, up to the token they carry.
const TOKEN_PATH = /(\/secrets\/request\/|\/secret-requests\/)[^/?#\s"'\\]+/g

/** `value` with every secret request's token read `:token`, changed in place. */
export function withoutTokens(value) {
  if (typeof value === 'string') return value.replace(TOKEN_PATH, '$1:token')
  if (value && typeof value === 'object') {
    for (const k of Object.keys(value)) value[k] = withoutTokens(value[k])
  }
  return value
}
