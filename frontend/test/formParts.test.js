// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/** The pieces the hook and event forms are built from. */

import { describe, it, expect, afterEach, vi } from 'vitest'
import { createPinia, setActivePinia } from 'pinia'
import { useTooltipStore } from '../src/stores/tooltipStore'
import { createApp, h, nextTick, ref } from 'vue'
import FormField from '../src/components/FormField.vue'
import ChoiceCards from '../src/components/ChoiceCards.vue'
import ToggleSwitch from '../src/components/ToggleSwitch.vue'
import SegmentedControl from '../src/components/SegmentedControl.vue'
import DeleteModal from '../src/components/DeleteModal.vue'
import { FIELD, SWITCH, SWITCH_KNOB, fieldClass } from '../src/utils/formStyles'
import { focusFirstInvalid, formKeyAction, submitHint } from '../src/utils/forms'

const apps = []
function mount(render) {
  const el = document.createElement('div')
  document.body.append(el)
  const app = createApp({ render })
  app.mount(el)
  apps.push(app)
  return el
}

afterEach(() => {
  apps.splice(0).forEach((app) => app.unmount())
  document.body.innerHTML = ''
})

describe('the form helpers', () => {
  it('reads Cmd/Ctrl+Enter as submit and Escape as cancel', () => {
    expect(formKeyAction({ key: 'Enter', metaKey: true })).toBe('submit')
    expect(formKeyAction({ key: 'Enter', ctrlKey: true })).toBe('submit')
    expect(formKeyAction({ key: 'Enter' })).toBe('')
    expect(formKeyAction({ key: 'Escape' })).toBe('cancel')
    expect(formKeyAction({ key: 'a', metaKey: true })).toBe('')
  })

  it('names the keys for the keyboard in use', () => {
    expect(submitHint(true)).toBe('⌘ Enter')
    expect(submitHint(false)).toBe('Ctrl Enter')
  })

  it('focuses the first invalid field, and does nothing without a form', () => {
    const form = document.createElement('form')
    form.innerHTML = '<input id="a"><input id="b" aria-invalid="true"><input id="c" aria-invalid="true">'
    document.body.append(form)
    focusFirstInvalid(form)
    expect(document.activeElement.id).toBe('b')
    expect(() => focusFirstInvalid(null)).not.toThrow()
  })

  it('draws a field red only while it is invalid', () => {
    expect(FIELD).toBe(fieldClass(false))
    expect(fieldClass(true)).toContain('border-red-500')
    expect(FIELD).not.toContain('red')
    expect(FIELD, 'a field, faded while disabled').toContain('disabled:opacity-50')
    expect(fieldClass(false, { answered: true }), "an answered card's field, read in full").not.toContain('disabled:opacity-50')
    expect(fieldClass(false, { answered: true }), "an answered card's field").toContain('disabled:bg-gray-50')
  })
})

describe('FormField', () => {
  it('ties its label, error and description to the control by id', async () => {
    const el = mount(() => h(FormField, { label: 'Name', id: 'nm', required: true, error: 'Too short.', description: 'Yours.' }, {
      default: (f) => h('input', { id: f.id, 'aria-describedby': f.describedBy, 'aria-invalid': f.invalid }),
    }))
    await nextTick()
    const input = el.querySelector('input')
    expect(el.querySelector('label').htmlFor).toBe('nm')
    expect(input.getAttribute('aria-describedby')).toBe('nm-error nm-description')
    expect(document.getElementById('nm-error').textContent.trim()).toBe('Too short.')
    expect(document.getElementById('nm-description').textContent.trim()).toBe('Yours.')
    expect(el.querySelector('[aria-hidden="true"]').textContent.trim()).toBe('*')
  })

  it('makes its own id, takes a description slot, says Optional, and describes nothing when bare', async () => {
    const el = mount(() => [
      h(FormField, { label: 'A', optional: true }, {
        default: (f) => h('input', { id: f.id, 'aria-describedby': f.describedBy }),
        description: () => 'From a slot',
      }),
      h(FormField, { label: 'B' }, { default: (f) => h('input', { id: f.id, 'aria-describedby': f.describedBy }) }),
    ])
    await nextTick()
    const [a, b] = el.querySelectorAll('input')
    expect(a.id).toMatch(/^field-/)
    expect(a.id).not.toBe(b.id)
    expect(document.getElementById(a.getAttribute('aria-describedby')).textContent.trim()).toBe('From a slot')
    expect(el.textContent).toContain('Optional')
    expect(b.hasAttribute('aria-describedby')).toBe(false)
  })
})

