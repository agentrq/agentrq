// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

// Draws a Pano doc's a2ui, mermaid and math blocks in its rendered body. The
// body stays the markdown's HTML, which the page's checklist, assignees and
// file links work on; each valid block's code block is hidden behind its card
// or diagram after it renders, and an invalid one stays as code. Hidden, not
// replaced: a body drawn again with the same HTML is not rewritten, and must
// still find its blocks.

import { getCurrentInstance, h, nextTick, onBeforeUnmount, render, watch } from 'vue'

import DiagramBlock from '../components/DiagramBlock.vue'
import PanoA2ui from '../components/a2ui/PanoA2ui.vue'
import { panoSurface } from '../a2ui/pano.js'
import { BUILT_IN_DRAWERS, builtInBlock } from '../drawers/builtIn.js'

/** Puts vnode where code's block was, hiding the block; returns what undoes it. */
function mountOver(code, vnode, appContext) {
  // The code block's whole frame, its header too.
  const pre = code.closest('.md-code')
  const host = document.createElement('div')
  host.dataset.panoA2uiHost = ''
  pre.hidden = true
  pre.after(host)
  vnode.appContext = appContext
  render(vnode, host)
  return () => {
    render(null, host)
    host.remove()
    pre.hidden = false
  }
}

/**
 * Mounts the cards of container's a2ui blocks, and returns what unmounts
 * them. appContext gives the cards the app's stores.
 */
export function mountPanoA2ui(container, { files, color, appContext = null }) {
  const mounted = []
  for (const code of container?.querySelectorAll('pre > code.language-a2ui') ?? []) {
    const surface = panoSurface(code.textContent, files)
    if (!surface) continue
    mounted.push(mountOver(code, h(PanoA2ui, { surface, files, color }), appContext))
  }
  // Drawn as chat draws them, with its Preview and Code switch; one chat would
  // leave as code (empty, too long, an init directive) stays code here too.
  const diagrams = BUILT_IN_DRAWERS.map((format) => `pre > code.language-${format}`).join(', ')
  for (const code of container?.querySelectorAll(diagrams) ?? []) {
    const format = /(?:^|\s)language-(\S+)/.exec(code.className)[1]
    const node = builtInBlock(format, code.textContent.replace(/\n$/, ''))
    if (!node) continue
    mounted.push(mountOver(code, h(DiagramBlock, { format: node.format, source: node.source, light: true }), appContext))
  }
  return () => {
    for (const unmount of mounted) unmount()
  }
}

/**
 * Keeps the cards of the element el() returns drawn: again whenever source()
 * changes, after the page renders it.
 */
export function usePanoA2ui(el, source) {
  const appContext = getCurrentInstance()?.appContext ?? null
  let unmount = null
  watch(source, async () => {
    unmount?.()
    unmount = null
    await nextTick()
    const { files, color } = source()
    unmount = mountPanoA2ui(el(), { files, color, appContext })
  }, { immediate: true, flush: 'post' })
  onBeforeUnmount(() => unmount?.())
}
