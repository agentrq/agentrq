// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

import { describe, it, expect, beforeEach, afterEach, vi } from 'vitest'
import { effectScope, ref, nextTick } from 'vue'

import {
  countUnsaved,
  forgetUnsaved,
  queueStorageKey,
  useQueuedMessages,
} from '../src/composables/useQueuedMessages'
import { forgetPersonState, lastShown } from '../src/utils/personState'

/** A localStorage stand-in that can be inspected, and made to fail. */
function fakeStorage(initial = {}) {
  // Its keys are its own properties, as the browser's are.
  const method = (value) => ({ value, writable: true })
  return Object.defineProperties({ ...initial }, {
    getItem: method(function (k) { return Object.hasOwn(this, k) ? this[k] : null }),
    setItem: method(function (k, v) { this[k] = String(v) }),
    removeItem: method(function (k) { delete this[k] }),
    data: { get() { return new Map(Object.entries(this)) } },
  })
}

/** What a storage has of a queue, in the order it goes. */
const kept = (from, key = KEY_A) => Object.keys(from).filter((k) => k.startsWith(`${key}:`))
  .map((k) => JSON.parse(from[k])).sort((a, b) => (a.order ?? a.id) - (b.order ?? b.id))

/** Another tab's writes: what it leaves of the queue, in place of what was there. */
function theyLeave(to, items, key = KEY_A) {
  for (const k of Object.keys(to)) if (k.startsWith(`${key}:`)) delete to[k]
  for (const m of items) to[`${key}:${m.key}`] = JSON.stringify(m)
}

const TASK_A = { workspaceId: 'ws1', taskId: 'task-a' }
const TASK_B = { workspaceId: 'ws1', taskId: 'task-b' }

const KEY_A = queueStorageKey(TASK_A.workspaceId, TASK_A.taskId)

let storage
let target
let queue

beforeEach(() => {
  // What storage refused is held for the person, past the test that wrote it.
  forgetUnsaved()
  Object.assign(lastShown, { person: null, ownerKept: false })
  storage = fakeStorage()
  target = ref(TASK_A)
  queue = useQueuedMessages({ target: () => target.value, storage })
})

describe('queueStorageKey', () => {
  it('names a key per task, not per workspace', () => {
    expect(queueStorageKey('ws1', 'task-a')).not.toBe(queueStorageKey('ws1', 'task-b'))
  })

  it('names no key without a workspace', () => {
    expect(queueStorageKey('', 'task-a')).toBeNull()
  })

  it('names no key without a task', () => {
    expect(queueStorageKey('ws1', '')).toBeNull()
  })
})

describe('queueing', () => {
  it('holds messages in the order they were written', () => {
    queue.enqueue({ text: 'first' })
    queue.enqueue({ text: 'second' })
    expect(queue.queued.value.map((m) => m.text)).toEqual(['first', 'second'])
  })

  it('gives each message an id of its own, so editing one cannot hit another', () => {
    queue.enqueue({ text: 'first' })
    queue.enqueue({ text: 'second' })
    const [a, b] = queue.queued.value
    expect(a.id).not.toBe(b.id)
  })

  it('defaults a message with no attachments to none rather than undefined', () => {
    queue.enqueue({ text: 'first' })
    expect(queue.queued.value[0].atts).toEqual([])
  })

  it('writes the queue to storage under its own task key', () => {
    queue.enqueue({ text: 'first' })
    expect(texts()).toEqual(['first'])
    expect(storage.data.size).toBe(1)
  })
})

describe('editing a queued message', () => {
  it('changes only the message asked for', () => {
    queue.enqueue({ text: 'first' })
    queue.enqueue({ text: 'second' })
    queue.edit(queue.queued.value[0].id, 'rewritten')
    expect(queue.queued.value.map((m) => m.text)).toEqual(['rewritten', 'second'])
  })

  it('persists the rewritten text', () => {
    queue.enqueue({ text: 'first' })
    queue.edit(queue.queued.value[0].id, 'rewritten')
    expect(texts()[0]).toBe('rewritten')
  })

  it('ignores an id that is not queued', () => {
    queue.enqueue({ text: 'first' })
    queue.edit('nope', 'rewritten')
    expect(queue.queued.value[0].text).toBe('first')
  })

  it('drops a message edited down to nothing rather than sending an empty one', () => {
    queue.enqueue({ text: 'first' })
    queue.edit(queue.queued.value[0].id, '   ')
    expect(queue.queued.value).toHaveLength(0)
  })

  it('keeps a message emptied of text when it still carries an attachment', () => {
    queue.enqueue({ text: 'first', atts: [{ filename: 'one.png' }] })
    queue.edit(queue.queued.value[0].id, '')
    expect(queue.queued.value).toHaveLength(1)
  })
})

describe('removing a queued message', () => {
  it('drops just that one', () => {
    queue.enqueue({ text: 'first' })
    queue.enqueue({ text: 'second' })
    queue.remove(queue.queued.value[0].id)
    expect(queue.queued.value.map((m) => m.text)).toEqual(['second'])
  })

  it('forgets the stored copy once the last one is removed', () => {
    queue.enqueue({ text: 'first' })
    queue.remove(queue.queued.value[0].id)
    expect(stored()).toEqual([])
  })
})

describe('moving a queued message to the front', () => {
  it('makes it the next to go, and keeps the rest in order', () => {
    queue.enqueue({ text: 'first' })
    queue.enqueue({ text: 'second' })
    queue.enqueue({ text: 'third' })
    queue.promote(queue.queued.value[2].id)
    expect(queue.next().item.text).toBe('third')
    expect(queue.queued.value.map((m) => m.text)).toEqual(['third', 'first', 'second'])
  })

  it('persists the new order, so a reload sends the same one first', () => {
    queue.enqueue({ text: 'first' })
    queue.enqueue({ text: 'second' })
    queue.promote(queue.queued.value[1].id)
    expect(texts()).toEqual(['second', 'first'])
  })

  it('ignores an id that is not queued', () => {
    queue.enqueue({ text: 'first' })
    queue.promote(999)
    expect(queue.queued.value.map((m) => m.text)).toEqual(['first'])
  })
})

