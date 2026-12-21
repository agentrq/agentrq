// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

// Teams' part of the WebMCP catalogue (addons/teams/webmcp.js): its tools,
// its actions on core's Git Sync tools, the pages they show, and the part of
// a team another add-on adds through Teams' registry (addOnFixture.js's
// "boards"). There only while Teams is on. Its parity with its own api.js is
// test/webmcpTools.test.js's, with every bundled add-on's.

import { describe, it, expect, vi } from 'vitest';

import { createToolCatalogue } from '../../../src/webmcp/tools';
import { createRouter, createMemoryHistory } from 'vue-router';
import { routes } from '../../../src/app';
import teams from '../index.js';
import { boards } from '../../../test/addOnFixture.js';

/** An API stand-in that records what the catalogue asked of it. */
function recordingApi() {
  const calls = [];
  const stub = new Proxy(
    {},
    {
      get: (_target, method) => (...args) => {
        calls.push({ method, args });
        return Promise.resolve({ ok: true });
      },
    }
  );
  return { stub, calls };
}

// Teams on, unless a test says otherwise.
const build = (overrides = {}) =>
  createToolCatalogue({
    api: recordingApi().stub,
    navigate: vi.fn().mockResolvedValue(undefined),
    currentPage: () => ({ path: '/', params: {}, query: {} }),
    addOns: [teams],
    ...overrides,
  });

const TOOLS = ['readTeams', 'manageTeam', 'readTeamSkills', 'manageTeamSkills', 'createTeam', 'cloneTeamTask'];

describe('Teams\' part of the catalogue', () => {
  const find = (catalogue, name) => catalogue.find((t) => t.name === name);

  it('is there only while Teams is on', () => {
    const off = build({ addOns: [] });
    const on = build();
    for (const name of TOOLS) {
      expect(find(off, name), name).toBeUndefined();
      expect(find(on, name), name).toBeDefined();
    }
    expect(on).toHaveLength(off.length + TOOLS.length);
    expect(find(off, 'readGit').inputSchema.properties.action.enum).not.toContain('teamSync');
    expect(find(on, 'readGit').inputSchema.properties.action.enum).toContain('teamSync');
    expect(find(on, 'manageGitSync').inputSchema.properties.action.enum).toEqual(expect.arrayContaining(['teamSave', 'teamStop']));
  });

  // Git Sync's write tool reads as it did before Teams was an add-on: a
  // teammate's change is pushed too, and the team actions follow. With
  // Teams off it says neither.
  it('words Git Sync\'s pushes as a team\'s only while Teams is on', () => {
    const pushes = 'Push a workspace\'s skills and memory to a branch of a GitHub repository or GitLab project, as one commit to its ' +
      '.agentrq folder after every change'
    const actions = '. action: save (provider: github or gitlab, repo: owner/name, ' +
      'branch: agentrq when left out; queues the first push: read sync for lastError), ' +
      'stop (the branch keeps what it has).'
    expect(find(build(), 'manageGitSync').description).toBe(pushes + ', a teammate\'s too' + actions +
      ' teamSave and teamStop do the same for a team workspace\'s skills ' +
      '(teamId, teamWorkspaceId, version: the team\'s), pushed with your own connection; 409 when the team changed first.');
    expect(find(build({ addOns: [] }), 'manageGitSync').description).toBe(pushes + actions);
  });

  it('marks what removes data as destructive', () => {
    const destructive = build().filter((t) => t.annotations.destructiveHint).map((t) => t.name);
    // Teams' changes, grouped in one tool: it deletes a team, removes
    // members, and unshares workspaces from teammates.
    expect(destructive).toContain('manageTeam');
    // A team workspace's skills, grouped in one tool: it deletes a skill or
    // a file for every workspace in the team, and opts a workspace out.
    expect(destructive).toContain('manageTeamSkills');
    expect(destructive).not.toContain('readTeams');
  });

  it('declares, for every write, a page the app has', () => {
    const router = createRouter({ history: createMemoryHistory(), routes });
    const input = { workspaceId: 'ws1', teamId: 'tm1', teamWorkspaceId: 'tw1', docId: 'd1', taskId: 't1', name: 'Core', action: 'share' };
    for (const t of build().filter((c) => TOOLS.includes(c.name) && !c.annotations.readOnlyHint)) {
      for (const result of [{}, { id: 'tm9', task: { id: 't9' } }]) {
        const path = t.screen.before ? t.screen.before(input) : t.screen.after(input, result);
        expect(router.resolve(path).matched.length, `${t.name} -> ${path}`).toBeGreaterThan(0);
      }
    }
  });

  it('opens the Git Sync tab of a team workspace, and a workspace\'s for core\'s actions', () => {
    const page = build().find((t) => t.name === 'manageGitSync').screen.before;
    expect(page({ action: 'teamStop', teamId: 't/1', teamWorkspaceId: 'tw1' })).toBe('/teams/t%2F1/team-workspaces/tw1/settings?tab=git');
    expect(page({ action: 'save', workspaceId: 'w1' })).toBe('/workspaces/w1/settings?tab=git');
    const withBoards = build({ addOns: [teams, boards] }).find((t) => t.name === 'manageGitSync').screen.before;
    expect(withBoards({ action: 'teamSave', teamId: 't1', teamWorkspaceId: 'tw1' })).toBe('/teams/t1/team-workspaces/tw1/settings?tab=git');
  });
});

