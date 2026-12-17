// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

import { describe, it, expect } from 'vitest'
import { readFileSync } from 'node:fs'
import { resolve } from 'node:path'

const app = readFileSync(resolve(__dirname, '../src/App.vue'), 'utf-8')

describe("the sidebar's Guidelines link", () => {
  const at = app.indexOf('href="https://agentrq.com/guidelines/"')
  const link = app.slice(app.lastIndexOf('<a', at), app.indexOf('</a>', at))

  it('opens the guidelines in a new tab', () => {
    expect(at).toBeGreaterThan(-1)
    expect(link).toContain('target="_blank"')
    expect(link).toContain('rel="noopener noreferrer"')
  })

  it('is named Guidelines, in the row and in the collapsed tooltip', () => {
    expect(link).toContain('>Guidelines</span>')
    expect(link).toContain("showTooltip($event, 'Guidelines')")
  })

  it('leaves no link to the old docs page', () => {
    expect(app).not.toContain('href="https://agentrq.com/docs"')
  })
})
