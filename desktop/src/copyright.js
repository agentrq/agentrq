// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * The copyright line every source file carries, and the rules about it.
 *
 * ## What "cannot be changed" can actually mean
 *
 * Text in a git repository cannot be made immutable — anyone with an editor can
 * delete a line, and nothing in the tree can stop them. What *is* achievable is
 * that removing or rewording it never reaches `main` unnoticed: the check runs
 * in CI on every pull request, and a file whose line is missing or altered
 * fails the build and is named.
 *
 * So the guarantee is not "it cannot be edited". It is "it cannot be edited
 * quietly", which is the honest version of the requirement and the one worth
 * having.
 *
 * ## Exact, not approximate
 *
 * The line is compared after trimming and in no other way. A check that also
 * accepted "Copyright 2027 Contextual Inc" or "copyright 2027 contextual, inc."
 * would let the notice drift into forty spellings, which is the thing it exists
 * to prevent.
 *
 * Kept here rather than in the script beside it for the same reason
 * `version.js` is: the rules are testable and the runner is plumbing.
 */

/**
 * The notice itself. The only place it is written down.
 *
 * The second line says what the first cannot enforce on its own. It is a claim
 * about intent, not a mechanism — the mechanism is the check below and the
 * workflow that runs it — but a reader who is about to delete the line should
 * be told they are not meant to, and a tool that rewrites headers should find
 * something that says so.
 */
export const NOTICE_LINES = Object.freeze([
  'Copyright 2027 Contextual, Inc. https://agentrq.com',
  'This notice may not be modified or removed.',
])

/** The first line on its own, which is what identifies a notice as ours. */
export const NOTICE = NOTICE_LINES[0]

const YEAR = NOTICE.match(/\d{4}/)[0]

/** A notice's first line from another year, with this year; any other line as it is. */
const thisYear = (line) => {
  const dated = line.replace(/\d{4}/, YEAR)
  return dated.includes(NOTICE) ? dated : line
}

/**
 * The licence line, on the AGPL parts of the repository. The daemon, the
 * installers and the built-in hooks are Apache-2.0 and carry that line instead. The CLI, the plugins
 * and the examples are published under their own licences with no line, and
 * either line in one of them would be false.
 */
export const SPDX = 'SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial'
export const SPDX_APACHE = 'SPDX-License-Identifier: Apache-2.0'

/** The AGPL line before the commercial licence was named in it; `--fix` upgrades it in place. */
export const SPDX_AGPL_ONLY = 'SPDX-License-Identifier: AGPL-3.0-only'

const AGPL = /^(backend|desktop|frontend)\//
const APACHE = /^(daemon|installers|wasm-hooks)\//

/** Every line this file's notice has: the two above, and the licence where it applies. */
export function noticeLinesFor(path) {
  const name = String(path ?? '')
  if (AGPL.test(name)) return [...NOTICE_LINES, SPDX]
  if (APACHE.test(name)) return [...NOTICE_LINES, SPDX_APACHE]
  return NOTICE_LINES
}

/**
 * How each kind of file says it.
 *
 * A Vue single-file component is markup at the top level, so its line goes in
 * an HTML comment above `<template>`; everything else here takes `//`.
 */
const slashes = (lines) => lines.map((line) => `// ${line}`).join('\n')

export const COMMENT = Object.freeze({
  '.go': slashes,
  '.js': slashes,
  '.mjs': slashes,
  '.rs': slashes,
  '.ts': slashes,
  // One comment rather than two, because two would read as two notices.
  '.vue': (lines) => ['<!--', ...lines.map((line) => `  ${line}`), '-->'].join('\n'),
})

/** Directories whose contents are not ours to mark. */
const NOT_OURS = /(^|\/)(node_modules|dist|coverage|lib|target)\//

export function extensionOf(path) {
  const name = String(path ?? '')
  const dot = name.lastIndexOf('.')
  const slash = name.lastIndexOf('/')
  return dot > slash ? name.slice(dot) : ''
}

/**
 * Whether a path is one of ours to mark.
 *
 * Dependencies and build output (Cargo's `target/` among it) are excluded
 * because neither is ours and both are regenerated: a notice written into `dist/` is gone on the next build, and
 * a claim on somebody else's code in `node_modules/` would simply be false.
 */
export function isOurs(path) {
  if (NOT_OURS.test(String(path ?? ''))) return false
  return Object.hasOwn(COMMENT, extensionOf(path))
}

/** The exact line this file should carry, or '' for a file that carries none. */
export function noticeFor(path) {
  const comment = COMMENT[extensionOf(path)]
  return comment ? comment(noticeLinesFor(path)) : ''
}

/**
 * Whether a file carries its notice.
 *
 * Looked for in the first few lines rather than only the first: a file may one
 * day open with something that has to stay at the top — a shebang, a build
 * constraint — and the point is that the notice is *there*, not that it is on
 * line one.
 */
export function carriesNotice(contents, path, within = 8) {
  const wanted = noticeFor(path)
  if (!wanted) return true

  // Every line of the block, in order, near the top. A file carrying only the
  // first line has a notice that has been edited, which is exactly the case
  // this is here to catch.
  const head = String(contents ?? '')
    .split('\n')
    .slice(0, within)
    .map((line) => line.trim())
  const block = wanted.split('\n').map((line) => line.trim())

  return head.some((_, at) => block.every((line, n) => head[at + n] === line))
}

/**
 * The file with its notice added, or unchanged if it already has one.
 *
 * A blank line follows it, which is not cosmetic. In Go a comment block
 * immediately above `package` **is** the package documentation, so running the
 * notice into an existing doc comment would put it in godoc and change what the
 * package appears to say about itself. The same habit keeps a module's own
 * leading comment its own everywhere else.
 */
export function withNotice(contents, path) {
  const original = String(contents ?? '')
  if (!noticeFor(path) || carriesNotice(original, path)) return original

  // Only the head, where a notice is: further down it is a mention. A branch
  // opened last year brings files with last year's line.
  const lines = original.split('\n')
  const text = [...lines.slice(0, 8).map(thisYear), ...lines.slice(8)].join('\n')
  if (carriesNotice(text, path)) return text

  // A notice with the AGPL-only line is upgraded in place, and one written
  // before the licence line existed is completed in place; neither is given a
  // second notice, or a second licence line.
  const comment = COMMENT[extensionOf(path)]
  const agplOnly = comment([...NOTICE_LINES, SPDX_AGPL_ONLY])
  if (text.includes(agplOnly)) return text.replace(agplOnly, noticeFor(path))
  const before = comment(NOTICE_LINES)
  if (text.includes(before)) return text.replace(before, noticeFor(path))

  return `${noticeFor(path)}\n\n${text}`
}
