// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

// @vitest-environment node

import { beforeAll, describe, expect, it } from 'vitest'
import { fileURLToPath } from 'node:url'
import { build } from 'vite'
import vue from '@vitejs/plugin-vue'

import { chunkGroups } from '../chunks.vite.js'

const path = (p) => fileURLToPath(new URL(p, import.meta.url))

let chunks

/** The modules a page's first open downloads, the app's own included. */
function downloads(view) {
  const seen = new Set()
  const add = (chunk) => {
    if (seen.has(chunk)) return
    seen.add(chunk)
    chunk.imports.forEach((file) => add(chunks.find((c) => c.fileName === file)))
  }
  add(chunks.find((chunk) => chunk.isEntry))
  add(chunks.find((chunk) => Object.keys(chunk.modules).some((id) => id.endsWith(`/src/views/${view}.vue`))))
  return [...seen].flatMap((chunk) => Object.keys(chunk.modules))
}

/** The pages that come with one. */
const pagesWith = (view) => downloads(view).flatMap((id) => /\/src\/views\/(\w+)\.vue$/.exec(id)?.[1] ?? []).sort()

describe('the files the app is built into', () => {
  beforeAll(async () => {
    const { output } = await build({
      configFile: false,
      root: path('..'),
      logLevel: 'silent',
      publicDir: false,
      define: { __APP_VERSION__: '"test"' },
      plugins: [vue()],
      resolve: { alias: { 'virtual:pwa-register/vue': path('../stubs/pwa-register.js') } },
      build: { write: false, minify: false, rolldownOptions: { output: { codeSplitting: { groups: chunkGroups } } } },
    })
    chunks = output.filter((file) => file.type === 'chunk')
  }, 60_000)

  // Each is a request on a first visit, and the DDoS guard counts them.
  it('are few', () => {
    expect(chunks.length).toBeLessThan(25)
  })

  it('bring no other page with the ones opened first', () => {
    expect(pagesWith('LoginView')).toEqual(['LicenseLockedView', 'LoginView'])
    expect(pagesWith('WorkspaceView')).toEqual(['TaskListView', 'WorkspaceView'])
    expect(pagesWith('TaskDetailView')).toEqual(['TaskDetailView', 'TaskListView', 'WorkspaceDetailView', 'WorkspaceView'])
  })

  it('bring xterm only to the terminal', () => {
    const terminal = (view) => downloads(view).some((id) => id.includes('/node_modules/@xterm/'))
    expect(terminal('SessionTerminalView')).toBe(true)
    for (const view of ['TaskDetailView', 'WorkspaceSettingsView', 'MachineDetailView', 'NotFoundView']) {
      expect(terminal(view)).toBe(false)
    }
  })
})
