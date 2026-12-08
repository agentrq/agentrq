// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

// Which edition a build makes (edition.vite.js), and the check CI runs on
// each bundle (scripts/edition-bundle.mjs).

import { describe, it, expect, afterEach } from 'vitest'
import { mkdtempSync, mkdirSync, rmSync, writeFileSync } from 'node:fs'
import { join } from 'node:path'
import { tmpdir } from 'node:os'
import { EDITIONS, editionAlias, editionGuard, editionOf } from '../edition.vite.js'
import { MARKERS, checkBundle, markersIn } from '../scripts/edition-bundle.mjs'

describe('the edition a build makes', () => {
  it('is commercial only when VITE_EDITION says so', () => {
    expect(EDITIONS).toEqual(['commercial', 'open-source'])
    expect(editionOf({ VITE_EDITION: 'commercial' })).toBe('commercial')
    expect(editionOf({ VITE_EDITION: 'open-source' })).toBe('open-source')
    expect(editionOf({ VITE_EDITION: 'Commercial' })).toBe('open-source')
    expect(editionOf({})).toBe('open-source')
    expect(EDITIONS).toContain(editionOf())
  })

  it('makes @edition, and only it, that edition\'s registry', () => {
    const commercial = editionAlias('commercial')
    expect(commercial.find.test('@edition')).toBe(true)
    expect(commercial.find.test('@edition/x')).toBe(false)
    expect(commercial.replacement).toMatch(/[/\\]src[/\\]commercial[/\\]index\.js$/)
    expect(editionAlias('open-source').replacement).toMatch(/[/\\]src[/\\]openSource\.js$/)
    expect(editionAlias().replacement).toBe(editionAlias(editionOf()).replacement)
  })

  it('fails an open-source build that loads any commercial file, however it got there', () => {
    const inside = editionAlias('commercial').replacement.replace(/index\.js$/, 'utils/projects.js')
    const ctx = { error: (msg) => { throw new Error(msg) } }
    const load = (edition, id) => editionGuard(edition).load.call(ctx, id)
    expect(editionGuard('open-source')).toMatchObject({ name: 'agentrq-edition-guard', enforce: 'pre' })
    expect(() => load('open-source', inside)).toThrow(`the open-source edition loaded commercial code: ${inside}`)
    // A Windows path, and a .vue part's query, are the same file.
    expect(() => load('open-source', `${inside.replaceAll('/', '\\')}?vue&type=style`)).toThrow('loaded commercial code')
    expect(load('commercial', inside)).toBeNull()
    expect(load('open-source', editionAlias('open-source').replacement)).toBeNull()
    expect(load('open-source', inside.replace('/commercial/', '/commercial-old/'))).toBeNull()
    expect(load(undefined, editionAlias('open-source').replacement)).toBeNull()
  })
})

describe('the bundle check', () => {
  let dir
  afterEach(() => rmSync(dir, { recursive: true, force: true }))

  function bundle(files) {
    dir = mkdtempSync(join(tmpdir(), 'edition-'))
    mkdirSync(join(dir, 'assets'))
    for (const [name, text] of Object.entries(files)) writeFileSync(join(dir, name), text)
    return dir
  }

  it('passes an open-source bundle with none of the commercial words', () => {
    bundle({ 'index.html': '<p>Teams</p>', 'assets/a.js': 'x', 'assets/a.png': MARKERS[0] })
    expect(markersIn(dir)).toEqual([])
    expect(checkBundle(dir, 'open-source')).toBe('')
  })

  it('fails an open-source bundle holding any of them, naming them', () => {
    bundle({ 'assets/a.js': `x("${MARKERS[2]}")`, 'assets/b.css': '' })
    expect(checkBundle(dir, 'open-source')).toBe(`the open-source bundle holds commercial code: ${MARKERS[2]}`)
  })

  it('passes a commercial bundle only with every one of them', () => {
    bundle({ 'assets/a.js': MARKERS.slice(1).join(';') })
    expect(checkBundle(dir, 'commercial')).toBe(`the commercial bundle lacks commercial code: ${MARKERS[0]}`)
    writeFileSync(join(dir, 'assets', 'b.js'), MARKERS[0])
    expect(checkBundle(dir, 'commercial')).toBe('')
  })
})
