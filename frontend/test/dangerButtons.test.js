// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * A destructive button is one of two: DANGER_BUTTON, solid red, for the
 * confirm of what cannot be undone, or the quiet QUIET_DANGER_BUTTON (and its
 * chat-sized CHAT_DANGER_BUTTON), red words on a red edge, for the button that
 * asks first. There were seven by hand.
 */

import { describe, it, expect } from 'vitest'
import { readdirSync, readFileSync } from 'node:fs'
import { resolve, relative } from 'node:path'
import { CHAT_DANGER_BUTTON, DANGER_BUTTON, QUIET_DANGER_BUTTON } from '../src/utils/formStyles'

const SRC = resolve(__dirname, '../src')
function vueFiles(dir) {
  return readdirSync(dir, { withFileTypes: true }).flatMap((d) =>
    d.isDirectory() ? vueFiles(resolve(dir, d.name)) : d.name.endsWith('.vue') ? [resolve(dir, d.name)] : [])
}

const BUTTON_TAG = /<button\b[^>]*>/gs
// Solid red, or red words in a bordered, lettered button, written out by hand.
const handRolled = (tag) => /\bbg-red-600\b/.test(tag) ||
  (/\btext-red-(500|600)\b/.test(tag) && /\bborder\b/.test(tag) && /uppercase|font-black|font-bold|font-semibold/.test(tag))

// The trajectory's Failed filter is red because failures are, not because it destroys anything.
const ALLOWED = ['components/TrajectoryPanel.vue']
// Fixed by the dialogs' pull request (#1524).
const PENDING = ['components/ArchiveModal.vue', 'components/DeleteModal.vue']

const offenders = (rel) => [...readFileSync(resolve(SRC, rel), 'utf8').matchAll(BUTTON_TAG)].filter((m) => handRolled(m[0]))

describe('danger buttons', () => {
  it('are one solid and one quiet style, both red', () => {
    expect(DANGER_BUTTON).toContain('bg-red-600')
    expect(QUIET_DANGER_BUTTON).toContain('text-red-600')
    expect(QUIET_DANGER_BUTTON).toContain('border-red-200')
    expect(CHAT_DANGER_BUTTON).toContain('text-red-600')
  })

  it('come from the tokens', () => {
    const found = vueFiles(SRC)
      .map((f) => relative(SRC, f))
      .filter((rel) => !ALLOWED.includes(rel) && !PENDING.includes(rel) && offenders(rel).length > 0)
    expect(found).toEqual([])
  })

  it('lists as pending only files that still need it', () => {
    expect(PENDING.filter((rel) => offenders(rel).length > 0)).toEqual(PENDING)
  })
})
