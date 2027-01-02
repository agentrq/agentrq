// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { IDBFactory } from 'fake-indexeddb'
import { readFileSync, readdirSync } from 'node:fs'
import { join, resolve } from 'node:path'

import {
  BROWSER_KEYS,
  BROWSER_PREFIXES,
  ACCOUNT_KEY, OWNER_KEY,
  PERSON_KEYS,
  PERSON_PREFIXES,
  PERSON_SESSION_KEYS,
  SEEN_KEY,
  SIGNED_IN_KEY,
  signedInHere,
  signedInLately,
  UNSENT_PREFIX,
  countUnsent,
  forgetPerson,
  forgetStorage,
  forgetWorkerCaches,
  noteSignedIn,
  watchOtherTabs,
  switchedAccount,
} from '../src/composables/useForgetPerson'
import { useQueuedMessages } from '../src/composables/useQueuedMessages'
import { addShellParts } from '../src/shellParts'
import { cachedUsers, openCache } from '../src/composables/useLocalCache'
import { forgetPersonState, onForgetPerson, onSessionEnded, personEpoch, sessionEnded, stillTheirs } from '../src/utils/personState'
import { refusal } from '../src/utils/pageAccount'

const LAPSED = 'agentrq-push-lapsed'
const DROP = 'agentrq-push-drop'
const QUEUED = `${UNSENT_PREFIX}w1:t1`
const PERSONS = ['agentrq.toastSilence', 'agentrq:sidebarCollapsedForks', 'agentrq:tasksFoldedSections', 'agentrq:lastLaunch', 'auto_title_w1', 'agentrq.cardPins.t1']
const BROWSERS = ['theme', 'stt_lang_w1', 'agentrq:tasks:view', 'local_cache_w1', 'local_cache_days_w1', 'iosHomeScreenHintShown', 'someone-elses-app']

function fill() {
  for (const key of [...PERSONS, ...BROWSERS, QUEUED]) localStorage.setItem(key, 'x')
  localStorage.setItem('agentrq:side-panel', JSON.stringify({ open: true, width: 400, page: 'https://example.test/secret' }))
  for (const key of PERSON_SESSION_KEYS) sessionStorage.setItem(key, '/pano/secret')
}

function world() {
  const deleted = []
  const marks = new Set()
  const notification = { close: vi.fn() }
  const subscription = { unsubscribe: vi.fn(async () => true) }
  const registration = {
    getNotifications: vi.fn(async () => [notification]),
    pushManager: { getSubscription: vi.fn(async () => subscription) },
  }
  const bridge = { attachments: { forgetAll: vi.fn(async () => {}) } }
  const env = {
    storage: localStorage,
    session: sessionStorage,
    caches: {
      // The push marks are not caches of anybody's.
      delete: vi.fn(async (name) => { if (name.startsWith('agentrq-push-')) return marks.delete(name); deleted.push(name); return true }),
      has: vi.fn(async (name) => marks.has(name)),
      open: vi.fn(async (name) => { marks.add(name) }),
    },
    factory: new IDBFactory(),
    serviceWorker: { getRegistration: vi.fn(async () => registration) },
    bridge,
  }
  return { env, deleted, marks, notification, subscription, bridge, registration }
}

const held = (env) => cachedUsers(env.factory)
const open = async (env, userId) => (await openCache({ userId, factory: env.factory })).close()

beforeEach(() => {
  localStorage.clear()
  sessionStorage.clear()
})

afterEach(async () => {
  // Leaves no tab signed in for the next test.
  await forgetPerson({ signedOut: true, env: world().env })
  vi.restoreAllMocks()
})