describe('ChoiceCards', () => {
  it('is a fieldset of radios that marks the one picked and names its error', async () => {
    const picked = ref('a')
    const el = mount(() => h(ChoiceCards, {
      legend: 'Pick', modelValue: picked.value, 'onUpdate:modelValue': (v) => { picked.value = v },
      options: [{ value: 'a', label: 'A', description: 'The first' }, { value: 'b', label: 'B' }], columns: 'grid-cols-3',
    }))
    await nextTick()
    expect(el.querySelector('legend').textContent.trim()).toBe('Pick')
    expect(el.querySelector('.grid').classList.contains('grid-cols-3')).toBe(true)
    const radios = el.querySelectorAll('input[type=radio]')
    expect(radios[0].checked).toBe(true)
    expect(radios[0].name).toBe(radios[1].name)
    radios[1].checked = true
    radios[1].dispatchEvent(new Event('change'))
    await nextTick()
    expect(picked.value).toBe('b')
    expect(el.querySelector('fieldset').hasAttribute('aria-describedby')).toBe(false)

    const el2 = mount(() => h(ChoiceCards, { legend: 'Pick', required: true, error: 'Pick one.', options: [{ value: 'a', label: 'A' }] }))
    await nextTick()
    const fieldset = el2.querySelector('fieldset')
    expect(document.getElementById(fieldset.getAttribute('aria-describedby')).textContent.trim()).toBe('Pick one.')
    expect(el2.querySelector('label').className).toContain('border-red-500')
  })
})

