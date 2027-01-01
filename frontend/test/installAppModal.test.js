// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

import { afterEach, describe, expect, it, vi } from 'vitest'
import { createApp, h, nextTick, reactive } from 'vue'

import InstallAppModal from '../src/components/InstallAppModal.vue'
import { INSTALL_COMMANDS } from '../src/utils/installPrompt'

let app
let el
function mount(props) {
  const state = reactive({ show: true, ...props })
  el = document.createElement('div')
  document.body.appendChild(el)
  app = createApp({ render: () => h(InstallAppModal, state) })
  app.mount(el)
  return state
}
const find = (test) => el.querySelector(`[data-test="${test}"]`)
const command = () => find('install-command').textContent

afterEach(() => {
  app.unmount()
  el.remove()
})

describe('InstallAppModal', () => {
  it("shows this computer's command, and the other one when picked", async () => {
    mount({ os: 'windows' })
    expect(command()).toBe(INSTALL_COMMANDS.windows)
    expect(el.textContent).toContain('PowerShell')
    find('install-os-unix').querySelector('input').click()
    await nextTick()
    expect(command()).toBe(INSTALL_COMMANDS.unix)
    expect(el.textContent).toContain('a terminal')
  })

  it("goes back to this computer's command when opened again", async () => {
    const state = mount({ os: 'unix' })
    find('install-os-windows').querySelector('input').click()
    await nextTick()
    expect(command()).toBe(INSTALL_COMMANDS.windows)
    state.show = false
    await nextTick()
    expect(find('install-app')).toBeNull()
    state.show = true
    await nextTick()
    expect(command()).toBe(INSTALL_COMMANDS.unix)
  })

  it('shows the macOS and Linux command where the system is not known', () => {
    mount({})
    expect(command()).toBe(INSTALL_COMMANDS.unix)
  })

  it('asks to be closed', () => {
    const onClose = vi.fn()
    mount({ os: 'unix', onClose })
    find('modal-close').click()
    expect(onClose).toHaveBeenCalledTimes(1)
  })
})