describe('forgetPerson', () => {
  it('on signing out, deletes everything of theirs and nothing of the browser\'s', async () => {
    const w = world()
    fill()
    await noteSignedIn({ id: 'alice' }, { env: w.env })
    await open(w.env, 'alice')
    await open(w.env, 'alice-before-the-id-moved')
    w.deleted.length = 0

    await forgetPerson({ signedOut: true, userId: 'alice', env: w.env })

    for (const key of [...PERSONS, QUEUED, OWNER_KEY, SIGNED_IN_KEY]) expect(localStorage.getItem(key), key).toBeNull()
    for (const key of BROWSERS) expect(localStorage.getItem(key), key).toBe('x')
    expect(JSON.parse(localStorage.getItem('agentrq:side-panel'))).toEqual({ open: true, width: 400 })
    expect(sessionStorage.length).toBe(0)
    expect(w.deleted).toEqual(['attachment-cache', 'api-cache'])
    expect(await held(w.env)).toEqual([])
    expect(w.notification.close).toHaveBeenCalled()
    expect(w.bridge.attachments.forgetAll).toHaveBeenCalled()
    await vi.waitFor(() => expect(w.subscription.unsubscribe).toHaveBeenCalled())
    await vi.waitFor(() => expect([...w.marks]).toEqual([]))
  })

  it('on a session the server ended, keeps what they chose or have not sent, and whose it is', async () => {
    const w = world()
    fill()
    await noteSignedIn({ id: 'alice' }, { env: w.env })
    await open(w.env, 'alice')

    await forgetPerson({ env: w.env })

    for (const key of [...PERSONS, ...BROWSERS, QUEUED]) expect(localStorage.getItem(key), key).toBe('x')
    // The page open in the side panel is on the screen no longer.
    expect(JSON.parse(localStorage.getItem('agentrq:side-panel'))).toEqual({ open: true, width: 400 })
    expect(sessionStorage.length).toBe(0)
    expect(localStorage.getItem(OWNER_KEY)).toBe('alice')
    expect(localStorage.getItem(SIGNED_IN_KEY)).toBeNull()
    expect(await held(w.env)).toEqual([])
    // Kept for the same person, showing nothing meanwhile.
    expect(w.subscription.unsubscribe).not.toHaveBeenCalled()
    expect([...w.marks]).toEqual([LAPSED])
  })

  it('marks nothing where push was never turned on', async () => {
    const w = world()
    w.registration.pushManager.getSubscription.mockResolvedValue(null)
    await forgetPerson({ env: w.env })
    expect([...w.marks]).toEqual([])
  })

  it('counts the messages still queued', () => {
    localStorage.setItem(`${UNSENT_PREFIX}w1:t1`, JSON.stringify([{ id: 1 }, { id: 2 }]))
    localStorage.setItem(`${UNSENT_PREFIX}w1:t2`, JSON.stringify([{ id: 1 }]))
    localStorage.setItem(`${UNSENT_PREFIX}w1:t2:k1`, JSON.stringify({ id: 2, key: 'k1' }))
    localStorage.setItem(`${UNSENT_PREFIX}w1:t3`, 'not json')
    localStorage.setItem(`${UNSENT_PREFIX}w1:t4`, '{}')
    localStorage.setItem('theme', 'dark')
    expect(countUnsent()).toBe(4)
    expect(countUnsent(null)).toBe(0)
  })

  it('has told the other tabs whose it was no longer by the time it tells them of a sign-out', async () => {
    localStorage.setItem(OWNER_KEY, 'alice')
    localStorage.setItem(SIGNED_IN_KEY, 'alice')
    const order = []
    const remove = vi.spyOn(Storage.prototype, 'removeItem').mockImplementation((key) => { order.push(key) })
    await forgetPerson({ signedOut: true, env: world().env })
    remove.mockRestore()
    expect(order.indexOf(OWNER_KEY)).toBeLessThan(order.indexOf(SIGNED_IN_KEY))
  })

  // Their session ended here: whose the unsent ones in memory are, and whether
  // they are still wanted, by what happened since.
  describe('what storage would not take, after the session ended', () => {
    const refuse = () => { throw new Error('SecurityError') }
    const refusing = { getItem: refuse, setItem: refuse, removeItem: refuse }
    it.each([
      ['stays for its writer', localStorage, 'alice', 'alice', 1],
      ['stays for its writer where storage is refused', refusing, null, 'alice', 1],
      ['goes with its writer signed out in another tab', localStorage, null, 'alice', 0],
      ['goes for somebody else', localStorage, 'alice', 'bob', 0],
      ['goes for somebody else signed in in another tab first', localStorage, 'bob', 'bob', 0],
    ])('%s', async (_, storage, owner, next, kept) => {
      const env = { ...world().env, storage }
      await noteSignedIn({ id: 'alice' }, { env })
      useQueuedMessages({ target: () => ({ workspaceId: 'w1', taskId: 't1' }), storage: null }).enqueue({ text: 'too big' })
      await forgetPerson({ env })
      if (owner) localStorage.setItem(OWNER_KEY, owner)
      else localStorage.removeItem(OWNER_KEY)

      await noteSignedIn({ id: next }, { env })
      expect(countUnsent()).toBe(kept)
    })
  })

  describe('whose browser it is, where storage is full', () => {
    const full = (...refused) => ({
      getItem: (k) => localStorage.getItem(k),
      removeItem: (k) => localStorage.removeItem(k),
      setItem: (k, v) => { if (refused.includes(k)) throw new Error('QuotaExceededError'); localStorage.setItem(k, v) },
    })

    it('is theirs where their name was never stored, until another tab has', async () => {
      await noteSignedIn({ id: 'bob' }, { env: { ...world().env, storage: full(OWNER_KEY) } })
      expect(stillTheirs('bob')).toBe(true)
      expect(stillTheirs('alice')).toBe(false)
      localStorage.setItem(OWNER_KEY, 'bob')
      expect(stillTheirs('bob')).toBe(true)
      localStorage.removeItem(OWNER_KEY)
      expect(stillTheirs('bob')).toBe(false)
    })

    it('is not taken back from a sign-out in another tab meanwhile', async () => {
      const { env } = world()
      await noteSignedIn({ id: 'alice' }, { env })
      const again = noteSignedIn({ id: 'alice' }, { env })
      localStorage.removeItem(OWNER_KEY)
      localStorage.removeItem(SIGNED_IN_KEY)
      localStorage.removeItem(SEEN_KEY)
      await again
      expect(localStorage.length).toBe(0)
    })

    it('is told by the owner alone', async () => {
      await noteSignedIn({ id: 'alice' }, { env: { ...world().env, storage: full(SIGNED_IN_KEY) } })
      expect(stillTheirs('alice')).toBe(true)
      localStorage.removeItem(OWNER_KEY)
      expect(stillTheirs('alice')).toBe(false)
    })
  })

  it('counts those storage would not take, once, and deletes them with the rest', async () => {
    const target = () => ({ workspaceId: 'w1', taskId: 't1' })
    useQueuedMessages({ target, storage: null }).enqueue({ text: 'too big' })
    // Another tab's, in the same queue.
    localStorage.setItem(QUEUED, JSON.stringify([{ id: 1 }]))
    expect(countUnsent()).toBe(2)
    expect(countUnsent(null)).toBe(1)

    await forgetPerson({ env: world().env })
    expect(countUnsent()).toBe(2)
    await forgetPerson({ signedOut: true, env: world().env })
    expect(countUnsent()).toBe(0)
  })

  // A signed-out visitor wrote it, on the way to another region.
  it('keeps the page a signed-out visitor is on the way to', async () => {
    sessionStorage.setItem('agentrq:region-page', '/signup?region=eu')
    await forgetPerson({ env: world().env })
    expect(sessionStorage.getItem('agentrq:region-page')).toBe('/signup?region=eu')
  })

  it('deletes their database where the browser cannot list them', async () => {
    const w = world()
    await noteSignedIn({ id: 'alice' }, { env: w.env })
    await open(w.env, 'alice')
    const gone = vi.spyOn(w.env.factory, 'deleteDatabase')
    w.env.factory.databases = undefined

    await forgetPerson({ env: w.env })

    expect(gone).toHaveBeenCalledWith('agentrq-cache:alice')
  })

  it('does what it can in a browser with no storage, caches or worker', async () => {
    const env = {
      storage: { getItem: () => { throw new Error('denied') } },
      session: undefined,
      caches: undefined,
      factory: undefined,
      serviceWorker: undefined,
      bridge: undefined,
    }
    await expect(forgetPerson({ env })).resolves.toBeUndefined()
    await expect(noteSignedIn({ id: 'alice' }, { env })).resolves.toBeUndefined()
  })

  it('goes on past a worker, a push service or a cache that fails', async () => {
    const failing = { getRegistration: async () => { throw new Error('gone') } }
    const env = { ...world().env, serviceWorker: failing, caches: { delete: async () => { throw new Error('gone') } } }
    await expect(forgetPerson({ env })).resolves.toBeUndefined()
    const bare = { ...world().env, serviceWorker: { getRegistration: async () => ({}) } }
    await expect(forgetPerson({ env: bare })).resolves.toBeUndefined()
    await expect(forgetWorkerCaches(env)).resolves.toBeUndefined()
  })

  it('uses the page\'s own stores unless told otherwise', async () => {
    fill()
    await noteSignedIn({ id: 'alice' })
    await forgetPerson({ signedOut: true })
    expect(localStorage.getItem('auto_title_w1')).toBeNull()
    expect(localStorage.getItem('theme')).toBe('x')
  })

  it('leaves a side panel entry it cannot read', () => {
    localStorage.setItem('agentrq:side-panel', 'not json')
    forgetStorage({ storage: localStorage, session: sessionStorage }, { gone: true })
    expect(localStorage.getItem('agentrq:side-panel')).toBe('not json')
  })
})

