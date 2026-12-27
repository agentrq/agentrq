// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/** The quick answer to a permission request on a board or a list. */

import { describe, it, expect, afterEach } from 'vitest'
import { createApp, h } from 'vue'
import PermissionAnswer from '../src/components/PermissionAnswer.vue'

let app
afterEach(() => app?.unmount())

function mount(metadata) {
  const heard = []
  const el = document.createElement('div')
  const task = { messages: [
    { id: 'old', metadata: { type: 'permission_request', status: 'pending', requestId: 'r0', toolName: 'Bash', inputPreview: '{"command":"older"}' } },
    { id: 'm1', metadata: { type: 'permission_request', status: 'pending', requestId: 'r1', ...metadata } },
  ] }
  const on = (name) => () => heard.push(name)
  app = createApp({ render: () => h(PermissionAnswer, { task, name: 'x', onAllow: on('allow'), onDeny: on('deny'), onOpen: on('open') }) })
  app.mount(el)
  const buttons = () => [...el.querySelectorAll('button')].map((b) => b.textContent.trim())
  return { el, heard, buttons, press: (label) => [...el.querySelectorAll('button')].find((b) => b.textContent.trim() === label).click() }
}

describe('PermissionAnswer', () => {
  it('shows the command its Allow is for, and the agent’s words as such', () => {
    const { el, heard, buttons, press } = mount({ toolName: 'Bash', description: 'Lists files', inputPreview: '{"command":"ls <b>","timeout":5}' })
    expect(el.querySelector('[data-test="x-input"]').textContent).toBe('ls <b>')
    expect(el.querySelector('[data-test="x-args"]').textContent).toBe('timeout: 5')
    expect(el.textContent).toContain('Bash')
    expect(el.textContent).toContain("The agent's own words: Lists files")
    expect(buttons()).toEqual(['Allow', 'Deny'])
    press('Allow')
    press('Deny')
    expect(heard).toEqual(['allow', 'deny'])
  })

  it('has no Allow for a command it cannot show whole, but the way to it', () => {
    const { el, heard, buttons, press } = mount({ toolName: 'Bash', inputPreview: JSON.stringify({ command: 'a'.repeat(1000) }) })
    expect(el.querySelector('[data-test="x-input"]').textContent).toContain('… 680 more characters …')
    expect(el.textContent).toContain('This is not all of it')
    expect(buttons()).toEqual(['Deny', 'Open to review'])
    press('Open to review')
    expect(heard).toEqual(['open'])
  })

  it('nor for arguments too long, or an input its agent cut or did not send', () => {
    for (const [inputPreview, says] of [
      [JSON.stringify({ file_path: 'a', content: 'a'.repeat(1000) }), 'This is not all of it'],
      ['{"command":"rm -rf /…', 'This is not all of it'],
      ['{}', 'did not send what it will do'],
    ]) {
      const { el, buttons } = mount({ toolName: 'X', inputPreview })
      expect(buttons()).toEqual(['Deny', 'Open to review'])
      expect(el.textContent).toContain(says)
      app.unmount()
    }
  })
})