describe('SegmentedControl', () => {
  it('is a radio group whose picked pill is raised, uppercase on request', async () => {
    const picked = ref(true)
    const el = mount(() => [
      h(SegmentedControl, {
        modelValue: picked.value, 'onUpdate:modelValue': (v) => { picked.value = v }, uppercase: true,
        options: [{ value: true, label: 'On', test: 'on' }, { value: false, label: 'Off', test: 'off' }],
      }),
      h(SegmentedControl, { options: [{ value: 'a', label: 'A' }] }),
    ])
    await nextTick()
    const [group, loose] = el.querySelectorAll('[role="radiogroup"]')
    const on = group.querySelector('[data-test="on"]')
    const off = group.querySelector('[data-test="off"]')
    expect(on.className).toContain('shadow-sm')
    expect(on.className).toContain('uppercase')
    expect(off.className).not.toContain('shadow-sm')
    const radio = off.querySelector('input')
    radio.checked = true
    radio.dispatchEvent(new Event('change'))
    await nextTick()
    expect(picked.value).toBe(false)
    expect(off.className).toContain('shadow-sm')
    expect(loose.querySelector('label').className).not.toContain('uppercase')
    expect(loose.querySelector('input').name).not.toBe(radio.name)
  })

  it("draws the chat's smaller toggle inside the task chat, as Agent | Human there", async () => {
    const picked = ref('a')
    const el = mount(() => h(SegmentedControl, {
      chat: true, modelValue: picked.value, 'onUpdate:modelValue': (v) => { picked.value = v },
      options: [{ value: 'a', label: 'A', test: 'a' }, { value: 'b', label: 'B', test: 'b' }],
    }))
    await nextTick()
    const group = el.querySelector('[role="radiogroup"]')
    expect(group.classList.contains('bg-gray-100'), 'the grey track').toBe(true)
    const [a, b] = [group.querySelector('[data-test="a"]'), group.querySelector('[data-test="b"]')]
    expect(a.classList.contains('text-[10px]'), "the chat buttons' type").toBe(true)
    expect(a.classList.contains('shadow-sm'), 'the picked segment, raised').toBe(true)
    b.querySelector('input').checked = true
    b.querySelector('input').dispatchEvent(new Event('change'))
    await nextTick()
    expect(picked.value, 'the pick').toBe('b')
    expect(b.classList.contains('shadow-sm'), 'the new pick, raised').toBe(true)
    expect(a.classList.contains('shadow-sm'), 'the old pick, lowered').toBe(false)
  })

  it("draws a rich block's switch, its highlight sliding under the pick", async () => {
    setActivePinia(createPinia())
    const picked = ref('preview')
    const el = mount(() => h(SegmentedControl, {
      block: true, modelValue: picked.value, 'onUpdate:modelValue': (v) => { picked.value = v },
      options: [{ value: 'preview', label: 'Preview', test: 'p', tip: 'Draw it' }, { value: 'code', label: 'Code', test: 'c' }],
    }))
    await nextTick()
    const group = el.querySelector('[data-test="segment-block"]')
    expect(group.getAttribute('role')).toBe('radiogroup')
    const slide = group.querySelector('[data-test="segment-slide"]')
    expect(slide.style.width, 'half the track').toBe('calc(0.5 * (100% - 4px))')
    expect(slide.style.transform).toBe('translateX(0%)')
    const [p, c] = [group.querySelector('[data-test="p"]'), group.querySelector('[data-test="c"]')]
    expect(p.classList.contains('text-gray-900'), 'the pick, in full ink').toBe(true)
    expect(c.classList.contains('text-gray-500'), 'the other, muted').toBe(true)
    p.dispatchEvent(new MouseEvent('mouseenter'))
    p.dispatchEvent(new MouseEvent('mouseleave'))
    p.click()
    const enter = new KeyboardEvent('keydown', { key: 'Enter', cancelable: true })
    p.querySelector('input').dispatchEvent(enter)
    expect(enter.defaultPrevented, 'Enter submits no form').toBe(true)
    c.querySelector('input').checked = true
    c.querySelector('input').dispatchEvent(new Event('change'))
    await nextTick()
    expect(picked.value).toBe('code')
    expect(slide.style.transform).toBe('translateX(100%)')
    expect(c.classList.contains('text-gray-900'), 'the new pick, in full ink').toBe(true)
  })

  it('keeps the highlight on the first pill while nothing is picked', async () => {
    const el = mount(() => h(SegmentedControl, { block: true, modelValue: 'none', options: [{ value: 'a', label: 'A' }, { value: 'b', label: 'B' }, { value: 'c', label: 'C' }] }))
    await nextTick()
    const slide = el.querySelector('[data-test="segment-slide"]')
    expect(slide.style.width, 'a third of the track').toMatch(/^calc\(0\.333+ \* \(100% - 4px\)\)$/)
    expect(slide.style.transform).toBe('translateX(0%)')
  })
})

describe('SegmentedControl, with an option not yet open', () => {
  it('shows it muted and never picks it', async () => {
    const picked = ref('overview')
    const el = mount(() => h(SegmentedControl, {
      uppercase: true, modelValue: picked.value, 'onUpdate:modelValue': (v) => { picked.value = v },
      options: [{ value: 'overview', label: 'Overview', test: 'o' }, { value: 'issues', label: 'Issues', test: 'i', disabled: true }],
    }))
    await nextTick()
    const issues = el.querySelector('[data-test="i"]')
    expect(issues.querySelector('input').disabled).toBe(true)
    expect(issues.className).toContain('text-gray-400')
    expect(issues.className).not.toContain('hover:text-gray-800')
    expect(el.querySelector('[data-test="o"] input').disabled).toBe(false)
  })

  it('does the same in the chat and block variants', async () => {
    for (const variant of ['chat', 'block']) {
      const el = mount(() => h(SegmentedControl, {
        [variant]: true, modelValue: 'a',
        options: [{ value: 'a', label: 'A', test: 'a' }, { value: 'b', label: 'B', test: 'b', disabled: true }],
      }))
      await nextTick()
      const b = el.querySelector('[data-test="b"]')
      expect(b.querySelector('input').disabled, variant).toBe(true)
      expect(b.className, variant).toContain('cursor-default')
      expect(el.querySelector('[data-test="a"] input').disabled, variant).toBe(false)
      expect(el.querySelector('[data-test="a"]').className, variant).not.toContain('cursor-default')
    }
  })
})

