// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

// @vitest-environment jsdom

import { afterEach, describe, expect, it, vi } from 'vitest'
import { createApp, h, nextTick, reactive } from 'vue'
import ApprovalInput from '../src/components/ApprovalInput.vue'

let app
afterEach(() => {
  app?.unmount()
  document.body.innerHTML = ''
})

function mount(props) {
  const el = document.createElement('div')
  document.body.appendChild(el)
  app = createApp({ render: () => h(ApprovalInput, { ...props }) })
  app.mount(el)
  return el
}

const at = (el, key) => el.querySelector(`[data-test="approval-${key}"]`)
const input = (more) => ({ label: 'Command', main: '', args: '', ...more })

describe('ApprovalInput', () => {
  it('shows the command and, apart from it, its other arguments, with one copy button', async () => {
    const onCopy = vi.fn()
    const el = mount({ input: input({ main: 'ls\n\tpwd\n\nid', args: 'timeout: 5' }), onCopy })
    expect(at(el, 'main').textContent).toBe('ls\n\tpwd\n\nid')
    expect(at(el, 'args').textContent).toBe('timeout: 5')
    expect(el.textContent).toContain('Other arguments')
    const copies = el.querySelectorAll('button[title="Copy"]')
    expect(copies).toHaveLength(1)
    copies[0].click()
    expect(onCopy).toHaveBeenCalledOnce()
    expect(at(el, 'fold')).toBe(null)
  })

  it('copies from the arguments when there is no command, and says once it has', async () => {
    const props = reactive({ input: input({ label: '', args: 'a: 1' }), copied: false })
    const el = mount(props)
    expect(at(el, 'main')).toBe(null)
    expect(el.textContent).toContain('Arguments')
    const copy = el.querySelector('button[title="Copy"]')
    expect(copy.querySelector('rect')).not.toBe(null)
    props.copied = true
    await nextTick()
    expect(copy.querySelector('rect')).toBe(null)
  })

  it('folds one very long line by characters, both ends shown', async () => {
    const main = `ls${' '.repeat(3000)}; rm -rf build`
    const el = mount({ input: input({ main }) })
    expect(at(el, 'main').textContent).toMatch(/^ls[\s\S]*… [\d,]+ more characters …[\s\S]*; rm -rf build$/)
    at(el, 'fold').click()
    await nextTick()
    expect(at(el, 'main').textContent).toBe(main)
    expect(at(el, 'fold').getAttribute('aria-expanded')).toBe('true')
  })

  it('keeps each right to left word in its own place', () => {
    const command = 'cp \u05d0\u05d0 \u05d1\u05d1 > 2'
    const el = mount({ input: input({ main: command }) })
    expect(at(el, 'main').textContent).toBe(command)
    expect([...at(el, 'main').querySelectorAll('bdi')].map((b) => b.textContent)).toEqual(['\u05d0\u05d0', '\u05d1\u05d1'])
  })

  it('draws nothing for no input', () => {
    const el = mount({ input: input({ label: '' }) })
    expect(el.querySelector('pre')).toBe(null)
    expect(el.querySelector('button')).toBe(null)
  })
})
