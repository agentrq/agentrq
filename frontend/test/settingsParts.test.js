// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/** The parts a page of settings is built from. */

import { afterEach, describe, expect, it, vi } from 'vitest'
import { createApp, h, nextTick, reactive } from 'vue'
import SettingsPanel from '../src/components/SettingsPanel.vue'
import SettingsCategory from '../src/components/SettingsCategory.vue'
import SettingRow from '../src/components/SettingRow.vue'
import NumberField from '../src/components/NumberField.vue'
import WrongFields from '../src/components/WrongFields.vue'
import StickyActions from '../src/components/StickyActions.vue'
import { focusFirstInvalid } from '../src/utils/forms'

const apps = []
function mount(render) {
  const el = document.createElement('div')
  document.body.append(el)
  const app = createApp({ render })
  app.mount(el)
  apps.push(app)
  return el
}
const q = (el, name) => el.querySelector(`[data-test="${name}"]`)
const describedBy = (el) => el.getAttribute('aria-describedby').split(' ').map((id) => document.getElementById(id).textContent.trim())

afterEach(() => {
  apps.splice(0).forEach((app) => app.unmount())
  document.body.innerHTML = ''
})

describe('SettingsPanel', () => {
  const panel = (props, slots = {}) => q(mount(() => h(SettingsPanel, { title: 'Storage', ...props }, { default: () => 'fields', ...slots })), 'settings-panel')

  it('is named by its title, and says its help and intro under it', () => {
    const el = panel({ help: 'Where files go.', name: 'storage' }, { intro: () => h('p', 'A note.') })
    expect(document.getElementById(el.getAttribute('aria-labelledby')).textContent).toBe('Storage')
    expect(el.querySelector('header').textContent).toBe('StoragestorageWhere files go.A note.')
    expect(panel({}).querySelector('header p'), 'no empty line without help').toBeNull()
  })

  it('takes the name and role a page gives it, as a tab panel', () => {
    const el = panel({ role: 'tabpanel', 'aria-labelledby': 'tab-storage' })
    expect(el.getAttribute('role')).toBe('tabpanel')
    expect(el.getAttribute('aria-labelledby')).toBe('tab-storage')
  })

  it('has a save bar only for a page with actions, whose submit button submits it', () => {
    expect(q(panel({}), 'sticky-actions')).toBeNull()
    const onSubmit = vi.fn()
    const el = panel({ onSubmit }, { actions: () => h('button', { type: 'submit' }, 'Save') })
    q(el, 'sticky-actions').querySelector('button').click()
    expect(onSubmit).toHaveBeenCalledTimes(1)
    expect(el.querySelector('form').noValidate, 'the page says what is wrong, not the browser').toBe(true)
  })

  it('is no form without actions, and never answers to a form inside it', () => {
    const onSubmit = vi.fn()
    const submit = (form) => form.dispatchEvent(new Event('submit', { bubbles: true, cancelable: true }))
    expect(panel({ onSubmit }).querySelector('form')).toBeNull()
    const el = panel({ onSubmit }, { default: () => h('form', { id: 'inner' }), actions: () => 'Save' })
    submit(el.querySelector('#inner'))
    expect(onSubmit).not.toHaveBeenCalled()
  })

  it('leaves the focus in the field while a button is pressed, and lets a message be selected', () => {
    const el = panel({}, { actions: () => [h('p', ['Not saved. ', h('a', { href: '#port' }, 'Port')]), h('button', { type: 'button' }, [h('span', 'Cancel')])] })
    const press = (target) => !target.dispatchEvent(new MouseEvent('mousedown', { bubbles: true, cancelable: true }))
    const bar = q(el, 'sticky-actions')
    expect(press(bar.querySelector('span'))).toBe(true)
    expect(press(bar.querySelector('a')), 'a link of the bar').toBe(true)
    expect(press(bar.querySelector('p'))).toBe(false)
  })

  it('does so for a button among the settings too, which has the focus once it is clicked', () => {
    const el = panel({}, { default: () => [h('input'), h('button', { type: 'button', class: 'more' }, [h('span', 'More')]), h('p', 'Help')] })
    const [input, button] = [el.querySelector('input'), el.querySelector('.more')]
    input.focus()
    expect(button.firstChild.dispatchEvent(new MouseEvent('mousedown', { bubbles: true, cancelable: true }))).toBe(false)
    expect(document.activeElement).toBe(input)
    button.firstChild.click()
    expect(document.activeElement).toBe(button)
    const words = new MouseEvent('mousedown', { bubbles: true, cancelable: true })
    expect(el.querySelector('p:last-child').dispatchEvent(words), 'words can be selected').toBe(true)
  })
})