describe('holding the queue', () => {
  it('passes over what is held, until it is moved to the front', () => {
    queue.enqueue({ text: 'first' })
    queue.enqueue({ text: 'second' })
    queue.hold()
    expect(queue.next()).toBeNull()
    queue.enqueue({ text: 'third' })
    expect(queue.next().item.text).toBe('third')
    queue.promote(queue.queued.value[1].id)
    expect(queue.next().item.text).toBe('second')
    expect(stored().map((m) => !!m.held)).toEqual([false, true, false])
  })

  it('stays held when it is rewritten', () => {
    queue.enqueue({ text: 'first' })
    queue.hold()
    queue.edit(queue.queued.value[0].id, 'first, again')
    expect(queue.queued.value[0]).toMatchObject({ text: 'first, again', held: true })
    expect(queue.next()).toBeNull()
  })

  it('is passed over by a tab that knows only refused', () => {
    queue.enqueue({ text: 'first' })
    queue.hold()
    queue.edit(queue.queued.value[0].id, 'first, again')
    expect(stored().find((m) => !m.refused)).toBeUndefined()
  })

  it('keeps what was refused refused when it lets go', () => {
    storage.setItem(KEY_A, JSON.stringify([{ id: 1, key: 'a', text: 'too big', atts: [], refused: true }]))
    queue = useQueuedMessages({ target: () => target.value, storage })
    queue.enqueue({ text: 'second' })
    queue.hold()()
    expect(queue.queued.value.map((m) => [!!m.refused, !!m.held])).toEqual([[true, false], [false, false]])
  })

  it('lets go of only what it held itself', () => {
    queue.enqueue({ text: 'first' })
    queue.hold()
    queue.enqueue({ text: 'second' })
    const release = queue.hold()
    release()
    expect(queue.queued.value.map((m) => !!m.held)).toEqual([true, false])
  })
})

describe('the next message', () => {
  it('is the first one alone, addressed to the task it was written in, and still queued', () => {
    const atts = [{ filename: 'a.png' }]
    queue.enqueue({ text: 'first', atts })
    queue.enqueue({ text: 'second' })
    const { item, target: to } = queue.next()
    expect(item).toMatchObject({ text: 'first', atts })
    expect(to).toEqual(TASK_A)
    expect(queue.queued.value).toHaveLength(2)
  })

  it('is none when nothing is queued', () => {
    expect(queue.next()).toBeNull()
  })
})

/** A server's answer, given when the test says so. */
function held() {
  let settle
  const answer = new Promise((resolve, reject) => { settle = { resolve, reject } })
  return { answer, ...settle }
}
const human = (text, more = {}) => ({ id: text, sender: 'human', text, ...more })
const stored = (key) => kept(storage, key)
const texts = (key) => stored(key).map((m) => m.text)

