// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * The settings pages' sidebar, one component for all five, and the guard
 * that keeps those pages on the shared tabs, fields and buttons.
 */

import { describe, it, expect, afterEach } from 'vitest'
import { createApp, h, nextTick, ref } from 'vue'
import { resolve } from 'node:path'
import SettingsTabs from '../src/components/SettingsTabs.vue'
import { READONLY_FIELD, fieldClass } from '../src/utils/formStyles'
import { oldSettingsLooks, settingsTabCopies, vueSources } from './formRules'

const apps = []
function mount(tabs, initial = 'a', props = {}) {
  const picked = ref(initial)
  const el = document.createElement('div')
  document.body.append(el)
  const app = createApp({
    render: () => h(SettingsTabs, { tabs, modelValue: picked.value, 'onUpdate:modelValue': (v) => { picked.value = v }, ...props }),
  })
  app.mount(el)
  apps.push(app)
  return { el, picked }
}

afterEach(() => {
  apps.splice(0).forEach((app) => app.unmount())
  document.body.innerHTML = ''
})

const TABS = [
  { id: 'a', label: 'Alpha', icon: 'M0 0h1', group: 'First' },
  { id: 'b', label: 'Beta', icon: '<svg viewBox="0 0 1 1"><path d="M0 0"/></svg>', group: 'First', badge: 3 },
  { id: 'c', label: 'Gamma', group: 'Second', dirty: true },
  { id: 'd', label: 'Danger Zone', divider: true, danger: true },
]
const tabs = (el) => [...el.querySelectorAll('[role=tab]')]
const key = (target, k) => target.dispatchEvent(new KeyboardEvent('keydown', { key: k, bubbles: true }))

describe('SettingsTabs', () => {
  it('is a vertical tablist of buttons, the picked one selected and the only one reached with Tab', () => {
    const { el } = mount(TABS, 'b', { label: 'Team settings' })
    const list = el.querySelector('[role=tablist]')
    expect(list.getAttribute('aria-orientation')).toBe('vertical')
    expect(list.getAttribute('aria-label')).toBe('Team settings')
    expect(tabs(el).map((t) => t.type)).toEqual(['button', 'button', 'button', 'button'])
    expect(tabs(el).map((t) => t.getAttribute('aria-selected'))).toEqual(['false', 'true', 'false', 'false'])
    expect(tabs(el).map((t) => t.tabIndex)).toEqual([-1, 0, -1, -1])
    expect(tabs(el).map((t) => t.id)).toEqual(['settings-tab-a', 'settings-tab-b', 'settings-tab-c', 'settings-tab-d'])
  })

  it('draws an icon from a path or a whole svg, a badge, an unsaved dot, group names, a divider and a red danger tab', () => {
    const { el } = mount(TABS, 'd', { idPrefix: 'config-tab' })
    const [a, b, c, d] = tabs(el)
    expect(a.querySelector('path').getAttribute('d')).toBe('M0 0h1')
    expect(b.querySelector('svg').getAttribute('viewBox')).toBe('0 0 1 1')
    expect(c.querySelector('svg')).toBeNull()
    expect(b.textContent.trim()).toBe('Beta3')
    expect(c.querySelector('[data-test=settings-dirty]').textContent).toBe('(unsaved)')
    expect([...el.querySelectorAll('[data-test=settings-group-name]')].map((g) => g.textContent)).toEqual(['First', 'Second'])
    expect(el.querySelectorAll('[aria-hidden=true].border-t')).toHaveLength(1)
    expect(d.className).toContain('bg-red-600')
    expect(a.className).toContain('text-gray-500')
    expect(d.dataset.test).toBe('config-tab-d')
  })

  it('draws an unpicked danger tab quiet red', () => {
    const { el } = mount(TABS, 'a')
    expect(tabs(el)[3].className).toContain('text-red-500')
    expect(tabs(el)[0].className).toContain('bg-gray-900')
  })

  it('lets the first tab be reached with Tab while none is picked', () => {
    const { el } = mount(TABS, 'nope')
    expect(tabs(el).map((t) => t.tabIndex)).toEqual([0, -1, -1, -1])
  })

  it('picks a tab on a click', async () => {
    const { el, picked } = mount(TABS)
    tabs(el)[2].click()
    await nextTick()
    expect(picked.value).toBe('c')
    expect(tabs(el)[2].getAttribute('aria-selected')).toBe('true')
  })

  it('moves and picks with the arrow keys, wrapping, and with Home and End', async () => {
    const { el, picked } = mount(TABS)
    key(tabs(el)[0], 'ArrowDown')
    expect(picked.value).toBe('b')
    expect(document.activeElement).toBe(tabs(el)[1])
    key(tabs(el)[0], 'ArrowUp')
    expect(picked.value).toBe('d')
    key(tabs(el)[3], 'ArrowDown')
    expect(picked.value).toBe('a')
    key(tabs(el)[1], 'End')
    expect(picked.value).toBe('d')
    key(tabs(el)[3], 'Home')
    expect(picked.value).toBe('a')
    await nextTick()
  })

  it('leaves other keys, and keys from outside a tab, alone', () => {
    const { el, picked } = mount(TABS)
    key(tabs(el)[0], 'Enter')
    key(el.querySelector('[data-test=settings-group-name]'), 'ArrowDown')
    expect(picked.value).toBe('a')
  })
})

describe('a read-only field', () => {
  it('is grey where an editable one is white', () => {
    expect(READONLY_FIELD).toContain('bg-gray-50')
    expect(READONLY_FIELD).not.toContain('bg-white')
    expect(fieldClass()).toContain('bg-white')
  })
})

// The settings pages, kept on the shared parts.
const SETTINGS = [
  'views/WorkspaceSettingsView.vue', 'views/AccountSettingsView.vue',
  'views/AdminConfigView.vue', 'views/MachineDetailView.vue', 'components/WorkspacePresetsPanel.vue',
]
const sources = vueSources(resolve(__dirname, '../src'))

describe('the settings pages', () => {
  const pages = sources.filter(({ name }) => SETTINGS.includes(name))

  it('draw their sidebar with SettingsTabs, and nothing else copies its tab', () => {
    expect(pages).toHaveLength(SETTINGS.length)
    expect(settingsTabCopies(sources)).toEqual(['components/SettingsTabs.vue'])
    for (const { name, source } of pages.filter((p) => p.name.startsWith('views/'))) {
      expect(source, name).toContain('<SettingsTabs')
    }
  })

  it('use the shared fields, labels, help lines and buttons', () => {
    expect(oldSettingsLooks(pages)).toEqual([])
    expect(oldSettingsLooks([{ name: 'Odd.vue', source: "x ? 'Saving...' : 'Save'" }])).toEqual(['Odd.vue: three dots for an ellipsis'])
  })
})
