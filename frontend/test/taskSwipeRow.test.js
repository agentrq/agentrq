// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * A task row on a phone slides left to show the buttons a desktop shows on
 * hover, the way a phone's mail list does: one row open at a time, a tap on
 * the open row shuts it, and a scroll is left alone.
 */

import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { createApp, h, nextTick, reactive } from 'vue'
import TaskSwipeRow, { openRow, BUTTON_WIDTH } from '../src/components/TaskSwipeRow.vue'
import { swipeActions } from '../src/composables/useTaskRowActions'

const ACTIONS = [{ key: 'edit', label: 'Edit' }, { key: 'delete', label: 'Delete' }]
const TRAY = ACTIONS.length * BUTTON_WIDTH

let app
let el
const state = reactive({ enabled: true, actions: ACTIONS })
const onAction = vi.fn()
const onRowClick = vi.fn()

function mount(keys = ['a']) {
  el = document.createElement('div')
  document.body.appendChild(el)
  app = createApp({
    render: () => keys.map((k) => h(TaskSwipeRow, { key: k, rowKey: k, enabled: state.enabled, actions: state.actions, onAction },
      () => h('div', { class: 'row', 'data-row': k, onClick: () => onRowClick(k) }, `task ${k}`))),
  })
  app.mount(el)
}

const row = (k = 'a') => el.querySelector(`[data-row="${k}"]`)
const slider = (k = 'a') => el.querySelector(`[data-row="${k}"]`).parentElement
const tray = (k = 'a') => el.querySelector(`[data-row="${k}"]`).closest('[data-test=swipe-row]').querySelector('[data-test=swipe-tray]')
const fire = (target, type, x, y = 0, extra = {}) =>
  target.dispatchEvent(new MouseEvent(type, { bubbles: true, cancelable: true, clientX: x, clientY: y, ...extra }))

async function swipe(k, dx, dy = 0) {
  const s = slider(k)
  fire(s, 'pointerdown', 300, 100)
  fire(s, 'pointermove', 300 + dx / 2, 100 + dy / 2)
  fire(s, 'pointermove', 300 + dx, 100 + dy)
  await nextTick()
  const during = s.style.transform
  fire(s, 'pointerup', 300 + dx, 100 + dy)
  await nextTick()
  return during
}

beforeEach(() => {
  openRow.value = null
  state.enabled = true
  state.actions = ACTIONS
  vi.clearAllMocks()
})
afterEach(() => {
  app?.unmount()
  document.body.innerHTML = ''
})

