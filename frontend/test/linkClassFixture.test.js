// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

import { readFileSync } from 'node:fs'
import { resolve } from 'node:path'

import { describe, expect, it } from 'vitest'

import { classifyLink } from '../src/composables/useTaskLinks'

// The server classifies a project's and an issue's links in Go
// (backend/internal/service/linkclass), from the same cases: a link must be
// the same link on the page and in the database.
const fixture = JSON.parse(readFileSync(resolve(__dirname, '../../backend/internal/service/linkclass/testdata/classify.json'), 'utf8'))

// Where a classified link points, as the server stores it.
const providerOf = (link) => link.mark || (link.to ? 'agentrq' : 'other')

describe('classifyLink agrees with the server', () => {
  it('has the cases', () => {
    expect(fixture.cases.length).toBeGreaterThan(20)
  })

  for (const c of fixture.cases) {
    it(`classifies ${c.href}${c.text ? ` (${c.text})` : ''}`, () => {
      const got = classifyLink({ href: c.href, text: c.text }, fixture.origin)
      if (c.want === null) {
        expect(got).toBeNull()
        return
      }
      expect({ kind: got.kind, provider: providerOf(got), key: got.key, label: got.label }).toEqual(c.want)
    })
  }
})
