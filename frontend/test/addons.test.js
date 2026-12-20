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

const {
  addOnApi, addOnIsOn, addOnWebMCP, addOnsOn, adminConfig, linkPaths, panoDocParts, textLinks, onAddOns, registeredAddOns, shortcutGroups, teamPageRoutes,
  teamSections, teamSettingsParts, triggerTargets, useAddOns, workspaceSettingsTabs,
} = await import('../src/addons')
const { SHORTCUT_SCOPES } = await import('../src/composables/useKeyboardShortcuts')
const { teamSectionAt } = await import('../src/composables/useTeamMode')
const triggerUtils = await import('../src/utils/triggerTargets')
const { default: inRepo } = await import('../addons/index.js')
const { default: teamAddOn } = await import('../src/composables/teamAddOn')

const Panel = defineComponent({ render: () => h('p', 'panel') })
const notes = { name: 'notes', workspaceSettingsTabs: [{ id: 'main', label: 'Notes', icon: 'M0 0', component: Panel }] }
const board = { name: 'board' }

beforeEach(() => fetchUser.mockReset())

const flush = () => new Promise((r) => setTimeout(r, 0))

describe('add-ons', () => {
  it('holds none of this repository\'s yet, and no external list', () => {
    expect(inRepo).toEqual([])
    expect(registeredAddOns()).toEqual([])
  })

  it('puts the external add-ons after this repository\'s', () => {
    expect(registeredAddOns([notes], { '../addons/external.js': [board] })).toEqual([notes, board])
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
    await flush()
    expect(on.value).toEqual([notes])

    fetchUser.mockRejectedValue(new Error('down'))
    const none = useAddOns([notes])
    await flush()
    expect(none.value).toEqual([])

    fetchUser.mockResolvedValue({ addons: [] })
    expect(useAddOns().value).toEqual([])
  })
})

// Two add-ons filling every slot, and one filling none.
const Page = defineComponent({ render: () => h('p', 'page') })
const Part = defineComponent({ render: () => h('p', 'part') })
const Icon = defineComponent({ render: () => h('i') })
const boards = {
  name: 'boards',
  api: { listBoards: () => 'boards' },
  teamPages: [
    { path: '/boards', component: () => Promise.resolve({ default: Page }) },
    { path: '/boards/:id', component: Page, meta: { remount: true } },
  ],
  teamSections: [{ pattern: /^\/boards(\/|$)/, landing: '/boards', editable: true, nav: { label: 'Boards', to: '/boards', icon: 'M0 0' } }],
  teamSettingsParts: [Part],
  adminConfig: { features: ['boards'], sections: { boards: { off: 'Off.', sections: [] } }, help: { boards: 'Boards.' } },
  shortcutGroups: [{ scope: 'boards', title: 'On boards', shortcuts: [{ id: 'new-board', key: 'b', label: 'New board' }] }],
  triggerTargets: [{ kind: 'board', label: 'board', makes: 'card', Icon }],
  linkPaths: [{ kind: 'issue', pattern: /^\/teams\/([^/]+)\/boards\/([^/]+)\/?$/ }],
  textLinks: [{ pattern: /BRD-\d+/, resolve: () => null }],
  webmcp: (kit) => ({
    teamPages: ['boards'],
    teamReads: (api) => ({ boards: () => api.listBoards() }),
    teamReadsText: ' boards.',
    teamReadFields: { board: kit.str('A board.') },
    triggerCreateText: ', or a card on a board.',
    triggerFields: { targetKind: kit.str('board') },
    tools: (api) => [{ name: 'readBoards', api }],
  }),
}
const lists = { name: 'lists', api: { listLists: () => 'lists' }, webmcp: () => ({ teamWrites: () => ({ pin: () => 1 }), teamWritesText: 'pin, ', tools: () => [{ name: 'readLists' }] }) }

