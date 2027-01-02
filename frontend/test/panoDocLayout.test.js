// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * A Pano doc is laid out by its own width, not the window's. Beside the
 * desktop app's side panel the view is a phone's width in a wide window, and a
 * window breakpoint there squeezed the note and its comments into one row
 * where a phone stacks them.
 */

import { describe, it, expect } from 'vitest'

import doc from '../src/views/PanoDocView.vue?raw'
import board from '../src/views/PanoView.vue?raw'
import usePano from '../src/composables/usePano.js?raw'

const template = (source) => source.slice(source.indexOf('<template>'))

describe('Pano layout', () => {
  it('measures the doc view against its own width', () => {
    expect(template(doc)).toMatch(/<template>\s*<div class="@container /)
  })

  it('puts the note and its comments side by side only when the view has room', () => {
    expect(template(doc)).toContain('class="grid gap-8 items-start" :class="layout"')
    expect(usePano).toContain("'@min-[64rem]:grid-cols-[minmax(0,1fr)_320px]'")
    expect(template(doc)).toContain('class="grid @min-[64rem]:grid-cols-[minmax(0,1fr)_340px]"')
  })

  // The title row is on the line of the sidebar's arrow, which stands beside
  // the page from a window's width on, however narrow the page is.
  it('asks no breakpoint of the window, but for the title row beside the sidebar and the board chat box that follows the window-wide chat column', () => {
    expect(template(doc).match(/(?<=[\s"'])(sm|md|lg|xl|2xl):[\w.[\]-]+/g)).toEqual(['md:pt-1.5', 'md:min-h-[50px]'])
    expect(template(board).match(/(?<=[\s"'])(sm|md|lg|xl|2xl):[\w@.[\]:-]+/g)).toEqual(['md:@max-[48rem]:mt-[3.75px]', 'lg:block'])
  })
})