describe('DeleteModal, with a name to type', () => {
  // The button is off until then; a click that reaches it all the same deletes nothing.
  it('confirms only once the name is typed', async () => {
    const onConfirm = vi.fn()
    mount(() => h(DeleteModal, { show: true, title: 'Delete board', message: 'Gone for good.', confirmText: 'board', onConfirm }))
    await nextTick()
    const field = document.querySelector('[data-test="confirm-text"]')
    const button = [...document.querySelectorAll('button')].find((b) => b.textContent.trim() === 'Delete')
    const type = async (text) => {
      field.value = text
      field.dispatchEvent(new Event('input'))
      await nextTick()
      button.dispatchEvent(new Event('click'))
    }
    await type('boar')
    expect(button.disabled).toBe(true)
    expect(onConfirm).not.toHaveBeenCalled()
    await type('board')
    expect(button.disabled).toBe(false)
    expect(onConfirm).toHaveBeenCalledOnce()
  })
})

describe('DeleteModal, with a gentler way out', () => {
  it('offers it beside the delete, and says which was pressed', async () => {
    const onAlternative = vi.fn()
    const onConfirm = vi.fn()
    mount(() => h(DeleteModal, { show: true, title: 'Delete board', message: 'Gone for good.', alternativeLabel: 'Archive instead', onAlternative, onConfirm }))
    await nextTick()
    const alt = document.querySelector('[data-test="delete-alternative"]')
    expect(alt.textContent.trim()).toBe('Archive instead')
    // Three buttons get the wider dialog, and none breaks its words in two.
    expect(document.querySelector('.max-w-lg'), 'the wide dialog').not.toBe(null)
    expect(alt.className).toContain('whitespace-nowrap')
    alt.click()
    expect(onAlternative).toHaveBeenCalledTimes(1)
    expect(onConfirm).not.toHaveBeenCalled()
  })

  it('offers none unless asked', async () => {
    mount(() => h(DeleteModal, { show: true, title: 'Delete', message: 'Sure?' }))
    await nextTick()
    expect(document.querySelector('[data-test="delete-alternative"]')).toBe(null)
    expect(document.querySelector('.max-w-lg'), 'the usual width').toBe(null)
  })
})