// Another add-on's part of a team: its reads on readTeams, its own tools,
// and its pages in navigate, through Teams' registry.
describe('an add-on\'s part of a team', () => {
  const find = (catalogue, name) => catalogue.find((t) => t.name === name);

  it('is there only while both it and Teams are on', () => {
    const teamsOnly = build();
    const both = build({ addOns: [teams, boards] });
    const boardsOnly = build({ addOns: [boards] });
    expect(find(teamsOnly, 'readBoards')).toBeUndefined();
    expect(find(boardsOnly, 'readBoards')).toBeUndefined();
    expect(find(both, 'readBoards').annotations.readOnlyHint).toBe(true);
    expect(both).toHaveLength(teamsOnly.length + 1);
    expect(find(teamsOnly, 'readTeams').inputSchema.properties.action.enum).not.toContain('boards');
    expect(find(both, 'readTeams').inputSchema.properties.action.enum).toContain('boards');
    expect(find(both, 'readTeams').description).toContain('boards (a team\'s boards)');
    expect(find(both, 'readTeams').inputSchema.properties.q.description).toBe('For boards: words in the name.');
    expect(find(both, 'navigate').description).toContain('{pano,boards}[/<id>]');
    expect(find(teamsOnly, 'navigate').description).toContain(',pano[/<id>]');
  });

  // One with a change of its own on manageTeam and nothing else.
  it('adds its writes to manageTeam, and only those', async () => {
    const pins = {
      name: 'pins',
      teams: { webmcp: (kit) => ({ writes: (api) => ({ pin: ({ teamId }) => api.pinTeam(teamId) }), writesText: 'pin, ', writeFields: { pinned: kit.str('Whether to pin it.') } }) },
    };
    const { stub, calls } = recordingApi();
    const on = build({ api: stub, addOns: [teams, pins] });
    const manage = find(on, 'manageTeam');
    expect(manage.inputSchema.properties.action.enum).toContain('pin');
    expect(manage.description).toContain('pin, ');
    expect(manage.inputSchema.properties.pinned.description).toBe('Whether to pin it.');
    expect(find(on, 'readTeams').inputSchema.properties.action.enum).toEqual(find(build(), 'readTeams').inputSchema.properties.action.enum);
    expect(on).toHaveLength(build().length);
    await manage.execute({ action: 'pin', teamId: 'tm1' }, {});
    expect(calls).toEqual([{ method: 'pinTeam', args: ['tm1'] }]);
  });

  it('runs its reads with the API it is given', async () => {
    const { stub, calls } = recordingApi();
    const on = build({ api: stub, addOns: [teams, boards] });
    await find(on, 'readTeams').execute({ action: 'boards', teamId: 'tm1' }, {});
    await find(on, 'readBoards').execute({ teamId: 'tm2' }, {});
    expect(calls).toEqual([{ method: 'listBoards', args: ['tm1'] }, { method: 'listBoards', args: ['tm2'] }]);
  });
});