describe('StickyActions', () => {
  it('is solid, so the fields under it do not show through', () => {
    const { classList } = q(mount(() => h(StickyActions)), 'sticky-actions')
    expect([...classList]).toEqual(expect.arrayContaining(['bg-white', 'dark:bg-zinc-900']))
    expect(classList.toString()).not.toMatch(/bg-\S+\/|backdrop/)
  })

  it('does not cover the field that has the focus when it grows', () => {
    let grow
    const disconnect = vi.fn()
    vi.stubGlobal('ResizeObserver', class { constructor(fn) { grow = fn } observe() {} disconnect() { disconnect() } })
    const el = mount(() => [h('button', 'Tab'), h('form', [h('input', { 'data-test': 'field' }), h('fieldset', { 'data-test': 'list', tabindex: '-1' }), h(StickyActions, () => h('input', { 'data-test': 'reason' }))])])
    const [tab, field, list, reason] = [el.querySelector('button'), q(el, 'field'), q(el, 'list'), q(el, 'reason')]
    for (const input of [tab, field, list, reason]) {
      input.scrollIntoView = vi.fn()
      input.getBoundingClientRect = () => ({ bottom: 500 })
    }
    let top = 500
    q(el, 'sticky-actions').getBoundingClientRect = () => ({ top })
    const scrolled = (input) => {
      input.focus()
      grow()
      return input.scrollIntoView.mock.calls
    }
    expect(scrolled(field), 'just above it').toEqual([])
    top = 499
    expect(scrolled(field)).toEqual([[{ block: 'center' }]])
    expect(scrolled(list), 'a list gone to stays at its heading').toEqual([])
    expect(scrolled(reason), 'in the bar').toEqual([])
    expect(scrolled(tab), 'not of this form').toEqual([])
    apps.splice(0).forEach((app) => app.unmount())
    expect(disconnect).toHaveBeenCalledOnce()
    vi.unstubAllGlobals()
  })
})

describe('SettingsCategory', () => {
  it('is a group named by a heading and described by its help', () => {
    const group = mount(() => h(SettingsCategory, { title: 'Uploads', name: 'files.uploads', help: 'What people attach.' }, () => 'rows')).querySelector('fieldset')
    expect(group.firstElementChild.tagName, 'a legend names its fieldset only as the first child').toBe('LEGEND')
    expect(group.querySelector('legend h3').textContent).toBe('Uploads')
    expect(q(group, 'setting-name').textContent).toBe('files.uploads')
    expect(describedBy(group)).toEqual(['What people attach.'])
  })

  it('is not taken for a group in error because of its help', () => {
    const form = mount(() => [
      h(SettingsCategory, { title: 'Uploads', help: 'What people attach.' }, () => h('input')),
      h('input', { id: 'port', 'aria-invalid': 'true' }),
    ])
    focusFirstInvalid(form)
    expect(document.activeElement.id).toBe('port')
  })

  it('points at no help when there is none', () => {
    const group = mount(() => h(SettingsCategory, { title: 'Uploads' })).querySelector('fieldset')
    expect(group.hasAttribute('aria-describedby')).toBe(false)
    expect(group.querySelector('p')).toBeNull()
  })
})

describe('HelpText', () => {
  it('shows the rest behind More, each about its own setting', async () => {
    const el = mount(() => [h(SettingRow, { label: 'Port', help: 'Usually 587.', more: 'Or 465.' }), h(SettingsCategory, { title: 'Mail', help: 'How it goes out.', more: 'By SMTP.' }), h(SettingsPanel, { title: 'SMTP', help: 'A server.', more: 'Of your own.' })])
    const more = [...el.querySelectorAll('[data-test="help-more"]')]
    expect(more.map((b) => b.getAttribute('aria-label'))).toEqual(['More about Port', 'More about Mail', 'More about SMTP'])
    expect(el.textContent).not.toContain('Or 465.')
    more[0].click()
    await nextTick()
    expect(more[0].parentElement.textContent).toBe('Usually 587. Or 465. Less')
    expect([more[0].getAttribute('aria-expanded'), more[0].getAttribute('aria-label')]).toEqual(['true', 'Less about Port'])
    expect(el.textContent).not.toContain('By SMTP.')
  })
})