describe('SegmentedControl, drawn by the caller', () => {
  it('draws a pill from its slot, ids its radio, and stretches across', async () => {
    const el = mount(() => [
      h(SegmentedControl, { stretch: true, modelValue: 'a', options: [{ value: 'a', label: 'A', id: 'pick-a' }, { value: 'b', label: 'B' }] },
        { default: ({ option, on }) => h('b', { 'data-on': String(on) }, `[${option.label}]`) }),
      h(SegmentedControl, { chat: true, stretch: true, modelValue: 'a', options: [{ value: 'a', label: 'A' }] }),
    ])
    await nextTick()
    const [group, chat] = el.querySelectorAll('[role="radiogroup"]')
    expect(group.classList.contains('w-full')).toBe(true)
    expect(group.querySelector('label').classList.contains('flex-1')).toBe(true)
    expect([...group.querySelectorAll('b')].map((b) => `${b.textContent} ${b.dataset.on}`)).toEqual(['[A] true', '[B] false'])
    expect(group.querySelector('#pick-a').checked).toBe(true)
    expect(chat.classList.contains('w-full')).toBe(true)
    expect(chat.querySelector('label').classList.contains('flex-1')).toBe(true)
  })

  it("shows a pill's tip where asked, and only for a pill that has one", async () => {
    setActivePinia(createPinia())
    const tooltip = useTooltipStore()
    const show = vi.spyOn(tooltip, 'show').mockImplementation(() => {})
    const hide = vi.spyOn(tooltip, 'hide').mockImplementation(() => {})
    const el = mount(() => [
      h(SegmentedControl, { chat: true, tipPlacement: 'top', options: [{ value: 'a', label: 'A', tip: 'Pick A', test: 'a' }, { value: 'b', label: 'B', test: 'b' }] }),
      h(SegmentedControl, { options: [{ value: 'c', label: 'C', tip: 'Pick C', test: 'c' }] }),
    ])
    await nextTick()
    for (const t of ['a', 'b', 'c']) {
      el.querySelector(`[data-test="${t}"]`).dispatchEvent(new MouseEvent('mouseenter'))
      el.querySelector(`[data-test="${t}"]`).dispatchEvent(new MouseEvent('mouseleave'))
    }
    expect(show.mock.calls.map((c) => [c[1], c[2]])).toEqual([['Pick A', 'top'], ['Pick C', 'bottom']])
    expect(hide).toHaveBeenCalledTimes(2)
    el.querySelector('[data-test="a"]').click()
    el.querySelector('[data-test="b"]').click()
    expect(hide.mock.calls.length, 'a click on a pill with a tip hides it').toBeGreaterThan(2)
  })

  it('answers a second click on a pill after the parent refused the first', async () => {
    const picked = ref('a')
    let accept = false
    const asked = []
    const el = mount(() => h(SegmentedControl, {
      modelValue: picked.value,
      'onUpdate:modelValue': (v) => { asked.push(v); if (accept) picked.value = v },
      options: [{ value: 'a', label: 'A', test: 'a' }, { value: 'b', label: 'B', test: 'b' }],
    }))
    await nextTick()
    const [a, b] = ['a', 'b'].map((t) => el.querySelector(`[data-test="${t}"] input`))
    b.click()
    await nextTick()
    await nextTick()
    expect(asked).toEqual(['b'])
    expect([a.checked, b.checked], 'the refused radio unchecked, the held one checked again').toEqual([true, false])
    accept = true
    b.click()
    await nextTick()
    await nextTick()
    expect(asked).toEqual(['b', 'b'])
    expect(picked.value).toBe('b')
    expect([a.checked, b.checked]).toEqual([false, true])
  })

  it('keeps Enter on a pill from submitting its form', async () => {
    const el = mount(() => [h(SegmentedControl, { modelValue: 'a', options: [{ value: 'a', label: 'A' }] }),
      h(SegmentedControl, { chat: true, modelValue: 'a', options: [{ value: 'a', label: 'A' }] })])
    await nextTick()
    for (const input of el.querySelectorAll('input')) {
      const enter = new KeyboardEvent('keydown', { key: 'Enter', cancelable: true })
      input.dispatchEvent(enter)
      expect(enter.defaultPrevented).toBe(true)
    }
  })

  it('does not throw when a pick unmounts the control', async () => {
    const shown = ref(true)
    const el = mount(() => shown.value && h(SegmentedControl, {
      modelValue: 'a', 'onUpdate:modelValue': () => { shown.value = false },
      options: [{ value: 'a', label: 'A' }, { value: 'b', label: 'B', test: 'b' }],
    }))
    await nextTick()
    el.querySelector('[data-test="b"] input').click()
    await nextTick()
    await nextTick()
    expect(el.querySelector('[role="radiogroup"]')).toBeNull()
  })
})

describe('ToggleSwitch', () => {
  it('flips itself when nobody holds its value, and stays put while off', async () => {
    const el = mount(() => [h(ToggleSwitch, { 'aria-label': 'Loose' }), h(ToggleSwitch, { 'aria-label': 'Held', modelValue: true, disabled: true })])
    await nextTick()
    const [loose, held] = el.querySelectorAll('[role="switch"]')
    expect(loose.getAttribute('aria-checked')).toBe('false')
    loose.click()
    await nextTick()
    expect(loose.getAttribute('aria-checked')).toBe('true')
    expect(loose.getAttribute('aria-label')).toBe('Loose')
    expect(held.disabled).toBe(true)
    expect(held.getAttribute('aria-checked')).toBe('true')
  })

  it('is drawn from the SWITCH tokens, the knob placed by aria-checked', async () => {
    const el = mount(() => h(ToggleSwitch, { 'aria-label': 'On', class: 'mt-1' }))
    await nextTick()
    const button = el.querySelector('[role="switch"]')
    expect(button.className).toBe(`${SWITCH} mt-1`)
    expect(button.querySelector('span').className).toBe(SWITCH_KNOB)
  })

  it('leaves the value to a parent that listens, as a switch that saves first', async () => {
    const save = vi.fn()
    const el = mount(() => h(ToggleSwitch, { 'aria-label': 'Saved', modelValue: false, 'onUpdate:modelValue': save }))
    await nextTick()
    const button = el.querySelector('[role="switch"]')
    button.click()
    await nextTick()
    expect(save).toHaveBeenCalledWith(true)
    expect(button.getAttribute('aria-checked'), 'still off until the parent says so').toBe('false')
  })
})
