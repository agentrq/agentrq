// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * Either/or switches are SegmentedControl (frontend/AGENTS.md). They were
 * rows of buttons, each raising its picked one with its own classes, so no
 * two matched: 8px to 11px type, three corner sizes, three kinds of ARIA or
 * none. This fails on a new row of raised buttons.
 */

import { describe, it, expect } from 'vitest'
import { readdirSync, readFileSync, statSync } from 'node:fs'
import { join, relative, resolve } from 'node:path'

const root = resolve(__dirname, '..')

// Not either/or switches, so not SegmentedControl.
const NOT_A_CHOICE = {
  'src/App.vue': 'the theme picker in the account menu: three icons, no labels',
  'src/components/TeamSwitcher.vue': 'Me | the team, where the team pill renames the team in place and opens a menu',
  'src/views/TaskListView.vue': 'the task filters: links to other pages',
  'src/views/WorkspaceDetailView.vue': 'the task filters: links to other pages',
}

// A picked segment: white, raised, in a ternary on what is picked.
const RAISED = /\? '[^']*bg-white dark:bg-zinc-(?:600|700|800)[^']*shadow-sm/

function vueFiles(dir) {
  return readdirSync(dir).flatMap((name) => {
    const path = join(dir, name)
    if (statSync(path).isDirectory()) return vueFiles(path)
    return name.endsWith('.vue') ? [path] : []
  })
}

describe('either/or switches', () => {
  it('are SegmentedControl, not rows of raised buttons', () => {
    const rows = [...vueFiles(join(root, 'src')), ...vueFiles(resolve(root, '../desktop/src/renderer'))]
      .map((path) => relative(root, path))
      .filter((path) => path !== 'src/components/SegmentedControl.vue' && !(path in NOT_A_CHOICE))
      .filter((path) => RAISED.test(readFileSync(join(root, path), 'utf8')))
    expect(rows, 'draw these with <SegmentedControl>').toEqual([])
  })

  it('lists only files that still draw such a row', () => {
    const stale = Object.keys(NOT_A_CHOICE).filter((path) => !RAISED.test(readFileSync(join(root, path), 'utf8')))
    expect(stale).toEqual([])
  })
})
