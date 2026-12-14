// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * A page's title row is built from shared parts, so every control there is one
 * height (32px): ToolbarIconButton, ToolbarDivider, TaskViewSwitcher, ItemPicker
 * and PageActionButton. This fails on a hand-rolled copy of the first two.
 */

import { describe, it, expect, afterEach } from 'vitest'
import { createApp, h, nextTick, ref } from 'vue'
import { readdirSync, readFileSync, statSync } from 'node:fs'
import { join, relative, resolve } from 'node:path'
import ToolbarIconButton from '../src/components/ToolbarIconButton.vue'
import ToolbarDivider from '../src/components/ToolbarDivider.vue'
import { TOOLBAR_ICONS } from '../src/utils/toolbarIcons'

let app, el
afterEach(() => {
  app?.unmount()
  el?.remove()
})

function mount(render) {
  el = document.createElement('div')
  document.body.appendChild(el)
  app = createApp({ render })
  app.mount(el)
  return el
}

describe('ToolbarIconButton', () => {
  it('is a 32px labelled button drawing its named icon, and no toggle unless pressed is given', () => {
    const btn = mount(() => h(ToolbarIconButton, { icon: 'analytics', label: 'Analytics', 'data-test': 'a' })).querySelector('button')
    expect(btn.getAttribute('type')).toBe('button')
    expect(btn.getAttribute('title')).toBe('Analytics')
    expect(btn.getAttribute('aria-label')).toBe('Analytics')
    expect(btn.hasAttribute('aria-pressed')).toBe(false)
    expect(btn.dataset.test).toBe('a')
    expect(btn.classList.contains('h-8')).toBe(true)
    expect(btn.classList.contains('w-8')).toBe(true)
    expect(btn.classList.contains('text-gray-500')).toBe(true)
    expect(btn.querySelector('path').getAttribute('d')).toBe(TOOLBAR_ICONS.analytics)
  })

  it('shows pressed, and follows it', async () => {
    const on = ref(false)
    const btn = mount(() => h(ToolbarIconButton, { icon: 'filters', label: 'Filters', pressed: on.value })).querySelector('button')
    expect(btn.getAttribute('aria-pressed')).toBe('false')
    expect(btn.classList.contains('border-black')).toBe(false)
    on.value = true
    await nextTick()
    expect(btn.getAttribute('aria-pressed')).toBe('true')
    expect(btn.classList.contains('border-black')).toBe(true)
  })

  it('colours an agent\'s state by tone', () => {
    const root = mount(() => ['live', 'waiting', 'off'].map((tone) => h(ToolbarIconButton, { icon: 'terminal', label: tone, tone })))
    const [live, waiting, off] = root.querySelectorAll('button')
    expect(live.classList.contains('text-emerald-600')).toBe(true)
    expect(waiting.classList.contains('text-yellow-500')).toBe(true)
    expect(waiting.classList.contains('border-yellow-300')).toBe(true)
    expect(off.classList.contains('text-gray-400')).toBe(true)
  })

  it('takes only icons it knows and the tones it has', () => {
    const { validator: icon } = ToolbarIconButton.props.icon
    const { validator: tone } = ToolbarIconButton.props.tone
    expect(Object.keys(TOOLBAR_ICONS).every(icon)).toBe(true)
    expect(icon('nope')).toBe(false)
    expect(tone('')).toBe(true)
    expect(tone('loud')).toBe(false)
  })
})

describe('ToolbarDivider', () => {
  it('is the short line, hidden from screen readers', () => {
    const line = mount(() => h(ToolbarDivider)).firstElementChild
    expect(line.className).toContain('w-px h-4')
    expect(line.getAttribute('aria-hidden')).toBe('true')
  })
})

// The composer's own toolbar draws its divider with its own spacing.
const DIVIDER_ELSEWHERE = { 'src/components/TaskOptionsTools.vue': 'the composer toolbar, not a title row' }

function vueFiles(dir) {
  return readdirSync(dir).flatMap((name) => {
    const path = join(dir, name)
    if (statSync(path).isDirectory()) return vueFiles(path)
    return name.endsWith('.vue') ? [path] : []
  })
}

describe('a title row', () => {
  const root = resolve(__dirname, '..')
  const files = vueFiles(join(root, 'src')).map((path) => [relative(root, path), readFileSync(path, 'utf8')])

  it('draws no icon button of its own', () => {
    const copies = files
      .filter(([path]) => path !== 'src/components/ToolbarIconButton.vue')
      .filter(([, text]) => /class="[^"]*\bh-8 w-8\b[^"]*rounded-lg[^"]*shadow-sm/.test(text))
      .map(([path]) => path)
    expect(copies, 'use <ToolbarIconButton>').toEqual([])
  })

  it('draws no divider of its own', () => {
    const copies = files
      .filter(([path]) => path !== 'src/components/ToolbarDivider.vue' && !(path in DIVIDER_ELSEWHERE))
      .filter(([, text]) => /\bw-px h-4\b/.test(text))
      .map(([path]) => path)
    expect(copies, 'use <ToolbarDivider>').toEqual([])
  })

  it('lists only files that still draw their own divider', () => {
    expect(Object.keys(DIVIDER_ELSEWHERE).filter((path) => !/\bw-px h-4\b/.test(readFileSync(join(root, path), 'utf8')))).toEqual([])
  })
})
