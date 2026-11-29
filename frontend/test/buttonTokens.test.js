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
    expect(found).toEqual([])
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
