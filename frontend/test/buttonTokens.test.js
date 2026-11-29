// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * A primary button is a token from formStyles (PRIMARY_BUTTON, the chat's
 * CHAT_PRIMARY_BUTTON, COMPACT_PRIMARY_BUTTON) or PageActionButton, never a
 * black pill copied by hand: the copies drift in height, corner, hover and
 * focus ring, which is how there came to be five families of them.
 */

import { describe, it, expect } from 'vitest'
import { readdirSync, readFileSync } from 'node:fs'
import { resolve, relative } from 'node:path'

const SRC = resolve(__dirname, '../src')
function vueFiles(dir) {
  return readdirSync(dir, { withFileTypes: true }).flatMap((d) =>
    d.isDirectory() ? vueFiles(resolve(dir, d.name)) : d.name.endsWith('.vue') ? [resolve(dir, d.name)] : [])
}

// A button or link with a text label, black (white on dark) by its own classes.
// An icon-only square (w-7 h-7, size-8) is not a labelled button.
const TAG = /<(button|router-link|RouterLink|a)\b[^>]*?\bclass="([^"]*)"/gs
const handRolled = (cls) =>
  /\b(bg-black|bg-gray-900) dark:bg-white\b/.test(cls) && /\btext-white\b/.test(cls) &&
  /uppercase|font-black|font-bold|font-semibold/.test(cls) && !/\bw-\d+ h-\d+\b|\bsize-\d/.test(cls)

// The token itself.
const ALLOWED = ['components/PageActionButton.vue']
// Fixed by the settings pages' and the dialogs' own pull requests (#1523,
// #1524); drop each from here as those land.
const PENDING = [
  'components/CloneTaskModal.vue', 'components/ForkNameModal.vue', 'components/GiveSkillModal.vue',
  'components/MergeForkModal.vue', 'components/MoveTaskModal.vue', 'components/WorkspacePresetsPanel.vue',
  'desktop/ExtensionGrantDialog.vue', 'desktop/ExtensionsView.vue', 'views/AdminConfigView.vue',
  'views/MachineDetailView.vue', 'views/TeamNewView.vue', 'views/TeamSettingsView.vue', 'views/WorkspaceSettingsView.vue',
]

describe('primary buttons', () => {
  it('come from the tokens, not a copied class string', () => {
    const found = []
    for (const file of vueFiles(SRC)) {
      const rel = relative(SRC, file)
      if (ALLOWED.includes(rel)) continue
      const source = readFileSync(file, 'utf8')
      for (const m of source.matchAll(TAG)) {
        if (handRolled(m[2])) found.push(`${rel}:${source.slice(0, m.index).split('\n').length}`)
      }
    }
    const pending = found.filter((f) => PENDING.includes(f.split(':')[0]))
    expect(found.filter((f) => !pending.includes(f))).toEqual([])
  })

  it('lists as pending only files that still need it', () => {
    const still = PENDING.filter((rel) => {
      const source = readFileSync(resolve(SRC, rel), 'utf8')
      return [...source.matchAll(TAG)].some((m) => handRolled(m[2]))
    })
    expect(still).toEqual(PENDING)
  })
})

describe('a page\'s New button', () => {
  it('is PageActionButton, whatever its label', () => {
    const NEW_TASK_LOOK = 'bg-gray-900 dark:bg-white text-white dark:text-zinc-900 px-3 h-8 rounded-sm'
    const copies = vueFiles(SRC)
      .filter((f) => readFileSync(f, 'utf8').includes(NEW_TASK_LOOK))
      .map((f) => relative(SRC, f))
    expect(copies).toEqual(['components/PageActionButton.vue'])
  })
})
