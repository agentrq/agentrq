// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * The title bar's workspace tabs, mounted: one per workspace in the family,
 * the sidebar's status dot on each, a click opening the workspace.
 */

import { afterEach, describe, expect, it, vi } from 'vitest'
import { createApp, h, reactive } from 'vue'

import WorkspaceTabs from '../src/components/WorkspaceTabs.vue'
import { workspaceTabs } from '../src/composables/useWorkspaceForks'

const tick = () => new Promise((r) => setTimeout(r, 0))

const WORKSPACES = [
  { id: 'A', name: 'agentrq', agentConnected: true },
  { id: 'A1', name: 'agentrq-docs', forkOfId: 'A' },
  { id: 'A2', name: 'agentrq-mac', forkOfId: 'A', agentConnected: true, agentAsking: true },
]

let app
let el

function mount(props) {
  const onOpen = vi.fn()
  const onFork = vi.fn()
  const state = reactive(props ?? {})
  el?.remove()
  el = document.createElement('div')
  document.body.appendChild(el)
  app = createApp({ render: () => h(WorkspaceTabs, { ...state, onOpen, onFork }) })
  app.mount(el)
  return { state, onOpen, onFork }
}

const tabs = () => [...el.querySelectorAll('button:not([data-test="title-bar-new-fork"])')]
const dot = (tab) => tab.querySelector('[data-tab-dot]')

afterEach(() => {
  app?.unmount()
  el?.remove()
  app = null
  delete Element.prototype.scrollIntoView
})

describe('WorkspaceTabs', () => {
  it('draws nothing with no tabs', () => {
    mount()
    expect(el.querySelector('[data-workspace-tabs]')).not.toBeNull()
    expect(tabs()).toHaveLength(0)
  })

  it('names the parent and its forks, marking the open one and the forks', () => {
    mount({ tabs: workspaceTabs(WORKSPACES, 'A1') })
    expect(tabs().map((t) => t.textContent.trim())).toEqual(['agentrq', 'docs', 'mac'])
    expect(tabs().map((t) => t.getAttribute('aria-current'))).toEqual([null, 'page', null])
    expect(tabs().map((t) => t.dataset.test)).toEqual(['title-bar-workspace', 'title-bar-fork', 'title-bar-fork'])
    // The fork mark only on forks.
    expect(tabs().map((t) => t.querySelectorAll('svg').length)).toEqual([0, 1, 1])
  })

  it('leaves every tab out of the drag region', () => {
    mount({ tabs: workspaceTabs(WORKSPACES, 'A') })
    expect(tabs().every((t) => t.getAttribute('data-tauri-drag-region') === 'false')).toBe(true)
  })

  it("shows each workspace's status dot, from its tasks and its agent", () => {
    mount({
      tabs: workspaceTabs(WORKSPACES, 'A'),
      overview: new Map([['A1', { counts: { blocked: 1 } }]]),
    })
    const [parent, docs, mac] = tabs()
    expect(parent.title).toBe('agentrq · Agent Online')
    expect(dot(parent).className).toContain('bg-green-500')
    expect(docs.title).toContain('agentrq-docs · ')
    expect(docs.title).not.toContain('Agent Offline')
    expect(mac.title).toBe('agentrq-mac · Waiting for you in its terminal')
  })

  it('opens another tab, and does nothing for the open one', () => {
    const { onOpen } = mount({ tabs: workspaceTabs(WORKSPACES, 'A') })
    tabs()[0].click()
    expect(onOpen).not.toHaveBeenCalled()
    tabs()[2].click()
    expect(onOpen).toHaveBeenCalledWith('A2')
  })

  it('offers a + that forks the parent, from the parent or a fork', async () => {
    const { state, onFork } = mount({ tabs: workspaceTabs(WORKSPACES, 'A1') })
    const plus = () => el.querySelector('[data-test="title-bar-new-fork"]')
    expect(plus().getAttribute('aria-label')).toBe('Fork agentrq')
    expect(plus().getAttribute('data-tauri-drag-region')).toBe('false')
    plus().click()
    expect(onFork).toHaveBeenCalledWith(WORKSPACES[0])

    state.tabs = workspaceTabs(WORKSPACES, 'A')
    await tick()
    plus().click()
    expect(onFork).toHaveBeenCalledTimes(2)
    expect(onFork).toHaveBeenLastCalledWith(WORKSPACES[0])
  })

  it('offers + on the supervisor', () => {
    const { onFork } = mount({ tabs: workspaceTabs([{ id: 'S', name: 'supervisor' }, { id: 'F', name: 'supervisor-fork001', forkOfId: 'S' }], 'F') })
    el.querySelector('[data-test="title-bar-new-fork"]').click()
    expect(onFork).toHaveBeenCalledWith({ id: 'S', name: 'supervisor' })
  })

  it('offers no + on a read-only page, such as a team’s', () => {
    mount({ tabs: workspaceTabs(WORKSPACES, 'A'), forkable: false })
    expect(el.querySelector('[data-test="title-bar-new-fork"]')).toBeNull()
    expect(tabs()).toHaveLength(3)
  })

  it('offers no + where a fork cannot be made', () => {
    const plus = () => el.querySelector('[data-test="title-bar-new-fork"]')
    mount()
    expect(plus()).toBeNull()
    app.unmount()
    mount({ tabs: workspaceTabs([{ id: 'F', name: 'lost', forkOfId: 'gone' }], 'F') })
    expect(plus()).toBeNull()
    app.unmount()
    mount({ tabs: workspaceTabs([{ id: 'X', name: 'old', archivedAt: '2026-01-01' }], 'X') })
    expect(plus()).toBeNull()
  })

  it('keeps the open tab in sight as it changes', async () => {
    const scroll = vi.fn()
    Element.prototype.scrollIntoView = scroll
    const { state } = mount({ tabs: workspaceTabs(WORKSPACES, 'A') })
    await tick()
    expect(scroll).toHaveBeenCalledTimes(1)
    expect(scroll.mock.contexts[0]).toBe(tabs()[0])
    expect(scroll).toHaveBeenCalledWith({ block: 'nearest', inline: 'nearest' })

    state.tabs = workspaceTabs(WORKSPACES, 'A2')
    await tick()
    expect(scroll).toHaveBeenCalledTimes(2)
    expect(scroll.mock.contexts[1]).toBe(tabs()[2])
  })

  it('scrolls nothing when no tab is open, or the browser cannot', async () => {
    const { state } = mount({ tabs: workspaceTabs(WORKSPACES, 'A').map((t) => ({ ...t, active: false })) })
    await tick()
    // jsdom has no scrollIntoView: the open tab is found and left alone.
    state.tabs = workspaceTabs(WORKSPACES, 'A1')
    await tick()
    expect(tabs()[1].getAttribute('aria-current')).toBe('page')
  })
})
