// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * Forgetting the person who was signed in, in everything the browser keeps.
 *
 * Three things end their turn here: signing out, the server ending the session,
 * and somebody else signing in. What belongs to the browser stays (the theme,
 * the layout, the dictation language). When the server ends a session, what the
 * person chose or has not sent yet stays in storage, so they find it on signing
 * back in; signing out, or anybody else signing in, deletes it.
 */

import { PERSON_CACHES, PUSH_DROP_CACHE, PUSH_LAPSED_CACHE } from '../utils/personCaches'
import { finishPushDrop, pushDropMarked } from '../utils/pushDrop'
import { ACCOUNT_KEY, ANOTHER_ACCOUNT, LOST_ACCOUNT_KEY, pageAccount, refusal, startPageAccount } from '../utils/pageAccount'
import { browserOwner, forgetPersonState, lastShown, OWNER_KEY } from '../utils/personState'
import { forgetInParts } from '../shellParts'
import { GITHUB_RETURN_KEY } from '../utils/githubConnect'
import { GITLAB_RETURN_KEY } from '../utils/gitlabConnect'
import { forgetEverything, tellShellToForgetAll } from './useCacheStorage'
import { cachedUsers, cacheUser, destroyCache } from './useLocalCache'
import { ARRIVED_KEY, ORGANIZATION_KEY } from '../utils/organizationKeys'
import { countUnsaved, forgetUnsaved } from './useQueuedMessages'
import { SIDE_PANEL_STORAGE_KEY } from './useSidePanel'
export { ACCOUNT_KEY, OWNER_KEY }
/** Who is signed in: what the other tabs watch. */
export const SIGNED_IN_KEY = 'agentrq:signedIn'
/** When they were last read as signed in. */
export const SEEN_KEY = 'agentrq:signedInAt'
// A session lasts two days from its renewal, which in use comes daily: within
// a day of a read it still holds.
const SESSION_SURE_MS = 24 * 60 * 60 * 1000

export const UNSENT_PREFIX = 'agentrq:queued:'

/**
 * Every storage key that is the person's. A key added to the app goes here, or
 * in BROWSER_KEYS: a test fails on one in neither.
 */
export const PERSON_KEYS = [
  'agentrq.toastSilence',
  'agentrq:sidebarCollapsedForks',
  'agentrq:tasksFoldedSections',
  'agentrq:lastAcpGateway',
  'agentrq:lastClaudeCode',
  'agentrq:lastLaunch',
  ACCOUNT_KEY,
  ORGANIZATION_KEY,
]
export const PERSON_PREFIXES = ['auto_title_', 'agentrq.cardPins.']
export const PERSON_SESSION_KEYS = [GITHUB_RETURN_KEY, GITLAB_RETURN_KEY, LOST_ACCOUNT_KEY, ARRIVED_KEY]

/**
 * The browser's own. `local_cache_` is the choice not to keep a copy of a
 * workspace on this device: dropping it would start copying again.
 */
export const BROWSER_KEYS = [
  'theme',
  'iosHomeScreenHintShown',
  'request_fullscreen',
  'agentrq:tasks:view',
  'agentrq:pano-chat-width',
  'agentrq:pano-enlarged',
  'agentrq.toolActivity.shown',
  'agentrq:staleChunkReload',
  // Written by a signed-out visitor on the way to another region.
  'agentrq:region-page',
]
export const BROWSER_PREFIXES = ['local_cache_', 'stt_lang_']

const defaultEnv = () => ({
  storage: globalThis.localStorage,
  session: globalThis.sessionStorage,
  caches: globalThis.caches,
  factory: globalThis.indexedDB,
  serviceWorker: globalThis.navigator?.serviceWorker,
  bridge: globalThis.window?.agentrq,
})

// A browser that refuses storage has nothing of anybody's in it.
function attempt(run) {
  try {
    return run()
  } catch {
    return null
  }
}

