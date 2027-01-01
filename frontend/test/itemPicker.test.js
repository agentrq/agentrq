// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/** Where an ItemPicker's menu opens, under a field or above a composer's tool, and when it closes itself. */

import { afterEach, describe, expect, it, vi } from 'vitest'
import { createApp, h, nextTick } from 'vue'
import ItemPicker from '../src/components/ItemPicker.vue'
import { POPOVER_GAP } from '../src/composables/useAgentModelPicker'

const items = [{ value: '1', label: 'agentrq-code' }, { value: '2', label: 'fork001', detail: 'Fix the form' }]
// A button low in a composer, and a menu of 200 by 120.
const LOW = { left: 40, right: 68, top: 400, bottom: 428, width: 28, height: 28 }

let app, box, at
afterEach(() => {
  app.unmount()
  box.remove()
  vi.restoreAllMocks()
})

async function openMenu(props) {
  at = LOW
  vi.spyOn(HTMLElement.prototype, 'getBoundingClientRect').mockImplementation(function () {
    if (this.matches('[data-test="pick"]')) return at
    if (this.matches('[data-input-box]')) return { left: 20, right: 420, top: 200, bottom: 440, width: 400, height: 240 }
    if (!this.matches('[data-test="pick-menu"]')) return { left: 0, right: 0, top: 0, bottom: 0, width: 0, height: 0 }
    const left = parseFloat(this.style.left) || 0
    const top = this.style.bottom && this.style.bottom !== 'auto' ? window.innerHeight - parseFloat(this.style.bottom) - 120 : parseFloat(this.style.top) || 0
    return { left, right: left + 200, top, bottom: top + 120, width: 200, height: 120 }
  })
  box = document.createElement('div')
  box.setAttribute('data-input-box', '')
  document.body.appendChild(box)
  app = createApp({ render: () => h(ItemPicker, { items, modelValue: '1', dataTest: 'pick', ...props }, () => 'icon') })
  app.mount(box)
  box.querySelector('[data-test="pick"]').click()
  await nextTick()
  await nextTick()
  return box.querySelector('[data-test="pick-menu"]').getBoundingClientRect()
}

describe('ItemPicker', () => {
  it('opens under a field', async () => {
    expect((await openMenu({})).top).toBe(LOW.bottom + POPOVER_GAP)
  })

  it('opens above a composer\'s tool, as the menus beside it do, and stays inside the composer', async () => {
    const menu = await openMenu({ tool: true })
    expect(menu.bottom).toBe(LOW.top - POPOVER_GAP)
    expect(menu.left).toBe(LOW.left)
  })

  it('closes once its button is scrolled out of sight', async () => {
    await openMenu({})
    at = { ...LOW, top: -60, bottom: -32 }
    document.body.dispatchEvent(new Event('scroll'))
    await nextTick()
    expect(box.querySelector('[data-test="pick-menu"]')).toBeNull()
  })
})
