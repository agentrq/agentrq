// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

// Checks a built bundle holds the commercial edition's code, or none of it.
// Run from frontend/ after a build: `node scripts/edition-bundle.mjs dist open-source`.
//
// It looks for words only commercial modules hold, one from each of four of
// them. The commercial bundle must hold every one, so a word that stops
// matching fails here rather than letting the open-source check pass blind.

import { readdirSync, readFileSync } from 'node:fs'
import { join } from 'node:path'
import { fileURLToPath } from 'node:url'

export const MARKERS = [
  // src/commercial/index.js
  "On a team's Projects",
  // src/commercial/adminConfig.js
  'Projects are off. These limits apply again once they are turned on.',
  // src/commercial/webmcp.js
  'readTeamProjects',
  // src/commercial/components/projects/WorkOnIssueModal.vue
  'Work on it in my workspace',
]

function files(dir) {
  return readdirSync(dir, { withFileTypes: true }).flatMap((e) =>
    e.isDirectory() ? files(join(dir, e.name)) : /\.(js|html|css)$/.test(e.name) ? [join(dir, e.name)] : [])
}

/** The markers found in the bundle at `dir`. */
export function markersIn(dir) {
  const text = files(dir).map((f) => readFileSync(f, 'utf8')).join('\n')
  return MARKERS.filter((m) => text.includes(m))
}

/** What is wrong with the bundle at `dir` for `edition`, or '' when nothing is. */
export function checkBundle(dir, edition) {
  const found = markersIn(dir)
  if (edition === 'commercial') {
    const missing = MARKERS.filter((m) => !found.includes(m))
    return missing.length ? `the commercial bundle lacks commercial code: ${missing.join(' | ')}` : ''
  }
  return found.length ? `the open-source bundle holds commercial code: ${found.join(' | ')}` : ''
}

/* v8 ignore next 6 -- the command line around checkBundle */
if (process.argv[1] === fileURLToPath(import.meta.url)) {
  const [dir, edition] = process.argv.slice(2)
  const problem = checkBundle(dir, edition)
  console.log(problem || `${dir}: the ${edition} edition, as it should be`)
  process.exitCode = problem ? 1 : 0
}
