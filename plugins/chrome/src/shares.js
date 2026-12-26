// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.

/**
 * The sites shared with a workspace, in chrome.storage.local under `shares`:
 * { [origin]: { workspaceId, lastUrl, tools, alwaysAllow, pending } }.
 *
 * `tools` is the last list announced, so a worker restarted with no tab of the
 * site open can re-announce it rather than erase it on the server. `pending`
 * marks a share the server has not listed yet: its snapshot on connect is
 * taken before it reads our announce, so without the mark reconcile would drop
 * every share made while offline.
 */

const read = async (chrome) => (await chrome.storage.local.get('shares')).shares ?? {}

/**
 * Change the shares, one change at a time across the worker and the popup: two
 * at once would each write back what they read, and bring back a share just
 * stopped. `edit` answers false for nothing to write.
 */
const change = (chrome, edit) =>
  navigator.locks.request('shares', async () => {
    const shares = await read(chrome)
    if (edit(shares) === false) return false
    await chrome.storage.local.set({ shares })
    return true
  })

export const listShares = read

export const share = (chrome, origin, workspaceId, lastUrl, tools = []) =>
  change(chrome, (shares) => {
    shares[origin] = { workspaceId, lastUrl, tools, alwaysAllow: [], pending: true }
  })

export const unshare = (chrome, origin) => change(chrome, (shares) => origin in shares && delete shares[origin])

/** Record a shared site's latest page and tools; false when it is not shared. */
export const remember = (chrome, origin, lastUrl, tools) =>
  change(chrome, (shares) => !!shares[origin] && Object.assign(shares[origin], { lastUrl, tools }))

/**
 * The server refused an announce: a share it never had is not a share. Its
 * reason is kept for the popup with the tools that were refused (null when not
 * known), under a key of its own per site so two sites' refusals cannot
 * overwrite each other. `retry` is a refusal that is not about the site's tools,
 * such as who may share it where.
 */
export async function refused(chrome, origin, error, tools = null, retry = false) {
  await chrome.storage.local.set({ [refusalKey(origin)]: { error, tools, ...(retry && { retry }) } })
  await change(chrome, (shares) => !!shares[origin]?.pending && delete shares[origin])
}

const refusalKey = (origin) => `refused:${origin}`
const readRefusal = async (chrome, origin) => (await chrome.storage.local.get(refusalKey(origin)))[refusalKey(origin)]

/** Why the server refused the site's latest announce, or null. */
export const lastRefusal = async (chrome, origin) => (await readRefusal(chrome, origin))?.error ?? null

/** Whether sharing again, or elsewhere, may get past the latest refusal. */
export const mayRetry = async (chrome, origin) => !!(await readRefusal(chrome, origin))?.retry

/** A new announce supersedes the last refusal; a new one comes back as its answer. */
export const clearRefusal = (chrome, origin) => chrome.storage.local.remove(refusalKey(origin))

/** A site now offering other tools than were refused may be shared again. */
export async function clearRefusalIfChanged(chrome, origin, tools) {
  const refusal = await readRefusal(chrome, origin)
  if (refusal && JSON.stringify(refusal.tools) !== JSON.stringify(tools)) await clearRefusal(chrome, origin)
}

export const isRefusalChange = (changes) => Object.keys(changes).some((key) => key.startsWith('refused:'))

/** This browser's id on the server, made once. */
export async function browserId(chrome) {
  const stored = (await chrome.storage.local.get('browserId')).browserId
  if (stored) return stored
  const id = crypto.randomUUID()
  await chrome.storage.local.set({ browserId: id })
  return id
}

/**
 * Bring the local shares in line with the server's list: drop what it no
 * longer has (a deleted workspace takes its shares with it), and take its
 * workspace and always-allowed tools for the rest. Pending shares keep ours.
 */
export const reconcile = (chrome, serverShares = []) =>
  change(chrome, (shares) => {
    const server = new Map(serverShares.map((s) => [s.origin, s]))
    for (const [origin, local] of Object.entries(shares)) {
      const remote = server.get(origin)
      if (remote && (!local.pending || remote.workspaceId === local.workspaceId)) {
        shares[origin] = { ...local, workspaceId: remote.workspaceId, alwaysAllow: remote.alwaysAllow ?? [], pending: false }
      } else if (!local.pending) {
        delete shares[origin]
      }
    }
  })
