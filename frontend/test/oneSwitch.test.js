// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * The app had six on/off switches, each a few pixels off the others and most
 * with no focus ring. ToggleSwitch is the one; this fails on a seventh.
 */

import { describe, it, expect } from 'vitest'
import { readdirSync, readFileSync, statSync } from 'node:fs'
import { join, relative, resolve } from 'node:path'

const root = resolve(__dirname, '..')

function vueFiles(dir) {
  return readdirSync(dir).flatMap((name) => {
    const path = join(dir, name)
    if (statSync(path).isDirectory()) return vueFiles(path)
    return name.endsWith('.vue') ? [path] : []
  })
}

describe('on/off switches', () => {
  it('are all ToggleSwitch, in the web and desktop renderers', () => {
    const sources = [...vueFiles(join(root, 'src')), ...vueFiles(resolve(root, '../desktop/src/renderer'))]
    const copies = sources
      .filter((path) => !path.endsWith('/components/ToggleSwitch.vue'))
      .filter((path) => {
        const text = readFileSync(path, 'utf8')
        return text.includes('role="switch"') || text.includes('peer-checked:') || /\bSWITCH(_KNOB)?\b/.test(text)
      })
      .map((path) => relative(root, path))
    expect(copies, 'draw these with <ToggleSwitch>').toEqual([])
  })
})