describe('add-on slots', () => {
  it('merges each across the add-ons given, empty with none', () => {
    expect(Object.keys(addOnApi([boards, lists, notes]))).toEqual(['listBoards', 'listLists'])
    expect(addOnApi([])).toEqual({})
    expect(teamSections([notes, boards]).map((x) => x.landing)).toEqual(['/boards'])
    expect(teamSettingsParts([notes, boards])).toEqual([Part])
    expect(panoDocParts([notes, { name: 'docs', panoDocParts: [Part] }])).toEqual([Part])
    expect(shortcutGroups([notes, boards]).map((g) => g.scope)).toEqual(['boards'])
    expect(triggerTargets([notes, boards]).map((t) => t.kind)).toEqual(['board'])
    expect(triggerTargets([])).toEqual([])
    expect(linkPaths([notes, boards])).toEqual(boards.linkPaths)
    expect(linkPaths([])).toEqual([])
    expect(textLinks([notes, boards])).toEqual(boards.textLinks)
    expect(textLinks([])).toEqual([])
  })

  it('reads every bundled add-on\'s admin config, on or off', () => {
    expect(adminConfig([notes, boards])).toEqual({ features: ['boards'], sections: { boards: { off: 'Off.', sections: [] } }, help: { boards: 'Boards.' } })
    expect(adminConfig([{ name: 'x', adminConfig: {} }])).toEqual({ features: [], sections: {}, help: {} })
    // Core's own team code's, read as an add-on's.
    expect(adminConfig()).toEqual({ features: ['teams'], sections: {}, help: teamAddOn.adminConfig.help })
  })

  it('joins their WebMCP additions, and has the empty words without any', () => {
    const kit = { str: (d) => ({ type: 'string', description: d }) }
    const api = { listBoards: () => 'B', listLists: () => 'L' }
    const w = addOnWebMCP([notes, boards, lists], kit)
    expect(w.teamPages).toEqual(['boards'])
    expect(Object.keys(w.teamReads(api))).toEqual(['boards'])
    expect(w.teamReads(api).boards()).toBe('B')
    expect(w.teamReadsText).toBe(' boards.')
    expect(w.teamReadFields).toEqual({ board: { type: 'string', description: 'A board.' } })
    expect(Object.keys(w.teamWrites(api))).toEqual(['pin'])
    expect(w.teamWritesText).toBe('pin, ')
    expect(w.triggerCreateText).toBe(', or a card on a board.')
    expect(w.triggerFields).toEqual({ targetKind: { type: 'string', description: 'board' } })
    expect(w.tools(api).map((t) => t.name)).toEqual(['readBoards', 'readLists'])

    const none = addOnWebMCP([], kit)
    expect(none.triggerCreateText).toBe('.')
    expect([none.teamReadsText, none.teamWritesText, none.triggerUpdateText, none.triggerTasksText]).toEqual(['', '', '', ''])
    expect([none.teamReadFields, none.teamWriteFields, none.triggerFields, none.triggerCreateFields]).toEqual([{}, {}, {}, {}])
    expect([none.teamReads(api), none.teamWrites(api), none.tools(api), none.teamPages]).toEqual([{}, {}, [], []])
    // An add-on that adds no tools of its own.
    expect(addOnWebMCP([{ name: 'bare', webmcp: () => ({}) }], kit).tools(api)).toEqual([])
  })

  it('registers every bundled add-on\'s team pages, drawing one only while its add-on is on', async () => {
    const on = new Set(['boards'])
    const routes = teamPageRoutes([notes, boards], async (name) => on.has(name))
    expect(routes.map((r) => [r.path, r.meta])).toEqual([
      ['/teams/:teamId/boards', { addOn: 'boards' }],
      ['/teams/:teamId/boards/:id', { remount: true, addOn: 'boards' }],
    ])
    expect(await routes[0].component()).toBe(Page)
    expect(await routes[1].component()).toBe(Page)
    const loose = teamPageRoutes([{ name: 'boards', teamPages: [{ path: '/b', component: async () => Page }] }], async () => true)
    expect(await loose[0].component()).toBe(Page)

    on.clear()
    const off = await routes[0].component()
    expect(off.name).toBe('AddOnOff')
    expect(off.render()).toBe(null)
    expect(teamPageRoutes()).toEqual([])
  })

  it('knows which are on from the user', async () => {
    fetchUser.mockResolvedValue({ addons: ['boards'] })
    expect(await onAddOns([notes, boards])).toEqual([boards])
    expect(await addOnIsOn('boards')).toBe(false) // Not in this bundle.
  })

  it('hands the bundle\'s shortcuts and sections over as it loads: none here', () => {
    expect(SHORTCUT_SCOPES).toEqual(['global', 'task', 'lists'])
    expect(teamSectionAt('/boards')).toBe(null)
  })
})

describe('a trigger\'s target', () => {
  const { article, capital, loadTriggerSources, parseTarget, targetValue, triggerTarget } = triggerUtils

  it('is a workspace or an add-on\'s target, as one value', () => {
    expect(targetValue({ workspaceId: 'w1' })).toBe('w:w1')
    expect(targetValue({ workspaceId: '', targetKind: 'board', targetId: 'b1' })).toBe('t:board:b1')
    expect(targetValue(null)).toBe('')
    expect(targetValue({})).toBe('')
    expect(parseTarget('w:w1')).toEqual({ kind: '', id: 'w1' })
    expect(parseTarget('t:board:b1')).toEqual({ kind: 'board', id: 'b1' })
  })

  it('words a noun', () => {
    expect([article('issue'), article('project'), article('Item')]).toEqual(['an', 'a', 'an'])
    expect(capital('issue')).toBe('Issue')
  })

  it('finds a trigger\'s target among what its kind read', () => {
    const find = (groups, id) => {
      for (const group of groups) {
        const target = group.targets.find((t) => t.id === id)
        if (target) return { target, group }
      }
      return null
    }
    const sources = [{ kind: 'board', find, groups: [{ id: 'g', name: 'Core', targets: [{ id: 'b1', name: 'Roadmap' }] }] }]
    expect(triggerTarget({ workspaceId: 'w1' }, sources)).toBe(null)
    expect(triggerTarget(null, sources)).toBe(null)
    expect(triggerTarget({ targetKind: 'list', targetId: 'l1' }, sources)).toBe(null)
    expect(triggerTarget({ targetKind: 'board', targetId: 'b1' }, sources)).toEqual({ source: sources[0], target: { id: 'b1', name: 'Roadmap' }, group: sources[0].groups[0] })
    expect(triggerTarget({ targetKind: 'board', targetId: 'gone' }, sources)).toEqual({ source: sources[0] })
    expect(triggerTarget({ targetKind: 'board', targetId: 'b1' }, [{ kind: 'board', find }])).toEqual({ source: { kind: 'board', find } })
  })

  it('reads each kind\'s groups, none for a kind whose read fails', async () => {
    const ok = { kind: 'board', load: async () => [{ id: 'g' }] }
    const down = { kind: 'list', load: async () => { throw new Error('down') } }
    expect(await loadTriggerSources([ok, down])).toEqual([{ ...ok, groups: [{ id: 'g' }] }, { ...down, groups: [] }])
  })
})
