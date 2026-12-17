// Copyright 2026 Contextual, Inc. https://agentrq.com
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
 * server leaves on the domain. Anyone can write it, so it only preselects.
 *
 * @param {string} [cookies]
 * @returns {string} its id, or ''
 */
export function lastRegion(cookies = document.cookie) {
  return /(?:^|;\s*)agentrq_region=([a-z0-9-]+)/.exec(cookies)?.[1] ?? ''
}