describe('noteSignedIn', () => {
  it('clears what somebody else left, their unsent messages too', async () => {
    const w = world()
    await noteSignedIn({ id: 'alice' }, { env: w.env })
    await open(w.env, 'alice')
    await open(w.env, 'bob')
    // Alice never signed out: the session just ran out with no tab open.
    fill()
    w.deleted.length = 0

    await noteSignedIn({ id: 'bob' }, { env: w.env })

    for (const key of [...PERSONS, QUEUED]) expect(localStorage.getItem(key), key).toBeNull()
    for (const key of BROWSERS) expect(localStorage.getItem(key), key).toBe('x')
    expect(await held(w.env)).toEqual(['bob'])
    expect(w.deleted).toEqual(['attachment-cache', 'api-cache'])
    expect(localStorage.getItem(OWNER_KEY)).toBe('bob')
    expect(w.notification.close).toHaveBeenCalled()
    await vi.waitFor(() => expect(w.subscription.unsubscribe).toHaveBeenCalled())
    expect(w.bridge.attachments.forgetAll).toHaveBeenCalled()
  })

  it('keeps everything for the same person, and reads once', async () => {
    const w = world()
    await noteSignedIn({ id: '1', cacheKey: 'former' }, { env: w.env })
    fill()
    w.deleted.length = 0

    await noteSignedIn({ id: '1', cacheKey: 'former' }, { env: w.env })

    for (const key of [...PERSONS, QUEUED]) expect(localStorage.getItem(key), key).toBe('x')
    expect(w.deleted).toEqual([])
    expect(localStorage.getItem(OWNER_KEY)).toBe('former')
  })

  // What an earlier version of the app left has no owner recorded.
  it('with no owner recorded, clears the caches and keeps the settings', async () => {
    const w = world()
    fill()
    await open(w.env, 'alice')
    await open(w.env, 'bob')

    // A new server's root has no cache name of its own.
    await noteSignedIn({ id: '1', cacheKey: '' }, { env: w.env })

    expect(w.deleted).toEqual(['attachment-cache', 'api-cache'])
    expect(await held(w.env)).toEqual([])
    for (const key of PERSONS) expect(localStorage.getItem(key), key).toBe('x')
    expect(localStorage.getItem(OWNER_KEY)).toBe('1')
  })

  it('records nobody for no user', async () => {
    const w = world()
    await noteSignedIn({}, { env: w.env })
    await noteSignedIn(null, { env: w.env })
    expect(localStorage.getItem(OWNER_KEY)).toBeNull()
  })
})

