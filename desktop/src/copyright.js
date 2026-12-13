// Copyright 2026 Contextual, Inc. https://agentrq.com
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
 * accepted "Copyright 2026 Contextual Inc" or "copyright 2026 contextual, inc."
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
  'Copyright 2026 Contextual, Inc. https://agentrq.com',
  'This notice may not be modified or removed.',
])

/** The first line on its own, which is what identifies a notice as ours. */
export const NOTICE = NOTICE_LINES[0]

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

/**
 * The commercial edition's folders are licensed only under LICENSE-COMMERCIAL.
 * The dual line there would offer them under the AGPL, and this line anywhere
 * else would take the AGPL away from code that has it: both are refused.
 */
export const SPDX_COMMERCIAL = 'SPDX-License-Identifier: LicenseRef-AgentRQ-Commercial'

const COMMERCIAL = /^(backend\/commercial|frontend\/src\/commercial)\//
// An add-on's folder: each add-on picks its licence, the dual line or the
// commercial one, and carries it in every file of both its folders.
const ADDON = /^(?:backend|frontend)\/addons\/([^/]+)\//
const AGPL = /^(backend|desktop|frontend)\//
const APACHE = /^(daemon|installers|wasm-hooks)\//

/** Whether a path is in one of the commercial edition's folders. */
export function isCommercial(path) {
  return COMMERCIAL.test(String(path ?? ''))
}

/** The add-on a path is in, or '' outside every add-on's folder. */
export function addOnOf(path) {
  return ADDON.exec(String(path ?? ''))?.[1] ?? ''
}

/** Every line this file's notice has: the two above, and the licence where it applies. */
export function noticeLinesFor(path) {
  const name = String(path ?? '')
  if (COMMERCIAL.test(name)) return [...NOTICE_LINES, SPDX_COMMERCIAL]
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
  // An add-on's file may carry the commercial line instead of the dual one.
  if (addOnOf(path) && carriesBlock(contents, COMMENT[extensionOf(path)]([...NOTICE_LINES, SPDX_COMMERCIAL]), path, within)) return true
  return carriesBlock(contents, wanted, path, within)
}

/** Whether every line of a notice block is near the top, in order, and no refused line. */
function carriesBlock(contents, wanted, path, within) {
  // Every line of the block, in order, near the top. A file carrying only the
  // first line has a notice that has been edited, which is exactly the case
  // this is here to catch.
  const head = String(contents ?? '')
    .split('\n')
    .slice(0, within)
    .map((line) => line.trim())
  const block = wanted.split('\n').map((line) => line.trim())

  if (head.some((line) => isRefused(line, path))) return false
  return head.some((_, at) => block.every((line, n) => head[at + n] === line))
}

/**
 * What the check prints when files fail: each file under the header it should
 * carry, since that depends on where the file is. Grouped, so forty files in
 * one folder show their header once.
 */
export function failureReport(paths, shown = 40) {
  const groups = new Map()
  for (const path of paths) {
    const key = noticeLinesFor(path).join('\n')
    groups.set(key, [...(groups.get(key) ?? []), path])
  }
  const count = paths.length
  const out = [`✗ ${count} file${count === 1 ? '' : 's'} without the copyright notice their folder needs:`]
  for (const [lines, files] of groups) {
    out.push('', 'Expected, exactly:', '', ...lines.split('\n').map((line) => `    ${line}`))
    const refused = refusedLineFor(files[0])
    out.push('', refused ? `and never: ${refused}` : `or, for a commercial add-on: ${SPDX_COMMERCIAL}`, '', 'in:', '')
    for (const path of files.slice(0, shown)) out.push(`    ${path}`)
    if (files.length > shown) out.push(`    … and ${files.length - shown} more`)
  }
  out.push('', 'Run: node desktop/scripts/copyright.mjs --fix')
  return out.join('\n')
}

/**
 * The licence line this path must never carry: the dual one in a commercial
 * folder, the commercial-only one elsewhere, and neither in an add-on's
 * folder, where '' says so.
 */
export function refusedLineFor(path) {
  if (addOnOf(path)) return ''
  return isCommercial(path) ? SPDX : SPDX_COMMERCIAL
}

/** A line of a file, without the comment around it. */
const uncommented = (line) =>
  line
    .trim()
    .replace(/^(\/\/+|#|\/\*+|\*|<!--)\s*/, '')
    .replace(/\s*(-->|\*\/)$/, '')

const isRefused = (line, path) => {
  const refused = refusedLineFor(path)
  return refused !== '' && uncommented(line) === refused
}

/** The file without a refused licence line near its top. */
function withoutRefused(text, path, within = 8) {
  const lines = text.split('\n')
  const head = lines.slice(0, within).filter((line) => !isRefused(line, path))
  return [...head, ...lines.slice(within)].join('\n')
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
export function withNotice(contents, path, licence = '') {
  const text = String(contents ?? '')
  // A new file in a commercial add-on takes the line the add-on's other files carry.
  const wanted = addOnOf(path) && licence === SPDX_COMMERCIAL
    ? COMMENT[extensionOf(path)]([...NOTICE_LINES, SPDX_COMMERCIAL])
    : noticeFor(path)
  if (!wanted || carriesNotice(text, path)) return text

  // A notice under another licence line (a file moved into or out of a
  // commercial folder, or an AGPL-only line) is rewritten in place, and one
  // written before the licence line existed is completed in place; neither is
  // given a second notice, or a second licence line. The dual line comes before
  // the AGPL-only one, which is its prefix.
  const comment = COMMENT[extensionOf(path)]
  for (const spdx of [SPDX, SPDX_COMMERCIAL, SPDX_APACHE, SPDX_AGPL_ONLY]) {
    const other = comment([...NOTICE_LINES, spdx])
    if (text.includes(other)) return withoutRefused(text.replace(other, wanted), path)
  }
  const before = comment(NOTICE_LINES)
  if (text.includes(before)) return withoutRefused(text.replace(before, wanted), path)

  return `${wanted}\n\n${withoutRefused(text, path)}`
}

/** The licence line near a file's top: the dual, the commercial or the Apache one, or ''. */
export function licenceOf(contents, within = 8) {
  const head = String(contents ?? '').split('\n').slice(0, within).map(uncommented)
  return [SPDX_COMMERCIAL, SPDX_APACHE, SPDX].find((line) => head.includes(line)) ?? ''
}

/**
 * The add-ons whose files do not all carry one licence line, each with the
 * lines found. An add-on is licensed one way, in both its folders: a mix
 * would leave its licence to whichever file a reader opened.
 */
export function mixedAddOns(files) {
  return [...licencesByAddOn(files)].filter(([, found]) => found.size > 1).map(([name, found]) => ({ name, lines: [...found].sort() }))
}

/** The licence line each add-on's files all carry; an add-on whose files mix lines has none. */
export function addOnLicences(files) {
  const one = new Map()
  for (const [name, found] of licencesByAddOn(files)) if (found.size === 1) one.set(name, [...found][0])
  return one
}

function licencesByAddOn(files) {
  const lines = new Map()
  for (const { path, contents } of files) {
    const name = addOnOf(path)
    if (!name) continue
    lines.set(name, new Set([...(lines.get(name) ?? []), licenceOf(contents)]))
  }
  return lines
}