describe('sending', () => {
  const post = vi.fn()
  const look = vi.fn()
  const idle = vi.fn(() => true)
  const sendNext = (messages) => {
    const { item, target: to } = queue.next()
    return queue.send(item, to, { post, look, idle, messages })
  }
  beforeEach(() => {
    post.mockReset().mockResolvedValue({ task: { id: 'task-a' } })
    look.mockReset()
  })

  it('keeps the message until the server has it', async () => {
    const { answer, resolve } = held()
    post.mockReturnValueOnce(answer)
    queue.enqueue({ text: 'first' })
    const sent = sendNext([])
    await nextTick()
    expect(texts()).toEqual(['first'])
    expect(queue.next()).toBeNull()

    resolve({ task: { id: 'task-a' } })
    expect(await sent).toEqual({ task: { id: 'task-a' }, next: false })
    expect(storage.data.size).toBe(0)
    expect(queue.queued.value).toEqual([])
  })

  it('keeps it when the send fails after its task was left, and leaves the other task alone', async () => {
    const { answer, reject } = held()
    post.mockReturnValueOnce(answer)
    queue.enqueue({ text: 'for A' })
    const sent = sendNext([])
    target.value = TASK_B
    await nextTick()
    reject(new Error('no answer'))

    expect((await sent).error.message).toBe('no answer')
    expect(texts()).toEqual(['for A'])
    expect(queue.queued.value).toEqual([])
    target.value = TASK_A
    await nextTick()
    expect(queue.next().item.text).toBe('for A')
  })

  it('marks it before it goes, so that a page opened after its tab was closed knows', async () => {
    post.mockReturnValueOnce(new Promise(() => {}))
    queue.enqueue({ text: 'first' })
    sendNext([human('first')])
    await vi.waitFor(() => expect(post).toHaveBeenCalled())
    expect(stored()).toMatchObject([{ text: 'first', tried: true, alike: 1 }])
  })

  it('sends it again under the key it had', async () => {
    post.mockRejectedValueOnce(new Error('no answer'))
    look.mockResolvedValue({ task: {} })
    queue.enqueue({ text: 'first' })
    await sendNext([])
    await sendNext([])
    const [one, two] = post.mock.calls.map(([, item]) => item.key)
    expect(one).toMatch(/^[0-9a-f]{32}$/)
    expect(two).toBe(one)
    expect(queue.queued.value).toEqual([])
  })

  it('looks before a second try, and does not send what has arrived', async () => {
    post.mockRejectedValueOnce(new Error('no answer'))
    queue.enqueue({ text: 'first' })
    await sendNext([])
    const { key } = queue.queued.value[0]
    const task = { messages: [human('first', { clientKey: key })] }
    look.mockResolvedValueOnce({ task })

    expect(await sendNext([])).toEqual({ task, next: true })
    expect(look).toHaveBeenCalledWith(TASK_A)
    expect(post).toHaveBeenCalledTimes(1)
    expect(queue.queued.value).toEqual([])
  })

  it('marks the one that failed, and not the one after it', async () => {
    post.mockRejectedValueOnce(new Error('no answer'))
    queue.enqueue({ text: 'first' })
    queue.enqueue({ text: 'second' })
    await sendNext([])
    expect(stored().map((m) => [m.text, m.tried])).toEqual([['first', true], ['second', undefined]])
  })

  it('stays when the look fails', async () => {
    post.mockRejectedValueOnce(new Error('no answer'))
    look.mockRejectedValueOnce(new Error('still away'))
    queue.enqueue({ text: 'first' })
    await sendNext([])
    expect((await sendNext([])).error.message).toBe('still away')
    expect(post).toHaveBeenCalledTimes(1)
    expect(texts()).toEqual(['first'])
  })

  // A server too old for keys shows none: one more like it means it arrived.
  describe('to a server that takes no keys', () => {
    const again = async (before, after, atts = [], text = 'go on') => {
      post.mockRejectedValueOnce(new Error('no answer'))
      queue.enqueue({ text, atts })
      await sendNext(before)
      look.mockResolvedValueOnce({ task: { messages: after } })
      return sendNext([])
    }

    it('takes one more of the same for the one it sent', async () => {
      expect((await again([human('go on')], [human('go on'), human('go on')])).next).toBe(true)
    })

    it('sends again when there is no more of them than before', async () => {
      await again([human('go on')], [human('go on')])
      expect(post).toHaveBeenCalledTimes(2)
    })

    it('counts neither an agent\'s, nor one with other files, nor one with a key of its own', async () => {
      await again([], [{ ...human('go on'), sender: 'agent' }, human('go on', { attachments: [{ filename: 'b.png' }] }), human('go on', { clientKey: 'x' })])
      expect(post).toHaveBeenCalledTimes(2)
    })

    it('sends again when the thread was not known the first time', async () => {
      await again(undefined, [human('go on')])
      expect(post).toHaveBeenCalledTimes(2)
    })

    it('tells messages of files alone by their names', async () => {
      const files = [{ filename: 'a.png' }]
      expect((await again([], [{ sender: 'human', attachments: files }], files, '')).next).toBe(true)
    })
  })

  it('waits for the turn that began while it looked', async () => {
    post.mockRejectedValueOnce(new Error('no answer'))
    queue.enqueue({ text: 'first' })
    await sendNext([])
    const task = { messages: [human('something else')] }
    look.mockResolvedValueOnce({ task })
    idle.mockReturnValueOnce(false)
    expect(await sendNext([])).toEqual({ task })
    expect(idle).toHaveBeenCalledWith(task)
    expect(post).toHaveBeenCalledTimes(1)
    expect(texts()).toEqual(['first'])
  })

  it('does not call it failed when the thread showed it before the answer was given up on', async () => {
    const { answer, reject } = held()
    post.mockReturnValueOnce(answer)
    queue.enqueue({ text: 'first' })
    const sent = sendNext([])
    queue.settle(TASK_A, [human('first', { clientKey: queue.queued.value[0].key })])
    window.dispatchEvent(new Event('pagehide'))
    expect(storage.data.size).toBe(0)
    reject(new Error('no answer'))
    expect(await sent).toEqual({})
  })

  // Too large, say: tried again at every turn's end, it would hold up the rest.
  it('passes over one the server refused, until it is asked for or rewritten', async () => {
    post.mockRejectedValueOnce(Object.assign(new Error('too large'), { status: 413 }))
    queue.enqueue({ text: 'first' })
    queue.enqueue({ text: 'second' })
    expect(await sendNext([])).toMatchObject({ error: { status: 413 }, next: true })
    expect(queue.next().item.text).toBe('second')

    const [{ id }] = queue.queued.value
    queue.promote(id)
    expect(queue.next().item.text).toBe('first')
  })

  it('keeps one the server could not take just now next in line', async () => {
    post.mockRejectedValueOnce(Object.assign(new Error('failed'), { status: 503 }))
    queue.enqueue({ text: 'first' })
    queue.enqueue({ text: 'second' })
    expect((await sendNext([])).next).toBe(false)
    expect(queue.next().item.text).toBe('first')
  })

  it('sends nothing another tab has sent or deleted meanwhile', async () => {
    queue.enqueue({ text: 'first' })
    theyLeave(storage, [])
    expect(await sendNext([])).toEqual({})
    expect(post).not.toHaveBeenCalled()
  })

  it('writes nothing back, and says nothing, once its writer has signed out', async () => {
    for (const end of ['resolve', 'reject']) {
      const waiting = held()
      post.mockReturnValueOnce(waiting.answer)
      queue.enqueue({ text: 'mine' })
      const sent = sendNext([])
      await nextTick()
      forgetPersonState({ gone: true })
      theyLeave(storage, [])
      waiting[end](end === 'resolve' ? { task: {} } : new Error('signed out'))
      expect(await sent).toEqual({})
      expect(storage.data.size).toBe(0)
      target.value = TASK_B
      await nextTick()
      target.value = TASK_A
      await nextTick()
    }
  })

  it('keeps it, saying nothing, when only the session ended', async () => {
    const waiting = held()
    post.mockReturnValueOnce(waiting.answer)
    queue.enqueue({ text: 'mine' })
    const sent = sendNext([])
    await nextTick()
    forgetPersonState()
    waiting.reject(new Error('signed out'))
    expect(await sent).toEqual({})
    expect(texts()).toEqual(['mine'])
  })

  it('does not send for somebody else what was being looked up', async () => {
    post.mockRejectedValueOnce(new Error('no answer'))
    queue.enqueue({ text: 'mine' })
    await sendNext([])
    const looking = held()
    look.mockReturnValueOnce(looking.answer)
    const sent = sendNext([])
    forgetPersonState({ gone: true })
    looking.resolve({ task: { messages: [] } })
    expect(await sent).toEqual({})
    expect(post).toHaveBeenCalledTimes(1)
  })
})

