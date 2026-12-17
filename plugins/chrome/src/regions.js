// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.

/**
 * The regions of the server the extension opens. Each region is a separate
 * server with accounts of its own, at an address of its own, so choosing one
 * is choosing the server to open: its address is what gets saved.
 */

// How long the server has to say its regions.
export const TIMEOUT_MS = 10_000

/**
 * The regions that can be opened, and the one the server at `serverUrl` is in;
 * none when it has no regions, or fewer than two with an address.
 *
 * @returns {Promise<{ current: string, regions: Array<{ id: string, name: string, appUrl: string }> }>}
 */
export async function listRegions(fetchImpl, serverUrl) {
  const none = { current: '', regions: [] }
  let config
  try {
    // A server that never answers offers no choice, rather than none ever.
    const res = await fetchImpl(`${serverUrl}/api/v1/auth/config`, { credentials: 'omit', signal: AbortSignal.timeout(TIMEOUT_MS) })
    if (!res.ok) return none
    config = await res.json()
  } catch {
    return none
  }
  const list = Array.isArray(config?.regions) ? config.regions : []
  const regions = list.filter((r) => r.id === config.region || r.appUrl)
  if (!regions.some((r) => r.id === config.region) || regions.length < 2) return none
  return { current: config.region, regions }
}
