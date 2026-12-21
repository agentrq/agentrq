// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * An add-on for tests, filling every slot src/addons.js reads: "boards",
 * whose trigger target is a board that gets a card. It fills Teams' registry
 * too (`teams`, addons/teams/README.md): its team pages are /boards. A test
 * makes it the bundle's with `vi.mock('../addons/index.js', ...)`, beside
 * Teams when it reads that part, and turns it on in the user's `addons`.
 */
import { defineComponent, h } from 'vue'

export const BoardIcon = defineComponent({
  props: { icon: String, color: String, size: String },
  setup: (props) => () => h('i', { 'data-test': 'board-icon', 'data-icon': props.icon, 'data-color': props.color, 'data-size': props.size }),
})
export const CardStatus = defineComponent({
  props: { status: String },
  setup: (props) => () => h('i', { 'data-test': 'card-status', 'data-status': props.status }),
})
export const BoardsPage = defineComponent({ setup: () => () => h('p', { 'data-test': 'boards-page' }, 'Boards') })
export const BoardsPart = defineComponent({
  props: { team: Object },
  setup: (props) => () => h('p', { 'data-test': 'boards-part' }, `Boards of ${props.team?.name}`),
})

// The person's boards, in a group per team.
export const boardGroups = [
  { id: 't1', name: 'Payments', targets: [{ id: 'b1', name: 'Checkout', icon: 'bolt', color: 'blue' }, { id: 'b2', name: 'Old flow', archived: true }] },
  { id: 't2', name: 'Growth', targets: [{ id: 'b3', name: 'Onboarding', icon: 'globe', color: 'pink' }] },
]

function findBoard(groups, id) {
  for (const group of groups) {
    const target = group.targets.find((t) => t.id === id)
    if (target) return { target, group }
  }
  return null
}

export const board = {
  kind: 'board',
  label: 'board',
  makes: 'card',
  help: 'A team\'s board: each time, a card on it.',
  load: async () => boardGroups,
  find: findBoard,
  Icon: BoardIcon,
  StatusIcon: CardStatus,
  statusLabel: (s) => ({ todo: 'To do', done: 'Done' })[s] ?? s,
  key: 'cards',
  madeLabel: 'Cards',
  itemRef: (c) => c.ref,
  itemPlace: (c) => c.boardName,
}

export const boards = {
  name: 'boards',
  api: {
    listBoards: (teamId) => Promise.resolve({ teamId, boards: [] }),
  },
  // Its part of a team, which Teams reads.
  teams: {
    pages: [
      { path: '/boards', component: () => Promise.resolve({ default: BoardsPage }) },
      { path: '/boards/:boardId', component: BoardsPage, meta: { remount: true } },
    ],
    sections: [{
      pattern: /^\/boards(\/|$)/,
      landing: '/boards',
      editable: true,
      nav: { label: 'Boards', to: '/boards', icon: 'M2 2h12v12H2z', grid: 16 },
    }],
    settingsParts: [BoardsPart],
    webmcp: (kit) => ({
      pages: ['boards'],
      reads: (api) => ({ boards: ({ teamId }) => api.listBoards(teamId) }),
      readsText: ' boards (a team\'s boards): an event trigger\'s targetId.',
      readFields: { q: kit.str('For boards: words in the name.') },
      tools: (api) => [
        kit.tool({
          name: 'readBoards',
          description: 'Read a team\'s boards.',
          properties: { teamId: kit.TEAM_ID },
          required: ['teamId'],
          readOnly: true,
          run: ({ teamId }) => api.listBoards(teamId),
        }),
      ],
    }),
  },
  adminConfig: {
    features: ['boards'],
    sections: {
      boards: {
        off: 'Boards are off. These limits apply again once they are turned on.',
        sections: [
          { title: 'Per team', help: 'How many boards one team may have.', keys: ['maxPerTeam'] },
          { title: 'Per board', help: 'What one board may hold.', keys: ['maxCardsPerBoard', 'maxListsPerBoard'] },
        ],
      },
    },
    help: {
      boards: 'Boards for teams.',
      'boards.enabled': 'Lets teams have boards.',
      'boards.maxPerTeam': 'The most boards one team may have. 0 is no cap.',
    },
  },
  shortcutGroups: [{ scope: 'boards', title: "On a team's boards", shortcuts: [{ id: 'new-board', key: 'b', label: 'New board' }] }],
  triggerTargets: [board],
  // A board's card, listed with a task's issues, and a lane, by its id, with its projects.
  linkPaths: [
    { kind: 'issue', pattern: /^\/teams\/([^/]+)\/boards\/(B-\d+)\/?$/, mark: 'agentrq' },
    { kind: 'project', pattern: /^\/teams\/([^/]+)\/lanes\/([0-9A-Za-z]+)\/?$/, mark: 'agentrq' },
  ],
  // A bare card number, B-1 on board t1's page.
  textLinks: [{ pattern: /B-\d+/, resolve: (m) => ({ to: `/teams/t1/boards/${m[0]}` }) }],
  webmcp: (kit) => ({
    triggerCreateText: ', or a card on a team\'s board: name workspaceId, or targetKind "board" and targetId.',
    triggerUpdateText: ' or targetKind and targetId for a card',
    triggerTasksText: ', and the cards it made',
    triggerFields: { targetKind: kit.str('"board", for a card on a board.'), targetId: kit.str('The board, from readTeams boards.') },
  }),
}
