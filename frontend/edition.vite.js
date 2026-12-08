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
import { dirname } from 'node:path';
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

const slashes = (p) => p.replaceAll('\\', '/');
const COMMERCIAL_DIR = `${slashes(dirname(fileURLToPath(import.meta.url)))}/src/commercial/`;

/**
 * Fails an open-source build the moment it loads any file under
 * src/commercial/, however it was reached: the lint rule sees only the import
 * forms it knows, and the bundle check only its marker words.
 */
export function editionGuard(edition = editionOf()) {
  return {
    name: 'agentrq-edition-guard',
    enforce: 'pre',
    load(id) {
      if (edition !== 'commercial' && slashes(id).startsWith(COMMERCIAL_DIR)) {
        this.error(`the open-source edition loaded commercial code: ${id}`);
      }
      return null;
    },
  };
}
