// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * Where the login page sends a person back to once they are signed in: the
 * `redirect_url` an MCP client's authorize step put on it, so a sign-in with
 * any provider returns to the consent page.
 *
 * Only an address on this same origin, or an http(s) one whose host is exactly
 * one of the server's `allowedRedirectDomains`, is kept; anything else is null,
 * so the page cannot be used to bounce someone to another site. The backend
 * checks the provider logins' copy again.
 *
 * @param {unknown} raw the `redirect_url` query value
 * @param {string} origin this page's origin
 * @param {string[]} [allowedDomains] from the server's auth config
 * @returns {string|null}
 */
export function loginRedirect(raw, origin, allowedDomains = []) {
  if (typeof raw !== 'string' || raw === '') return null
  let target
  try {
    target = new URL(raw, origin)
  } catch {
    return null
  }
  if (target.origin === origin) return target.href
  const web = target.protocol === 'https:' || target.protocol === 'http:'
  const allowed = allowedDomains.some((d) => d.toLowerCase() === target.host)
  return web && allowed ? target.href : null
}

/**
 * A provider's login route, carrying the return address when there is one, and
 * the region to make an account in when the person is signing up.
 *
 * @param {string} route e.g. `/api/v1/auth/github/login`
 * @param {string|null} redirect from {@link loginRedirect}
 * @param {string} [region] the id of this server's region
 */
export function providerLoginUrl(route, redirect, region = '') {
  const query = [
    redirect && `redirect_url=${encodeURIComponent(redirect)}`,
    region && `region=${encodeURIComponent(region)}`,
  ].filter(Boolean).join('&')
  return query ? `${route}?${query}` : route
}

/** The code the app itself sends someone to the login page with, when the server cannot tell who is signed in. */
export const SIGN_IN_UNAVAILABLE = 'signInUnavailable'

/**
 * What the login page says when the server sent a provider sign-in back to
 * it with `?error=<code>`. Only these fixed codes have a message; anything
 * else shows nothing, so a crafted link cannot put its own words on the page.
 */
const LOGIN_ERRORS = {
  adminNotAllowed: 'This account is not an admin of this server. Ask its superadmin to add you.',
  adminOidcOff: 'Signing in with a provider is off on this server.',
  adminSignInFailed: "The sign-in provider didn't confirm who you are. Try again.",
  adminStateExpired: "This sign-in can't be finished: it took too long, or wasn't started on this page. Start again.",
  githubEmailUnverified: 'Verify an email address on GitHub, then sign in again.',
  googleEmailUnverified: 'Verify your email address with Google, then sign in again.',
  licenseUserLimit: "This server's license has no room for another account. Ask the server's admin.",
  oauth2EmailUnverified: 'Verify your email address with the sign-in provider, then sign in again.',
  signInExpired: "This sign-in can't be finished: it took too long, or wasn't started on this page. Start again.",
  signInFailed: 'Sign-in failed. Try again.',
  [SIGN_IN_UNAVAILABLE]: "The server can't check who is signed in right now. You may still be signed in.",
}

/** The code for someone with no account in this region, which the page answers with links rather than a line. */
export const NO_ACCOUNT_IN_REGION = 'noAccountInRegion'

/** The code for someone with no account on a server that takes no new ones, which the page answers with where to sign up instead. */
export const SIGN_UPS_OFF = 'signUpsOff'

/**
 * @param {unknown} code the `error` query value
 * @returns {string} the message, or '' for an unknown code
 */
export function loginErrorMessage(code) {
  return typeof code === 'string' && Object.hasOwn(LOGIN_ERRORS, code) ? LOGIN_ERRORS[code] : ''
}
