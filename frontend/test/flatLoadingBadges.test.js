// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * Three small rules that drift back one copy-paste at a time: cards do not
 * lift on hover, a page waits behind the one LoadingState spinner, and a
 * count is the COUNT_BADGE or ALERT_BADGE pill from formStyles.
 */

import { describe, it, expect } from 'vitest'
import { readFileSync, readdirSync } from 'node:fs'
import { join, relative } from 'node:path'

const SRC = join(__dirname, '..', 'src')
const files = readdirSync(SRC, { recursive: true })
  .filter(f => f.endsWith('.vue'))
  .map(f => ({ path: relative(SRC, join(SRC, f)), text: readFileSync(join(SRC, f), 'utf8') }))

// The Pano's notes are paper: the tilt and the shadow that lands with it are the look.
const HOVER_ALLOWED = ['views/PanoView.vue']

const hits = (re, skip = []) => files
  .filter(f => !skip.includes(f.path))
  .flatMap(f => f.text.split('\n').flatMap((line, i) => re.test(line) ? [`${f.path}:${i + 1}`] : []))

describe('flat cards, one loading spinner, one count badge', () => {
  it('nothing grows a shadow or lifts on hover', () => {
    expect(hits(/hover:(shadow-|-translate-y-)/, HOVER_ALLOWED)).toEqual([])
  })

  it('a spinner the size of a page is LoadingState, and no loading text pulses', () => {
    expect(hits(/border-4[^"]*animate-spin/, ['components/LoadingState.vue'])).toEqual([])
    expect(files.filter(f => /animate-pulse[^<]*>\s*Loading/.test(f.text)).map(f => f.path)).toEqual([])
  })

  it('loading text is "Loading…" with the ellipsis, never three dots', () => {
    expect(hits(/Loading[ A-Za-z]*\.\.\./)).toEqual([])
  })

  it('a count is never a hand-rolled pill', () => {
    const pill = /<span[^>]*\sclass="[^"]*\bbg-[^"]*"[^>]*>\{\{[^}]*(\.length|[cC]ount|[tT]otal|queued)[^}]*\}\}<\/span>/
    expect(hits(pill)).toEqual([])
  })
})