describe('a task row on a phone', () => {
  it('rests shut, with no tray behind it', () => {
    mount()
    expect(tray()).toBeNull()
    expect(slider().style.transform).toBe('')
    expect(slider().className).toContain('touch-pan-y')
  })

  it('opens on a swipe left past half the tray, showing each button', async () => {
    mount()
    await swipe('a', -80)
    expect(openRow.value).toBe('a')
    expect(slider().style.transform).toBe(`translateX(-${TRAY}px)`)
    expect(tray().style.width).toBe(`${TRAY}px`)
    expect([...tray().querySelectorAll('button')].map((b) => b.title)).toEqual(['Edit', 'Delete'])
  })

  it('follows the finger, and gives only a third past the tray', async () => {
    mount()
    const s = slider()
    fire(s, 'pointerdown', 300, 100)
    fire(s, 'pointermove', 260, 100)
    await nextTick()
    expect(s.style.transform).toBe('translateX(-40px)')
    expect(s.style.transition).toContain('none')
    fire(s, 'pointermove', 300 - TRAY - 30, 100)
    await nextTick()
    expect(s.style.transform).toBe(`translateX(-${TRAY + 10}px)`)
  })

  it('snaps back on a short swipe, and never slides right', async () => {
    mount()
    await swipe('a', -40)
    expect(openRow.value).toBeNull()
    expect(slider().style.transform).toBe('')
    expect(await swipe('a', 60)).toBe('')
    expect(openRow.value).toBeNull()
  })

  it('leaves a scroll alone', async () => {
    mount()
    expect(await swipe('a', -20, 60)).toBe('')
    expect(openRow.value).toBeNull()
  })

  it('waits until the finger has moved past the slop', async () => {
    mount()
    const s = slider()
    fire(s, 'pointerdown', 300, 100)
    fire(s, 'pointermove', 295, 103)
    await nextTick()
    expect(s.style.transform).toBe('')
  })

  it('ignores a move with no press, and a right-click drag', async () => {
    mount()
    const s = slider()
    fire(s, 'pointermove', 100, 100)
    fire(s, 'pointerdown', 300, 100, { button: 2 })
    fire(s, 'pointermove', 200, 100)
    await nextTick()
    expect(s.style.transform).toBe('')
  })

  it('shuts on a swipe right, and stays open on a short one', async () => {
    mount()
    await swipe('a', -80)
    await swipe('a', 20)
    expect(openRow.value).toBe('a')
    await swipe('a', 80)
    expect(openRow.value).toBeNull()
  })

  it('does not open the task on the click a swipe ends with, nor on a tap that shuts it', async () => {
    mount()
    await swipe('a', -80)
    fire(row(), 'click', 0)
    expect(onRowClick).not.toHaveBeenCalled()
    expect(openRow.value).toBe('a')
    fire(slider(), 'pointerdown', 10, 10)
    fire(row(), 'click', 10)
    expect(onRowClick).not.toHaveBeenCalled()
    expect(openRow.value).toBeNull()
    fire(slider(), 'pointerdown', 10, 10)
    fire(row(), 'click', 10)
    expect(onRowClick).toHaveBeenCalledWith('a')
  })

  it('opens one row at a time, and a touch on another shuts the open one', async () => {
    mount(['a', 'b'])
    await swipe('a', -80)
    await swipe('b', -80)
    expect(openRow.value).toBe('b')
    expect(tray('a')).toBeNull()
    fire(slider('a'), 'pointerdown', 10, 10)
    expect(openRow.value).toBeNull()
  })

  it('runs a button, passes its event, and shuts', async () => {
    mount()
    await swipe('a', -80)
    tray().querySelector('[data-test=swipe-delete]').click()
    expect(onAction).toHaveBeenCalledWith('delete', expect.any(MouseEvent))
    expect(onRowClick).not.toHaveBeenCalled()
    expect(openRow.value).toBeNull()
  })

  it('draws the reorder arrows as heavy as the hover row does', async () => {
    state.actions = swipeActions({ status: 'notstarted' }, false, { reorder: true })
    mount()
    await swipe('a', -200)
    expect(tray().querySelector('[data-test=swipe-up] svg').getAttribute('stroke-width')).toBe('3')
    expect(tray().querySelector('[data-test=swipe-edit] svg').getAttribute('stroke-width')).toBe('2')
  })

  it('snaps back when the browser takes the gesture over', async () => {
    mount()
    const s = slider()
    fire(s, 'pointerdown', 300, 100)
    fire(s, 'pointermove', 250, 100)
    fire(s, 'pointercancel', 250, 100)
    await nextTick()
    expect(s.style.transform).toBe('')
    expect(openRow.value).toBeNull()
  })

  it('does nothing with no buttons to show', async () => {
    state.actions = []
    mount()
    await swipe('a', -80)
    expect(openRow.value).toBeNull()
  })

  it('is a plain row off a phone, and shuts when the screen widens', async () => {
    mount()
    await swipe('a', -80)
    state.enabled = false
    await nextTick()
    expect(openRow.value).toBeNull()
    expect(slider().className).not.toContain('touch-pan-y')
    expect(await swipe('a', -80)).toBe('')
    fire(row(), 'click', 0)
    expect(onRowClick).toHaveBeenCalled()
  })

  it('shuts only the row that is open when a list of them widens', async () => {
    mount(['a', 'b'])
    await swipe('b', -80)
    state.enabled = false
    await nextTick()
    expect(openRow.value).toBeNull()
  })
})

describe('the swipe tray’s buttons', () => {
  it('follow the hover row’s order', () => {
    expect(swipeActions({ status: 'notstarted' }, false, { reorder: true, spinUp: true }).map((a) => a.key))
      .toEqual(['up', 'down', 'spinUp', 'move', 'edit', 'delete'])
    expect(swipeActions({ status: 'ongoing' }, false).map((a) => a.key)).toEqual(['move', 'delete'])
  })

  it('offer nothing on an archived workspace', () => {
    expect(swipeActions({ status: 'notstarted' }, true)).toEqual([])
  })
})