describe('a tab whose copy is late', () => {
  it('does not post what another tab has held meanwhile', async () => {
    queue.enqueue({ text: 'mine' })
    const { item, target: to } = queue.next()
    // Written by the other tab, its storage event not yet here.
    theyLeave(storage, stored().map((m) => ({ ...m, held: true, refused: true })))
    const post = vi.fn()

    expect(await queue.send(item, to, { post, messages: [] })).toEqual({})
    expect(post).not.toHaveBeenCalled()
    expect(texts()).toEqual(['mine'])
  })
})

describe('two tabs stopping', () => {
  it('holds nothing already on its way', () => {
    queue.enqueue({ text: 'going' })
    const { item, target: to } = queue.next()
    queue.send(item, to, { post: () => new Promise(() => {}), messages: [] })
    queue.hold()
    expect(stored()[0].held).toBeUndefined()
  })

  // The other's Stop may have worked: the refused one must not let its hold go.
  it('lets go of nothing the other holds too', () => {
    const other = useQueuedMessages({ target: () => target.value, storage })
    queue.enqueue({ text: 'mine' })
    const release = queue.hold()
    other.hold()
    release()
    expect(stored()[0].held).toBeTruthy()
    expect(queue.next()).toBeNull()
  })
})

describe('a message sent at once', () => {
  it('goes at once when nothing waits before it, in the task it names', () => {
    expect(queue.put(TASK_A, { text: 'now' }).text).toBe('now')

    expect(queue.put(TASK_B, { text: 'elsewhere' }).text).toBe('elsewhere')
    expect(texts(queueStorageKey('ws1', 'task-b'))).toEqual(['elsewhere'])
    expect(queue.queued.value).toHaveLength(1)
  })

  // "wait, don't" must not arrive before what it takes back.
  it('goes behind what is still to be sent, which goes first', async () => {
    const post = vi.fn(() => Promise.reject(new Error('away')))
    await queue.send(queue.put(TASK_A, { text: 'delete the branch' }), TASK_A, { post, messages: [] })
    const head = queue.put(TASK_A, { text: "wait, don't" })

    expect(head.text).toBe('delete the branch')
    expect(texts()).toEqual(['delete the branch', "wait, don't"])
    expect(new Set(queue.queued.value.map((m) => m.id)).size).toBe(2)

    post.mockResolvedValue({ task: { id: 'task-a' } })
    const look = () => Promise.resolve({ task: { id: 'task-a', messages: [] } })
    // The one held behind it may go after it.
    expect(await queue.send(head, TASK_A, { post, look, idle: () => true })).toMatchObject({ next: true })
    expect(await queue.send(queue.next().item, TASK_A, { post, messages: [] })).toMatchObject({ next: false })
  })

  it('passes over one the server refused', async () => {
    const post = () => Promise.reject(Object.assign(new Error('too large'), { status: 413 }))
    await queue.send(queue.put(TASK_A, { text: 'huge' }), TASK_A, { post, messages: [] })
    expect(queue.put(TASK_A, { text: 'small' }).text).toBe('small')
  })

  it('waits while one before it is on its way', () => {
    queue.send(queue.put(TASK_A, { text: 'first' }), TASK_A, { post: () => new Promise(() => {}), messages: [] })
    expect(queue.put(TASK_A, { text: 'second' })).toBeNull()
    expect(texts()).toEqual(['first', 'second'])
  })

  it('is not queued without a task to queue it in', () => {
    expect(queue.put({}, { text: 'nowhere' })).toBeUndefined()
  })

  it('is queued like any other once its send has failed', async () => {
    const item = queue.put(TASK_A, { text: 'now' })
    expect(queue.queued.value[0].direct).toBe(true)
    await queue.send(item, TASK_A, { post: () => Promise.reject(new Error('no')), messages: [] })
    expect(queue.queued.value[0].direct).toBeUndefined()
    expect(texts()).toEqual(['now'])
  })
})

describe('what the thread shows', () => {
  // From Slack or the supervisor: a server that shows keys has not got this one.
  it('keeps a message another one only looks like, on a server that takes keys', async () => {
    const image = [{ filename: 'image.png', data: 'x' }]
    await queue.send(queue.put(TASK_A, { atts: image, text: '' }), TASK_A, { post: () => Promise.reject(new Error('away')), messages: [] })

    queue.settle(TASK_A, [human('', { attachments: image }), human('other', { clientKey: 'theirs' })])
    expect(queue.queued.value).toHaveLength(1)
  })

  // Another task showed a key: this thread having none says nothing of the server.
  it('goes by keys alone once the server has shown one', async () => {
    queue.settle(TASK_B, [human('earlier', { clientKey: 'seen' })])
    await queue.send(queue.put(TASK_A, { text: 'yes' }), TASK_A, { post: () => Promise.reject(new Error('away')), messages: [] })

    queue.settle(TASK_A, [human('yes')])
    expect(queue.queued.value).toHaveLength(1)
  })

  it('leaves the queue, whoever\'s answer was lost', () => {
    queue.enqueue({ text: 'first' })
    queue.enqueue({ text: 'second' })
    queue.settle(TASK_A, [human('first', { clientKey: queue.queued.value[0].key })])
    expect(queue.queued.value.map((m) => m.text)).toEqual(['second'])
  })

  it('changes nothing when it shows none of them, or is not known', () => {
    queue.enqueue({ text: 'first' })
    const before = queue.queued.value
    // Never sent, so one like it is another.
    queue.settle(TASK_A, [human('first')])
    queue.settle(TASK_A, undefined)
    expect(queue.queued.value).toBe(before)
  })
})

