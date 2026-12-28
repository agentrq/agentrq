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
  accountList, accountSettingsTabs, addOnApi, addOnIsOn, agentTextOf, memorySources, skillGroups, skillGroupsOn, workspaceTextNotices, addOnWebMCP, addOnsOn, adminConfig, linkPaths, panoDocParts, pausedWorkParts, textLinks, onAddOns, pageRoutes, registeredAddOns, shortcutGroups,
  triggerTargets, useAddOns, whileOn, workspaceSettingsTabs,
} = await import('../src/addons')
const { bundledAddOns } = await import('../src/addOnRegistry')
const { SHORTCUT_SCOPES } = await import('../src/composables/useKeyboardShortcuts')
const triggerUtils = await import('../src/utils/triggerTargets')
const { default: inRepo } = await import('../addons/index.js')

const Panel = defineComponent({ render: () => h('p', 'panel') })
const notes = { name: 'notes', workspaceSettingsTabs: [{ id: 'main', label: 'Notes', icon: 'M0 0', component: Panel }] }
const board = { name: 'board' }

beforeEach(() => fetchUser.mockReset())

const flush = () => new Promise((r) => setTimeout(r, 0))

describe('add-ons', () => {
  it('joins the text notices, skill groups and memory sources of the add-ons', async () => {
    const full = { name: 'full', workspaceTextNotices: ['n'], skillGroups: ['g'], memorySources: ['m'] }
    expect(workspaceTextNotices([notes, full])).toEqual(['n'])
    expect(skillGroups([notes, full])).toEqual(['g'])
    expect(memorySources([notes, full])).toEqual(['m'])
    fetchUser.mockResolvedValue({ addons: ['full'] })
    // The bundle holds none, whatever the server says is on.
    expect(await skillGroupsOn()).toEqual([])
  })

  it('reads the accounts from the one add-on that lists them, when asked', async () => {
    const a = { name: 'a', accounts: vi.fn(async () => [{ id: '1', name: 'Ada' }]) }
    const b = { name: 'b', accounts: async () => [{ id: '2', name: 'Grace', note: 'Member' }] }
    const read = accountList([notes, a, b])
    expect(a.accounts).not.toHaveBeenCalled()
    // Each list holds the person's own, so two would name it twice.
    expect(await read()).toEqual([{ id: '1', name: 'Ada' }])
    expect(accountList([notes])).toBeNull()
  })

  it('gives an agent the first add-on\'s text, else the workspace\'s own', () => {
    const ws = { description: 'Ship it.', selfLearningLoopNote: 'Note it.' }
    const shared = { name: 'shared', agentText: (answer, key) => (key === 'mission' ? answer.sharedMission ?? null : null) }
    expect(agentTextOf([notes, shared], ws, 'mission', { sharedMission: 'Ours.' })).toBe('Ours.')
    expect(agentTextOf([notes, shared], ws, 'mission')).toBe('Ship it.')
    expect(agentTextOf([shared], ws, 'selfLearningLoopNote', { sharedMission: 'Ours.' })).toBe('Note it.')
    expect(agentTextOf([], null, 'mission')).toBe('')
  })

  it('holds none of this repository\'s own, and no external list', () => {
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

  it('makes each settings tab id the add-on\'s own, but one that keeps the id it names', () => {
    expect(workspaceSettingsTabs([notes, board])).toEqual([{ id: 'addon-notes-main', label: 'Notes', icon: 'M0 0', component: Panel }])
    const kept = { name: 'notes', workspaceSettingsTabs: [{ ...notes.workspaceSettingsTabs[0], keepId: true }] }
    expect(workspaceSettingsTabs([kept])).toEqual([{ id: 'main', label: 'Notes', icon: 'M0 0', component: Panel }])
    expect(workspaceSettingsTabs([])).toEqual([])
  })

  it('gives an account settings tab an id of the add-on\'s own, and leaves the rest of it', () => {
    const tab = { id: 'main', label: 'Notes', icon: 'M0 0', after: 'profile', component: Panel }
    expect(accountSettingsTabs([board, { name: 'notes', accountSettingsTabs: [tab] }])).toEqual([{ ...tab, id: 'addon-notes-main' }])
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
  pages: [
    { path: '/boards', component: () => Promise.resolve({ default: Page }) },
    { path: '/boards/:id', component: Page, meta: { remount: true } },
  ],
  adminConfig: { features: ['boards'], titles: { boards: 'Task boards' }, order: { boards: ['name'] }, sections: { boards: { off: 'Off.', sections: [] } }, help: { boards: 'Boards.' } },
  shortcutGroups: [{ scope: 'boards', title: 'On boards', shortcuts: [{ id: 'new-board', key: 'b', label: 'New board' }] }],
  triggerTargets: [{ kind: 'board', label: 'board', makes: 'card', Icon }],
  linkPaths: [{ kind: 'issue', pattern: /^\/teams\/([^/]+)\/boards\/([^/]+)\/?$/ }],
  textLinks: [{ pattern: /BRD-\d+/, resolve: () => null }],
  webmcp: (kit) => ({
    gitReads: (api) => ({ boardSync: () => api.listBoards() }),
    gitReadsText: ' boardSync.',
    gitReadFields: { board: kit.str('A board.') },
    triggerCreateText: ', or a card on a board.',
    triggerFields: { targetKind: kit.str('board') },
    tools: (api) => [{ name: 'readBoards', api }],
  }),
}
const lists = { name: 'lists', api: { listLists: () => 'lists' }, webmcp: (kit) => ({ gitWrites: () => ({ pin: () => 1 }), gitWritesText: 'pin, ', tools: () => [{ name: 'readLists', on: kit.addOns.map((a) => a.name) }] }) }

describe('add-on slots', () => {
  it('merges each across the add-ons given, empty with none', () => {
    expect(Object.keys(addOnApi([boards, lists, notes]))).toEqual(['listBoards', 'listLists'])
    expect(addOnApi([])).toEqual({})
    expect(panoDocParts([notes, { name: 'docs', panoDocParts: [Part] }])).toEqual([Part])
    expect(pausedWorkParts([notes, { name: 'teams', pausedWorkParts: [Part] }])).toEqual([Part])
    expect(shortcutGroups([notes, boards]).map((g) => g.scope)).toEqual(['boards'])
    expect(triggerTargets([notes, boards]).map((t) => t.kind)).toEqual(['board'])
    expect(triggerTargets([])).toEqual([])
    expect(linkPaths([notes, boards])).toEqual(boards.linkPaths)
    expect(linkPaths([])).toEqual([])
    expect(textLinks([notes, boards])).toEqual(boards.textLinks)
    expect(textLinks([])).toEqual([])
  })

  it('reads every bundled add-on\'s admin config, on or off', () => {
    const boardLists = { 'boards.sources': { noun: 'source', fields: { id: '' } } }
    const callbacks = { 'boards.hub': [{ path: '/hub', hint: 'h' }] }
    expect(adminConfig([notes, boards, { name: 'y', adminConfig: { lists: boardLists, callbacks } }])).toEqual({
      features: ['boards'], titles: { boards: 'Task boards' }, order: { boards: ['name'] }, sections: { boards: { off: 'Off.', sections: [] } }, help: { boards: 'Boards.' },
      lists: boardLists, callbacks,
    })
    expect(adminConfig([{ name: 'x', adminConfig: {} }])).toEqual({ features: [], titles: {}, order: {}, sections: {}, help: {}, lists: {}, callbacks: {} })
    // The bundle's: none.
    expect(adminConfig()).toEqual(adminConfig([]))
  })

  it('joins their WebMCP additions, each given the add-ons that are on, and has the empty words without any', () => {
    const kit = { str: (d) => ({ type: 'string', description: d }) }
    const api = { listBoards: () => 'B', listLists: () => 'L' }
    const w = addOnWebMCP([notes, boards, lists], kit)
    expect(Object.keys(w.gitReads(api))).toEqual(['boardSync'])
    expect(w.gitReads(api).boardSync()).toBe('B')
    expect(w.gitReadsText).toBe(' boardSync.')
    expect(w.gitReadFields).toEqual({ board: { type: 'string', description: 'A board.' } })
    expect(Object.keys(w.gitWrites(api))).toEqual(['pin'])
    expect(w.gitWritesText).toBe('pin, ')
    expect(w.triggerCreateText).toBe(', or a card on a board.')
    expect(w.triggerFields).toEqual({ targetKind: { type: 'string', description: 'board' } })
    expect(w.tools(api).map((t) => t.name)).toEqual(['readBoards', 'readLists'])
    expect(w.tools(api)[1].on).toEqual(['notes', 'boards', 'lists'])

    const none = addOnWebMCP([], kit)
    expect(none.triggerCreateText).toBe('.')
    expect([none.gitReadsText, none.gitWritesText, none.gitPushesText, none.triggerUpdateText, none.triggerTasksText]).toEqual(['', '', '', '', ''])
    expect([none.gitReadFields, none.gitWriteFields, none.triggerFields, none.triggerCreateFields]).toEqual([{}, {}, {}, {}])
    expect([none.gitReads(api), none.gitWrites(api), none.tools(api)]).toEqual([{}, {}, []])
    // An add-on that adds no tools of its own.
    expect(addOnWebMCP([{ name: 'bare', webmcp: () => ({}) }], kit).tools(api)).toEqual([])
  })

  it('registers every bundled add-on\'s pages, drawing one only while its add-on is on', async () => {
    const on = new Set(['boards'])
    const routes = pageRoutes([notes, boards], async (name) => on.has(name))
    expect(routes.map((r) => [r.path, r.meta])).toEqual([
      ['/boards', { addOn: 'boards' }],
      ['/boards/:id', { remount: true, addOn: 'boards' }],
    ])
    expect(await routes[0].component()).toBe(Page)
    expect(await routes[1].component()).toBe(Page)
    const loose = whileOn('boards', async () => Page, async () => true)
    expect(await loose()).toBe(Page)
    // A page one add-on registers for another is that one's.
    expect(pageRoutes([{ name: 'host', pages: [{ path: '/x', meta: { addOn: 'guest' } }] }])[0].meta).toEqual({ addOn: 'guest' })

    on.clear()
    const off = await routes[0].component()
    expect(off.name).toBe('AddOnOff')
    expect(off.render()).toBe(null)
  })

  it('knows which are on from the user', async () => {
    fetchUser.mockResolvedValue({ addons: ['boards'] })
    expect(await onAddOns([notes, boards])).toEqual([boards])
    expect(await addOnIsOn('boards')).toBe(false) // Not in this bundle.
  })

  it('hands the bundle over as it loads, and its shortcuts: none here', () => {
    expect(bundledAddOns()).toEqual(registeredAddOns())
    expect(SHORTCUT_SCOPES).toEqual(['global', 'task', 'lists'])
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
