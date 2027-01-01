// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * The regions a person can choose on the sign-in pages, each a separate server
 * with accounts of its own, read from `/auth/config`.
 *
 * @typedef {{ id: string, name: string, appUrl: string }} Region
 */

/**
 * The regions that can be opened from here: this one, and each other with an
 * address. Empty when the server has none.
 *
 * @param {{ regions?: Region[], region?: string }} config
 * @returns {{ current: Region|null, all: Region[], others: Region[] }}
 */
export function readRegions(config) {
  const list = Array.isArray(config?.regions) ? config.regions : []
  const current = list.find((r) => r.id === config.region) ?? null
  if (!current) return { current: null, all: [], others: [] }
  const all = list.filter((r) => r === current || r.appUrl)
  return { current, all, others: all.filter((r) => r !== current) }
}

/**
 * The region this browser last signed up or in to: a hint every region's
 * server leaves on the domain. Anyone can write it, so it only preselects. A
 * parent domain's servers leave theirs here too, so the first that names one of
 * `regions` counts.
 *
 * @param {Region[]} regions those offered here
 * @param {string} [cookies]
 * @returns {string} its id, or ''
 */
export function lastRegion(regions, cookies = document.cookie) {
  const hints = cookies.matchAll(/(?:^|;\s*)agentrq_region=([a-z0-9-]+)/g)
  return [...hints].map((m) => m[1]).find((id) => regions.some((r) => r.id === id)) ?? ''
}

/**
 * The origins a link to a page of this server may start with: the one the app
 * talks to first, then every one the server says its web app is served at
 * (the region's and, in the home region, the one with no region). Never
 * another region's, whose accounts are not this one's.
 *
 * @param {string} serverOrigin from `serverOrigin()`
 * @param {{ appOrigins?: string[] }|null} [user] from `fetchUser()`
 * @returns {string[]}
 */
export function ownOrigins(serverOrigin, user) {
  const listed = Array.isArray(user?.appOrigins) ? user.appOrigins : []
  return [...new Set([serverOrigin, ...listed].filter(Boolean))]
}

/**
 * The origin a machine is enrolled with: its region's own app address, which
 * the daemon keeps, else the one the app talks to.
 *
 * @param {string} serverOrigin from `serverOrigin()`
 * @param {{ region?: Region }|null} [user] from `fetchUser()`
 * @returns {string}
 */
export function enrolOrigin(serverOrigin, user) {
  try {
    return new URL(user.region.appUrl).origin
  } catch {
    return serverOrigin
  }
}
