// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

import { describe, it, expect } from 'vitest'

import {
  COLUMN_GAP,
  MAX_NODE_WIDTH,
  MIN_NODE_WIDTH,
  columnOffsets,
  enforceEdgeGaps,
  nodeWidth,
  sharedWidth,
  stackRows,
} from '../src/composables/useWorkflowLayout'

describe('nodeWidth', () => {
  it('is the minimum for a short name', () => {
    expect(nodeWidth({ kind: 'event', label: 'go' })).toBe(MIN_NODE_WIDTH)
  })

  // The reported bug: at a fixed 200px names read "feature_rel…" and "agentrq…".
  it('grows to fit a long event name', () => {
    const width = nodeWidth({ kind: 'event', label: 'documentation_published' + '_again' })
    expect(width).toBeGreaterThan(MIN_NODE_WIDTH)
    expect(width).toBeLessThan(MAX_NODE_WIDTH)
  })

  it('grows to fit the task title of a step or a global subscriber', () => {
    const title = 'Tag it and write the release notes'
    const step = nodeWidth({ kind: 'step', label: 'qa', title })
    expect(step).toBeGreaterThan(MIN_NODE_WIDTH)
    expect(nodeWidth({ kind: 'global', label: 'qa', title })).toBe(step)
    // An event draws no title.
    expect(nodeWidth({ kind: 'event', label: 'qa', title })).toBe(MIN_NODE_WIDTH)
  })

  it('makes room for what shares the name line: a step\'s controls, a global subscriber\'s link', () => {
    const label = 'agentrq-release-team' // fits the minimum on its own
    expect(nodeWidth({ kind: 'event', label })).toBe(MIN_NODE_WIDTH)
    expect(nodeWidth({ kind: 'step', label })).toBeGreaterThan(MIN_NODE_WIDTH)
    expect(nodeWidth({ kind: 'global', label })).toBeGreaterThan(MIN_NODE_WIDTH)
  })

  it('stops growing, leaving the rest to the tooltip', () => {
    expect(nodeWidth({ kind: 'step', label: 'n'.repeat(200) })).toBe(MAX_NODE_WIDTH)
  })

  it('tolerates a node with no label', () => {
    expect(nodeWidth({ kind: 'event' })).toBe(MIN_NODE_WIDTH)
    expect(nodeWidth(undefined)).toBe(MIN_NODE_WIDTH)
  })

  it('returns whole pixels', () => {
    expect(Number.isInteger(nodeWidth({ kind: 'step', label: 'x', title: 'Tag it and write the release notes' }))).toBe(true)
  })
})

describe('sharedWidth', () => {
  it('is the widest any box needs', () => {
    const wide = { kind: 'step', label: 'qa', title: 'Tag it and write the release notes' }
    expect(sharedWidth([{ kind: 'event', label: 'go' }, wide])).toBe(nodeWidth(wide))
    expect(sharedWidth([])).toBe(MIN_NODE_WIDTH)
  })
})

describe('stackRows', () => {
  // "ab" is an edge from a to b; a row reads id, depth, link, rails.
  const rows = (names, links) => {
    const nodes = names.split(' ').map((id) => ({ id }))
    const by = Object.fromEntries(nodes.map((n) => [n.id, n]))
    const edges = links.split(' ').filter(Boolean).map((l) => ({ from: by[l[0]], to: by[l[1]] }))
    return stackRows(nodes, edges).map(({ node, depth, link, rails }) => [node.id, depth, link, rails.join()].join(' ').trim())
  }

  it('keeps a chain at one level, each box joined to the one above', () => {
    expect(rows('a b c', 'ab bc')).toEqual(['a 0', 'b 0 line', 'c 0 line'])
  })

  it('indents a branch and reads it to its end, its line running on to the next', () => {
    expect(rows('a c e b d', 'ab ac bd ce')).toEqual([
      'a 0',
      'b 1 elbow 0', 'd 1 line 0',
      'c 1 elbow', 'e 1 line',
    ])
  })

  it('carries the outer line past a branch inside a branch', () => {
    expect(rows('a b c d e', 'ab ac bd be')).toEqual([
      'a 0', 'b 1 elbow 0', 'd 2 elbow 0,1', 'e 2 elbow 0', 'c 1 elbow',
    ])
  })

  it('lists a box two branches join on once, under the first', () => {
    expect(rows('a b c d', 'ab ac bd cd')).toEqual(['a 0', 'b 1 elbow 0', 'd 1 line 0', 'c 1 elbow'])
  })

  it('still lists every box of a cycle', () => {
    expect(rows('a b', 'ab ba')).toEqual(['a 0', 'b 0 line'])
  })
})

describe('columnOffsets', () => {
  it('places each column after the widest box before it', () => {
    const offsets = columnOffsets([
      { column: 0, width: 200 },
      { column: 1, width: 300 },
      { column: 1, width: 220 },
      { column: 2, width: 200 },
    ], 32)
    expect(offsets).toEqual([32, 32 + 200 + COLUMN_GAP, 32 + 200 + 300 + 2 * COLUMN_GAP])
  })

  it('keeps a slot for a column nothing landed in', () => {
    const offsets = columnOffsets([{ column: 0, width: 250 }, { column: 2, width: 200 }], 0)
    expect(offsets[2]).toBe(250 + MIN_NODE_WIDTH + 2 * COLUMN_GAP)
  })

  it('has nothing to place for an empty graph', () => {
    expect(columnOffsets([], 32)).toEqual([])
  })
})

describe('enforceEdgeGaps', () => {
  const box = (x, y = 0) => ({ x, y, width: 230, height: 40 })

  // The reported bug: positions saved at 200px left today's boxes ~27px apart.
  it('pushes a crowded neighbour out to the standard gap, down the chain', () => {
    const a = box(0)
    const b = box(257)
    const c = box(300)
    enforceEdgeGaps([{ from: b, to: c }, { from: a, to: b }])
    expect(b.x).toBe(230 + COLUMN_GAP)
    expect(c.x).toBe(2 * (230 + COLUMN_GAP))
  })

  it('leaves a node that already has room', () => {
    const b = box(500)
    enforceEdgeGaps([{ from: box(0), to: b }])
    expect(b.x).toBe(500)
  })

  it('leaves a node placed on another row or to the left', () => {
    const below = box(10, 100)
    const left = box(-300)
    enforceEdgeGaps([{ from: box(0), to: below }, { from: box(0), to: left }])
    expect(below.x).toBe(10)
    expect(left.x).toBe(-300)
  })

  it('stops on a cycle', () => {
    const a = box(0)
    const b = box(10)
    enforceEdgeGaps([{ from: a, to: b }, { from: b, to: a }])
    expect(b.x).toBe(230 + COLUMN_GAP)
    expect(a.x).toBe(0)
  })
})
