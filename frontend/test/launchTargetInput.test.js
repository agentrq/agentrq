// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * Where a session starts, picked as Git Sync's repository is: a field with the
 * sidebar's icon, a list typing narrows, the keyboard working as in a select.
 */

import { describe, it, expect, afterEach } from 'vitest'
import { createApp, h, nextTick, ref } from 'vue'

import LaunchTargetInput from '../src/components/LaunchTargetInput.vue'
import { MACHINE_ICON, WORKSPACE_ICON } from '../src/composables/useTeamMode'

const WORKSPACES = [
  { id: 'w1', name: 'ops', ready: true, note: '/srv/ops' },
  { id: 'w2', name: 'agentrq', ready: false, note: 'agent running', tone: 'good' },
  { id: 'w3', name: 'docs', ready: false, note: 'no folder set', tone: 'warn' },
  { id: 'w4', name: 'notes' },
]

let app
afterEach(() => {
  app?.unmount()
  document.body.innerHTML = ''
})

async function mount(props = {}) {
  const el = document.createElement('div')
  document.body.appendChild(el)
  const value = ref(props.modelValue ?? '')
  app = createApp({
    render: () =>
      h(LaunchTargetInput, {
        items: WORKSPACES,
        icon: WORKSPACE_ICON,
        idPrefix: 'pick',
        ...props,
        modelValue: value.value,
        'onUpdate:modelValue': (v) => { value.value = v },
      }),
  })
  app.mount(el)
  await nextTick()
  const field = el.querySelector('input')
  const options = () => [...el.querySelectorAll('[role=option]')]
  const names = () => options().map((o) => o.querySelector('span').textContent.trim())
  const key = async (k) => {
    field.dispatchEvent(new KeyboardEvent('keydown', { key: k, bubbles: true, cancelable: true }))
    await nextTick()
  }
  const type = async (text) => {
    field.value = text
    field.dispatchEvent(new Event('input'))
    await nextTick()
  }
  return { el, field, value, options, names, key, type }
}

