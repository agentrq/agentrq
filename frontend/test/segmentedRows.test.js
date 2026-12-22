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
import { resolve } from 'node:path'
import { raisedRows, vueSources } from './formRules'

const root = resolve(__dirname, '..')

// Not either/or switches, so not SegmentedControl.
const NOT_A_CHOICE = {
  'src/App.vue': 'the theme picker in the account menu: three icons, no labels',
  'src/components/TaskViewSwitcher.vue': 'the task lists and the board: links to other pages',
}

describe('either/or switches', () => {
  const rows = [resolve(root, 'src'), resolve(root, '../desktop/src/renderer')].flatMap((dir) => raisedRows(vueSources(dir, root)))
    .filter((path) => path !== 'src/components/SegmentedControl.vue')

  it('are SegmentedControl, not rows of raised buttons', () => {
    expect(rows.filter((path) => !(path in NOT_A_CHOICE)), 'draw these with <SegmentedControl>').toEqual([])
  })

  it('lists only files that still draw such a row', () => {
    expect(Object.keys(NOT_A_CHOICE).filter((path) => !rows.includes(path))).toEqual([])
  })
})