describe('somebody else signing in with no sign-out before', () => {
  it('drops what the same tab holds in memory, and nothing on a tab\'s first read', async () => {
    vi.resetModules()
    const { noteSignedIn: note } = await import('../src/composables/useForgetPerson')
    const state = await import('../src/utils/personState')
    const reset = vi.fn()
    state.onForgetPerson(reset)
    localStorage.setItem(OWNER_KEY, 'carol')
    const w = world()

    await note({ id: 'alice' }, { env: w.env })
    expect(reset).not.toHaveBeenCalled()
    await note({ id: 'alice' }, { env: w.env })
    expect(reset).not.toHaveBeenCalled()
    await note({ id: 'bob' }, { env: w.env })
    expect(reset).toHaveBeenCalledOnce()
  })

})

describe('a push subscription the push service does not let go', () => {
  const takenOver = async (answer) => {
    const w = world()
    await noteSignedIn({ id: 'alice' }, { env: w.env })
    await forgetPerson({ env: w.env })
    w.subscription.unsubscribe.mockImplementation(answer)
    await noteSignedIn({ id: 'bob' }, { env: w.env })
    return w
  }

  it.each([
    ['never answers', () => new Promise(() => {})],
    ['fails', async () => { throw new Error('unreachable') }],
    ['says no', async () => false],
  ])('keeps nobody waiting where it %s, shows nothing and tries again', async (_, answer) => {
    const w = await takenOver(answer)
    expect(localStorage.getItem(OWNER_KEY)).toBe('bob')
    // The next page load is Bob's own: the mark is not taken for his to clear.
    await noteSignedIn({ id: 'bob' }, { env: w.env })
    await new Promise((r) => setTimeout(r, 0))
    expect([...w.marks]).toContain(DROP)

    w.subscription.unsubscribe.mockClear()
    w.subscription.unsubscribe.mockResolvedValue(true)
    await noteSignedIn({ id: 'bob' }, { env: w.env })
    await vi.waitFor(() => expect([...w.marks]).toEqual([]))
    expect(w.subscription.unsubscribe).toHaveBeenCalled()
  })

  it('waits for it only where the mark cannot be kept', async () => {
    const w = world()
    await noteSignedIn({ id: 'alice' }, { env: w.env })
    w.env.caches.open.mockRejectedValue(new Error('no space'))
    let answer
    w.subscription.unsubscribe.mockReturnValue(new Promise((resolve) => { answer = resolve }))
    const signedIn = noteSignedIn({ id: 'bob' }, { env: w.env })
    await vi.waitFor(() => expect(w.subscription.unsubscribe).toHaveBeenCalledOnce())
    expect(localStorage.getItem(OWNER_KEY)).toBe('alice')
    answer(true)
    await signedIn
    expect(localStorage.getItem(OWNER_KEY)).toBe('bob')
  })

  it('does not hold up a log out', async () => {
    const w = world()
    await noteSignedIn({ id: 'alice' }, { env: w.env })
    w.subscription.unsubscribe.mockReturnValue(new Promise(() => {}))
    await forgetPerson({ signedOut: true, env: w.env })
    expect([...w.marks]).toEqual([DROP])
  })
})

