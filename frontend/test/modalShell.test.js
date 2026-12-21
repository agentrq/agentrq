// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * Every dialog's one frame, and the guard that keeps the dialogs on it.
 */

import { describe, it, expect, afterEach, vi } from 'vitest'
import { createPinia, setActivePinia } from 'pinia'
import { createApp, h, nextTick, ref } from 'vue'
import { readdirSync, readFileSync } from 'node:fs'
import { resolve, relative } from 'node:path'
import ModalShell from '../src/components/ModalShell.vue'

// LoginView reads the platform store.
setActivePinia(createPinia())

const apps = []
function mount(props = {}, slots = {}) {
  const show = ref(props.show ?? true)
  const onClose = vi.fn(() => { show.value = false })
  const onSubmit = vi.fn()
  const el = document.createElement('div')
  document.body.append(el)
  const app = createApp({
    render: () => h(ModalShell, { title: 'Move Task', ...props, show: show.value, onClose, onSubmit }, slots),
  })
  app.mount(el)
  apps.push(app)
  return { el, show, onClose, onSubmit }
}
const dialog = () => document.querySelector('[role=dialog]')
const esc = () => {
  const event = new KeyboardEvent('keydown', { key: 'Escape', bubbles: true, cancelable: true })
  window.dispatchEvent(event)
  return event
}

afterEach(() => {
  apps.splice(0).forEach((app) => app.unmount())
  document.body.innerHTML = ''
})

describe('ModalShell', () => {
  it('is a modal dialog named by its title, with the body and the footer band', () => {
    const { el } = mount({ 'data-test': 'move-modal' }, {
      default: () => h('p', 'Body text'),
      footer: () => h('button', { type: 'button' }, 'Move'),
    })
    const d = el.querySelector('[role=dialog]')
    expect(d.getAttribute('aria-modal')).toBe('true')
    expect(d.dataset.test).toBe('move-modal')
    const title = d.querySelector(`#${d.getAttribute('aria-labelledby')}`)
    expect(title.textContent).toBe('Move Task')
    expect(d.textContent).toContain('Body text')
    expect(d.querySelector('[data-test=modal-actions]').textContent).toBe('Move')
    expect(d.querySelector('[data-test=modal-icon]')).toBeNull()
    expect(d.querySelector('.modal-shell-card').className).toContain('max-w-md')
    expect(d.className).toContain('items-center')
  })

  it('has no footer band without buttons, and is wider when asked', () => {
    mount({ wide: true })
    expect(dialog().querySelector('[data-test=modal-actions]')).toBeNull()
    expect(dialog().querySelector('.modal-shell-card').className).toContain('max-w-lg')
  })

  it('roomier on a large screen when large, for a form with much to fill in', () => {
    mount({ large: true, wide: true })
    const card = dialog().querySelector('.modal-shell-card')
    expect(card.className).toContain('max-w-lg lg:max-w-3xl')
  })

  it('as wide as the screen allows when full, for a diagram opened to read', () => {
    mount({ panel: true, full: true, wide: true })
    const card = dialog().querySelector('.modal-shell-card')
    expect(card.className).toContain('max-w-6xl')
    expect(card.className).not.toContain('max-w-lg')
  })

  it('anchored, sits near the top on a phone and centres from sm up, so the keyboard never pushes it about', () => {
    mount({ anchored: true })
    const outer = document.querySelector('.modal-shell')
    expect(outer.className).toContain('items-start sm:items-center pt-[8vh]')
    expect(document.querySelector('.modal-shell-card').className).toContain('sm:my-auto')
    expect(document.querySelector('.modal-shell-card').className).not.toMatch(/(^| )my-auto/)
  })

  it('as a panel, puts the title and the ✕ in a slim header bar over a bare body', () => {
    const { onClose } = mount({ panel: true, title: 'Keyboard shortcuts' }, {
      default: () => h('section', { class: 'px-5' }, 'Anywhere'),
      footer: () => h('button', 'Never drawn'),
    })
    const d = dialog()
    const title = d.querySelector(`#${d.getAttribute('aria-labelledby')}`)
    expect(title.tagName).toBe('H2')
    expect(title.textContent).toBe('Keyboard shortcuts')
    expect(title.parentElement.contains(d.querySelector('[data-test=modal-close]'))).toBe(true)
    expect(d.querySelector('.modal-shell-card').className).toContain('overflow-hidden')
    expect(d.className).toContain('items-start')
    expect(d.querySelector('.modal-shell-card > section').textContent).toBe('Anywhere')
    expect(d.querySelector('[data-test=modal-actions]')).toBeNull()
    d.querySelector('[data-test=modal-close]').click()
    expect(onClose).toHaveBeenCalledTimes(1)
  })

  it('draws the icon tile grey, or red for what cannot be undone', async () => {
    mount({}, { icon: () => h('svg') })
    expect(dialog().querySelector('[data-test=modal-icon]').className).toContain('bg-gray-50')
    apps.splice(0).forEach((app) => app.unmount())
    mount({ danger: true }, { icon: () => h('svg') })
    expect(dialog().querySelector('[data-test=modal-icon]').className).toContain('bg-red-50')
  })

  it('closes on the ✕', async () => {
    const { onClose } = mount()
    dialog().querySelector('[data-test=modal-close]').click()
    expect(onClose).toHaveBeenCalledTimes(1)
    await nextTick()
    expect(dialog()).toBeNull()
  })

  it('closes on the backdrop', () => {
    const { onClose } = mount()
    dialog().querySelector('[data-test=modal-backdrop]').click()
    expect(onClose).toHaveBeenCalledTimes(1)
  })

  it('answers Escape only while open, so a closed one leaves the key alone', async () => {
    const { onClose } = mount()
    expect(esc().defaultPrevented).toBe(true)
    expect(onClose).toHaveBeenCalledTimes(1)
    await nextTick()
    expect(esc().defaultPrevented).toBe(false)
    expect(onClose).toHaveBeenCalledTimes(1)
  })

  it('draws nothing while closed', () => {
    mount({ show: false })
    expect(dialog()).toBeNull()
  })

  it('is a form when asked, its submit emitted', () => {
    const { onSubmit } = mount({ as: 'form' }, { footer: () => h('button', { type: 'submit' }, 'Fork') })
    const form = dialog().querySelector('form')
    form.dispatchEvent(new Event('submit', { cancelable: true }))
    expect(onSubmit).toHaveBeenCalledTimes(1)
  })

  it('draws on the body when teleported', () => {
    const { el } = mount({ teleport: true })
    expect(el.querySelector('[role=dialog]')).toBeNull()
    expect(dialog().parentElement).toBe(document.body)
  })
})

