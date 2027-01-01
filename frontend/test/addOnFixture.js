// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * An add-on for tests, filling every slot src/addons.js reads: "boards",
 * whose trigger target is a board that gets a card. A test makes it the
 * bundle's with `vi.mock('../addons/index.js', ...)`, and turns it on in the
 * user's `addons`. An add-on's own tests may use it too.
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

// Its one way to sign in, offered while the server's config names it.
export const BoardSignIn = defineComponent({
  props: { config: Object, redirect: String, region: String, signUp: Boolean },
  setup: (props) => () => h('a', {
    'data-test': 'board-sign-in', href: `/api/v1/auth/boards/${props.config.boards}/login`,
    'data-redirect': props.redirect, 'data-region': props.region, 'data-sign-up': String(props.signUp),
  }, 'Continue with Boards'),
})

// What it says of signing up.
export const BoardNote = defineComponent({ setup: () => () => h('p', { 'data-test': 'board-note' }, 'Boards may write to you.') })

// Its page among the operator's.
export const BoardAdmin = defineComponent({ setup: () => () => h('p', { 'data-test': 'board-admin' }, 'Boards') })

// The accounts it lets its person work on.
export const boardAccounts = []

export const boards = {
  name: 'boards',
  accounts: async () => [...boardAccounts],
  signIn: { offered: (config) => !!config.boards, component: BoardSignIn },
  signUpNote: BoardNote,
  api: {
    listBoards: (teamId) => Promise.resolve({ teamId, boards: [] }),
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
  adminPage: { label: 'Boards', icon: 'M4 4h16v16H4z', component: async () => ({ default: BoardAdmin }) },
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
    triggerFields: { targetKind: kit.str('"board", for a card on a board.'), targetId: kit.str('The board, from readBoards.') },
    tools: (api) => [
      kit.tool({
        name: 'readBoards',
        description: 'Read a team\'s boards.',
        properties: { teamId: kit.str('The team, by its id.') },
        required: ['teamId'],
        readOnly: true,
        run: ({ teamId }) => api.listBoards(teamId),
      }),
    ],
  }),
}
