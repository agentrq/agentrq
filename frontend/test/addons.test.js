// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * The add-ons the app shows are the ones the server has on: the user names
 * them, and an add-on the bundle holds but the server does not run is not
 * shown, nor one the server runs that the bundle lacks.
 */
import { describe, it, expect, vi, beforeEach } from 'vitest'
import { defineComponent, h, nextTick } from 'vue'

const fetchUser = vi.fn()
vi.mock('../src/api', () => ({ fetchUser: () => fetchUser() }))

const { addOnsOn, registeredAddOns, useAddOns, workspaceSettingsTabs } = await import('../src/addons')
const { default: inRepo } = await import('../addons/index.js')

const Panel = defineComponent({ render: () => h('p', 'panel') })
const notes = { name: 'notes', workspaceSettingsTabs: [{ id: 'main', label: 'Notes', icon: 'M0 0', component: Panel }] }
const board = { name: 'board' }

beforeEach(() => fetchUser.mockReset())

describe('add-ons', () => {
  it('holds none of this repository\'s yet, and no external list', () => {
    expect(inRepo).toEqual([])
    expect(registeredAddOns()).toEqual([])
  })

  it('puts the edition\'s add-ons after this repository\'s, and the external ones last', () => {
    const paid = { name: 'paid' }
    expect(registeredAddOns([notes], { '../addons/external.js': [board] })).toEqual([notes, board])
    expect(registeredAddOns([notes], { '../addons/external.js': [board] }, [paid])).toEqual([notes, paid, board])
    expect(registeredAddOns([notes], {})).toEqual([notes])
  })

  it('shows only the add-ons the server has on', () => {
    expect(addOnsOn({ addons: ['board', 'gone'] }, [notes, board])).toEqual([board])
    expect(addOnsOn({}, [notes])).toEqual([])
    expect(addOnsOn(null, [notes])).toEqual([])
    expect(addOnsOn({ addons: ['notes'] })).toEqual([])
  })

  it('makes each settings tab id the add-on\'s own', () => {
    expect(workspaceSettingsTabs([notes, board])).toEqual([{ id: 'addon-notes-main', label: 'Notes', icon: 'M0 0', component: Panel }])
    expect(workspaceSettingsTabs([])).toEqual([])
  })

  it('reads the user once, and shows none until then or if it cannot', async () => {
    fetchUser.mockResolvedValue({ addons: ['notes'] })
    const on = useAddOns([notes, board])
    expect(on.value).toEqual([])
    await nextTick()
    await nextTick()
    expect(on.value).toEqual([notes])

    fetchUser.mockRejectedValue(new Error('down'))
    const none = useAddOns([notes])
    await nextTick()
    await nextTick()
    expect(none.value).toEqual([])

    fetchUser.mockResolvedValue({ addons: [] })
    expect(useAddOns().value).toEqual([])
  })
})
