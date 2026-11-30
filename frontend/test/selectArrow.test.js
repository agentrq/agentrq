// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * Every select draws one arrow, inset from its edge, from style.css: Chrome's
 * own sat on the border while the Tauri app's was inset. A select marked
 * `appearance-none` loses the arrow, so only the clock's bare selects may.
 */

import { describe, it, expect } from 'vitest'
import { readdirSync, readFileSync, statSync } from 'node:fs'
import { join, relative } from 'node:path'

const SRC = join(__dirname, '..', 'src')
const css = readFileSync(join(SRC, 'style.css'), 'utf8')

function vueFiles(dir) {
  return readdirSync(dir).flatMap((name) => {
    const path = join(dir, name)
    if (statSync(path).isDirectory()) return vueFiles(path)
    return name.endsWith('.vue') ? [path] : []
  })
}

describe('the select arrow', () => {
  it('is drawn by the page, inset, in both themes', () => {
    const rule = /\nselect:not\(\.appearance-none, \[multiple\], \[size\]\) \{([^}]*)\}/.exec(css)
    expect(rule, 'the select rule in style.css').not.toBeNull()
    expect(rule[1]).toMatch(/appearance: none;/)
    expect(rule[1]).toMatch(/padding-right: 2\.25rem;/)
    expect(rule[1]).toMatch(/background-position: right 0\.75rem center;/)
    expect(css).toMatch(/\.dark select:not\(\.appearance-none, \[multiple\], \[size\]\) \{\s*background-image:/)
    // Unlayered: inside @layer base a field's px-* would pull text under the arrow.
    expect(css.slice(0, rule.index)).not.toMatch(/@layer [a-z]+ \{[^}]*$/)
  })

  it('is opted out of only by the clock', () => {
    const optedOut = vueFiles(SRC)
      .filter((path) => {
        const src = readFileSync(path, 'utf8')
        return src.includes('<select') && src.includes('appearance-none')
      })
      .map((path) => relative(SRC, path))
    expect(optedOut).toEqual(['components/ClockInput.vue'])
  })
})