describe('LaunchTargetInput', () => {
  it('shows the chosen one by name, with the icon it is given inside the field', async () => {
    const { el, field } = await mount({ modelValue: 'w1', icon: MACHINE_ICON, id: 'f', labelledBy: 'lab', placeholder: 'Pick a machine' })
    expect(field.value).toBe('ops')
    expect(field.id).toBe('f')
    expect(field.getAttribute('aria-labelledby')).toBe('lab')
    expect(field.placeholder).toBe('Pick a machine')
    expect(field.getAttribute('aria-expanded')).toBe('false')
    expect(el.querySelector('svg path').getAttribute('d')).toBe(MACHINE_ICON)
  })

  it('is empty with none chosen, and names nobody as labelling it', async () => {
    const { field } = await mount()
    expect(field.value).toBe('')
    expect(field.hasAttribute('aria-labelledby')).toBe(false)
  })

  it('lists them all on focus, each with the icon and its note in its tone', async () => {
    const { el, field, options, names } = await mount({ modelValue: 'w1' })
    field.focus()
    await nextTick()
    expect(names()).toEqual(['ops', 'agentrq', 'docs', 'notes'])
    expect(options().map((o) => o.id)).toEqual(['pick-w1', 'pick-w2', 'pick-w3', 'pick-w4'])
    expect(options()[0].getAttribute('aria-selected')).toBe('true')
    expect(options()[0].querySelector('span').classList.contains('font-semibold')).toBe(true)
    expect(options()[1].querySelector('span').classList.contains('font-medium')).toBe(true)
    expect(options().every((o) => o.querySelector('svg path').getAttribute('d') === WORKSPACE_ICON)).toBe(true)
    const notes = [...el.querySelectorAll('[data-test=launch-target-note]')]
    expect(notes.map((n) => n.textContent.trim())).toEqual(['/srv/ops', 'agent running', 'no folder set'])
    expect(notes[0].classList.contains('font-mono')).toBe(true)
    expect(notes[1].classList.contains('text-emerald-600')).toBe(true)
    expect(notes[2].classList.contains('text-amber-600')).toBe(true)
    expect(el.querySelector('[role=listbox]').id).toBe(field.getAttribute('aria-controls'))
  })

  it('indents a fork under its parent with the fork mark and its short name, searched and shown by its full one', async () => {
    const items = [{ id: 'w1', name: 'ops' }, { id: 'f1', name: 'ops-try', label: 'try', fork: true }, { id: 'w2', name: 'web' }]
    const { el, field, value, options, names, type } = await mount({ items })
    field.focus()
    await nextTick()
    expect(options().map((o) => !!o.querySelector('[data-test=launch-target-fork]'))).toEqual([false, true, false])
    expect(el.querySelector('[data-test=launch-target-fork]').classList.contains('ml-4')).toBe(true)
    expect(names()).toEqual(['ops', 'try', 'web'])
    await type('ops-t')
    expect(names()).toEqual(['try'])
    el.querySelector('#pick-f1').dispatchEvent(new MouseEvent('mousedown', { bubbles: true, cancelable: true }))
    await nextTick()
    expect(value.value).toBe('f1')
    expect(field.value).toBe('ops-try')
  })

  it('opens on a click too', async () => {
    const { field, options } = await mount()
    field.click()
    await nextTick()
    expect(options()).toHaveLength(4)
  })

  it('narrows to those holding what is typed, in the order given', async () => {
    const { el, type, names } = await mount()
    await type('O')
    expect(names()).toEqual(['ops', 'docs', 'notes'])
    await type('n')
    expect(names()).toEqual(['agentrq', 'notes'])
    await type('zzz')
    expect(names()).toEqual([])
    expect(el.querySelector('[data-test=launch-target-empty]').textContent.trim()).toBe('Nothing matches.')
  })

  it('picks with a press, and shows the picked one by name', async () => {
    const { el, field, value, type } = await mount({ modelValue: 'w1' })
    await type('doc')
    el.querySelector('#pick-w3').dispatchEvent(new MouseEvent('mousedown', { bubbles: true, cancelable: true }))
    await nextTick()
    expect(value.value).toBe('w3')
    expect(field.value).toBe('docs')
    expect(el.querySelector('[role=listbox]')).toBe(null)
  })

  it('moves with the arrows, wrapping, and picks with Enter', async () => {
    const { field, value, key, options } = await mount()
    await key('ArrowUp')
    expect(options()[3].dataset.active).toBe('true')
    expect(field.getAttribute('aria-activedescendant')).toBe('pick-w4')
    await key('ArrowDown')
    expect(options()[0].dataset.active).toBe('true')
    options()[2].dispatchEvent(new MouseEvent('mousemove'))
    await nextTick()
    expect(options()[2].dataset.active).toBe('true')
    await key('Enter')
    expect(value.value).toBe('w3')
  })

  it('leaves Enter alone with nothing highlighted, and Escape alone when closed', async () => {
    const { field, value, key } = await mount()
    field.click()
    await nextTick()
    await key('Enter')
    expect(value.value).toBe('')
    await key('Escape')
    expect(field.getAttribute('aria-expanded')).toBe('false')
    const esc = new KeyboardEvent('keydown', { key: 'Escape', bubbles: true, cancelable: true })
    field.dispatchEvent(esc)
    expect(esc.defaultPrevented).toBe(false)
    await key('a')
    expect(field.getAttribute('aria-expanded')).toBe('false')
  })

  it('drops what was typed and not picked on Escape, or when focus leaves', async () => {
    const { el, field, type, key } = await mount({ modelValue: 'w1' })
    await type('xyz')
    await key('Escape')
    expect(field.value).toBe('ops')
    await type('xyz')
    const option = el.querySelector('[role=option]') ?? el.querySelector('[data-test=launch-target-empty]')
    field.dispatchEvent(new FocusEvent('focusout', { bubbles: true, relatedTarget: option }))
    await nextTick()
    expect(field.value).toBe('xyz')
    field.dispatchEvent(new FocusEvent('focusout', { bubbles: true, relatedTarget: null }))
    await nextTick()
    expect(field.value).toBe('ops')
    expect(el.querySelector('[data-test=launch-target-menu]')).toBe(null)
  })

  it('focus leaving as the field is taken away, a dialog closing round it, is no error', async () => {
    const { field } = await mount({ modelValue: 'w1' })
    field.focus()
    app.unmount()
    app = null
    // A browser sends focusout from an element it removes, after Vue has let go of it.
    expect(() => field.dispatchEvent(new FocusEvent('focusout', { bubbles: true, relatedTarget: null }))).not.toThrow()
  })

  it('shows fifty at a time and says how many more', async () => {
    const many = Array.from({ length: 53 }, (_, i) => ({ id: `m${i}`, name: `box-${i}` }))
    const { el, field, options } = await mount({ items: many, icon: MACHINE_ICON, dataTest: 'machines' })
    field.focus()
    await nextTick()
    expect(options()).toHaveLength(50)
    expect(el.querySelector('[data-test=machines-more]').textContent.trim()).toBe('3 more. Keep typing to narrow the list.')
  })

  it('takes the compact size in a popover', async () => {
    const { field } = await mount({ size: 'compact' })
    expect(field.classList.contains('text-xs')).toBe(true)
    expect(field.classList.contains('pl-9')).toBe(true)
  })
})
