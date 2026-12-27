// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

import { describe, it, expect } from 'vitest'
import { liveLabel, rowLabel } from '../src/composables/useToolActivity'
import { describeToolCall } from '../src/composables/useTrajectory'

const command = '\n# remove the build, then test\nrm -rf build\n\nnpm test\n'
const bash = (command, extra = {}) => ({ toolName: 'Bash', inputPreview: JSON.stringify({ command }), ...extra })

describe('a command of several lines in the activity line', () => {
  const shown = '# remove the build, then test (and 3 more lines)'

  it('shows its first line and how many follow, so no comment seems to cover the rest', () => {
    const waiting = bash(command, { status: 'pending' })
    expect(describeToolCall(waiting)).toBe(`Wants to run ${shown}`)
    expect(rowLabel(waiting)).toBe(`Wants to run ${shown}`)
    expect(rowLabel(bash(command, { status: 'allow' }))).toBe(shown)
    expect(liveLabel(bash(command))).toBe(`Running ${shown}`)
    expect(liveLabel(bash('echo a\necho b'))).toBe('Running echo a (and 1 more line)')
  })

  it('cuts a long first line short and still says what follows', () => {
    expect(describeToolCall(bash(`${'x'.repeat(100)}\necho b`, { status: 'pending' })))
      .toBe(`Wants to run ${'x'.repeat(80)}… (and 1 more line)`)
  })

  it('leaves emoji and Windows line ends as they read', () => {
    expect(describeToolCall(bash('echo "I ❤️ 👩🏽\u200d💻"\r\n', { status: 'pending' }))).toBe('Wants to run echo "I ❤️ 👩🏽\u200d💻"')
    expect(describeToolCall(bash('a\u200db\rc', { status: 'pending' }))).toBe('Wants to run a⟨U+200D⟩b⟨U+000D⟩c')
  })

  it('writes out a character that hides others, also in a title or a preview cut for storage', () => {
    expect(describeToolCall(bash('echo a\u202eb', { status: 'pending' }))).toBe('Wants to run echo a⟨U+202E⟩b')
    expect(describeToolCall({ toolName: 'Bash', description: 'one\ntwo', status: 'pending' })).toBe('Wants to run one (and 1 more line)')
    expect(describeToolCall({ toolName: 'Bash', inputPreview: 'cut\nshort', status: 'pending' })).toBe('Wants to run cut (and 1 more line)')
  })
})
