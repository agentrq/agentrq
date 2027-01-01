// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * What a permission card asks to run, as every place in the app shows it. The
 * cases are the server's own (backend/internal/service/toolinput), so that Slack
 * and the app cannot show one request two ways.
 */

import { describe, it, expect } from 'vitest'
import { readFileSync } from 'node:fs'
import { resolve } from 'node:path'
import { copyOfInput, cutInput, readToolInput, visible } from '../src/composables/useToolInput'

const { cases, cuts } = JSON.parse(readFileSync(resolve(import.meta.dirname, '../../backend/internal/service/toolinput/testdata/cases.json'), 'utf-8'))
const join = (parts) => parts.map(([s, n]) => s.repeat(n)).join('')

describe('what a permission card asks to run', () => {
  it.each(cases)('$name', ({ tool, description, preview, want }) => {
    expect(readToolInput({ toolName: tool, description, inputPreview: preview })).toEqual({ ...want, sent: expect.any(Boolean) })
  })

  it('is read from an older card too', () => {
    const want = { tool: 'Bash', label: 'Command', main: 'ls', args: '', agent: '', whole: true, sent: true }
    expect(readToolInput({ tool_name: 'Bash', input_preview: '{"command":"ls"}' })).toEqual(want)
    expect(readToolInput(undefined)).toEqual({ tool: '', label: '', main: '', args: '', agent: '', whole: false, sent: false })
  })

  it('tells a tool name too long to show from an input the agent cut', () => {
    expect(readToolInput({ toolName: 'x'.repeat(200), inputPreview: '{"a":1}' })).toMatchObject({ whole: false, sent: true })
    expect(readToolInput({ toolName: 'Bash', inputPreview: '{"command":"l' })).toMatchObject({ whole: false, sent: false })
  })

  it('copies the command of an input that starts with a space', () => {
    expect(copyOfInput(' \n{"command":"pwd"}')).toBe('pwd');
  });

  it('shows what cannot be seen', () => {
    expect(visible('a\u200bb\n')).toBe('a⟨U+200B⟩b\n')
  })
})

describe('an input too long for its place', () => {
  it.each(cuts)('$name', ({ rows, text, want, whole }) => {
    expect(cutInput(join(text), rows)).toEqual({ text: join(want), whole })
  })
})