/**
 * Drop what storage shows of the person, and with `gone` also what they chose
 * and have not sent: they signed out, or somebody else is here.
 */
export function forgetStorage({ storage, session }, { gone }) {
  if (gone) {
    forgetUnsaved()
    attempt(() => {
      const prefixes = [...PERSON_PREFIXES, UNSENT_PREFIX]
      for (const key of Object.keys(storage)) {
        if (PERSON_KEYS.includes(key) || prefixes.some((p) => key.startsWith(p))) storage.removeItem(key)
      }
    })
  }
  // The side panel's width is the browser's; the page open in it is not.
  attempt(() => {
    const panel = JSON.parse(storage.getItem(SIDE_PANEL_STORAGE_KEY))
    if (!panel) return
    delete panel.page
    storage.setItem(SIDE_PANEL_STORAGE_KEY, JSON.stringify(panel))
  })
  attempt(() => PERSON_SESSION_KEYS.forEach((key) => session.removeItem(key)))
}

/** Delete what the service worker cached. The page can reach it itself. */
export async function forgetWorkerCaches({ caches }) {
  await Promise.all(PERSON_CACHES.map((name) => Promise.resolve(caches?.delete(name)).catch(() => {})))
}

// System notifications carry task titles.
async function closeNotifications({ serviceWorker }) {
  try {
    const registration = await serviceWorker?.getRegistration()
    for (const notification of (await registration?.getNotifications()) ?? []) notification.close()
  } catch {
    // Nothing to close where there is no worker to ask.
  }
}

// The subscription is somebody else's from now on. Marked first: dropping it is
// a round trip to the push service, which no page waits on, and which may fail:
// the next sign-in tries again. Only where the mark cannot be written is it
// waited for, as nothing would try again.
async function markPushForDrop(env) {
  try {
    await env.caches.open(PUSH_DROP_CACHE)
  } catch {
    await dropPushSubscription(env, { unmarked: true })
  }
}

// Only the browser's own half: the server drops its row when the next push to
// it is refused.
async function dropPushSubscription({ serviceWorker, caches }, { unmarked } = {}) {
  try {
    await finishPushDrop({ registration: await serviceWorker?.getRegistration(), caches, unmarked })
  } catch {
    // No push here.
  }
}

// A session the server ended keeps the subscription, so the same person has
// push again on signing back in; meanwhile the worker shows nothing of theirs.
async function lapsePushSubscription({ serviceWorker, caches }) {
  try {
    const registration = await serviceWorker?.getRegistration()
    if (await registration?.pushManager?.getSubscription()) await caches?.open(PUSH_LAPSED_CACHE)
  } catch {
    // No push here.
  }
}

/** How many queued messages are waiting to be sent: signing out deletes them. */
export function countUnsent(storage = globalThis.localStorage) {
  const stored = attempt(() => Object.keys(storage)
    .filter((key) => key.startsWith(UNSENT_PREFIX))
    .reduce((n, key) => n + (attempt(() => {
      const kept = JSON.parse(storage.getItem(key))
      // A list is from an earlier release.
      return Array.isArray(kept) ? kept.length : Number(Boolean(kept.key))
    }) ?? 0), 0))
  return countUnsaved() + (stored ?? 0)
}

/** Whether this browser still records somebody as signed in. */
export function signedInHere(storage = globalThis.localStorage) {
  return Boolean(attempt(() => storage.getItem(SIGNED_IN_KEY)))
}

/** Whether they were read as signed in too lately for their session to have run out. */
export function signedInLately(storage = globalThis.localStorage) {
  return signedInHere(storage) && Date.now() - Number(attempt(() => storage.getItem(SEEN_KEY))) < SESSION_SURE_MS
}

/** Who this tab shows, for telling a change in another tab from its own. */
let tabPerson = null

let signedOutHere = false