describe('a message rewritten', () => {
  it('is another message, with a key of its own', async () => {
    queue.enqueue({ text: 'first' })
    const { item, target: to } = queue.next()
    await queue.send(item, to, { post: () => Promise.reject(new Error('no')), messages: [] })
    queue.edit(item.id, 'first')
    expect(queue.queued.value[0]).toMatchObject({ key: item.key, tried: true })
    queue.edit(item.id, 'better')
    expect(queue.queued.value[0].key).not.toBe(item.key)
    expect(queue.queued.value[0].tried).toBeUndefined()
  })
})

describe('a message another tab is sending', () => {
  const underWay = () => queue.queued.value.map((m) => queue.underWay(m))
  const theirs = (fields) => theyLeave(storage, [{ id: 1, key: 'k1', text: 'first', atts: [], tried: true, ...fields }])
  const tell = () => window.dispatchEvent(new StorageEvent('storage', { key: `${KEY_A}:k1` }))
  beforeEach(() => vi.useFakeTimers())
  afterEach(() => vi.useRealTimers())

  it('is on its way here too, and up to this one once its answer is overdue', () => {
    const onOverdue = vi.fn(() => queue.next().item.text)
    queue = useQueuedMessages({ target: () => TASK_A, storage, onOverdue })
    theirs({ overdueAt: Date.now() + 40000 })
    tell()
    expect(underWay()).toEqual([true])
    expect(queue.next()).toBeNull()
    vi.advanceTimersByTime(39999)
    expect(onOverdue).not.toHaveBeenCalled()

    vi.advanceTimersByTime(1)
    expect(underWay()).toEqual([false])
    expect(onOverdue).toHaveReturnedWith('first')
    vi.advanceTimersByTime(100000)
    expect(onOverdue).toHaveBeenCalledOnce()
  })

  // As long as respondToTask gives it.
  it('is given longer the more bytes there are to upload', async () => {
    const item = queue.put(TASK_A, { text: '字'.repeat(333333) })
    queue.send(item, TASK_A, { post: () => new Promise(() => {}), messages: [] })
    expect(stored()[0].overdueAt - Date.now()).toBeGreaterThan(130000)
  })

  it('is free again as soon as that tab says it failed', () => {
    theirs({ overdueAt: Date.now() + 40000 })
    tell()
    theirs({})
    tell()
    expect(underWay()).toEqual([false])
  })

  it('is left for the next page when this one is closed, wherever it was by then', async () => {
    const scope = effectScope()
    queue = scope.run(() => useQueuedMessages({ target: () => TASK_A, storage }))
    const item = queue.put(TASK_A, { text: 'now' })
    queue.send(item, TASK_A, { post: () => new Promise(() => {}), messages: [] })
    await nextTick()
    expect(stored()[0]).toMatchObject({ direct: true, overdueAt: expect.any(Number) })
    scope.stop()
    window.dispatchEvent(new Event('pagehide'))
    expect(stored()[0]).toEqual({ id: item.id, key: item.key, text: 'now', atts: [], tried: true, alike: 0 })
  })
})

