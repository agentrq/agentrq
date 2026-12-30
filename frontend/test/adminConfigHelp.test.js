// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

import { describe, it, expect } from 'vitest'
import { readFileSync } from 'node:fs'
import { resolve } from 'node:path'
import { configWords } from '../src/utils/adminConfigHelp'

const repo = (path) => readFileSync(resolve(__dirname, '../../backend', path), 'utf8')

/** Whether the config page never shows a path: what stays in env vars, by the server's own lists, and the license, which has a panel. */
function neverShown() {
  const code = repo('internal/controller/appconfig/appconfig.go')
  const words = (s) => [...s.matchAll(/"(\w+)"/g)].map(([, w]) => w)
  const blocks = words(/envOnlyBlocks = \[\]string\{(.*)\}/.exec(code)[1])
  const fields = [.../envOnlyFields = map\[string\]\[\]string\{(.*)\}\n/.exec(code)[1].matchAll(/"(\w+)": \{([^}]*)\}/g)]
    .flatMap(([, block, names]) => words(names).map((n) => `${block}.${n}`))
  return (path) => ['license', ...blocks].includes(path.split('.')[0]) || fields.includes(path)
}

/** The path of every setting of the server's config that is no block or list, such as account.exportsOff. */
function settingPaths() {
  const paths = []
  const at = []
  for (const line of repo('cmd/server/_config/base.yaml').split('\n')) {
    const m = /^( *)([A-Za-z][A-Za-z0-9]*):(.*)$/.exec(line)
    if (!m) continue
    at.length = m[1].length / 2
    at.push(m[2])
    if (m[3].trim()) paths.push(at.join('.'))
  }
  return paths
}

describe('the words of the config page', () => {
  it('explain every setting an admin can change', () => {
    const hidden = neverShown()
    const paths = settingPaths().filter((p) => !hidden(p))
    expect(paths).toContain('account.exportsOff')
    expect(paths.filter((p) => !configWords(p).help)).toEqual([])
  })
})