/** Whether the last person signed out in this tab, and nobody is in since. */
export const alreadySignedOut = () => signedOutHere

/**
 * Everything the browser holds for the person signed in, gone.
 *
 * @param {object} [options]
 * @param {boolean} [options.signedOut]  they asked: their choices and unsent messages go too
 * @param {string} [options.userId]  what their local databases are named by
 */
export async function forgetPerson({ signedOut = false, userId, env = defaultEnv() } = {}) {
  const owner = browserOwner(env.storage)
  // Read before the keys go: on another account the database has a name of its own.
  const account = attempt(() => env.storage.getItem(ACCOUNT_KEY)) ?? ''
  tabPerson = null
  signedOutHere ||= signedOut
  // By name as well, for a browser that cannot list its databases.
  const person = userId ?? owner ?? undefined
  const named = new Set([account, pageAccount()].filter(Boolean).map((accountId) => cacheUser({ id: person, accountId })))
  forgetStorage(env, { gone: signedOut })
  attempt(() => {
    // The other tabs read the owner when they are told of the second.
    if (signedOut) env.storage.removeItem(OWNER_KEY)
    env.storage.removeItem(SIGNED_IN_KEY)
    env.storage.removeItem(SEEN_KEY)
  })
  await Promise.all([
    forgetWorkerCaches(env),
    forgetEverything({ userId: person, factory: env.factory, bridge: env.bridge }),
    ...[...named].map((id) => destroyCache({ userId: id, factory: env.factory })),
    closeNotifications(env),
    signedOut ? markPushForDrop(env).then(() => { dropPushSubscription(env) }) : lapsePushSubscription(env),
  ])
}

/**
 * Called with each user read, before a page draws them. Anything left by
 * somebody else goes: they may have never signed out, or their session may
 * have ended with no tab open to see it.
 *
 * `onOtherPerson` is called at once where this browser was somebody else's.
 */
export async function noteSignedIn(user, { env = defaultEnv(), onOtherPerson } = {}) {
  const person = String(user?.cacheKey || user?.id || '')
  if (!person) return
  const account = user.accountId ?? ''
  if (tabPerson === null) startPageAccount(account)
  // A tab left showing another account writes nothing over what the browser has now.
  if (refusal.value && browserOwner(env.storage) === person) return
  const shown = tabPerson
  tabPerson = person
  signedOutHere = false
  const owner = browserOwner(env.storage)
  // Those in memory are whose this tab showed last, unless they signed out since.
  if (lastShown.person !== person || (lastShown.ownerKept && owner === null)) forgetUnsaved()
  lastShown.person = person
  // Signed in over somebody else with no reload: what this tab holds is theirs.
  // Only then, so that a page's first read is not dropped with it.
  const takenOver = shown !== null && shown !== person
  if (takenOver) forgetPersonState({ gone: !!owner && owner !== person })
  if (owner !== person) {
    if (owner) {
      onOtherPerson?.()
      forgetStorage(env, { gone: true })
      if (!takenOver) forgetInParts({ gone: true })
      await Promise.all([closeNotifications(env), markPushForDrop(env), tellShellToForgetAll(env.bridge)])
    } else if (await Promise.resolve(env.caches?.has(PUSH_LAPSED_CACHE)).catch(() => false)) {
      // Whose it was is no longer known.
      await markPushForDrop(env)
    }
    // With no owner recorded, the caches may still be an earlier person's.
    const others = (await cachedUsers(env.factory)).filter((id) => id !== String(cacheUser(user)))
    await Promise.all([forgetWorkerCaches(env), ...others.map((id) => destroyCache({ userId: id, factory: env.factory }))])
  }
  const last = attempt(() => env.storage.getItem(ACCOUNT_KEY)) ?? ''
  if (owner === person && last !== account) await forgetAccount(env, person, last, account)
  // Theirs again, if it was waiting for them.
  if (owner === person) await Promise.resolve(env.caches?.delete(PUSH_LAPSED_CACHE)).catch(() => {})
  // One the push service never answered for is tried again.
  if (await pushDropMarked(env.caches)) dropPushSubscription(env)
  // Another tab signed them out, or somebody else in, while this one was at it.
  if (owner === person && browserOwner(env.storage) !== person) return
  // Or switched account: the name it wrote stays.
  const now = attempt(() => env.storage.getItem(ACCOUNT_KEY)) ?? ''
  if (owner === person && (refusal.value || (now !== last && now !== account))) return
  // Each on its own: a full storage may take one. A name in place of another
  // always fits, as ids are of one length.
  for (const key of [OWNER_KEY, SIGNED_IN_KEY]) attempt(() => env.storage.setItem(key, person))
  keepAccount(env, account)
  attempt(() => env.storage.setItem(SEEN_KEY, String(Date.now())))
  lastShown.ownerKept = browserOwner(env.storage) === person
}

