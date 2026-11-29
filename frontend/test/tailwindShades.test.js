// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * A colour shade Tailwind does not have (`bg-gray-105`, `zinc-850`) compiles
 * to nothing, so the element silently loses its colour: the composer's
 * buttons and the slash menu's selected row had no background for that.
 */

import { describe, it, expect } from 'vitest'
import { readdirSync, readFileSync, statSync } from 'node:fs'
import { join, relative, resolve } from 'node:path'

const root = resolve(__dirname, '..')
const SHADES = new Set(['50', '100', '200', '300', '400', '500', '600', '700', '800', '900', '950'])
const PALETTE = 'slate|gray|zinc|neutral|stone|red|orange|amber|yellow|lime|green|emerald|teal|cyan|sky|blue|indigo|violet|purple|fuchsia|pink|rose'
const SHADE = new RegExp(`\\b(?:bg|text|border|ring|from|to|via|fill|stroke|outline|divide|placeholder|accent|decoration|shadow|caret)-(?:${PALETTE})-(\\d+)\\b`, 'g')

function files(dir) {
  return readdirSync(dir).flatMap((name) => {
    const path = join(dir, name)
    if (statSync(path).isDirectory()) return files(path)
    return /\.(vue|js)$/.test(name) ? [path] : []
  })
}

describe('Tailwind colour shades', () => {
  it('uses only shades Tailwind has, in the web and desktop renderers', () => {
    const sources = [...files(join(root, 'src')), ...files(resolve(root, '../desktop/src/renderer'))]
    const bad = []
    for (const path of sources) {
      for (const m of readFileSync(path, 'utf8').matchAll(SHADE)) {
        if (!SHADES.has(m[1])) bad.push(`${relative(root, path)}: ${m[0]}`)
      }
    }
    expect(bad, `these shades draw nothing; use one of ${[...SHADES].join(', ')}`).toEqual([])
  })
})