describe('a message counting down for the send delay', () => {
  const written = { text: 'wait', atts: [{ filename: 'a.png' }] }
  const post = vi.fn(() => Promise.resolve({ task: {} }))
  beforeEach(() => {
    vi.useFakeTimers()
    post.mockClear()
  })
  afterEach(() => vi.useRealTimers())

  it('is stored from the start, and holds up no other', () => {
    const key = queue.countDown(TASK_A, written, 5)
    expect(stored()).toEqual([expect.objectContaining({ ...written, key, held: 'counting', refused: true })])
    queue.enqueue({ text: 'second' })
    expect(queue.next().item.text).toBe('second')
    expect(queue.put(TASK_A, { text: 'third' }).text).toBe('second')
  })

  it('goes at the end, under the key it had', async () => {
    const key = queue.countDown(TASK_A, written, 5)
    const item = queue.put(TASK_A, written, key)
    expect(item).toMatchObject({ ...written, key, direct: true })
    await queue.send(item, TASK_A, { post, messages: [] })
    expect(post).toHaveBeenCalledOnce()
    expect(stored()).toEqual([])
  })

  it('goes behind what is still to be sent', () => {
    queue.enqueue({ text: 'first' })
    const key = queue.countDown(TASK_A, written, 5)
    expect(queue.put(TASK_A, written, key).text).toBe('first')
  })

  it('leaves the queue when it is taken back', () => {
    const key = queue.countDown(TASK_A, written, 5)
    expect(queue.takeBack(TASK_A, key)).toBe(true)
    expect(stored()).toEqual([])
  })

  it('waits for the person once its tab is closed, and never goes by itself', () => {
    const key = queue.countDown(TASK_A, written, 5)
    window.dispatchEvent(new Event('pagehide'))
    expect(stored()).toEqual([{ id: expect.any(Number), key, ...written, held: true, refused: true }])
    // Brought back by the browser, the page leaves it alone too.
    expect(queue.put(TASK_A, written, key)).toBeNull()

    const reopened = useQueuedMessages({ target: () => TASK_A, storage })
    expect(reopened.queued.value).toHaveLength(1)
    expect(reopened.underWay(reopened.queued.value[0])).toBe(false)
    expect(reopened.next()).toBeNull()
    reopened.promote(reopened.queued.value[0].id)
    expect(reopened.next().item).toMatchObject({ ...written, key })
  })

  it('waits for the person too when its tab died without a word, a moment after its end', () => {
    theyLeave(storage, [{ id: 1, key: 'k1', ...written, held: 'counting', refused: true, direct: true, overdueAt: Date.now() + 10000 }])
    const other = useQueuedMessages({ target: () => TASK_A, storage })
    expect(other.underWay(other.queued.value[0])).toBe(true)
    vi.advanceTimersByTime(10000)
    expect(other.underWay(other.queued.value[0])).toBe(false)
    expect(other.next()).toBeNull()
  })

  // A tab the browser froze: by the time it goes on, its countdown is overdue.
  it.each([
    ['sent', () => []],
    ['rewritten', ([m]) => [{ ...m, key: 'k2', text: 'better', held: true }]],
    ['moved to the front', ([m]) => [{ ...m, held: undefined, refused: undefined }]],
  ])('is left alone once another tab has %s it', (_, change) => {
    const key = queue.countDown(TASK_A, written, 5)
    const theirs = change(stored())
    theyLeave(storage, theirs)
    const left = stored()
    window.dispatchEvent(new Event('pagehide'))
    expect(queue.takeBack(TASK_A, key)).toBe(false)
    expect(queue.put(TASK_A, written, key)).toBeNull()
    expect(stored()).toEqual(left)
  })

  it('is given back once its writer has signed out elsewhere', () => {
    lastShown.person = 'u1'
    lastShown.ownerKept = true
    storage.setItem('agentrq:owner', 'u1')
    const mine = useQueuedMessages({ target: () => TASK_A, storage })
    const key = mine.countDown(TASK_A, written, 5)
    theyLeave(storage, [])
    storage.removeItem('agentrq:owner')
    expect(mine.put(TASK_A, written, key)).toBeUndefined()
    expect(mine.takeBack(TASK_A, key)).toBe(true)
    expect(stored()).toEqual([])
  })
})

describe('two pages with one queue', () => {
  it('each show what the other did, until they are closed', () => {
    const scope = effectScope()
    const other = scope.run(() => useQueuedMessages({ target: () => TASK_A, storage }))
    queue.enqueue({ text: 'first' })
    expect(other.queued.value.map((m) => m.text)).toEqual(['first'])
    scope.stop()
    queue.enqueue({ text: 'second' })
    expect(other.queued.value).toHaveLength(1)
  })

  it('follow what another tab writes', () => {
    queue.enqueue({ text: 'first' })
    const [{ key }] = stored()
    theyLeave(storage, [])
    window.dispatchEvent(new StorageEvent('storage', { key: 'theme' }))
    window.dispatchEvent(new StorageEvent('storage', { key: null }))
    expect(queue.queued.value).toHaveLength(1)
    window.dispatchEvent(new StorageEvent('storage', { key: `${KEY_A}:${key}` }))
    expect(queue.queued.value).toEqual([])
  })
})

describe('surviving a reload', () => {
  it('loads what the last session left queued', () => {
    queue.enqueue({ text: 'from before' })
    const reopened = useQueuedMessages({ target: () => TASK_A, storage })
    expect(reopened.queued.value.map((m) => m.text)).toEqual(['from before'])
  })

  it('keeps ids unique across the reload', () => {
    queue.enqueue({ text: 'from before' })
    const reopened = useQueuedMessages({ target: () => TASK_A, storage })
    reopened.enqueue({ text: 'and now this' })
    const [a, b] = reopened.queued.value
    expect(a.id).not.toBe(b.id)
  })

  it('gives a message queued before there were keys one, and keeps it', () => {
    storage.setItem(KEY_A, JSON.stringify([{ id: 1, text: 'old', atts: [] }]))
    const { key } = useQueuedMessages({ target: () => TASK_A, storage }).queued.value[0]
    expect(key).toBeTruthy()
    expect(useQueuedMessages({ target: () => TASK_A, storage }).queued.value[0].key).toBe(key)
  })

  // One list, as an earlier release kept it, with its second moved to the front.
  it('takes over the queue an earlier release left, in its order', () => {
    const list = [{ id: 20, key: 'k2', text: 'moved up', atts: [] }, { id: 10, key: 'k1', text: 'first', atts: [] }, { id: 30, key: 'k3', text: 'last', atts: [], held: true, refused: true }]
    storage.setItem(KEY_A, JSON.stringify(list))
    const reopened = useQueuedMessages({ target: () => TASK_A, storage })
    reopened.enqueue({ text: 'new' })
    expect(reopened.queued.value.map((m) => m.text)).toEqual(['moved up', 'first', 'last', 'new'])
    expect(reopened.queued.value[2]).toMatchObject(list[2])
    expect(storage.getItem(KEY_A)).toBeNull()
  })

  // A tab of that release still open writes its list again, with its copy of
  // what has changed here since.
  it('takes what such a tab adds, and not its older copy of the rest', () => {
    queue.enqueue({ text: 'first' })
    const [first] = stored()
    queue.hold()
    storage.setItem(KEY_A, JSON.stringify([first, { id: first.id + 1, key: 'k2', text: 'theirs', atts: [] }]))
    window.dispatchEvent(new StorageEvent('storage', { key: KEY_A }))
    expect(queue.queued.value.map((m) => [m.text, !!m.held])).toEqual([['first', true], ['theirs', false]])
  })

  it('reads a queue it cannot parse as an empty one', () => {
    storage.setItem(KEY_A, 'not json')
    const reopened = useQueuedMessages({ target: () => TASK_A, storage })
    expect(reopened.queued.value).toEqual([])
  })

  it('reads a stored value that is not a list as an empty queue', () => {
    storage.setItem(KEY_A, '{"text":"a single message"}')
    const reopened = useQueuedMessages({ target: () => TASK_A, storage })
    expect(reopened.queued.value).toEqual([])
  })
})

