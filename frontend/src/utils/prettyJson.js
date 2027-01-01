// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

// Indentation grows with the square of the depth: past this, a small file could fill the memory.
const MAX_DEPTH = 100

/**
 * JSON indented by two spaces, or the text itself when it is not JSON or is
 * nested too deep. Only the space between tokens changes: through
 * `JSON.stringify` a long number would lose digits and a repeated key vanish.
 *
 * @param {string} text
 * @returns {string}
 */
export function prettyJson(text) {
  try {
    JSON.parse(text)
  } catch {
    return text
  }
  const tokens = text.match(/"(?:[^"\\]|\\.)*"|[{}[\],:]|[^\s{}[\],:"]+/g)
  const out = []
  let depth = 0
  const newLine = () => out.push('\n', '  '.repeat(depth))
  for (const [i, token] of tokens.entries()) {
    const opens = token === '{' || token === '['
    const closes = token === '}' || token === ']'
    const empty = closes && /^[{[]$/.test(tokens[i - 1])
    if (closes) depth--
    if (closes && !empty) newLine()
    out.push(token)
    if (opens && ++depth > MAX_DEPTH) return text
    if (token === ',' || (opens && !/^[}\]]$/.test(tokens[i + 1]))) newLine()
    if (token === ':') out.push(' ')
  }
  return out.join('')
}
