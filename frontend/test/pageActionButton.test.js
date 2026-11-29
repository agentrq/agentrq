// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * A page's "+ New / + Add" button is one component, drawn as New Task is, and
 * no page draws its own: a hand-rolled copy is how Add machine ended up with
 * rounder corners than New Task.
 */

import { describe, it, expect, vi, afterEach } from 'vitest'
import { createApp, h } from 'vue'
import { readdirSync, readFileSync, statSync } from 'node:fs'
import { join, relative } from 'node:path'

const { default: PageActionButton } = await import('../src/components/PageActionButton.vue')
const { default: NewTaskButton } = await import('../src/components/NewTaskButton.vue')

const apps = []
function mount(render) {
  const el = document.createElement('div')
  document.body.appendChild(el)
  const app = createApp({ render })
  app.mount(el)
  apps.push(app)
  return el
}
afterEach(() => {
  apps.splice(0).forEach((app) => app.unmount())
  document.body.innerHTML = ''
})

const SRC = join(__dirname, '..', 'src')
function vueFiles(dir) {
  return readdirSync(dir).flatMap((name) => {
    const path = join(dir, name)
    if (statSync(path).isDirectory()) return vueFiles(path)
    return name.endsWith('.vue') ? [path] : []
  })
}

describe('PageActionButton', () => {
  it('draws a plus and its label, and passes attributes and clicks through', () => {
    const onClick = vi.fn()
    const el = mount(() => h(PageActionButton, { 'data-test': 'add', disabled: false, onClick }, () => 'Add machine'))
    const button = el.querySelector('[data-test=add]')
    expect(button.type).toBe('button')
    expect(button.textContent.trim()).toBe('Add machine')
    expect(button.querySelector('svg[aria-hidden=true]')).not.toBeNull()
    expect(button.className).toContain('rounded-sm')
    expect(button.className).toContain('h-8')
    button.click()
    expect(onClick).toHaveBeenCalledTimes(1)
  })

  it('is what New Task draws', () => {
    const el = mount(() => h(NewTaskButton))
    const plain = mount(() => h(PageActionButton))
    expect(el.querySelector('[data-test=new-task]').className).toBe(plain.querySelector('button').className)
  })

  // A filled button labelled "+ Something" is a page action, whatever page
  // it is on; a plain-text "+ Attach" link is not.
  it('is the only filled "+ New / + Add" button in the app', () => {
    const handRolled = vueFiles(SRC)
      .filter((path) => !path.endsWith('PageActionButton.vue'))
      .filter((path) => /<button[^>]*\bbg-(?:black|gray-900)\b[^>]*>\s*\+ [A-Z]/.test(readFileSync(path, 'utf8')))
      .map((path) => relative(SRC, path))
    expect(handRolled).toEqual([])
  })
})
