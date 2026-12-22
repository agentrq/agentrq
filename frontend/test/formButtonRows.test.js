// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * One rule for every form's buttons: its own row sits at the right, Cancel
 * (or Close, Decline, Not now) first and the primary last, and Cancel is the
 * borderless CANCEL_BUTTON, at the chat's size CHAT_SECONDARY_BUTTON as the
 * chat's own Cancel and Send Now. Some forms had their buttons at the left,
 * the primary first, or a bordered or hand-styled Cancel.
 */

import { describe, it, expect, afterEach } from 'vitest'
import { createApp, h, nextTick } from 'vue'
import { resolve } from 'node:path'
import DeleteModal from '../src/components/DeleteModal.vue'
import ExtensionNode from '../src/components/ExtensionNode.vue'
import { BUTTON_ROW, CANCEL_BUTTON, DANGER_BUTTON, PRIMARY_BUTTON } from '../src/utils/formStyles'
import { expectButtonRow } from './buttonRow'
import { oddCancels, primariesNotLast, vueSources } from './formRules'

const sources = vueSources(resolve(__dirname, '../src'))

describe('a way out of a form', () => {
  it('is the Cancel token, never a bordered or hand-styled button', () => {
    expect(oddCancels(sources)).toEqual([])
    const odd = '<div>\n<button class="border">Cancel</button><button :class="CANCEL_BUTTON">Close</button></div>'
    expect(oddCancels([{ name: 'Odd.vue', source: odd }])).toEqual(['Odd.vue:2 Cancel'])
  })

  it('comes before the primary in every dialog, which is last', () => {
    expect(primariesNotLast(sources)).toEqual([])
    const odd = '<template #footer><button :class="PRIMARY_BUTTON">Save</button><button :class="CANCEL_BUTTON">Cancel</button></template>'
    expect(primariesNotLast([{ name: 'Odd.vue', source: odd }])).toEqual(['Odd.vue'])
  })
})

const apps = []
async function mount(component, props) {
  const el = document.createElement('div')
  document.body.append(el)
  const app = createApp({ render: () => h(component, props) })
  app.mount(el)
  apps.push(app)
  await nextTick()
  return el
}
afterEach(() => {
  apps.splice(0).forEach((app) => app.unmount())
  document.body.innerHTML = ''
})

describe('the rows', () => {
  it('BUTTON_ROW puts a card\'s buttons at its right', () => {
    expect(BUTTON_ROW.split(' ')).toEqual(expect.arrayContaining(['flex', 'justify-end']))
  })

  it('a delete dialog: Cancel, borderless, then the red confirm', async () => {
    await mount(DeleteModal, { show: true, title: 'Delete Task', message: 'Gone for good.' })
    expectButtonRow(document.querySelector('[data-test=modal-actions]'), { labels: ['Cancel', 'Delete'], primary: DANGER_BUTTON, cancel: CANCEL_BUTTON })
  })

  it('a delete dialog with a gentler way out keeps the confirm last', async () => {
    await mount(DeleteModal, { show: true, alternativeLabel: 'Archive instead' })
    expectButtonRow(document.querySelector('[data-test=modal-actions]'), { labels: ['Cancel', 'Archive instead', 'Delete'], primary: DANGER_BUTTON })
  })

  it('an extension\'s form submits from its right', async () => {
    const el = await mount(ExtensionNode, { node: { type: 'form', action: 'save', submit: 'Save rules', children: [] }, values: {} })
    const submit = el.querySelector('[data-test=extension-form-submit]')
    expect(submit.className).toContain('self-end')
    expect(submit.className).not.toContain('self-start')
    expect(submit.className).toContain(PRIMARY_BUTTON)
  })
})