describe('switching task', () => {
  it('shows the queue belonging to the task now open', async () => {
    queue.enqueue({ text: 'for A' })
    target.value = TASK_B
    await nextTick()
    expect(queue.queued.value).toEqual([])
  })

  it('leaves the other task\'s queue where it was', async () => {
    queue.enqueue({ text: 'for A' })
    target.value = TASK_B
    await nextTick()
    queue.enqueue({ text: 'for B' })
    target.value = TASK_A
    await nextTick()
    expect(queue.queued.value.map((m) => m.text)).toEqual(['for A'])
  })

  it('stores nothing while no task is open, having nowhere to key it', () => {
    const unopened = useQueuedMessages({ target: () => ({}), storage })
    unopened.enqueue({ text: 'nowhere to put this' })
    expect(storage.data.size).toBe(0)
  })
})

describe('a storage that will not cooperate', () => {
  /** A storage with room for short queues only, and a second page on it. */
  function nearlyFull() {
    const small = fakeStorage()
    const setItem = small.setItem
    small.setItem = (key, value) => {
      if (value.length > 300) throw new Error('QuotaExceededError')
      setItem.call(small, key, value)
    }
    return { small, page: useQueuedMessages({ target: () => TASK_A, storage: small }) }
  }
  const big = { text: 'big', atts: [{ filename: 'c', data: 'x'.repeat(300) }] }
  const shown = (page) => page.queued.value.map((m) => m.text)

  // Another tab's changes go to storage alone: this one's copy must not undo them.
  it('takes what another tab queued, changed or removed in a queue only partly stored', () => {
    const { small, page } = nearlyFull()
    page.enqueue({ text: 'sent there' })
    page.enqueue({ text: 'edited there' })
    page.enqueue(big)

    // What the other tab writes: it saw only what was stored.
    const [, second] = kept(small)
    theyLeave(small, [{ ...second, key: 'k2', text: 'edited' }, { id: Date.now() + 9, key: 'k3', text: 'run tests', atts: [] }])
    page.enqueue({ text: 'here' })

    // The edit stays in its place, before what was written after it.
    expect(shown(page)).toEqual(['edited', 'big', 'run tests', 'here'])
    expect(kept(small).map((m) => m.text)).toEqual(['edited', 'run tests', 'here'])
    expect(countUnsaved()).toBe(1)
  })

  it('takes a move another tab made', () => {
    const { small, page } = nearlyFull()
    page.enqueue({ text: 'x' })
    page.enqueue({ text: 'y' })
    page.enqueue(big)
    const [x, y] = kept(small)
    theyLeave(small, [x, { ...y, order: x.id - 1 }])
    page.enqueue({ text: 'here' })
    expect(shown(page)).toEqual(['y', 'x', 'big', 'here'])
  })

  // Nothing but the one moved passes what only this tab holds.
  it('moves only what another tab moved, past a message storage did not take', () => {
    const { small, page } = nearlyFull()
    page.enqueue({ text: 'x' })
    page.enqueue(big)
    page.enqueue({ text: 'y' })
    const [x, y] = kept(small)
    theyLeave(small, [x, { ...y, order: x.id - 1 }])
    page.enqueue({ text: 'here' })
    expect(shown(page)).toEqual(['y', 'x', 'big', 'here'])
  })

  it('keeps its own copy where storage cannot be read', () => {
    const { small, page } = nearlyFull()
    page.enqueue(big)
    small.getItem = small.setItem = () => {
      throw new Error('SecurityError')
    }
    page.enqueue({ text: 'after' })
    expect(shown(page)).toEqual(['big', 'after'])
  })

  it('still queues in memory when the write is refused', () => {
    const full = fakeStorage()
    full.setItem = () => {
      throw new Error('QuotaExceededError')
    }
    const overflowing = useQueuedMessages({ target: () => TASK_A, storage: full })
    overflowing.enqueue({ text: 'too big to keep' })
    expect(overflowing.queued.value.map((m) => m.text)).toEqual(['too big to keep'])
  })

  // Leaving its task must not lose it either, and logging out must warn of it.
  it('keeps what storage refused past its page, until it is gone or its writer is', () => {
    const full = fakeStorage()
    full.setItem = () => {
      throw new Error('QuotaExceededError')
    }
    const page = () => useQueuedMessages({ target: () => TASK_A, storage: full })
    page().enqueue({ text: 'too big to keep' })
    expect(page().queued.value.map((m) => m.text)).toEqual(['too big to keep'])
    expect(countUnsaved()).toBe(1)

    full.removeItem = full.setItem
    page().remove(page().queued.value[0].id)
    expect(countUnsaved()).toBe(0)

    // The session's end leaves what is unsent; its writer's does not.
    page().enqueue({ text: 'again' })
    forgetPersonState()
    expect(countUnsaved()).toBe(1)
    forgetUnsaved()
    expect(page().queued.value).toEqual([])
  })

  // The old copy left there would bring back, and send, what was deleted.
  it('keeps in storage what fits of a queue that does not', () => {
    const small = fakeStorage()
    const setItem = small.setItem
    small.setItem = (key, value) => {
      if (value.length > 300) throw new Error('QuotaExceededError')
      setItem.call(small, key, value)
    }
    const page = useQueuedMessages({ target: () => TASK_A, storage: small })
    const there = () => kept(small).map((m) => m.text)
    page.enqueue({ text: 'first', atts: [{ filename: 'a', data: 'x'.repeat(100) }] })
    page.enqueue({ text: 'big', atts: [{ filename: 'c', data: 'x'.repeat(300) }] })
    page.enqueue({ text: 'after it' })
    expect(there()).toEqual(['first', 'after it'])
    expect(shown(page)).toEqual(['first', 'big', 'after it'])

    page.edit(page.queued.value[0].id, 'y'.repeat(300))
    expect(there()).toEqual(['after it'])
    expect(countUnsaved()).toBe(2)
  })

  it('stores what it held in memory once there is room', () => {
    let room = false
    const small = fakeStorage()
    const setItem = small.setItem
    small.setItem = function (key, value) {
      if (!room) throw new Error('QuotaExceededError')
      setItem.call(this, key, value)
    }
    const page = useQueuedMessages({ target: () => TASK_A, storage: small })
    page.enqueue({ text: 'first' })
    expect(countUnsaved()).toBe(1)
    room = true
    page.enqueue({ text: 'second' })
    expect(kept(small).map((m) => m.text)).toEqual(['first', 'second'])
    expect(countUnsaved()).toBe(0)
  })

  it.each([['nobody', null], ['somebody else', 'bob']])('stores and sends nothing of a page whose browser is %s\'s by now', async (_, owner) => {
    storage.setItem('agentrq:owner', 'alice')
    Object.assign(lastShown, { person: 'alice', ownerKept: true })
    const page = useQueuedMessages({ target: () => TASK_A, storage })
    page.enqueue({ text: 'queued' })
    expect(texts()).toEqual(['queued'])
    const { item: next, target: to } = page.next()

    theyLeave(storage, [])
    if (owner) storage.setItem('agentrq:owner', owner)
    else storage.removeItem('agentrq:owner')
    const post = vi.fn()
    expect(page.put(TASK_A, { text: 'was waiting' })).toBeUndefined()
    expect(await page.send(next, to, { post, messages: [] })).toEqual({})
    expect(post).not.toHaveBeenCalled()
    expect(stored()).toEqual([])
    expect(countUnsaved()).toBe(0)
  })

  // Full or refused when she signed in, so storage never had her name.
  it('knows whose page it is where storage does not', () => {
    Object.assign(lastShown, { person: 'alice', ownerKept: false })
    const page = useQueuedMessages({ target: () => TASK_A, storage })
    page.enqueue({ text: 'queued' })
    expect(texts()).toEqual(['queued'])

    storage.setItem('agentrq:owner', 'bob')
    page.enqueue({ text: 'was waiting' })
    storage.removeItem('agentrq:owner')
    lastShown.person = 'bob'
    page.enqueue({ text: 'was waiting too' })
    expect(texts()).toEqual(['queued'])
  })

  it('still queues in memory when there is no storage at all', () => {
    const privateWindow = useQueuedMessages({ target: () => TASK_A, storage: null })
    privateWindow.enqueue({ text: 'nothing to write to' })
    expect(privateWindow.queued.value.map((m) => m.text)).toEqual(['nothing to write to'])
  })

  it('reads an unreadable storage as an empty queue', () => {
    const locked = fakeStorage()
    locked.getItem = () => {
      throw new Error('SecurityError')
    }
    const blocked = useQueuedMessages({ target: () => TASK_A, storage: locked })
    expect(blocked.queued.value).toEqual([])
  })
})

