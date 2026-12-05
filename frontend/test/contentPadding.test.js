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

  // Every page's header row is 32px, its buttons' height, centred on one line;
  // a 36px close button set the form bars 2px lower. Phones keep 36px.
  // The task form measures its own width (taskFormLayout.test.js), so its
  // breakpoint is the container's.
  it.each([
    ['views/TaskFormView.vue', '@min-[48rem]:p-1.5'],
    ['views/WorkspaceFormView.vue', 'md:p-1.5'],
  ])("%s: the bar's close button is 32px on a wide window", (file, wide) => {
    const button = classesOf(read(file), `p-2 ${wide} text-gray-500`)
    expect(button).toEqual(expect.arrayContaining(['p-2', wide]))
  })

  // Like the task chat's reply box, the workspaces page's counts end on the
  // content box's 16px bottom edge; a phone keeps pb-4 above the Menu pill.
  it("ends the workspaces page's counts where the content box does", () => {
    const footer = classesOf(read('views/WorkspaceView.vue'), 'flex flex-wrap items-center gap-6 border-t')
    expect(footer).toEqual(expect.arrayContaining(['pb-4', 'md:pb-0']))
  })

  // 8px here plus each row's own px-2 keeps the sidebar's rows 16px from the
  // screen and from the card, expanded or not; the phone drawer keeps p-4.
  it('pads the expanded sidebar as the collapsed one on a wide window', () => {
    expect(read('App.vue')).toContain(`<div :class="[isCollapsed ? 'px-2 py-4' : 'p-4 md:px-2']"`)
  })

  // 8px here plus each column's px-2 puts the cards on the title's 16px edge.
  it("lines the board's cards up with the page title, keeping a phone's padding", () => {
    const board = classesOf(read('views/KanbanBoardView.vue'), 'flex-1 flex gap-2 md:gap-3')
    expect(board).toEqual(expect.arrayContaining(['p-3', 'md:px-2', 'md:py-4']))
    expect(board).not.toContain('md:p-4')
  })
})
