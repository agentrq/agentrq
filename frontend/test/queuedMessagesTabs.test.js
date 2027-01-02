// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

// Two tabs on one task's queue. A browser runs them in processes of their own,
// and each hears of the other's writes to localStorage a moment late.

import { beforeEach, describe, expect, it, vi } from 'vitest'

const TASK = { workspaceId: 'ws1', taskId: 't1' }

/** One browser's storage: a tab's write is its own at once, the others' on `settle`. */
function browser() {
  const tabs = []
  let wire = []
  const write = (from, key, value) => {
    const old = from.data[key]
    if (value === undefined) delete from.data[key]
    else from.data[key] = value
    if (old !== value) wire.push({ from, key, value })
  }
  const open = async () => {
    vi.resetModules()
    const { useQueuedMessages } = await import('../src/composables/useQueuedMessages')
    const tab = { data: Object.assign({}, ...tabs.slice(0, 1).map((t) => t.data)) }
    const storage = new Proxy(tab.data, {
      get: (data, name) => ({
        getItem: (k) => data[k] ?? null,
        setItem: (k, v) => write(tab, k, String(v)),
        removeItem: (k) => write(tab, k, undefined),
      })[name],
    })
    tabs.push(tab)
    tab.queue = useQueuedMessages({ target: () => TASK, storage })
    tab.texts = () => tab.queue.queued.value.map((m) => m.text)
    return tab
  }
  // The browser takes the writes in the order they came, and the last one to a
  // key is what every tab ends with.
  const settle = () => {
    const sent = wire
    wire = []
    for (const { key, value } of sent) {
      for (const tab of tabs) {
        if (value === undefined) delete tab.data[key]
        else tab.data[key] = value
      }
    }
    for (const { key } of sent) window.dispatchEvent(new StorageEvent('storage', { key }))
  }
  return { open, settle }
}

let one
let two
let settle

beforeEach(async () => {
  const b = browser()
  settle = b.settle
  one = await b.open()
  two = await b.open()
})

describe('a message written in one tab while another changes the queue', () => {
  it('stays when the other tab\'s message is accepted at that moment', async () => {
    let accept
    const sent = one.queue.send(one.queue.put(TASK, { text: 'first' }), TASK, { post: () => new Promise((resolve) => { accept = resolve }), messages: [] })
    settle()
    expect(two.texts()).toEqual(['first'])

    two.queue.enqueue({ text: 'second' })
    accept({ task: {} })
    await sent
    settle()
    expect(one.texts()).toEqual(['second'])
    expect(two.texts()).toEqual(['second'])
  })

  it('stays when the other tab writes one in the same millisecond, each its own to change', () => {
    vi.spyOn(Date, 'now').mockReturnValue(1_800_000_000_000)
    one.queue.enqueue({ text: 'from one' })
    two.queue.enqueue({ text: 'from two' })
    vi.restoreAllMocks()
    settle()
    expect(one.texts().sort()).toEqual(['from one', 'from two'])
    expect(two.texts()).toEqual(one.texts())

    one.queue.remove(one.queue.queued.value.find((m) => m.text === 'from one').id)
    settle()
    expect(two.texts()).toEqual(['from two'])
  })

  it.each([
    ['deletes', (tab) => tab.queue.remove(tab.queue.queued.value[0].id), ['second']],
    ['rewrites', (tab) => tab.queue.edit(tab.queue.queued.value[0].id, 'better'), ['better', 'second']],
    ['holds, as Stop does,', (tab) => tab.queue.hold(), ['first', 'second']],
    ['sends next', (tab) => tab.queue.promote(tab.queue.queued.value[0].id), ['first', 'second']],
  ])('stays when the other tab %s another at that moment', (_, change, left) => {
    one.queue.enqueue({ text: 'first' })
    settle()
    two.queue.enqueue({ text: 'second' })
    change(one)
    settle()
    expect(one.texts()).toEqual(left)
    expect(two.texts()).toEqual(left)
  })
})

describe('a message counting down in one tab', () => {
  it('is on its way to the other, which neither sends it nor waits for it', () => {
    one.queue.countDown(TASK, { text: 'wait' }, 5)
    settle()
    expect(two.queue.underWay(two.queue.queued.value[0])).toBe(true)
    two.queue.enqueue({ text: 'second' })
    expect(two.queue.next().item.text).toBe('second')
  })

  it('goes under one key when both send it before either hears of the other', async () => {
    vi.useFakeTimers()
    const counted = one.queue.countDown(TASK, { text: 'wait' }, 5)
    settle()
    // The first tab was frozen past its countdown.
    vi.advanceTimersByTime(60_000)
    two.queue.promote(two.queue.queued.value[0].id)
    vi.useRealTimers()
    const keys = []
    const post = (_, item) => { keys.push(item.key); return Promise.resolve({ task: {} }) }
    await Promise.all([
      one.queue.send(one.queue.put(TASK, { text: 'wait' }, counted), TASK, { post, messages: [] }),
      two.queue.send(two.queue.next().item, TASK, { post, messages: [] }),
    ])
    settle()
    expect(keys).toEqual([counted, counted])
    expect(one.texts()).toEqual([])
    expect(two.texts()).toEqual([])
  })
})
