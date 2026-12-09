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

import { carriesNotice, failureReport, isOurs, mixedAddOns, withNotice } from '../src/copyright.js'

/** The repository, not this package: the notice belongs on every file in it. */
const REPO_ROOT = fileURLToPath(new URL('../../', import.meta.url))

const tracked = () =>
  execFileSync('git', ['ls-files'], { cwd: REPO_ROOT, encoding: 'utf8', maxBuffer: 32 * 1024 * 1024 })
    .split('\n')
    .filter(Boolean)
    .filter(isOurs)

const fix = process.argv.includes('--fix')
const files = tracked()
const missing = []
const read = []

for (const path of files) {
  const full = fileURLToPath(new URL(path, `file://${REPO_ROOT}`))
  const contents = readFileSync(full, 'utf8')
  read.push({ path, contents })
  if (carriesNotice(contents, path)) continue

  if (fix) writeFileSync(full, withNotice(contents, path))
  else missing.push(path)
}

// An add-on is licensed one way, in every file: --fix cannot choose which.
const mixed = mixedAddOns(read)
for (const { name, lines } of mixed) {
  console.error(`✗ add-on ${name} mixes licence lines: ${lines.map((l) => l || '(none)').join(', ')}`)
}
if (mixed.length > 0) process.exit(1)

if (fix) {
  console.log(`✓ ${files.length} source files carry the notice`)
} else if (missing.length > 0) {
  // The header each file needs depends on its folder, so each is shown with its own.
  console.error(failureReport(missing))
  process.exit(1)
} else {
  console.log(`✓ ${files.length} source files carry the copyright notice`)
}
