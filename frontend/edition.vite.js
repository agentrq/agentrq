// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * Which edition a build is: `@edition`, the one import `src/edition.js`
 * makes, resolves to the commercial registry (`src/commercial/index.js`)
 * when VITE_EDITION is `commercial`, and to the open-source one, which is
 * empty, otherwise. The open-source bundle then holds no commercial module.
 *
 * Used by the web build, the tests and the desktop renderer build alike: a
 * build that leaves `@edition` unresolved fails, rather than silently picking
 * an edition.
 */
import { fileURLToPath } from 'node:url';

export const EDITIONS = ['commercial', 'open-source'];

/** The edition an environment asks for: open source unless it says commercial. */
export function editionOf(env = process.env) {
  return env.VITE_EDITION === 'commercial' ? 'commercial' : 'open-source';
}

/** The alias entry that makes `@edition` that edition's registry. */
export function editionAlias(edition = editionOf()) {
  const file = edition === 'commercial' ? './src/commercial/index.js' : './src/openSource.js';
  return { find: /^@edition$/, replacement: fileURLToPath(new URL(file, import.meta.url)) };
}
