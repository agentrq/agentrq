// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { createApp, h, nextTick, reactive, withDirectives } from 'vue'

import { scrollToBottom } from '../src/composables/useChatScroll'
import { settle, vSettled } from '../src/composables/useSettledAnswer'

const Cards = {
  props: { cards: { type: Array, required: true }, tick: { type: Number, default: 0 } },
  emits: ['answer'],
  setup: (props, { emit }) => () => h('div', props.cards.map((c) => withDirectives(
    h('section', { key: c.key ?? c.id, 'data-id': c.id, 'data-tick': props.tick },
      [h('button', { type: 'button', onClick: () => emit('answer', c.id) }, 'Allow'),
        h('button', { type: 'button', 'data-not-an-answer': '', onClick: () => emit('answer', 'opened') }, 'Open')]),
    [[vSettled, c.id]],
  ))),
}

// Where each card stands; jsdom lays nothing out.
let tops
let app
let root
let state
let emitted

beforeEach(() => {
  vi.useFakeTimers({ toFake: ['setInterval', 'clearInterval', 'performance'] })
  settle.ms = 500
  tops = {}
  vi.spyOn(Element.prototype, 'getBoundingClientRect').mockImplementation(function () {
    const top = tops[this.dataset.id] ?? 0
    return { left: 0, right: 100, top, bottom: top + 20 }
  })
})

afterEach(() => {
  app?.unmount()
  app = null
  root?.remove()
  settle.ms = 0
  vi.restoreAllMocks()
  vi.useRealTimers()
})

function show(cards) {
  state = reactive({ cards, tick: 0 })
  emitted = []
  root = document.body.appendChild(document.createElement('div'))
  app = createApp({ render: () => h(Cards, { ...state, onAnswer: (id) => emitted.push(id) }) })
  app.mount(root)
}
const redraw = async (changes) => {
  Object.assign(state, changes)
  await nextTick()
}
const list = () => root.firstElementChild
const button = (id) => root.querySelector(`[data-id="${id}"] button`)
const click = (id, detail = 1) => {
  const event = new MouseEvent('click', { bubbles: true, cancelable: true, detail })
  button(id).dispatchEvent(event)
  return event
}
const answers = () => [...emitted]
const wait = (ms) => vi.advanceTimersByTime(ms)

