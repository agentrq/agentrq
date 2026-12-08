// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

import { defineConfig } from 'vitest/config'
import { editionAlias } from '../frontend/edition.vite.js'

export default defineConfig({
  // The example tests import frontend composables, some of which reach
  // `@edition` through src/edition.js: the open-source registry, as nothing
  // here needs the commercial one.
  resolve: { alias: [editionAlias('open-source')] },
  test: {
    environment: 'node',
    include: ['test/**/*.test.js'],
    coverage: {
      provider: 'v8',
      include: ['src/main/**/*.js', 'src/contract.js', 'src/version.js', 'src/copyright.js'],
      // fetch-source.js is the shim that copies a directory, shells out to git
      // and unpacks an archive, and none of that is observable without a real
      // disk and a real git. Its
      // decisions — what a source is, whether a digest matches, what a failure
      // does — all live in source.js and install.js, which are covered, and the
      // two things in it that are judgement rather than plumbing (the clone
      // arguments, and hashing before anything is written) have tests of their
      // own in fetch-source.test.js.
      exclude: ['src/main/extensions/fetch-source.js'],
      // The example extensions in `examples/extensions/` are tested from this
      // suite (`test/examples/`) but are **not** in the numbers above: a
      // coverage include cannot reach outside the project root, and rooting
      // this config at the repository breaks the provider's own resolution.
      // Their tests are written to the same standard regardless; what is
      // missing is the gate, not the coverage.
      reporter: ['text', 'lcov'],
      thresholds: {
        lines: 100,
        functions: 100,
        branches: 100,
        statements: 100,
      },
    },
  },
})
