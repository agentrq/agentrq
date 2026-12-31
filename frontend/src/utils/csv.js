// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * The rows of a CSV file, blank lines left out. A short row stays short: filled
 * up to the widest, a small file could grow to millions of cells. A spreadsheet
 * in a locale with decimal commas separates cells with `;`, so the first line
 * says which of the two it is.
 *
 * @param {string} text
 * @returns {string[][]}
 */
export function parseCsv(text) {
  const source = text.replace(/\r\n?/g, '\n')
  const [head] = source.replace(/"[^"]*"/g, '').split('\n', 1)
  const separator = head.split(';').length > head.split(',').length ? ';' : ','

  const rows = [['']]
  let quoted = false
  for (let i = 0; i < source.length; i++) {
    const char = source[i]
    const row = rows.at(-1)
    const cell = row.length - 1
    if (quoted) {
      if (char !== '"') row[cell] += char
      else if (source[i + 1] === '"') row[cell] += source[i++]
      else quoted = false
    } else if (char === '"' && row[cell] === '') quoted = true
    else if (char === separator) row.push('')
    else if (char === '\n') rows.push([''])
    else row[cell] += char
  }

  return rows.filter((row) => row.length > 1 || row[0] !== '')
}