const SRC = resolve(__dirname, '../src')
function vueFiles(dir) {
  return readdirSync(dir, { withFileTypes: true }).flatMap((d) =>
    d.isDirectory() ? vueFiles(resolve(dir, d.name)) : d.name.endsWith('.vue') ? [resolve(dir, d.name)] : [])
}

// Not dialogs with a title and buttons: pickers and popovers that list and
// filter, the Pro entries' notes beside the sidebar, the native <dialog> A2UI
// renders, and the sign-in screens.
const NOT_A_MODAL = [
  'components/AgentPickerChip.vue', 'components/CommandPalette.vue', 'components/MachineSwitcher.vue', 'components/SpinUpPopover.vue',
  'components/WorkspaceSwitcher.vue', 'components/ProProjectsRow.vue', 'components/ProTeamSwitch.vue', 'components/a2ui/A2uiModal.vue',
  'desktop/ConnectionView.vue', 'views/LoginView.vue',
]

describe('the dialogs', () => {
  it('are drawn with ModalShell', () => {
    const own = vueFiles(SRC)
      .filter((f) => /role="dialog"|<dialog\b/.test(readFileSync(f, 'utf8')))
      .map((f) => relative(SRC, f))
      .filter((f) => f !== 'components/ModalShell.vue' && !NOT_A_MODAL.includes(f))
    expect(own).toEqual([])
  })

  it('never bring back the old centring shell, or an unnamed overlay', () => {
    const old = vueFiles(SRC)
      .filter((f) => /sm:align-middle sm:h-screen|fixed inset-0[^"]*bg-black\/40/.test(readFileSync(f, 'utf8')))
      .map((f) => relative(SRC, f))
      .filter((f) => !NOT_A_MODAL.includes(f))
    expect(old).toEqual([])
  })
})