describe('each Teams tool calls the interface the way the UI does', () => {
  // One row per call: the input an agent might send, and the API call it
  // must turn into.
  const CASES = [
    ['readGit', { action: 'teamSync', teamId: 'tm1', teamWorkspaceId: 'tw1' }, 'getTeamGitSync', ['tm1', 'tw1']],
    ['manageGitSync', { action: 'teamSave', teamId: 'tm1', teamWorkspaceId: 'tw1', version: 3, provider: 'gitlab', repo: 'g/p', branch: 'b' }, 'saveTeamGitSync',
      ['tm1', 'tw1', 3, { provider: 'gitlab', repo: 'g/p', branch: 'b' }]],
    ['manageGitSync', { action: 'teamSave', teamId: 'tm1', teamWorkspaceId: 'tw1', version: 3, provider: 'github', repo: 'o/r' }, 'saveTeamGitSync',
      ['tm1', 'tw1', 3, { provider: 'github', repo: 'o/r', branch: '' }]],
    ['manageGitSync', { action: 'teamStop', teamId: 'tm1', teamWorkspaceId: 'tw1', version: 3 }, 'deleteTeamGitSync', ['tm1', 'tw1', 3]],
    ['readTeams', { action: 'list' }, 'listTeams', []],
    ['readTeams', { action: 'get', teamId: 'tm1' }, 'getTeam', ['tm1']],
    ['readTeams', { action: 'members', teamId: 'tm1' }, 'listTeamMembers', ['tm1']],
    ['readTeams', { action: 'invitations', teamId: 'tm1' }, 'listTeamInvitations', ['tm1']],
    ['readTeams', { action: 'activities', teamId: 'tm1' }, 'fetchTeamActivities', ['tm1', { limit: 20, before: '' }]],
    ['readTeams', { action: 'activities', teamId: 'tm1', limit: 5, before: 'a9' }, 'fetchTeamActivities', ['tm1', { limit: 5, before: 'a9' }]],
    ['readTeams', { action: 'myInvitations' }, 'listMyInvitations', []],
    ['readTeams', { action: 'preview', token: 'tok' }, 'previewInvitation', ['tok']],
    ['readTeams', { action: 'shares', workspaceId: 'ws1' }, 'listWorkspaceShares', ['ws1']],
    ['createTeam', { name: 'Core' }, 'createTeam', ['Core']],
    ['manageTeam', { action: 'rename', teamId: 'tm1', name: 'Infra', version: 3 }, 'renameTeam', ['tm1', 'Infra', 3]],
    ['manageTeam', { action: 'delete', teamId: 'tm1', version: 3 }, 'deleteTeam', ['tm1', 3]],
    ['manageTeam', { action: 'removeMember', teamId: 'tm1', userId: 'u1', version: 3 }, 'removeTeamMember', ['tm1', 'u1', 3]],
    ['manageTeam', { action: 'leave', teamId: 'tm1', version: 3 }, 'leaveTeam', ['tm1', 3]],
    ['manageTeam', { action: 'invite', teamId: 'tm1', email: 'b@acme.com', version: 3 }, 'createTeamInvitation', ['tm1', 'b@acme.com', 3]],
    ['manageTeam', { action: 'revokeInvitation', teamId: 'tm1', invitationId: 'i1', version: 3 }, 'revokeTeamInvitation', ['tm1', 'i1', 3]],
    ['manageTeam', { action: 'accept', token: 'tok' }, 'acceptInvitation', ['tok']],
    ['manageTeam', { action: 'accept', invitationId: 'i1' }, 'acceptInvitationById', ['i1']],
    ['manageTeam', { action: 'decline', invitationId: 'i1' }, 'declineInvitation', ['i1']],
    ['manageTeam', { action: 'share', workspaceId: 'ws1', teamId: 'tm1', version: 3 }, 'shareWorkspace', ['ws1', 'tm1', 3, {}]],
    ['manageTeam', { action: 'share', workspaceId: 'ws1', teamId: 'tm1', version: 3, tasks: false, memory: false }, 'shareWorkspace', ['ws1', 'tm1', 3, { tasks: false, memory: false }]],
    ['manageTeam', { action: 'unshare', workspaceId: 'ws1', teamId: 'tm1', version: 3 }, 'unshareWorkspace', ['ws1', 'tm1', 3]],
    ['manageTeam', { action: 'share', workspaceId: 'ws1', teamId: 'tm1', version: 3, autoOptInSkills: false }, 'shareWorkspace', ['ws1', 'tm1', 3, { autoOptInSkills: false }]],
    ['readTeamSkills', { action: 'workspace', workspaceId: 'ws1' }, 'listWorkspaceTeamSkills', ['ws1', '']],
    ['readTeamSkills', { action: 'workspace', workspaceId: 'ws1', q: 'dep' }, 'listWorkspaceTeamSkills', ['ws1', 'dep']],
    ['readTeamSkills', { action: 'list', teamId: 'tm1', teamWorkspaceId: 'tw1' }, 'listTeamWorkspaceSkills', ['tm1', 'tw1']],
    ['readTeamSkills', { action: 'get', teamId: 'tm1', teamWorkspaceId: 'tw1', skillId: 's1' }, 'getTeamWorkspaceSkill', ['tm1', 'tw1', 's1']],
    ['readTeamSkills', { action: 'file', teamId: 'tm1', teamWorkspaceId: 'tw1', skillId: 's1', path: 'SKILL.md' }, 'getTeamWorkspaceSkillFile', ['tm1', 'tw1', 's1', 'SKILL.md']],
    ['manageTeamSkills', { action: 'optIn', workspaceId: 'ws1', skillId: 's1' }, 'setWorkspaceTeamSkill', ['ws1', 's1', true]],
    ['manageTeamSkills', { action: 'optIn', workspaceId: 'ws1', skillId: 's1', on: false }, 'setWorkspaceTeamSkill', ['ws1', 's1', false]],
    ['manageTeamSkills', { action: 'give', workspaceId: 'ws1', name: 'deploy', teamWorkspaceId: 'tw1' }, 'giveSkillToTeam', ['ws1', 'deploy', 'tw1']],
    ['manageTeamSkills', { action: 'create', teamId: 'tm1', teamWorkspaceId: 'tw1', content: '---' }, 'createTeamWorkspaceSkill', ['tm1', 'tw1', '---']],
    ['manageTeamSkills', { action: 'import', teamId: 'tm1', teamWorkspaceId: 'tw1', url: 'https://github.com/a/b' }, 'importTeamWorkspaceSkills', ['tm1', 'tw1', 'https://github.com/a/b', false, []]],
    ['manageTeamSkills', { action: 'import', teamId: 'tm1', teamWorkspaceId: 'tw1', url: 'u', overwrite: true, skills: ['x'] }, 'importTeamWorkspaceSkills', ['tm1', 'tw1', 'u', true, ['x']]],
    ['manageTeamSkills', { action: 'delete', teamId: 'tm1', teamWorkspaceId: 'tw1', skillId: 's1' }, 'deleteTeamWorkspaceSkill', ['tm1', 'tw1', 's1']],
    ['manageTeamSkills', { action: 'saveFile', teamId: 'tm1', teamWorkspaceId: 'tw1', skillId: 's1', path: 'a.md', content: 'x', version: 2 }, 'saveTeamWorkspaceSkillFile', ['tm1', 'tw1', 's1', 'a.md', 'x', 2]],
    ['manageTeamSkills', { action: 'deleteFile', teamId: 'tm1', teamWorkspaceId: 'tw1', skillId: 's1', path: 'a.md' }, 'deleteTeamWorkspaceSkillFile', ['tm1', 'tw1', 's1', 'a.md']],
    ['readTeams', { action: 'teammateMemories', workspaceId: 'ws1' }, 'listTeammateMemories', ['ws1']],
    ['readTeams', { action: 'teammateMemory', workspaceId: 'ws1', teammateWorkspaceId: 'ws2' }, 'listTeammateMemoryNames', ['ws1', 'ws2']],
    ['readTeams', { action: 'teammateMemory', workspaceId: 'ws1', teammateWorkspaceId: 'ws2', name: 'memory.md' }, 'getTeammateMemory', ['ws1', 'ws2', 'memory.md']],
    ['manageTeam', { action: 'teammateMemory', workspaceId: 'ws1', userId: 'u1', included: false }, 'setTeammateMemory', ['ws1', 'u1', false]],
    ['manageTeam', { action: 'teammateMemory', workspaceId: 'ws1', userId: 'u1' }, 'setTeammateMemory', ['ws1', 'u1', true]],
    ['readTeams', { action: 'workspaces', teamId: 'tm1' }, 'fetchTeamWorkspaces', ['tm1']],
    ['readTeams', { action: 'tasks', teamId: 'tm1' }, 'fetchTeamTasks', ['tm1', { status: '', workspace: '', member: '', limit: 10, offset: 0 }]],
    [
      'readTeams',
      { action: 'tasks', teamId: 'tm1', status: 'ongoing', workspace: 'backend', member: 'u1', limit: 5, offset: 5 },
      'fetchTeamTasks',
      ['tm1', { status: 'ongoing', workspace: 'backend', member: 'u1', limit: 5, offset: 5 }],
    ],
    ['readTeams', { action: 'task', teamId: 'tm1', taskId: 't1' }, 'getTeamTask', ['tm1', 't1']],
    ['readTeams', { action: 'panoShares', docId: 'd1' }, 'listPanoShares', ['d1']],
    ['readTeams', { action: 'panoDocs', teamId: 'tm1' }, 'listTeamPanoDocs', ['tm1']],
    ['readTeams', { action: 'panoDoc', teamId: 'tm1', docId: 'd1' }, 'getTeamPanoDoc', ['tm1', 'd1']],
    ['manageTeam', { action: 'sharePano', docId: 'd1', teamId: 'tm1', version: 3 }, 'sharePanoDoc', ['d1', 'tm1', 3]],
    ['manageTeam', { action: 'unsharePano', docId: 'd1', teamId: 'tm1', version: 3 }, 'unsharePanoDoc', ['d1', 'tm1', 3]],
    ['cloneTeamTask', { teamId: 'tm1', taskId: 't1', workspaceId: 'ws1' }, 'cloneTeamTask', ['tm1', 't1', 'ws1', 'human']],
    ['cloneTeamTask', { teamId: 'tm1', taskId: 't1', workspaceId: 'ws1', assignee: 'agent' }, 'cloneTeamTask', ['tm1', 't1', 'ws1', 'agent']],
  ];

  it.each(CASES)('%s(%o) calls %s', async (toolName, input, method, args) => {
    const { stub, calls } = recordingApi();
    const found = build({ api: stub }).find((t) => t.name === toolName);

    await found.execute(input, { signal: undefined });

    expect(calls).toEqual([{ method, args }]);
  });
});