describe('push after a session the server ended', () => {
  const lapse = async () => {
    const w = world()
    await noteSignedIn({ id: 'alice' }, { env: w.env })
    await forgetPerson({ env: w.env })
    return w
  }

  it('is the same person\'s again when they sign back in', async () => {
    const w = await lapse()
    await noteSignedIn({ id: 'alice' }, { env: w.env })
    expect([...w.marks]).toEqual([])
    expect(w.subscription.unsubscribe).not.toHaveBeenCalled()
  })

  it('is never another person\'s', async () => {
    const w = await lapse()
    await noteSignedIn({ id: 'bob' }, { env: w.env })
    await vi.waitFor(() => expect(w.subscription.unsubscribe).toHaveBeenCalled())
    await vi.waitFor(() => expect([...w.marks]).toEqual([]))
  })

  it('goes where whose it was is no longer known', async () => {
    const w = await lapse()
    localStorage.clear()
    await noteSignedIn({ id: 'alice' }, { env: w.env })
    await vi.waitFor(() => expect(w.subscription.unsubscribe).toHaveBeenCalled())
    await vi.waitFor(() => expect([...w.marks]).toEqual([]))
  })
})

describe('a cache storage that fails', () => {
  it('does not stop anybody signing in', async () => {
    const fail = async () => { throw new Error('gone') }
    const env = { ...world().env, caches: { has: fail, delete: fail, open: fail } }
    await expect(noteSignedIn({ id: 'alice' }, { env })).resolves.toBeUndefined()
    await expect(noteSignedIn({ id: 'alice' }, { env })).resolves.toBeUndefined()
    localStorage.clear()
    await expect(noteSignedIn({ id: 'alice' }, { env })).resolves.toBeUndefined()
    expect(localStorage.getItem(OWNER_KEY)).toBe('alice')
    await expect(noteSignedIn({ id: 'bob' }, { env })).resolves.toBeUndefined()
    expect(localStorage.getItem(OWNER_KEY)).toBe('bob')
  })
})

describe('what an add-on keeps of a person', () => {
  const forgetTeams = vi.fn()
  addShellParts([
    { name: 'broken', forgetPerson: () => { throw new Error('no') } },
    { name: 'teams-like', forgetPerson: forgetTeams },
  ])
  beforeEach(() => {
    forgetTeams.mockClear()
    vi.spyOn(console, 'error').mockImplementation(() => {})
  })

  it('is dropped with the rest, one failing part aside', () => {
    forgetPersonState()
    expect(forgetTeams).toHaveBeenCalledOnce()
  })

  it('is dropped when somebody else signs in with no sign-out before', async () => {
    const w = world()
    await noteSignedIn({ id: 'alice' }, { env: w.env })
    forgetTeams.mockClear()
    await noteSignedIn({ id: 'bob' }, { env: w.env })
    expect(forgetTeams).toHaveBeenCalledExactlyOnceWith({ gone: true })
  })

  it('may keep what they chose when their session ended or another tab says so', async () => {
    forgetPersonState()
    expect(forgetTeams).toHaveBeenLastCalledWith({ gone: false })
    forgetPersonState({ gone: true })
    expect(forgetTeams).toHaveBeenLastCalledWith({ gone: true })
    // Taken over in another tab first: what is stored is the new person's.
    await noteSignedIn({ id: 'alice' }, { env: world().env })
    localStorage.setItem(OWNER_KEY, 'bob')
    await noteSignedIn({ id: 'bob' }, { env: world().env })
    expect(forgetTeams).toHaveBeenLastCalledWith({ gone: false })
  })
})

