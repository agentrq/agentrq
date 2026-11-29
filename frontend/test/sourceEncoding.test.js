// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

import { describe, it, expect } from 'vitest'
import { readFileSync, readdirSync } from 'node:fs'
import { resolve, relative, extname } from 'node:path'

// UTF-8 text read as Latin-1 and saved again as UTF-8 turns every character
// past ASCII into one with a C1 control in it: '…' becomes 'â' + U+0080 + '¦',
// which the page shows as "â¦". No source file has a reason to hold one.
const C1 = /[\u0080-\u009f]/u
const TEXT = new Set(['.vue', '.js', '.mjs', '.ts', '.css', '.html', '.json', '.md', '.svg'])

const root = resolve(__dirname, '..')
const files = (dir) => readdirSync(dir, { withFileTypes: true }).flatMap((d) => {
  const p = resolve(dir, d.name)
  if (d.isDirectory()) return files(p)
  return TEXT.has(extname(d.name)) ? [p] : []
})

const garbled = (paths) => paths.flatMap((p) => readFileSync(p, 'utf8').split('\n')
  .flatMap((line, i) => (C1.test(line) ? [`${relative(root, p)}:${i + 1}`] : [])))

describe('frontend source encoding', () => {
  it('finds a double-encoded character', () => {
    expect(C1.test(Buffer.from('Loading\xc3\xa2\xc2\x80\xc2\xa6', 'latin1').toString('utf8'))).toBe(true)
    expect(C1.test('Loading…')).toBe(false)
  })

  it('has none in src or test', () => {
    const scanned = [...files(resolve(root, 'src')), ...files(resolve(root, 'test'))]
    expect(scanned.length).toBeGreaterThan(100)
    expect(garbled(scanned)).toEqual([])
  })
})
