// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * The `/` menu's list, mounted: a team skill carries the team icon, and
 * nothing else does.
 */

import { afterEach, describe, it, expect, vi } from 'vitest'
import { createApp, h, nextTick, ref } from 'vue'
import SlashCommandMenu from '../src/components/SlashCommandMenu.vue'

describe('SlashCommandMenu', () => {
  let app
  afterEach(() => {
    app?.unmount()
    document.body.innerHTML = ''
  })

  let menu, onAccept
  function mount(matches) {
    menu = { open: ref(true), matches: ref(matches), selected: ref(0), highlight: vi.fn() }
    onAccept = vi.fn()
    const root = document.createElement('div')
    document.body.appendChild(root)
    app = createApp({ render: () => h(SlashCommandMenu, { menu, onAccept }) })
    app.mount(root)
    return root
  }

  it('marks a skill group\'s skill with its group\'s icon, such as a team skill, and only that skill', () => {
    const root = mount([
      { name: 'mine', description: 'Own skill', skill: true },
      { name: 'theirs', description: 'Team skill', skill: true, icon: 'M1 1', iconLabel: 'Team skill' },
      { name: 'compact', description: 'Agent command' },
    ])
    const rows = [...root.querySelectorAll('[role=option]')]
    expect(rows.map((r) => !!r.querySelector('[data-test=skill-group-icon]'))).toEqual([false, true, false])
    expect(rows[1].querySelector('[data-test=skill-group-icon]').getAttribute('aria-label')).toBe('Team skill')
    expect(rows[1].querySelector('[data-test=skill-group-icon] path').getAttribute('d')).toBe('M1 1')
    expect(rows[1].textContent).toContain('skill')
  })

  it('marks a preset with where it is kept, as an icon and no text', () => {
    const root = mount([
      { name: 'deploy', description: 'deploy to staging', scope: 'workspace' },
      { name: 'standup', description: 'post the standup', scope: 'account' },
      { name: 'review', description: 'Needs a PR', input: { hint: '<pr>' } },
    ])
    const rows = [...root.querySelectorAll('[role=option]')]
    const icon = (r) => r.querySelector('[data-test^=preset-]')
    expect(rows.map((r) => icon(r)?.dataset.test ?? null)).toEqual(['preset-workspace-icon', 'preset-account-icon', null])
    expect(rows.slice(0, 2).map((r) => icon(r).getAttribute('aria-label'))).toEqual(['Workspace preset', 'Account preset'])
    // The icon's title is its tooltip; there is no hint text beside it.
    expect(rows.map((r) => r.querySelector('.ml-auto').textContent.replace(icon(r)?.textContent ?? '', '').trim())).toEqual(['', '', '<pr>'])
  })

  it('highlights on hover, accepts on press, and scrolls the highlight into view', async () => {
    const root = mount([{ name: 'a', skill: true }, { name: 'b', skill: true, icon: 'M1 1', iconLabel: 'Team skill' }])
    const rows = root.querySelectorAll('[role=option]')
    rows[1].scrollIntoView = vi.fn()
    rows[1].dispatchEvent(new Event('mouseenter'))
    expect(menu.highlight).toHaveBeenCalledWith(1)
    rows[1].dispatchEvent(new MouseEvent('mousedown', { cancelable: true }))
    expect(onAccept).toHaveBeenCalledWith(menu.matches.value[1])
    menu.selected.value = 1
    await nextTick()
    await nextTick()
    expect(rows[1].scrollIntoView).toHaveBeenCalledWith({ block: 'nearest' })
  })
})