describe('the grouped team tools', () => {
  it.each(['readTeams', 'manageTeam', 'readTeamSkills', 'manageTeamSkills'])('%s refuses an action it does not list, naming the ones it does', (name) => {
    const found = build().find((t) => t.name === name);

    expect(() => found.execute({ action: 'explode' }, {})).toThrow(/takes an action of .*(list|rename|optIn)/);
    expect(() => found.execute(undefined, {})).toThrow('not undefined');
  });

  it('shows each change on the page that holds it', () => {
    const page = (input) => build().find((t) => t.name === 'manageTeam').screen.before(input);

    expect(page({ action: 'share', workspaceId: 'ws1', teamId: 'tm1' })).toBe('/workspaces/ws1/settings?tab=sharing');
    expect(page({ action: 'unshare', workspaceId: 'ws1', teamId: 'tm1' })).toBe('/workspaces/ws1/settings?tab=sharing');
    expect(page({ action: 'teammateMemory', workspaceId: 'ws1', userId: 'u1' })).toBe('/workspaces/ws1/settings?tab=sharing');
    expect(page({ action: 'accept', token: 'tok' })).toBe('/invitations');
    expect(page({ action: 'decline', invitationId: 'i1' })).toBe('/invitations');
    expect(page({ action: 'invite', teamId: 't/1' })).toBe('/teams/t%2F1/settings?tab=invitations');
    expect(page({ action: 'revokeInvitation', teamId: 'tm1' })).toBe('/teams/tm1/settings?tab=invitations');
    expect(page({ action: 'removeMember', teamId: 'tm1' })).toBe('/teams/tm1/settings?tab=members');
    expect(page({ action: 'teamWorkspace', teamId: 'tm1', teamWorkspaceId: 'tw1' })).toBe('/teams/tm1/team-workspaces/tw1/settings?tab=general');
    expect(page({ action: 'sharePano', docId: 'd/1', teamId: 'tm1' })).toBe('/pano/d%2F1');
    expect(page({ action: 'unsharePano', docId: 'd1', teamId: 'tm1' })).toBe('/pano/d1');
    expect(page(undefined)).toBe('/teams//settings?tab=members');
  });

  it('shows a team skill change on the workspace\'s Skills tab, or the team\'s Skills page', () => {
    const page = (input) => build().find((t) => t.name === 'manageTeamSkills').screen.before(input);

    expect(page({ action: 'optIn', workspaceId: 'ws1', skillId: 's1' })).toBe('/workspaces/ws1/settings?tab=skills');
    expect(page({ action: 'give', workspaceId: 'w/1', name: 'deploy' })).toBe('/workspaces/w%2F1/settings?tab=skills');
    expect(page({ action: 'create', teamId: 'tm1', teamWorkspaceId: 'tw1' })).toBe('/teams/tm1/skills');
    expect(page({ action: 'deleteFile', teamId: 't/1' })).toBe('/teams/t%2F1/skills');
    expect(page({ action: 'delete' })).toBe('/');
  });

  it('opens a new team\'s invitations, or the create form when the answer names none', () => {
    const after = build().find((t) => t.name === 'createTeam').screen.after;

    expect(after({ name: 'Core' }, { id: 'tm8', name: 'Core' })).toBe('/teams/tm8/settings?tab=invitations');
    expect(after({ name: 'Core' }, {})).toBe('/team/new');
  });

  it('names no role or memory, and every change but accept and decline takes a version', () => {
    const tools = build();
    const reads = tools.find((t) => t.name === 'readTeams');
    const writes = tools.find((t) => t.name === 'manageTeam');

    expect(reads.inputSchema.properties.action.enum).not.toContain('memory');
    expect(writes.inputSchema.properties.action.enum).not.toContain('setRole');
    expect(writes.inputSchema.properties.role).toBeUndefined();
    expect(writes.inputSchema.properties.version.type).toBe('integer');
  });

  it('opens the clone in your workspace, or the workspace when the answer names none', () => {
    const after = build().find((t) => t.name === 'cloneTeamTask').screen.after;

    expect(after({ workspaceId: 'ws1' }, { task: { id: 't9' } })).toBe('/workspaces/ws1/tasks/t9');
    expect(after({ workspaceId: 'ws1' }, {})).toBe('/workspaces/ws1');
  });
});