describe('watchOtherTabs', () => {
  const changed = (newValue, key = SIGNED_IN_KEY) => window.dispatchEvent(new StorageEvent('storage', { key, newValue }))
  const settle = () => new Promise((r) => setTimeout(r, 0))

  it.each([['signs them out', null], ['signs somebody else in', 'bob']])('forgets this tab\'s person when another %s', async (_, value) => {
    const w = world()
    const leave = vi.fn()
    const reset = vi.fn()
    const off = onForgetPerson(reset)
    const stop = watchOtherTabs(leave, { env: w.env })
    await noteSignedIn({ id: 'alice' }, { env: w.env })
    w.deleted.length = 0

    changed(value)
    await settle()
    changed(value)
    await settle()

    expect(leave).toHaveBeenCalledOnce()
    expect(reset).toHaveBeenCalledOnce()
    expect(w.deleted).toEqual(['attachment-cache', 'api-cache'])
    stop()
    off()
  })

  // The page being left queues what was waiting in it, after the other tab
  // cleared storage: nothing clears it again before the next person.
  it.each([['ended the session', 'alice', 1], ['signed them out', null, 0], ['signed somebody else in', 'bob', 0]])('stores what a page left behind only where another tab %s', async (_, owner, kept) => {
    const w = world()
    await noteSignedIn({ id: 'alice' }, { env: w.env })
    const queue = useQueuedMessages({ target: () => ({ workspaceId: 'w1', taskId: 't1' }) })
    const stop = watchOtherTabs(() => queue.enqueue({ text: 'was waiting' }), { env: w.env })
    if (owner) localStorage.setItem(OWNER_KEY, owner)
    else localStorage.removeItem(OWNER_KEY)

    changed(owner === 'bob' ? 'bob' : null)
    await settle()

    expect(countUnsent()).toBe(kept)
    expect(Object.keys(localStorage).filter((k) => k.startsWith(UNSENT_PREFIX))).toHaveLength(kept)
    stop()
  })

  it('takes storage cleared by hand for no sign-out, until it is told of one', async () => {
    const w = world()
    const leave = vi.fn()
    const stop = watchOtherTabs(leave, { env: w.env })
    await noteSignedIn({ id: 'alice' }, { env: w.env })
    localStorage.clear()
    expect(stillTheirs('alice')).toBe(false)
    changed(null, null)
    expect(stillTheirs('alice')).toBe(true)
    expect(localStorage.length).toBe(0)
    expect(leave).not.toHaveBeenCalled()

    changed(null)
    expect(stillTheirs('alice')).toBe(false)
    await settle()
    changed(null, null)
    expect(stillTheirs('alice')).toBe(false)
    stop()
  })

  it('forgets them even where their page cannot be left', async () => {
    const w = world()
    const reset = vi.fn()
    const off = onForgetPerson(reset)
    const onError = vi.fn()
    const add = vi.fn()
    const stop = watchOtherTabs(() => Promise.reject(new Error('no such chunk')), {
      env: w.env,
      win: { addEventListener: (_, fn) => add.mockImplementation((e) => fn(e).catch(onError)), removeEventListener: () => {} },
    })
    await noteSignedIn({ id: 'alice' }, { env: w.env })
    reset.mockClear()

    await add({ key: SIGNED_IN_KEY, newValue: null })

    expect(reset).toHaveBeenCalledOnce()
    expect(onError).toHaveBeenCalled()
    stop()
    off()
  })

  it('ignores the same person, other keys, a tab with nobody, and itself once stopped', async () => {
    const w = world()
    const leave = vi.fn()
    const stop = watchOtherTabs(leave, { env: w.env })
    changed(null)
    await noteSignedIn({ id: 'alice' }, { env: w.env })
    changed('alice')
    changed(null, 'theme')
    stop()
    changed(null)
    await settle()
    expect(leave).not.toHaveBeenCalled()
  })

  it('reaches the page\'s own caches unless told otherwise', async () => {
    const del = vi.fn(async () => true)
    vi.stubGlobal('caches', { delete: del })
    const stop = watchOtherTabs(() => {})
    await noteSignedIn({ id: 'alice' }, { env: world().env })
    changed(null)
    await settle()
    expect(del).toHaveBeenCalledWith('attachment-cache')
    stop()
    vi.unstubAllGlobals()
  })
})

describe('personState', () => {
  it('counts each forgetting, and one failing reset does not stop the others', () => {
    vi.spyOn(console, 'error').mockImplementation(() => {})
    const after = vi.fn()
    const offs = [onForgetPerson(() => { throw new Error('no') }), onForgetPerson(after)]
    const epoch = personEpoch()
    forgetPersonState()
    expect(personEpoch()).toBe(epoch + 1)
    expect(after).toHaveBeenCalledOnce()
    offs.forEach((off) => off())
    forgetPersonState()
    expect(after).toHaveBeenCalledOnce()
  })

  it('tells whoever handles the end of a session', () => {
    const ended = vi.fn()
    onSessionEnded(ended)
    sessionEnded()
    expect(ended).toHaveBeenCalledOnce()
    onSessionEnded(() => {})
  })
})

