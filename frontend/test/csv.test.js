// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

import { describe, expect, it } from 'vitest'
import { parseCsv } from '../src/utils/csv'

describe('parseCsv', () => {
  it.each([
    ['rows and cells', 'a,b\n1,2\n', [['a', 'b'], ['1', '2']]],
    ['no newline at the end', 'a,b\n1,2', [['a', 'b'], ['1', '2']]],
    ['Windows and old Mac line ends', 'a,b\r\n1,2\r3,4', [['a', 'b'], ['1', '2'], ['3', '4']]],
    ['empty cells', ',b\n1,', [['', 'b'], ['1', '']]],
    ['blank lines, left out', 'a\n\n1\n\n', [['a'], ['1']]],
    ['a short row, left short', 'a,b,c\n1\n', [['a', 'b', 'c'], ['1']]],
    ['a separator and a newline in quotes', '"a,b","c\nd"\n', [['a,b', 'c\nd']]],
    ['quotes in quotes', '"say ""hi""",""\n', [['say "hi"', '']]],
    ['a quote inside a plain cell', '5" pipe,b', [['5" pipe', 'b']]],
    ['a quote never closed', 'a,"b\nc', [['a', 'b\nc']]],
    ['semicolons', 'a;b\n1,5;2', [['a', 'b'], ['1,5', '2']]],
    ['semicolons only inside quotes', '"a;b;c",d\n1,2', [['a;b;c', 'd'], ['1', '2']]],
    ['nothing', '', []],
  ])('reads %s', (_, text, want) => expect(parseCsv(text)).toEqual(want))
})
