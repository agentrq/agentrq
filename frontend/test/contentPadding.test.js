// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

import { describe, it, expect } from 'vitest'
import { readFileSync } from 'node:fs'
import { resolve } from 'node:path'

const read = (file) => readFileSync(resolve(__dirname, '../src', file), 'utf-8')
const classesOf = (source, marker) => {
  const at = source.indexOf(marker)
  const tag = source.slice(source.lastIndexOf('<', at), source.indexOf('>', at))
  return tag.match(/class="([^"]*)"/)[1].split(/\s+/)
}

// On a wide window a page's own px-4 is the whole side inset: a side padding
// on the shell's content box as well put every page 32px in from the card.
describe('the content box inside the card', () => {
  const area = classesOf(read('App.vue'), 'data-terminal-launch-area')

  it('adds no side padding of its own on a wide window, and 8px above, 16px below', () => {
    expect(area).toEqual(expect.arrayContaining(['md:px-0', 'md:pt-2', 'md:pb-4']))
    expect(area.filter((c) => /^md:p[xlr]?-/.test(c) && c !== 'md:px-0')).toEqual([])
  })

  it('keeps the phone padding, clear of the floating Menu pill', () => {
    expect(area).toEqual(expect.arrayContaining(['px-2', 'pt-4', 'pb-6']))
  })

  it("lets the workspace's empty task pane end where the content box does", () => {
    const pane = classesOf(read('views/WorkspaceDetailView.vue'), 'justify-center-safe m-4')
    expect(pane).toEqual(expect.arrayContaining(['m-4', 'md:mb-0']))
  })

  // 8px here plus each column's px-2 puts the cards on the title's 16px edge.
  it("lines the board's cards up with the page title, keeping a phone's padding", () => {
    const board = classesOf(read('views/KanbanBoardView.vue'), 'flex-1 flex gap-2 md:gap-3')
    expect(board).toEqual(expect.arrayContaining(['p-3', 'md:px-2', 'md:py-4']))
    expect(board).not.toContain('md:p-4')
  })
})