describe('SettingRow', () => {
  const row = (props, slots = {}) => mount(() => h(SettingRow, { label: 'Port', ...props }, {
    default: (f) => h('input', { id: f.id, 'aria-describedby': f.describedBy, 'aria-invalid': f.invalid }),
    ...slots,
  }))

  it('ties its label, error and help to the control, and always shows the technical name', () => {
    const el = row({ id: 'port', name: 'smtp.port', help: 'Usually 587.', error: 'Type a number.' }, { after: () => h('button', 'Reload') })
    const input = el.querySelector('input')
    expect(el.querySelector('label').htmlFor).toBe('port')
    expect(input.getAttribute('aria-invalid')).toBe('true')
    expect(describedBy(input)).toEqual(['Type a number.', 'Usually 587.'])
    expect(q(el, 'field-error').getAttribute('role'), 'said aloud with the cursor already in the field').toBe('alert')
    expect(q(el, 'setting-name').textContent).toBe('smtp.port')
    expect(q(el, 'field-error').nextElementSibling.textContent, 'what puts the error right follows it').toBe('Reload')
  })

  it('leaves saying the error aloud to a page that does', () => {
    const el = row({ announced: true, error: 'Type a number.' })
    expect(q(el, 'field-error').hasAttribute('role')).toBe(false)
    expect(describedBy(el.querySelector('input'))).toEqual(['Type a number.'])
  })

  it('says how a setting stands beside its name, and to its control', () => {
    const el = row({ name: 'smtp.port', note: 'Saved, waits for a restart' })
    expect(q(el, 'setting-name').textContent).toBe('smtp.port · Saved, waits for a restart')
    expect(describedBy(el.querySelector('input'))).toEqual(['· Saved, waits for a restart'])
    const group = mount(() => h(SettingsCategory, { title: 'S3', name: 'ssl.s3', note: 'Saved, waits for a restart' }, () => 'rows')).querySelector('fieldset')
    expect(q(group, 'setting-name').textContent).toBe('ssl.s3 · Saved, waits for a restart')
    expect(describedBy(group)).toEqual(['· Saved, waits for a restart'])
  })

  it('keeps a switch beside its label where the panel is narrow', () => {
    const columns = (props) => q(row(props), 'setting-row').className
    expect(columns({ beside: true })).toContain(' grid-cols-[minmax(0,1fr)_auto]')
    expect(columns({})).not.toContain(' grid-cols-')
    // What is said of it takes the whole width, or its label has none left.
    expect(q(row({ beside: true, error: 'It needs a certificate.' }), 'field-error').className).toContain('col-span-full')
  })

  it('makes an id of its own, and shows nothing it was not given', () => {
    const el = row({})
    const input = el.querySelector('input')
    expect(input.id).toMatch(/^setting-/)
    expect(el.querySelector('label').htmlFor).toBe(input.id)
    expect(input.getAttribute('aria-invalid')).toBe('false')
    expect(input.hasAttribute('aria-describedby')).toBe(false)
    expect(el.querySelector('p')).toBeNull()
  })
})

describe('NumberField', () => {
  it('keeps what was typed as text, and passes attributes to the input', async () => {
    const state = reactive({ value: '20' })
    const el = mount(() => h(NumberField, { id: 'days', placeholder: 'Unlimited', disabled: true, modelValue: state.value, 'onUpdate:modelValue': (v) => { state.value = v } }))
    const input = el.querySelector('input')
    expect([input.id, input.placeholder, input.disabled, input.value]).toEqual(['days', 'Unlimited', true, '20'])
    expect([input.type, input.inputMode ?? input.getAttribute('inputmode'), input.autocomplete]).toEqual(['text', 'numeric', 'off'])
    input.value = 'ten'
    input.dispatchEvent(new Event('input'))
    await nextTick()
    expect(state.value).toBe('ten')
    expect(input.hasAttribute('aria-describedby')).toBe(false)
    expect(input.hasAttribute('aria-invalid')).toBe(false)
  })

  it('reads its unit with the help, and is red only while invalid', () => {
    const el = mount(() => [h('p', { id: 'help' }, 'How long.'), h(NumberField, { unit: 'days', describedBy: 'help', invalid: true })])
    const input = el.querySelector('input')
    expect(describedBy(input)).toEqual(['How long.', 'days'])
    expect(input.getAttribute('aria-invalid')).toBe('true')
    expect(input.className).toContain('border-red-500')
  })
})

describe('WrongFields', () => {
  it('names each wrong field as a link that puts the cursor in it', () => {
    const el = mount(() => [
      h('input', { id: 'host' }), h('input', { id: 'port' }),
      h(WrongFields, { fields: [{ id: 'host', label: 'Host' }, { id: 'port', label: 'Port' }] }),
    ])
    const port = document.getElementById('port')
    port.scrollIntoView = vi.fn()
    const said = q(el, 'wrong-fields')
    expect(said.getAttribute('role'), 'after the errors themselves').toBe('status')
    expect(said.textContent.trim()).toBe('Check: Host, Port')
    const [host, link] = said.querySelectorAll('a')
    link.click()
    expect(document.activeElement).toBe(port)
    expect(port.scrollIntoView).toHaveBeenCalledWith({ block: 'center' })
    document.getElementById('host').remove()
    expect(() => host.click(), 'a field that is gone').not.toThrow()
  })

  it('says nothing while no field is wrong', () => {
    expect(q(mount(() => h(WrongFields, { fields: [] })), 'wrong-fields')).toBeNull()
  })
})