describe('an answer button on a card', () => {
  it('takes no answer while its card is new, and takes one after', () => {
    show([{ id: 'a' }])
    expect(click('a').defaultPrevented).toBe(true)
    wait(499)
    click('a')
    expect(answers()).toEqual([])
    wait(1)
    click('a')
    expect(answers()).toEqual(['a'])
  })

  it('gives the second click of a double click to no other card', async () => {
    show([{ id: 'a' }, { id: 'b' }])
    tops = { a: 0, b: 40 }
    wait(1000)
    click('a')
    // The answered card goes and the next one moves to where it was.
    await redraw({ cards: [{ id: 'b' }] })
    tops = { b: 0 }
    wait(150)
    click('b', 2)
    expect(answers()).toEqual(['a'])
    // Still the same run of clicks, however long the system allows it.
    wait(1000)
    click('b', 2)
    click('b', 3)
    expect(answers()).toEqual(['a'])
    click('b')
    expect(answers()).toEqual(['a', 'b'])
  })

  it('drops a single click on a card that has just moved, sampled or not', () => {
    show([{ id: 'a' }])
    wait(1000)
    // Moved since the last look: the click finds out.
    tops = { a: 40 }
    click('a')
    wait(499)
    click('a')
    expect(answers()).toEqual([])
    wait(1)
    click('a')
    expect(answers()).toEqual(['a'])

    // Moved and seen by the sampling: the wait counts from then.
    tops = { a: 80 }
    wait(100)
    wait(500)
    click('a')
    expect(answers()).toEqual(['a', 'a'])
  })

  it('takes a second quick click on the card the first one hit', () => {
    show([{ id: 'a' }])
    wait(1000)
    click('a')
    click('a', 2)
    expect(answers()).toEqual(['a', 'a'])
  })

  it('starts again when the same row shows another card', async () => {
    show([{ key: 'row', id: 'first' }])
    wait(1000)
    click('first')
    await redraw({ cards: [{ key: 'row', id: 'second' }] })
    click('second', 2)
    expect(answers()).toEqual(['first'])
    wait(500)
    // A later click of the run that began on the card before.
    click('second', 2)
    expect(answers()).toEqual(['first'])
    click('second')
    expect(answers()).toEqual(['first', 'second'])
  })

  it('looks again when the page draws it again', async () => {
    show([{ id: 'a' }])
    wait(1000)
    tops = { a: 40 }
    await redraw({ tick: 1 })
    wait(400)
    click('a')
    expect(answers()).toEqual([])
    wait(100)
    click('a')
    expect(answers()).toEqual(['a'])
  })

  it('is not moved by a scroll alone', () => {
    show([{ id: 'a' }])
    wait(1000)
    // Scrolled by 40: up on the screen, at the same place in as much content.
    list().scrollTop = 40
    tops = { a: -40 }
    click('a')
    // Seen by the sampling too, and scrolled back.
    wait(100)
    list().scrollTop = 0
    tops = { a: 0 }
    click('a')
    expect(answers()).toEqual(['a', 'a'])
  })

  it('is moved when the content shrinks and the scroll is pulled up with it', () => {
    let height = 900
    show([{ id: 'a' }])
    Object.defineProperty(list(), 'scrollHeight', { get: () => height })
    wait(1000)
    list().scrollTop = 200
    tops = { a: -200 }
    wait(1000)
    // What was below goes: the browser scrolls back, the card slides down.
    height = 800
    list().scrollTop = 100
    tops = { a: -100 }
    click('a')
    expect(answers()).toEqual([])
    wait(500)
    click('a')
    expect(answers()).toEqual(['a'])
  })

  it('is moved when the box around it grows and the scroll is pulled up with it', () => {
    let box = 400
    show([{ id: 'a' }])
    Object.defineProperty(list(), 'clientHeight', { get: () => box })
    wait(1000)
    list().scrollTop = 200
    tops = { a: -200 }
    wait(1000)
    // As much content, but the box shows more of it: the card slides down.
    box = 500
    list().scrollTop = 100
    tops = { a: -100 }
    click('a')
    expect(answers()).toEqual([])
  })

  // A thread that follows its newest message: the list is the box that scrolls.
  async function thread() {
    let height = 200
    let scrolled = 0
    vi.spyOn(Element.prototype, 'getBoundingClientRect').mockImplementation(function () {
      const top = (tops[this.dataset.id] ?? 0) - scrolled
      return { left: 0, right: 100, top, bottom: top + 20 }
    })
    show([{ id: 'a' }, { id: 'b' }])
    Object.defineProperty(list(), 'scrollHeight', { get: () => height })
    Object.defineProperty(list(), 'scrollTop', {
      get: () => scrolled,
      set: (v) => { scrolled = Math.min(v, height - 200) },
    })
    tops = { a: 0, b: 40 }
    wait(1000)
    const follow = () => scrollToBottom(() => list(), (fn) => fn())
    // A message arrives: the list is drawn again, taller.
    const message = async (tall, tick) => {
      height += tall
      await redraw({ tick })
    }
    return { follow, message }
  }

  it('is moved when the chat scrolls itself to a new message', async () => {
    const { follow, message } = await thread()
    await message(40, 1)
    follow()
    click('b')
    expect(answers()).toEqual([])
    wait(500)
    click('b')
    expect(answers()).toEqual(['b'])
  })

  it('is not held anew by a chat that was at its newest message already', async () => {
    const { follow } = await thread()
    follow()
    click('b')
    expect(answers()).toEqual(['b'])
  })

  it('keeps its age when the chat scrolls a box it is not in', () => {
    show([{ id: 'a' }])
    wait(1000)
    let scrolled = 0
    const box = document.body.appendChild(document.createElement('div'))
    Object.defineProperty(box, 'scrollTop', { get: () => scrolled, set: (v) => { scrolled = v } })
    Object.defineProperty(box, 'scrollHeight', { get: () => 400 })
    scrollToBottom(() => box, (fn) => fn())
    box.remove()
    click('a')
    expect(answers()).toEqual(['a'])
  })

  it('is moved when the box scrolls sideways because its content got narrower', async () => {
    let width = 300
    let scrolled = 100
    vi.spyOn(Element.prototype, 'getBoundingClientRect').mockImplementation(() => (
      { left: 100 - scrolled, right: 200 - scrolled, top: 0, bottom: 20 }
    ))
    show([{ id: 'a' }])
    Object.defineProperty(list(), 'scrollWidth', { get: () => width })
    Object.defineProperty(list(), 'scrollLeft', { get: () => scrolled })
    wait(1000)
    width = 200
    scrolled = 0
    click('a')
    expect(answers()).toEqual([])
  })

  it('does not measure a row that holds nothing back', () => {
    show([{ id: null, key: 'n' }])
    const measured = Element.prototype.getBoundingClientRect.mock.calls.length
    wait(1000)
    expect(Element.prototype.getBoundingClientRect.mock.calls.length).toBe(measured)
  })

  it('is not moved by content that changes and leaves it where it was', () => {
    let height = 900
    show([{ id: 'a' }])
    Object.defineProperty(list(), 'scrollHeight', { get: () => height })
    wait(1000)
    height = 1200
    wait(100)
    // What was above grows and the scroll keeps the card where it stood.
    list().scrollTop = 60
    click('a')
    // A scroll after it is still a scroll.
    wait(100)
    list().scrollTop = 90
    tops = { a: -30 }
    click('a')
    expect(answers()).toEqual(['a', 'a'])
  })

  it('keeps its age when the list is rebuilt and it is back where it was', async () => {
    show([{ id: 'a' }, { id: 'b' }])
    tops = { a: 0, b: 40 }
    wait(1000)
    await redraw({ cards: [] })
    wait(200)
    await redraw({ cards: [{ id: 'a' }, { id: 'b' }] })
    click('b')
    expect(answers()).toEqual(['b'])

    // Back somewhere else, or back late, it is a new card.
    await redraw({ cards: [] })
    tops = { a: 0, b: 0 }
    await redraw({ cards: [{ id: 'b' }] })
    click('b')
    wait(1000)
    await redraw({ cards: [] })
    wait(1000)
    await redraw({ cards: [{ id: 'b' }] })
    click('b')
    expect(answers()).toEqual(['b'])
  })

  it('leaves a button beside the answers alone', () => {
    show([{ id: 'a' }])
    const open = root.querySelectorAll('button')[1]
    open.click()
    const repeat = new KeyboardEvent('keydown', { key: 'Enter', repeat: true, bubbles: true, cancelable: true })
    open.dispatchEvent(repeat)
    expect(answers()).toEqual(['opened'])
    expect(repeat.defaultPrevented).toBe(false)
  })

  it('lets a held Enter click nothing', () => {
    show([{ id: 'a' }])
    const press = (init) => {
      const event = new KeyboardEvent('keydown', { bubbles: true, cancelable: true, ...init })
      button('a').dispatchEvent(event)
      return event.defaultPrevented
    }
    expect(press({ key: 'Enter', repeat: true })).toBe(true)
    expect(press({ key: 'Enter' })).toBe(false)
    expect(press({ key: 'Tab', repeat: true })).toBe(false)
  })

  it('holds a key press to the same rule', () => {
    show([{ id: 'a' }])
    click('a', 0)
    expect(answers()).toEqual([])
    wait(500)
    click('a', 0)
    expect(answers()).toEqual(['a'])
  })

  it('holds nothing back without a card to name', () => {
    show([{ id: null }])
    root.querySelector('button').click()
    const repeat = new KeyboardEvent('keydown', { key: 'Enter', repeat: true, bubbles: true, cancelable: true })
    root.querySelector('button').dispatchEvent(repeat)
    expect(answers()).toEqual([null])
    expect(repeat.defaultPrevented).toBe(false)
  })

  it('stops watching once no card is left', async () => {
    show([{ id: 'a' }, { id: 'b' }])
    expect(vi.getTimerCount()).toBe(1)
    await redraw({ cards: [{ id: 'b' }] })
    expect(vi.getTimerCount()).toBe(1)
    await redraw({ cards: [] })
    expect(vi.getTimerCount()).toBe(0)
  })
})
