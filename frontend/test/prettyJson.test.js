// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

import { describe, expect, it } from 'vitest'
import { prettyJson } from '../src/utils/prettyJson'

describe('prettyJson', () => {
  it.each([
    [{ a: [1, -2.5e3, true, null], b: { c: {}, d: [] }, e: 'x' }],
    [[[], {}, [[1]]]],
    [{ 'a:b,{': '[", \\ \n}', '{': '}' }],
    ['alone'],
    [{}],
  ])('indents %j as JSON.stringify does', (value) => {
    expect(prettyJson(JSON.stringify(value))).toBe(JSON.stringify(value, null, 2))
    expect(prettyJson(JSON.stringify(value, null, '\t'))).toBe(JSON.stringify(value, null, 2))
  })

  it('keeps the digits of a long number and a repeated key', () => {
    expect(prettyJson('{"a":12345678901234567890,"a":1.0}')).toBe('{\n  "a": 12345678901234567890,\n  "a": 1.0\n}')
  })

  it.each(['', '{"a":', '{a: 1}'])('leaves %j, which is not JSON', (text) => expect(prettyJson(text)).toBe(text))

  it('indents a hundred levels, and leaves deeper ones', () => {
    const nested = (depth) => '['.repeat(depth) + '1' + ']'.repeat(depth)
    expect(prettyJson(nested(100)).split('\n')).toHaveLength(201)
    expect(prettyJson(nested(101))).toBe(nested(101))
  })
})
