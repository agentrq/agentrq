// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * The New Task form is laid out by its own width, not the window's. On the
 * desktop the form can be a phone's width in a wide window — beside the side
 * panel — and a window breakpoint there showed the Agent/Human switcher
 * where a phone shows one button.
 */

import { describe, it, expect } from 'vitest'

import source from '../src/views/TaskFormView.vue?raw'

import tools from '../src/components/TaskOptionsTools.vue?raw'

const template = source.slice(0, source.indexOf('<script'))
const toolsTemplate = tools.slice(tools.indexOf('<template>'))

describe('TaskFormView layout', () => {
  it('is a container its breakpoints are measured against', () => {
    expect(template).toMatch(/<template>\s*(<!--[\s\S]*?-->\s*)?<div class="@container /)
  })

  it('asks no breakpoint of the window', () => {
    for (const t of [template, toolsTemplate]) expect(t.match(/(?<=[\s"'])(sm|md|lg|xl|2xl):[\w[\]-]+/g)).toBeNull()
  })

  it('shows one assignee button until the form has room for the Agent/Human switcher', () => {
    expect(toolsTemplate).toMatch(/data-test="task-assignee-toggle"[^>]*class="flex @min-\[40rem\]:hidden /)
    expect(toolsTemplate).toMatch(/<div class="hidden @min-\[40rem\]:flex">\s*<SegmentedControl chat :options="ASSIGNEES"/)
  })
})
