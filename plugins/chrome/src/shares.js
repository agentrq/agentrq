// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.

/**
 * The sites shared with a workspace, in chrome.storage.local under `shares`:
 * { [origin]: { workspaceId, lastUrl, tools, alwaysAllow, pending, accounts } }.
 *
 * `tools` is the last list announced, so a worker restarted with no tab of the
 * site open can re-announce it rather than erase it on the server. `pending`
 * marks a share the server has not listed yet: its snapshot on connect is
 * taken before it reads our announce, so without the mark reconcile would drop
 * every share made while offline.
 *
 * `accounts` are the { server, user } the share was announced to or listed by.
 * Stopping it adds it to `stops`, [{ origin, server, user, at }], once for
 * each, until that account's server has it or it is STOP_LIFE old.
 */

// An account may never sign in here again. If it does later, its server ends
// what this browser had and no longer announces.
export const STOP_LIFE = 30 * 24 * 3600e3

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
    const { accounts } = shares[origin] ?? {}
    shares[origin] = { workspaceId, lastUrl, tools, alwaysAllow: [], pending: true, ...(accounts && { accounts }) }
  })

export const sameAccount = (a, b) => !!a && !!b && a.server === b.server && a.user === b.user

const has = (accounts = [], account) => accounts.some((a) => sameAccount(a, account))

const noted = (accounts = [], account) => (has(accounts, account) ? accounts : [...accounts, account])

export const listStops = async (chrome) => (await chrome.storage.local.get('stops')).stops ?? []

/** Whether `account`'s server has yet to get the stop of `origin`. */
export const isOwed = (stops, origin, account) => stops.some((s) => s.origin === origin && sameAccount(s, account))

const without = (stops, origin, account) => stops.filter((s) => s.origin !== origin || !sameAccount(s, account))

/** The person's Stop sharing. One write, so the share never goes without its stop. */
export const unshare = (chrome, origin) =>
  navigator.locks.request('shares', async () => {
    const shares = await read(chrome)
    if (!(origin in shares)) return
    const { accounts = [] } = shares[origin]
    delete shares[origin]
    let stops = await listStops(chrome)
    for (const account of accounts) stops = [...without(stops, origin, account), { origin, ...account, at: Date.now() }]
    await chrome.storage.local.set({ shares, ...(accounts.length && { stops }) })
  })

/**
 * Whether the share may be announced to `account`, which is then noted on it:
 * not one stopped since, nor one whose stop that account's server has yet to
 * get. The stop goes first, and takes the old approvals with it.
 */
export const announcing = (chrome, origin, account) =>
  navigator.locks.request('shares', async () => {
    const shares = await read(chrome)
    if (!shares[origin] || isOwed(await listStops(chrome), origin, account)) return false
    if (!has(shares[origin].accounts, account)) {
      shares[origin].accounts = noted(shares[origin].accounts, account)
      await chrome.storage.local.set({ shares })
    }
    return true
  })

/** Give up the stops that have waited too long. */
export const expireStops = (chrome) =>
  navigator.locks.request('shares', async () => {
    const stops = await listStops(chrome)
    const left = stops.filter((s) => Date.now() - s.at < STOP_LIFE)
    if (left.length < stops.length) await chrome.storage.local.set({ stops: left })
  })

/** The server has these stops. */
export const forgetStops = (chrome, sent) =>
  navigator.locks.request('shares', async () => {
    const stops = sent.reduce((left, s) => without(left, s.origin, s), await listStops(chrome))
    await chrome.storage.local.set({ stops })
  })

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
 * workspace and always-allowed tools for the rest. Pending shares keep ours,
 * and so does one whose stop `account` has yet to get: what is listed of it is
 * from before the stop.
 */
export const reconcile = async (chrome, serverShares = [], account = null) => {
  const stopped = new Set((await listStops(chrome)).filter((s) => sameAccount(s, account)).map((s) => s.origin))
  return change(chrome, (shares) => {
    const server = new Map(serverShares.map((s) => [s.origin, s]))
    for (const [origin, local] of Object.entries(shares)) {
      if (stopped.has(origin)) continue
      const remote = server.get(origin)
      if (remote && (!local.pending || remote.workspaceId === local.workspaceId)) {
        shares[origin] = { ...local, workspaceId: remote.workspaceId, alwaysAllow: remote.alwaysAllow ?? [], pending: false, ...(account && { accounts: noted(local.accounts, account) }) }
      } else if (!local.pending) {
        delete shares[origin]
      }
    }
  })
}