describe('telling that this browser was somebody else\'s', () => {
  it.each([
    ['of another person', 'bob', 1],
    ['of the same person', 'alice', 0],
    ['of nobody', null, 0],
  ])('a browser %s', async (_, owner, calls) => {
    localStorage.clear()
    if (owner) localStorage.setItem(OWNER_KEY, owner)
    const onOtherPerson = vi.fn()

    await noteSignedIn({ id: 'alice' }, { env: world().env, onOtherPerson })

    expect(onOtherPerson).toHaveBeenCalledTimes(calls)
  })
})

describe('whether somebody is still signed in here', () => {
  it('is not said of a browser that records nobody', () => {
    localStorage.clear()
    expect(signedInHere()).toBe(false)
    expect(signedInLately()).toBe(false)
  })

  it('is said for a day of a read, and not past it', async () => {
    localStorage.clear()
    const at = Date.now()
    await noteSignedIn({ id: 'alice' }, { env: world().env })
    expect(signedInHere()).toBe(true)
    expect(signedInLately()).toBe(true)
    vi.spyOn(Date, 'now').mockReturnValue(at + 25 * 60 * 60 * 1000)
    expect(signedInLately()).toBe(false)
    vi.restoreAllMocks()
  })

  it('is not said where storage is refused', () => {
    const refusing = { getItem: () => { throw new Error('SecurityError') } }
    expect(signedInHere(refusing)).toBe(false)
    expect(signedInLately(refusing)).toBe(false)
  })
})

