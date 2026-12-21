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
import { readdirSync, readFileSync } from 'node:fs'
import { resolve, relative } from 'node:path'
import DeleteModal from '../src/components/DeleteModal.vue'
import ExtensionNode from '../src/components/ExtensionNode.vue'
import { BUTTON_ROW, CANCEL_BUTTON, DANGER_BUTTON, PRIMARY_BUTTON } from '../src/utils/formStyles'
import { expectButtonRow } from './buttonRow'

const SRC = resolve(__dirname, '../src')
const ADDONS = resolve(__dirname, '../addons')
function vueFiles(dir) {
  return readdirSync(dir, { withFileTypes: true }).flatMap((d) =>
    d.isDirectory() ? vueFiles(resolve(dir, d.name)) : d.name.endsWith('.vue') ? [resolve(dir, d.name)] : [])
}
const sources = () => [...vueFiles(SRC), ...vueFiles(ADDONS)].map((f) => ({ rel: relative(SRC, f), source: readFileSync(f, 'utf8') }))

// The ways out of a form, and the tokens they are drawn with: the form's,
// the chat's and the compact panel's.
const CANCEL_LABEL = /^(Cancel|Close|Decline|Dismiss|Not now)$/
const CANCEL_TOKEN = /\b(CANCEL_BUTTON|CHAT_SECONDARY_BUTTON|COMPACT_SECONDARY_BUTTON)\b/
const LABELLED = /<(button|router-link|RouterLink|a)\b([^>]*)>\s*([^<{]+?)\s*<\/\1>/gs

// An invitation's Decline is a decision beside Accept, as Allow and Deny are,
// not a way out of a form.
const ALLOWED = ['../addons/teams/views/InvitationsView.vue']

describe('a way out of a form', () => {
  it('is the Cancel token, never a bordered or hand-styled button', () => {
    const found = []
    for (const { rel, source } of sources()) {
      if (ALLOWED.includes(rel)) continue
      for (const m of source.matchAll(LABELLED)) {
        if (CANCEL_LABEL.test(m[3]) && !CANCEL_TOKEN.test(m[2])) found.push(`${rel}:${source.slice(0, m.index).split('\n').length} ${m[3]}`)
      }
    }
    expect(found).toEqual([])
  })

  // Several primaries in a row are one button's v-if alternatives, as a
  // sign-in's Sign in, Try again and Done.
  it('comes before the primary in every dialog, which is last', () => {
    const PRIMARY = /\b(PRIMARY_BUTTON|DANGER_BUTTON)\b/
    const found = []
    for (const { rel, source } of sources()) {
      for (const footer of source.matchAll(/<template #footer>(.*?)<\/template>/gs)) {
        const buttons = [...footer[1].matchAll(/<(button|router-link|RouterLink|a)\b([^>]*)>/gs)].map((m) => m[2])
        const primary = buttons.findIndex((attrs) => PRIMARY.test(attrs))
        if (primary !== -1 && !buttons.slice(primary).every((attrs) => PRIMARY.test(attrs))) found.push(rel)
      }
    }
    expect(found).toEqual([])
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
