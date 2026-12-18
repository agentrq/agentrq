// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * An extension's secret settings, in its view and on its install screen: no
 * browser or password manager keeps or offers what is typed there.
 */

import { describe, it, expect, afterEach } from 'vitest'
import { createApp, h, nextTick } from 'vue'
import ExtensionNode from '../src/components/ExtensionNode.vue'
import ExtensionGrantDialog from '../src/desktop/ExtensionGrantDialog.vue'

const apps = []
afterEach(() => {
  apps.splice(0).forEach((app) => app.unmount())
  document.body.innerHTML = ''
})

async function mount(component, props) {
  const el = document.createElement('div')
  document.body.append(el)
  const app = createApp({ render: () => h(component, props) })
  app.mount(el)
  apps.push(app)
  await nextTick()
  return el
}

const marks = (input) => [input.type, input.getAttribute('autocomplete'), input.getAttribute('data-1p-ignore'), input.getAttribute('data-lpignore'), input.getAttribute('data-form-type')]

describe('extension secret settings', () => {
  it('are never remembered in a view, and a plain field is left as it is', async () => {
    const secret = await mount(ExtensionNode, { node: { type: 'field', input: 'secret', key: 'token', label: 'Token' }, values: {} })
    expect(marks(secret.querySelector('input'))).toEqual(['password', 'new-password', '', 'true', 'other'])
    const plain = await mount(ExtensionNode, { node: { type: 'field', input: 'text', key: 'name', label: 'Name' }, values: {} })
    expect(marks(plain.querySelector('input'))).toEqual(['text', null, null, null, null])
  })

  it('are never remembered on the install screen', async () => {
    const manifest = {
      name: 'standup', displayName: 'Standup', version: '1.0.0',
      mcp: { workspace: [], supervisor: [] },
      config: [{ key: 'token', type: 'secret', label: 'API token' }, { key: 'team', type: 'text', label: 'Team' }],
    }
    await mount(ExtensionGrantDialog, { candidate: { manifest } })
    const [secret, plain] = document.querySelectorAll('section input:not([type="radio"])')
    expect(marks(secret)).toEqual(['password', 'new-password', '', 'true', 'other'])
    expect(marks(plain)).toEqual(['text', null, null, null, null])
  })
})
