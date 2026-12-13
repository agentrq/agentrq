// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * Fail the build when a source file has lost its copyright notice.
 *
 * Run in CI on every pull request. The rules live in `src/copyright.js`, where
 * they are tested; this is the part that talks to git and the disk.
 *
 *   node scripts/copyright.mjs          # check, and name what is missing
 *   node scripts/copyright.mjs --fix    # add it where it is absent
 */
import { execFileSync } from 'node:child_process'
import { readFileSync, writeFileSync } from 'node:fs'
import { fileURLToPath, URL } from 'node:url'

import { addOnLicences, addOnOf, carriesNotice, failureReport, isOurs, mixedAddOns, withNotice } from '../src/copyright.js'

/** The repository, not this package: the notice belongs on every file in it. */
const REPO_ROOT = fileURLToPath(new URL('../../', import.meta.url))

const tracked = () =>
  execFileSync('git', ['ls-files'], { cwd: REPO_ROOT, encoding: 'utf8', maxBuffer: 32 * 1024 * 1024 })
    .split('\n')
    .filter(Boolean)
    .filter(isOurs)

const fix = process.argv.includes('--fix')
const files = tracked().map((path) => {
  const full = fileURLToPath(new URL(path, `file://${REPO_ROOT}`))
  return { path, full, contents: readFileSync(full, 'utf8') }
})
// The line each add-on's files already carry, which --fix gives a new one.
const licences = addOnLicences(files.filter(({ path, contents }) => carriesNotice(contents, path)))
const missing = []

for (const file of files) {
  if (carriesNotice(file.contents, file.path)) continue

  if (fix) {
    file.contents = withNotice(file.contents, file.path, licences.get(addOnOf(file.path)))
    writeFileSync(file.full, file.contents)
  } else missing.push(file.path)
}

if (missing.length > 0) {
  // The header each file needs depends on its folder, so each is shown with its own.
  console.error(failureReport(missing))
  process.exit(1)
}

// An add-on is licensed one way, in every file: --fix cannot choose which.
const mixed = mixedAddOns(files)
for (const { name, lines } of mixed) {
  console.error(`✗ add-on ${name} mixes licence lines: ${lines.map((l) => l || '(none)').join(', ')}`)
}
if (mixed.length > 0) process.exit(1)

console.log(`✓ ${files.length} source files carry the ${fix ? 'notice' : 'copyright notice'}`)
