// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

import { execFileSync } from 'node:child_process'

// buildWasmHooks builds the built-in hooks as the release builds them, into
// wasm-hooks/dist. The Postgres rig (postgres.sh) builds them before it starts
// its container, which has no Go, and says so with QA_WASM_HOOKS_BUILT.
export function buildWasmHooks(repo) {
  if (!process.env.QA_WASM_HOOKS_BUILT) {
    execFileSync('make', ['wasm-hooks'], { cwd: repo, stdio: 'ignore' })
  }
}