// A new key that is in neither list would outlive its person, or be taken from
// the browser. This names every file that writes to storage, and what it writes.
describe('every storage key is somebody\'s', () => {
  const WRITES = {
    'components/GitHubConnection.vue': ['agentrq.githubConnectReturn'],
    'components/GitLabConnection.vue': ['agentrq.gitlabConnectReturn'],
    'components/WorkspaceGitSync.vue': ['agentrq.githubConnectReturn', 'agentrq.gitlabConnectReturn'],
    'composables/useAccountSwitch.js': ['agentrq:arrived'],
    'composables/useAgentLaunch.js': ['agentrq:lastAcpGateway', 'agentrq:lastClaudeCode', 'agentrq:lastLaunch'],
    'composables/useCacheRetention.js': ['local_cache_days_w'],
    'composables/useCacheStorage.js': ['local_cache_w'],
    'composables/useCardPins.js': ['agentrq.cardPins.t'],
    'composables/useFoldedRows.js': ['agentrq:sidebarCollapsedForks', 'agentrq:tasksFoldedSections'],
    'composables/useForgetPerson.js': ['agentrq:side-panel', OWNER_KEY, SIGNED_IN_KEY, SEEN_KEY],
    'composables/useLostAccount.js': ['agentrq:lostAccount'],
    'composables/useOrganizationName.js': ['agentrq:organizationName'],
    'composables/usePano.js': ['agentrq:pano-chat-width', 'agentrq:pano-enlarged'],
    'composables/useQueuedMessages.js': [QUEUED],
    'composables/useSidePanel.js': ['agentrq:side-panel'],
    'composables/useTaskView.js': ['agentrq:tasks:view'],
    'composables/useToastSilence.js': ['agentrq.toastSilence'],
    'composables/useToolActivity.js': ['agentrq.toolActivity.shown'],
    'composables/useUntitledTaskTitles.js': ['auto_title_w'],
    'utils/iosHomeScreen.js': ['iosHomeScreenHintShown'],
    'utils/staleChunk.js': ['agentrq:staleChunkReload'],
    'views/LoginView.vue': ['agentrq:region-page', 'request_fullscreen'],
    'views/WorkspaceSettingsView.vue': ['stt_lang_w'],
  }
  const src = resolve(__dirname, '../src')

  it('and every writing file is listed here', () => {
    const writing = readdirSync(src, { recursive: true })
      .map((f) => String(f).replaceAll('\\', '/'))
      .filter((f) => /\.(js|vue)$/.test(f) && /setItem\(/.test(readFileSync(join(src, f), 'utf8')))
      .sort()
    expect(writing).toEqual(Object.keys(WRITES).sort())
  })

  it('and every key is the person\'s or the browser\'s', () => {
    // Recorded as whose data this is, and handled by name.
    const own = [OWNER_KEY, SIGNED_IN_KEY, SEEN_KEY, 'agentrq:side-panel']
    const known = (key) => own.includes(key)
      || [...PERSON_KEYS, ...BROWSER_KEYS, ...PERSON_SESSION_KEYS].includes(key)
      || [...PERSON_PREFIXES, ...BROWSER_PREFIXES, UNSENT_PREFIX].some((p) => key.startsWith(p))
    expect(Object.values(WRITES).flat().filter((key) => !known(key))).toEqual([])
  })
})

// The same person on another account: the copies go, what is theirs stays.
describe('switching accounts', () => {
  it('drops the last account\'s copies and keeps the person\'s own', async () => {
    const w = world()
    await noteSignedIn({ id: 'alice' }, { env: w.env })
    await open(w.env, 'alice')
    fill()
    w.deleted.length = 0

    await noteSignedIn({ id: 'alice', accountId: 'team' }, { env: w.env })

    expect(w.deleted).toEqual(['attachment-cache', 'api-cache'])
    expect(await held(w.env)).toEqual([])
    for (const key of [...PERSONS, QUEUED]) expect(localStorage.getItem(key), key).toBe('x')
    expect(w.subscription.unsubscribe).not.toHaveBeenCalled()
    expect(w.bridge.attachments.forgetAll).toHaveBeenCalled()
    expect(localStorage.getItem(ACCOUNT_KEY)).toBe('team')

    // Read again on the same account, nothing goes.
    await open(w.env, 'alice+team')
    w.deleted.length = 0
    await noteSignedIn({ id: 'alice', accountId: 'team' }, { env: w.env })
    expect(w.deleted).toEqual([])
    expect(await held(w.env)).toEqual(['alice+team'])

    await noteSignedIn({ id: 'alice' }, { env: w.env })
    expect(await held(w.env)).toEqual([])
    expect(localStorage.getItem(ACCOUNT_KEY)).toBeNull()
  })

  it('is made ready by the switch itself, before the page is loaded again', async () => {
    const w = world()
    await switchedAccount('team', { env: w.env })
    expect(localStorage.getItem(ACCOUNT_KEY)).toBeNull()

    await noteSignedIn({ id: 'alice' }, { env: w.env })
    await open(w.env, 'alice')
    w.deleted.length = 0

    await switchedAccount('team', { env: w.env })

    expect(localStorage.getItem(ACCOUNT_KEY)).toBe('team')
    expect(w.deleted).toEqual(['attachment-cache', 'api-cache'])
    expect(await held(w.env)).toEqual([])

    w.deleted.length = 0
    await switchedAccount('team', { env: w.env })
    expect(w.deleted).toEqual([])

    // With the browser's own storage, as the banner calls it.
    await switchedAccount('')
    expect(localStorage.getItem(ACCOUNT_KEY)).toBeNull()
  })

  it('lets a tab left on the last account write nothing', async () => {
    const w = world()
    await noteSignedIn({ id: 'alice' }, { env: w.env })
    await open(w.env, 'alice+team')
    localStorage.setItem(ACCOUNT_KEY, 'team')
    refusal.value = 'another_account'
    w.deleted.length = 0

    await noteSignedIn({ id: 'alice' }, { env: w.env })

    expect(w.deleted).toEqual([])
    expect(await held(w.env)).toContain('alice+team')
    expect(localStorage.getItem(ACCOUNT_KEY)).toBe('team')
    forgetPersonState()
  })

  it('drops the last account\'s database where the browser cannot list them', async () => {
    const w = world()
    w.env.factory.databases = undefined
    const gone = vi.spyOn(w.env.factory, 'deleteDatabase')
    const names = () => gone.mock.calls.map(([name]) => name)
    await noteSignedIn({ id: 'alice' }, { env: w.env })
    await noteSignedIn({ id: 'alice', accountId: 'team' }, { env: w.env })
    expect(names()).toContain('agentrq-cache:alice')

    gone.mockClear()
    await forgetPerson({ env: w.env })
    expect(names()).toEqual(expect.arrayContaining(['agentrq-cache:alice', 'agentrq-cache:alice+team']))
  })

  it('says so in a tab that shows another account', async () => {
    const w = world()
    const stop = watchOtherTabs(vi.fn(), { env: w.env })
    await noteSignedIn({ id: 'alice' }, { env: w.env })
    const changed = (newValue) => window.dispatchEvent(new StorageEvent('storage', { key: ACCOUNT_KEY, newValue }))

    changed(null)
    expect(refusal.value).toBe('')
    changed('team')
    expect(refusal.value).toBe('another_account')
    stop()
    forgetPersonState()

    // With the browser's own storage, as the app watches.
    const plain = watchOtherTabs(vi.fn())
    changed('team')
    expect(refusal.value).toBe('another_account')
    plain()
    forgetPersonState()
  })
})