describe('a task moved to another workspace', () => {
  const MOVED = { workspaceId: 'ws2', taskId: 'task-a' }
  const at = (to) => texts(queueStorageKey(to.workspaceId, to.taskId))

  it('takes what waits along, behind what is queued there', () => {
    theyLeave(storage, [{ id: 1, key: 'k', text: 'there', atts: [] }], queueStorageKey('ws2', 'task-a'))
    queue.enqueue({ text: 'one' })
    queue.enqueue({ text: 'two' })
    queue.carry(MOVED)
    expect(at(TASK_A)).toEqual([])
    expect(at(MOVED)).toEqual(['there', 'one', 'two'])
  })

  it('leaves the message on its way to whoever is sending it', async () => {
    const item = queue.put(TASK_A, { text: 'going' })
    let answer
    const sent = queue.send(item, TASK_A, { post: () => new Promise((resolve) => { answer = resolve }), messages: [] })
    queue.enqueue({ text: 'waiting' })
    queue.carry(MOVED)
    expect(at(TASK_A)).toEqual(['going'])
    expect(at(MOVED)).toEqual(['waiting'])
    answer({ task: {} })
    await sent
    expect(at(TASK_A)).toEqual([])
  })

  it('takes one whose send fails after the move along too', async () => {
    const item = queue.put(TASK_A, { text: 'going' })
    let fail
    const sent = queue.send(item, TASK_A, { post: () => new Promise((_, reject) => { fail = reject }), messages: [] })
    queue.carry(MOVED)
    fail(Object.assign(new Error('not found'), { status: 404 }))
    expect((await sent).error.message).toBe('not found')
    expect(at(TASK_A)).toEqual([])
    expect(at(MOVED)).toEqual(['going'])
  })

  it('does not take along what another tab has taken already', () => {
    queue.enqueue({ text: 'one' })
    const [one] = queue.queued.value
    // That tab wrote both queues; this one has not heard of it yet.
    theyLeave(storage, [one], queueStorageKey('ws2', 'task-a'))
    queue.carry(MOVED)
    expect(at(MOVED)).toEqual(['one'])
    theyLeave(storage, [])
    queue.carry(MOVED)
    expect(at(MOVED)).toEqual(['one'])
  })

  it('writes nothing with nothing waiting', () => {
    queue.carry(MOVED)
    expect(storage.data.size).toBe(0)
  })
})