const keepAccount = (env, account) => attempt(() => account
  ? env.storage.setItem(ACCOUNT_KEY, account)
  : env.storage.removeItem(ACCOUNT_KEY))

// The same person on another account: what the browser copied of the last one
// goes, and what is theirs stays, unsent messages and push included.
async function forgetAccount(env, person, last, account) {
  forgetStorage(env, { gone: false })
  // The last one by name too, for a browser that cannot list its databases.
  const others = new Set([...await cachedUsers(env.factory), String(cacheUser({ id: person, accountId: last }))])
  others.delete(String(cacheUser({ id: person, accountId: account })))
  await Promise.all([forgetWorkerCaches(env), tellShellToForgetAll(env.bridge), ...[...others].map((id) => destroyCache({ userId: id, factory: env.factory }))])
}

/**
 * Called once the session has been put on `account`, '' for one's own, before
 * the page is loaded again. The other tabs are told by the name it writes.
 */
export async function switchedAccount(account, { env = defaultEnv() } = {}) {
  const person = browserOwner(env.storage)
  const last = attempt(() => env.storage.getItem(ACCOUNT_KEY)) ?? ''
  if (!person || last === account) return
  await forgetAccount(env, person, last, account)
  // Written last: a page closed half way leaves the next one to finish.
  keepAccount(env, account)
}

/**
 * Forget this tab's person when another tab signs them out or signs somebody
 * else in, and call `leave` to take their pages off the screen.
 *
 * @returns {() => void} stops watching
 */
export function watchOtherTabs(leave, { win = globalThis.window, env } = {}) {
  const onStorage = async (event) => {
    const mine = tabPerson
    // Switched to another account there: this tab keeps what it shows, and
    // says so before the server refuses it.
    // Switched back there, this tab is answered again.
    if (event.key === ACCOUNT_KEY && mine && attempt(() => (env ?? defaultEnv()).storage.getItem(SIGNED_IN_KEY)) === mine) {
      if ((event.newValue ?? '') !== pageAccount()) refusal.value = ANOTHER_ACCOUNT
      else refusal.value = ''
    }
    // All of it was cleared, by hand: no name there says nothing of a sign-out.
    if (event.key === null && mine) lastShown.ownerKept = false
    if (event.key !== SIGNED_IN_KEY || !mine || event.newValue === mine) return
    // Signed out there, or somebody else in, and not only the session's end.
    if (browserOwner((env ?? defaultEnv()).storage) !== mine) {
      forgetUnsaved()
      lastShown.ownerKept = true
    }
    try {
      await leave()
    } finally {
      // Not forgotten first: whoever signed in meanwhile is this tab's now.
      if (tabPerson === mine) tabPerson = null
      forgetPersonState()
      // This tab's own requests may have filled them again since the other's.
      await forgetWorkerCaches(env ?? defaultEnv())
    }
  }
  win.addEventListener('storage', onStorage)
  return () => win.removeEventListener('storage', onStorage)
}
